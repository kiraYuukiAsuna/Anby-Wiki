package auth

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	jwtAlgorithmES256 = "ES256"
	jwtTypeAccess     = "at+jwt"
	jwtAudience       = "anby-wiki"
	jwtDefaultIssuer  = "anby-wiki"
	jwkCoordLenP256   = 32
	keyRingCacheTTL   = 5 * time.Minute
)

// JWK is a public EC P-256 JSON Web Key exposed via /.well-known/jwks.json.
type JWK struct {
	Kty string `json:"kty"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	Alg string `json:"alg"`
}

// JWKS is a JSON Web Key Set (RFC 7517).
type JWKS struct {
	Keys []JWK `json:"keys"`
}

type jwtHeader struct {
	Alg string `json:"alg"`
	Typ string `json:"typ"`
	Kid string `json:"kid"`
}

// JWTClaims represents RFC 9068 OAuth 2.0 JWT Access Token claims.
type JWTClaims struct {
	Issuer    string `json:"iss"`
	Subject   string `json:"sub"`
	Audience  string `json:"aud"`
	ClientID  string `json:"client_id"`
	JTI       string `json:"jti"`
	GrantID   string `json:"sid"`
	Scope     string `json:"scope"`
	ActorType string `json:"actor_type"`
	MFA       bool   `json:"mfa"`
	IssuedAt  int64  `json:"iat"`
	NotBefore int64  `json:"nbf"`
	ExpiresAt int64  `json:"exp"`
}

type oauthSigningKey struct {
	kid        string
	privateKey *ecdsa.PrivateKey
	jwk        JWK
}

type oauthKeyRing struct {
	mu         sync.RWMutex
	active     *oauthSigningKey
	verifyKeys map[string]*ecdsa.PublicKey
	jwks       []JWK
	loadedAt   time.Time
}

// RequireEncryptedKeys enforces that OAuth signing keys are never persisted
// without AES-256-GCM encryption (used in production).
func (s *Service) RequireEncryptedKeys() {
	s.requireEncryptedKeys = true
}

func (s *Service) PublicJWKS(ctx context.Context) (JWKS, error) {
	if _, err := s.activeSigningKey(ctx); err != nil {
		return JWKS{}, err
	}
	if err := s.reloadKeyRing(ctx); err != nil {
		return JWKS{}, err
	}
	s.keys.mu.RLock()
	defer s.keys.mu.RUnlock()
	copied := append([]JWK(nil), s.keys.jwks...)
	if copied == nil {
		copied = []JWK{}
	}
	return JWKS{Keys: copied}, nil
}

func (s *Service) signAccessJWT(ctx context.Context, claims JWTClaims) (string, error) {
	key, err := s.activeSigningKey(ctx)
	if err != nil {
		return "", err
	}
	if claims.Issuer == "" {
		claims.Issuer = jwtDefaultIssuer
	}
	if claims.Audience == "" {
		claims.Audience = jwtAudience
	}
	headerBytes, err := json.Marshal(jwtHeader{
		Alg: jwtAlgorithmES256,
		Typ: jwtTypeAccess,
		Kid: key.kid,
	})
	if err != nil {
		return "", fmt.Errorf("auth: marshal jwt header: %w", err)
	}
	payloadBytes, err := json.Marshal(claims)
	if err != nil {
		return "", fmt.Errorf("auth: marshal jwt claims: %w", err)
	}
	signingInput := base64.RawURLEncoding.EncodeToString(headerBytes) + "." +
		base64.RawURLEncoding.EncodeToString(payloadBytes)
	signature, err := signES256(key.privateKey, []byte(signingInput))
	if err != nil {
		return "", fmt.Errorf("auth: sign jwt: %w", err)
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

func (s *Service) verifyAccessJWT(ctx context.Context, rawToken string) (JWTClaims, error) {
	parts := strings.Split(rawToken, ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return JWTClaims{}, ErrUnauthenticated
	}
	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return JWTClaims{}, ErrUnauthenticated
	}
	var header jwtHeader
	if err := json.Unmarshal(headerBytes, &header); err != nil {
		return JWTClaims{}, ErrUnauthenticated
	}
	if header.Alg != jwtAlgorithmES256 || header.Kid == "" || header.Typ != jwtTypeAccess {
		return JWTClaims{}, ErrUnauthenticated
	}
	pub, err := s.lookupVerifyKey(ctx, header.Kid)
	if err != nil {
		return JWTClaims{}, err
	}
	if pub == nil {
		return JWTClaims{}, ErrUnauthenticated
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return JWTClaims{}, ErrUnauthenticated
	}
	if !verifyES256(pub, []byte(parts[0]+"."+parts[1]), sig) {
		return JWTClaims{}, ErrUnauthenticated
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return JWTClaims{}, ErrUnauthenticated
	}
	var claims JWTClaims
	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		return JWTClaims{}, ErrUnauthenticated
	}
	nowUnix := s.now().UTC().Unix()
	if claims.Issuer != jwtDefaultIssuer || claims.Audience != jwtAudience ||
		claims.ExpiresAt <= nowUnix || claims.NotBefore > nowUnix+60 {
		return JWTClaims{}, ErrUnauthenticated
	}
	return claims, nil
}

func (s *Service) activeSigningKey(ctx context.Context) (*oauthSigningKey, error) {
	now := s.now()
	s.keys.mu.RLock()
	active := s.keys.active
	fresh := active != nil && !s.keys.loadedAt.IsZero() && now.Sub(s.keys.loadedAt) < keyRingCacheTTL
	s.keys.mu.RUnlock()
	if fresh {
		return active, nil
	}
	if err := s.reloadKeyRing(ctx); err != nil {
		return nil, err
	}
	s.keys.mu.RLock()
	active = s.keys.active
	s.keys.mu.RUnlock()
	if active != nil {
		return active, nil
	}
	if err := s.ensureActiveSigningKey(ctx); err != nil {
		return nil, err
	}
	if err := s.reloadKeyRing(ctx); err != nil {
		return nil, err
	}
	s.keys.mu.RLock()
	active = s.keys.active
	s.keys.mu.RUnlock()
	if active == nil {
		return nil, ErrSecurityUnavailable
	}
	return active, nil
}

func (s *Service) lookupVerifyKey(ctx context.Context, kid string) (*ecdsa.PublicKey, error) {
	now := s.now()
	s.keys.mu.RLock()
	pub := s.keys.verifyKeys[kid]
	fresh := pub != nil && !s.keys.loadedAt.IsZero() && now.Sub(s.keys.loadedAt) < keyRingCacheTTL
	s.keys.mu.RUnlock()
	if fresh {
		return pub, nil
	}
	if err := s.reloadKeyRing(ctx); err != nil {
		return nil, err
	}
	s.keys.mu.RLock()
	pub = s.keys.verifyKeys[kid]
	s.keys.mu.RUnlock()
	return pub, nil
}

func (s *Service) ensureActiveSigningKey(ctx context.Context) error {
	return s.txm.InTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('oauth_signing_key', 0))`); err != nil {
			return err
		}
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM oauth_signing_key WHERE status='active')`).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return nil
		}
		kidUUID, err := s.ids.New()
		if err != nil {
			return fmt.Errorf("auth: generate signing key id: %w", err)
		}
		kid := kidUUID.String()
		privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return fmt.Errorf("auth: generate ES256 key: %w", err)
		}
		jwk, err := publicKeyToJWK(kid, &privateKey.PublicKey)
		if err != nil {
			return err
		}
		jwkBytes, err := json.Marshal(jwk)
		if err != nil {
			return err
		}
		ciphertext, err := s.sealSigningKey(kid, privateKey)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO oauth_signing_key
			(kid,algorithm,public_jwk_json,private_key_ciphertext,status)
			VALUES ($1,$2,$3,$4,'active')`,
			kid, jwtAlgorithmES256, jwkBytes, ciphertext)
		return err
	})
}

func (s *Service) reloadKeyRing(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT kid,public_jwk_json,private_key_ciphertext,status
		FROM oauth_signing_key
		WHERE status IN ('active','verify_only')
		ORDER BY created_at DESC`)
	if err != nil {
		return fmt.Errorf("auth: load oauth signing keys: %w", err)
	}
	defer rows.Close()

	verifyKeys := make(map[string]*ecdsa.PublicKey)
	jwks := make([]JWK, 0)
	var active *oauthSigningKey
	for rows.Next() {
		var kid, ciphertext, status string
		var jwkBytes []byte
		if err := rows.Scan(&kid, &jwkBytes, &ciphertext, &status); err != nil {
			return fmt.Errorf("auth: scan oauth signing key: %w", err)
		}
		var jwk JWK
		if err := json.Unmarshal(jwkBytes, &jwk); err != nil {
			return fmt.Errorf("auth: decode oauth jwk: %w", err)
		}
		pub, err := jwkToPublicKey(jwk)
		if err != nil {
			return err
		}
		verifyKeys[kid] = pub
		jwks = append(jwks, jwk)
		if status == "active" && active == nil {
			priv, err := s.openSigningKey(kid, ciphertext)
			if err != nil {
				return err
			}
			active = &oauthSigningKey{kid: kid, privateKey: priv, jwk: jwk}
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("auth: iterate oauth signing keys: %w", err)
	}
	s.keys.mu.Lock()
	s.keys.active = active
	s.keys.verifyKeys = verifyKeys
	s.keys.jwks = jwks
	s.keys.loadedAt = s.now()
	s.keys.mu.Unlock()
	return nil
}

func (s *Service) sealSigningKey(kid string, key *ecdsa.PrivateKey) (string, error) {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", fmt.Errorf("auth: marshal ES256 private key: %w", err)
	}
	encoded := base64.StdEncoding.EncodeToString(der)
	if s.securityCipher != nil {
		sealed, err := s.sealSecurity(encoded, "oauth-signing-key/"+kid)
		if err != nil {
			return "", err
		}
		return "enc:" + sealed, nil
	}
	if s.requireEncryptedKeys {
		return "", ErrSecurityUnavailable
	}
	return "dev:" + encoded, nil
}

func (s *Service) openSigningKey(kid, stored string) (*ecdsa.PrivateKey, error) {
	var encoded string
	switch {
	case strings.HasPrefix(stored, "enc:"):
		plain, err := s.openSecurity(strings.TrimPrefix(stored, "enc:"), "oauth-signing-key/"+kid)
		if err != nil {
			return nil, err
		}
		encoded = plain
	case strings.HasPrefix(stored, "dev:"):
		if s.requireEncryptedKeys {
			return nil, ErrSecurityUnavailable
		}
		encoded = strings.TrimPrefix(stored, "dev:")
	default:
		return nil, ErrSecurityUnavailable
	}
	der, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, ErrSecurityUnavailable
	}
	parsed, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return nil, ErrSecurityUnavailable
	}
	ecKey, ok := parsed.(*ecdsa.PrivateKey)
	if !ok {
		return nil, ErrSecurityUnavailable
	}
	return ecKey, nil
}

func publicKeyToJWK(kid string, pub *ecdsa.PublicKey) (JWK, error) {
	if pub == nil || pub.Curve != elliptic.P256() {
		return JWK{}, errors.New("auth: unsupported signing key curve")
	}
	xBytes := make([]byte, jwkCoordLenP256)
	yBytes := make([]byte, jwkCoordLenP256)
	pub.X.FillBytes(xBytes)
	pub.Y.FillBytes(yBytes)
	return JWK{
		Kty: "EC",
		Crv: "P-256",
		X:   base64.RawURLEncoding.EncodeToString(xBytes),
		Y:   base64.RawURLEncoding.EncodeToString(yBytes),
		Kid: kid,
		Use: "sig",
		Alg: jwtAlgorithmES256,
	}, nil
}

func jwkToPublicKey(jwk JWK) (*ecdsa.PublicKey, error) {
	if jwk.Kty != "EC" || jwk.Crv != "P-256" {
		return nil, errors.New("auth: unsupported JWK type")
	}
	xBytes, err := base64.RawURLEncoding.DecodeString(jwk.X)
	if err != nil || len(xBytes) != jwkCoordLenP256 {
		return nil, errors.New("auth: invalid JWK x coordinate")
	}
	yBytes, err := base64.RawURLEncoding.DecodeString(jwk.Y)
	if err != nil || len(yBytes) != jwkCoordLenP256 {
		return nil, errors.New("auth: invalid JWK y coordinate")
	}
	return &ecdsa.PublicKey{
		Curve: elliptic.P256(),
		X:     new(big.Int).SetBytes(xBytes),
		Y:     new(big.Int).SetBytes(yBytes),
	}, nil
}

func signES256(priv *ecdsa.PrivateKey, signingInput []byte) ([]byte, error) {
	digest := sha256.Sum256(signingInput)
	r, s, err := ecdsa.Sign(rand.Reader, priv, digest[:])
	if err != nil {
		return nil, err
	}
	out := make([]byte, jwkCoordLenP256*2)
	r.FillBytes(out[:jwkCoordLenP256])
	s.FillBytes(out[jwkCoordLenP256:])
	return out, nil
}

func verifyES256(pub *ecdsa.PublicKey, signingInput, sig []byte) bool {
	if len(sig) != jwkCoordLenP256*2 {
		return false
	}
	r := new(big.Int).SetBytes(sig[:jwkCoordLenP256])
	s := new(big.Int).SetBytes(sig[jwkCoordLenP256:])
	if r.Sign() <= 0 || s.Sign() <= 0 {
		return false
	}
	digest := sha256.Sum256(signingInput)
	return ecdsa.Verify(pub, digest[:], r, s)
}
