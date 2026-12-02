package ast

import (
	"encoding/json"
	"testing"
)

func TestCanonicalizeJSONSupportsFiniteSafeDecimals(t *testing.T) {
	got, err := CanonicalizeJSON([]byte(
		`{"z":2.1200,"a":8.5,"small":1e-7,"negative":-0.25,"zero":-0}`,
	))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"a":8.5,"negative":-0.25,"small":0.0000001,"z":2.12,"zero":0}`
	if string(got) != want {
		t.Fatalf("canonical=%s, want %s", got, want)
	}
}

func TestCanonicalizeJSONRejectsUnsafeNumber(t *testing.T) {
	if _, err := CanonicalizeJSON([]byte(`{"value":9007199254740992}`)); err == nil {
		t.Fatal("expected unsafe number to be rejected")
	}
}

func TestApplyPatchesAndCanonicalHelpers(t *testing.T) {
	doc := NewDocument()
	id1, err := NewID()
	if err != nil {
		t.Fatal(err)
	}
	id2, err := NewID()
	if err != nil {
		t.Fatal(err)
	}
	patched, err := ApplyPatches(doc, []Patch{
		{
			Op: OpInsertBlock, Index: 0,
			Block: &Block{
				ID: id1, Type: BlockQuote,
				Children: []*Block{{
					ID: id2, Type: BlockParagraph,
					Content: json.RawMessage(`[{"type":"text","text":"hello"}]`),
				}},
			},
		},
		{Op: OpDeleteBlock, ID: id2},
	})
	if err != nil {
		t.Fatalf("ApplyPatches failed: %v", err)
	}
	if len(doc.Children) != 0 {
		t.Fatal("ApplyPatches mutated input document")
	}
	canon, hash, err := CanonicalJSONWithHash(patched)
	if err != nil {
		t.Fatal(err)
	}
	validatedCanon, err := ValidateAndCanonicalizeJSON(canon)
	if err != nil {
		t.Fatalf("ValidateAndCanonicalizeJSON failed: %v", err)
	}
	if string(validatedCanon) != string(canon) {
		t.Fatalf("canonical mismatch: got %s, want %s", validatedCanon, canon)
	}
	wantHash, err := ContentHash(patched)
	if err != nil || hash != wantHash {
		t.Fatalf("hash=%s, want %s (err=%v)", hash, wantHash, err)
	}
	snapDoc, err := ParseSnapshot(canon)
	if err != nil || len(snapDoc.Children) != 1 || snapDoc.Children[0].Children == nil {
		t.Fatalf("ParseSnapshot failed: doc=%+v err=%v", snapDoc, err)
	}
}
