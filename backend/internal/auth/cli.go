package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var (
	ErrInvalidCLIInput              = errors.New("auth: invalid CLI authorization input")
	ErrInvalidCLIAuthorizationCode  = errors.New("auth: invalid CLI authorization code")
	ErrCLIAuthorizationCodeNotFound = errors.New("auth: CLI authorization code not found")
	ErrCLITokenNotFound             = errors.New("auth: CLI token not found")
	ErrActiveCLITokenDeletion       = errors.New("auth: active CLI token cannot be deleted")
)

// CLIAuthorizationCode is a one-time OAuth 2.0 authorization code issued for
// the built-in first-party anby-cli client (redirect_uri = urn:ietf:wg:oauth:2.0:oob).
type CLIAuthorizationCode struct {
	CLIActorIdentity
	Code           string
	Name           string
	ExpiresAt      time.Time
	TokenExpiresAt time.Time
}

// CLIAuthorizationCodeSummary is an unredeemed CLI OAuth code audit entry.
type CLIAuthorizationCodeSummary struct {
	CLIActorIdentity
	ID             uuid.UUID
	Name           string
	ExpiresAt      time.Time
	TokenExpiresAt time.Time
	CreatedAt      time.Time
}

// CLIToken is the redacted OAuth 2.0 grant record exposed to the account that
// owns it (covers built-in anby-cli grants and machine actor grants).
type CLIToken struct {
	CLIActorIdentity
	ID          uuid.UUID
	ClientID    string
	ClientName  string
	Name        string
	TokenPrefix string
	Scope       string
	Status      string
	ExpiresAt   time.Time
	LastUsedAt  *time.Time
	RevokedAt   *time.Time
	CreatedAt   time.Time
}

type CreateCLIAuthCodeParams struct {
	IssuedBy uuid.UUID
	ActorID  uuid.UUID
	Name     string
}

func (s *Service) CreateCLIAuthorizationCode(
	ctx context.Context,
	in CreateCLIAuthCodeParams,
) (CLIAuthorizationCode, error) {
	name, err := validateCLITokenName(in.Name)
	actorID := in.ActorID
	if actorID == uuid.Nil {
		actorID = in.IssuedBy
	}
	if err != nil || in.IssuedBy == uuid.Nil {
		return CLIAuthorizationCode{}, ErrInvalidCLIInput
	}
	raw, err := randomToken(32)
	if err != nil {
		return CLIAuthorizationCode{}, err
	}
	code := oauthCodePrefix + raw
	codeHash := tokenHash(code)
	id, err := s.ids.New()
	if err != nil {
		return CLIAuthorizationCode{}, fmt.Errorf("auth: generate CLI authorization id: %w", err)
	}
	now := s.now().UTC()
	var result CLIAuthorizationCode
	err = s.txm.InTx(ctx, func(tx pgx.Tx) error {
		mfaVerified := false
		if principal, ok := PrincipalFrom(ctx); ok {
			account, err := s.securityAccountForPrincipal(ctx, tx, principal)
			if err != nil {
				return err
			}
			if err := tx.QueryRow(ctx, `SELECT mfa_verified FROM oauth_grant WHERE id=$1`, principal.CredentialID).Scan(&mfaVerified); err != nil {
				return err
			}
			if account.TOTP != "" && !mfaVerified {
				return ErrUnauthenticated
			}
		} else {
			// Direct domain callers without request principal (e.g. unit tests)
			// inherit verified status if the account has no TOTP configured.
			var totp string
			if err := tx.QueryRow(ctx, `SELECT totp_ciphertext FROM local_account WHERE actor_id=$1`, in.IssuedBy).Scan(&totp); err == nil && totp == "" {
				mfaVerified = false
			}
		}
		if err := lockCLICredentialAccount(ctx, tx, actorID); err != nil {
			return err
		}
		identity, err := lockCLIActor(ctx, tx, actorID, in.IssuedBy)
		if err != nil {
			return err
		}
		_, refreshTTL, err := s.oauthTokenTTLs(ctx, tx)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM oauth_authorization_code
			WHERE actor_id=$1 AND client_id=$2 AND (used_at IS NOT NULL OR expires_at<=now())`,
			actorID, OAuthClientCLI); err != nil {
			return err
		}
		expiresAt := now.Add(oauthAuthorizationCodeTTL)
		if _, err := tx.Exec(ctx, `INSERT INTO oauth_authorization_code
			(id,code_hash,client_id,actor_id,issued_by,label,redirect_uri,scope,
			 code_challenge,code_challenge_method,state,mfa_verified,expires_at,created_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'','','',$9,$10,$11)`,
			id, codeHash[:], OAuthClientCLI, actorID, in.IssuedBy, name,
			OAuthOOBRedirectURI, strings.Join(CLIDefaultScopes, " "),
			mfaVerified, expiresAt, now,
		); err != nil {
			return err
		}
		result = CLIAuthorizationCode{
			CLIActorIdentity: identity,
			Code:             code,
			Name:             name,
			ExpiresAt:        expiresAt,
			TokenExpiresAt:   now.Add(refreshTTL),
		}
		return nil
	})
	if err != nil {
		return CLIAuthorizationCode{}, fmt.Errorf("auth: create CLI authorization code: %w", err)
	}
	return result, nil
}

// Serialize credential issuance with password/MFA changes and mass revocation.
// This lock precedes Actor and authorization-code locks.
func lockCLICredentialAccount(ctx context.Context, tx pgx.Tx, actorID uuid.UUID) error {
	var ownerID uuid.UUID
	err := tx.QueryRow(ctx, `SELECT la.actor_id FROM local_account la JOIN actor a ON a.user_id=la.id
		WHERE a.id=$1 FOR UPDATE OF la`, actorID).Scan(&ownerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	return err
}

func (s *Service) ListCLIAuthorizationCodes(
	ctx context.Context,
	actorID uuid.UUID,
) ([]CLIAuthorizationCodeSummary, error) {
	if actorID == uuid.Nil {
		return nil, ErrUnauthenticated
	}
	_, refreshTTL, err := s.oauthTokenTTLs(ctx, s.pool)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT
		c.id,c.label,c.expires_at,c.created_at,
		a.id,COALESCE(a.wiki_id,$2),a.actor_type,a.display_name
		FROM oauth_authorization_code c JOIN actor a ON a.id=c.actor_id
		LEFT JOIN local_account la ON la.id=a.user_id
		WHERE c.client_id=$3
		  AND (c.actor_id=$1 OR (a.actor_type IN ('ai','import') AND la.actor_id=$1))
		  AND c.used_at IS NULL AND c.expires_at>now()
		ORDER BY c.created_at DESC,c.id DESC`, actorID, uuid.Nil, OAuthClientCLI)
	if err != nil {
		return nil, fmt.Errorf("auth: list CLI authorization codes: %w", err)
	}
	defer rows.Close()
	result := []CLIAuthorizationCodeSummary{}
	for rows.Next() {
		var item CLIAuthorizationCodeSummary
		if err := rows.Scan(
			&item.ID, &item.Name, &item.ExpiresAt, &item.CreatedAt,
			&item.ActorID, &item.WikiID, &item.ActorType, &item.DisplayName,
		); err != nil {
			return nil, fmt.Errorf("auth: scan CLI authorization code: %w", err)
		}
		item.TokenExpiresAt = item.CreatedAt.Add(refreshTTL)
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("auth: iterate CLI authorization codes: %w", err)
	}
	return result, nil
}

func (s *Service) DeleteCLIAuthorizationCode(
	ctx context.Context,
	actorID, codeID uuid.UUID,
) error {
	if actorID == uuid.Nil || codeID == uuid.Nil {
		return ErrCLIAuthorizationCodeNotFound
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM oauth_authorization_code c USING actor a
		LEFT JOIN local_account la ON la.id=a.user_id
		WHERE c.actor_id=a.id AND c.id=$1 AND c.client_id=$3
		  AND (c.actor_id=$2 OR (a.actor_type IN ('ai','import') AND la.actor_id=$2))
		  AND c.used_at IS NULL AND c.expires_at>now()`,
		codeID, actorID, OAuthClientCLI)
	if err != nil {
		return fmt.Errorf("auth: delete CLI authorization code: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrCLIAuthorizationCodeNotFound
	}
	return nil
}

func (s *Service) ListCLITokens(
	ctx context.Context,
	actorID uuid.UUID,
) ([]CLIToken, error) {
	if actorID == uuid.Nil {
		return nil, ErrUnauthenticated
	}
	rows, err := s.pool.Query(ctx, `SELECT
		g.id,g.client_id,oc.name,g.label,g.scope,g.expires_at,g.last_seen_at,g.revoked_at,g.created_at,
		COALESCE((SELECT rt.token_prefix FROM oauth_refresh_token rt WHERE rt.grant_id=g.id ORDER BY rt.created_at DESC LIMIT 1),
		         (SELECT at.token_prefix FROM oauth_access_token at WHERE at.grant_id=g.id ORDER BY at.created_at DESC LIMIT 1),
		         ''),
		a.id,COALESCE(a.wiki_id,$2),a.actor_type,a.display_name
		FROM oauth_grant g
		JOIN oauth_client oc ON oc.client_id=g.client_id
		JOIN actor a ON a.id=g.actor_id
		LEFT JOIN local_account la ON la.id=a.user_id
		WHERE g.client_id<>$3
		  AND (g.actor_id=$1 OR (a.actor_type IN ('ai','import') AND la.actor_id=$1))
		ORDER BY g.created_at DESC,g.id DESC`, actorID, uuid.Nil, OAuthClientWeb)
	if err != nil {
		return nil, fmt.Errorf("auth: list CLI grants: %w", err)
	}
	defer rows.Close()
	now := s.now().UTC()
	result := []CLIToken{}
	for rows.Next() {
		var item CLIToken
		var lastSeen time.Time
		if err := rows.Scan(
			&item.ID, &item.ClientID, &item.ClientName, &item.Name, &item.Scope,
			&item.ExpiresAt, &lastSeen, &item.RevokedAt, &item.CreatedAt, &item.TokenPrefix,
			&item.ActorID, &item.WikiID, &item.ActorType, &item.DisplayName,
		); err != nil {
			return nil, fmt.Errorf("auth: scan CLI grant: %w", err)
		}
		if item.Name == "" {
			item.Name = item.ClientName
		}
		if !lastSeen.IsZero() {
			value := lastSeen
			item.LastUsedAt = &value
		}
		item.Status = cliTokenStatus(item, now)
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("auth: iterate CLI grants: %w", err)
	}
	return result, nil
}

func (s *Service) RevokeCLIToken(
	ctx context.Context,
	actorID, grantID uuid.UUID,
) error {
	if actorID == uuid.Nil || grantID == uuid.Nil {
		return ErrCLITokenNotFound
	}
	return s.txm.InTx(ctx, func(tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(
			SELECT 1 FROM oauth_grant g JOIN actor a ON a.id=g.actor_id
			LEFT JOIN local_account la ON la.id=a.user_id
			WHERE g.id=$1 AND g.client_id<>$3
			  AND (g.actor_id=$2 OR (a.actor_type IN ('ai','import') AND la.actor_id=$2))
		)`, grantID, actorID, OAuthClientWeb).Scan(&exists); err != nil {
			return fmt.Errorf("auth: lookup CLI grant: %w", err)
		}
		if !exists {
			return ErrCLITokenNotFound
		}
		return revokeGrantFamilyTx(ctx, tx, grantID)
	})
}

func (s *Service) DeleteCLITokenRecord(
	ctx context.Context,
	actorID, grantID uuid.UUID,
) error {
	if actorID == uuid.Nil || grantID == uuid.Nil {
		return ErrCLITokenNotFound
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM oauth_grant g USING actor a
		LEFT JOIN local_account la ON la.id=a.user_id
		WHERE g.actor_id=a.id AND g.id=$1 AND g.client_id<>$3
		  AND (g.actor_id=$2 OR (a.actor_type IN ('ai','import') AND la.actor_id=$2))
		  AND (g.revoked_at IS NOT NULL OR g.expires_at<=now())`,
		grantID, actorID, OAuthClientWeb)
	if err != nil {
		return fmt.Errorf("auth: delete CLI grant record: %w", err)
	}
	if tag.RowsAffected() == 1 {
		return nil
	}
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM oauth_grant g JOIN actor a ON a.id=g.actor_id
		LEFT JOIN local_account la ON la.id=a.user_id
		WHERE g.id=$1 AND g.client_id<>$3
		  AND (g.actor_id=$2 OR (a.actor_type IN ('ai','import') AND la.actor_id=$2))
	)`, grantID, actorID, OAuthClientWeb).Scan(&exists); err != nil {
		return fmt.Errorf("auth: inspect CLI grant record: %w", err)
	}
	if !exists {
		return ErrCLITokenNotFound
	}
	return ErrActiveCLITokenDeletion
}

func (s *Service) DeleteInactiveCLITokenRecords(
	ctx context.Context,
	actorID uuid.UUID,
) (int64, error) {
	if actorID == uuid.Nil {
		return 0, ErrUnauthenticated
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM oauth_grant g USING actor a
		LEFT JOIN local_account la ON la.id=a.user_id
		WHERE g.actor_id=a.id AND g.client_id<>$2
		  AND (g.actor_id=$1 OR (a.actor_type IN ('ai','import') AND la.actor_id=$1))
		  AND (g.revoked_at IS NOT NULL OR g.expires_at<=now())`,
		actorID, OAuthClientWeb)
	if err != nil {
		return 0, fmt.Errorf("auth: delete inactive CLI grant records: %w", err)
	}
	return tag.RowsAffected(), nil
}

func validateCLITokenName(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" || !utf8.ValidString(value) ||
		utf8.RuneCountInString(value) > 120 {
		return "", ErrInvalidCLIInput
	}
	return value, nil
}

func cliTokenStatus(value CLIToken, now time.Time) string {
	if value.RevokedAt != nil {
		return "revoked"
	}
	if !value.ExpiresAt.After(now) {
		return "expired"
	}
	return "active"
}
