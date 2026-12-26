package collaboration

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"

	"github.com/google/uuid"
)

// ValidPresenceCursor accepts an empty heartbeat or a complete v1 text selection.
func ValidPresenceCursor(raw json.RawMessage) bool {
	_, ok := CanonicalPresenceCursor(raw)
	return ok
}

// CanonicalPresenceCursor strictly validates exact lowercase v1 cursor keys
// and returns re-marshaled canonical cursor JSON.
func CanonicalPresenceCursor(raw json.RawMessage) (json.RawMessage, bool) {
	var object map[string]json.RawMessage
	if err := decodeStrictSingleJSON(raw, &object); err != nil || object == nil {
		return nil, false
	}
	if len(object) == 0 {
		return json.RawMessage(`{}`), true
	}
	if len(object) != 3 {
		return nil, false
	}
	versionRaw, hasVersion := object["version"]
	anchorRaw, hasAnchor := object["anchor"]
	headRaw, hasHead := object["head"]
	if !hasVersion || !hasAnchor || !hasHead {
		return nil, false
	}
	var version int
	if err := decodeStrictSingleJSON(versionRaw, &version); err != nil || version != 1 {
		return nil, false
	}
	anchor, ok := parsePresencePosition(anchorRaw)
	if !ok {
		return nil, false
	}
	head, ok := parsePresencePosition(headRaw)
	if !ok {
		return nil, false
	}
	encoded, err := json.Marshal(struct {
		Version int              `json:"version"`
		Anchor  presencePosition `json:"anchor"`
		Head    presencePosition `json:"head"`
	}{
		Version: 1,
		Anchor:  anchor,
		Head:    head,
	})
	if err != nil {
		return nil, false
	}
	return encoded, true
}

type presencePosition struct {
	BlockID          uuid.UUID `json:"block_id"`
	Offset           int       `json:"offset"`
	RelativePosition string    `json:"relative_position,omitempty"`
}

func parsePresencePosition(raw json.RawMessage) (presencePosition, bool) {
	var object map[string]json.RawMessage
	if err := decodeStrictSingleJSON(raw, &object); err != nil || object == nil {
		return presencePosition{}, false
	}
	for key := range object {
		if key != "block_id" && key != "offset" && key != "relative_position" {
			return presencePosition{}, false
		}
	}
	blockIDRaw, hasBlockID := object["block_id"]
	offsetRaw, hasOffset := object["offset"]
	if !hasBlockID || !hasOffset {
		return presencePosition{}, false
	}
	var blockID uuid.UUID
	if err := decodeStrictSingleJSON(blockIDRaw, &blockID); err != nil || blockID == uuid.Nil {
		return presencePosition{}, false
	}
	var offset int
	if err := decodeStrictSingleJSON(offsetRaw, &offset); err != nil || offset < 0 || offset > MaxUpdateBytes {
		return presencePosition{}, false
	}
	var relPos string
	if relRaw, hasRel := object["relative_position"]; hasRel {
		if err := decodeStrictSingleJSON(relRaw, &relPos); err != nil {
			return presencePosition{}, false
		}
		if relPos != "" {
			decoded, err := base64.StdEncoding.DecodeString(relPos)
			if err != nil || len(decoded) == 0 || len(decoded) > 256 {
				return presencePosition{}, false
			}
		}
	}
	return presencePosition{
		BlockID:          blockID,
		Offset:           offset,
		RelativePosition: relPos,
	}, true
}

func decodeStrictSingleJSON(raw []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return io.ErrUnexpectedEOF
	}
	return nil
}
