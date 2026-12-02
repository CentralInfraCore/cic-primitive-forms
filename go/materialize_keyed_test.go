package forms

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The shared keyed-materialization cases (testdata/p5/materialize-keyed.json, written by tools/p5/materialize_keyed_cases.py, whose expectations are
// computed by Python and not by this package). The Rust peer is rust/tests/materialize_keyed.rs.

type keyedFile struct {
	Grammar    string            `json:"grammar"`
	AccessKeys []string          `json:"access_keys"`
	Schemas    map[string]string `json:"schemas"`
	Cases      []struct {
		ID           string            `json:"id"`
		Schema       string            `json:"schema"`
		YAML         string            `json:"yaml"`
		Capabilities map[string]string `json:"capabilities"`
		Expect       struct {
			ExpectedKeys []string `json:"expected_keys"`
			Projection   string   `json:"projection"`
			OutputDigest string   `json:"output_digest"`
			Refused      []string `json:"refused"`
			ParseRefused bool     `json:"parse_refused"`
		} `json:"expect"`
	} `json:"cases"`
}

func loadKeyed(t *testing.T) keyedFile {
	t.Helper()
	root := os.Getenv("CIC_FORMS_ROOT")
	if root == "" {
		root = ".."
	}
	b, err := os.ReadFile(filepath.Join(root, "testdata", "p5", "materialize-keyed.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f keyedFile
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestSharedMaterializeKeyedCases(t *testing.T) {
	f := loadKeyed(t)
	accepted, refused, parseRefused := 0, 0, 0
	for _, c := range f.Cases {
		text := []byte(f.Schemas[c.Schema])
		compiled, err := CompileSchema(SchemaInput{Bytes: text, SHA256: SHA256Hex(text), Grammar: f.Grammar, Surface: "config_surface"})
		if err != nil {
			t.Fatalf("%s: schema %s: %v", c.ID, c.Schema, err)
		}
		doc, perr := ParsePoCDocument(c.YAML)
		if c.Expect.ParseRefused {
			parseRefused++
			if perr == nil {
				t.Errorf("%s: ParsePoCDocument accepted a document the profile refuses", c.ID)
			}
			continue
		}
		if perr != nil {
			t.Fatalf("%s: %v", c.ID, perr)
		}
		got, err := MaterializeKeyed(doc, compiled.Root, f.AccessKeys, c.Capabilities)
		if c.Expect.Refused != nil {
			refused++
			me, ok := err.(*MaterializeError)
			if !ok {
				t.Fatalf("%s: want a refusal, got %v", c.ID, err)
			}
			if !slices.Equal([]string{me.Reason, me.Field}, c.Expect.Refused) {
				t.Errorf("%s: got %q %q, want %v", c.ID, me.Reason, me.Field, c.Expect.Refused)
			}
			continue
		}
		accepted++
		if err != nil {
			t.Fatalf("%s: %v", c.ID, err)
		}
		if !slices.Equal(got.ExpectedKeys, c.Expect.ExpectedKeys) {
			t.Errorf("%s: expected keys %v, want %v", c.ID, got.ExpectedKeys, c.Expect.ExpectedKeys)
		}
		if got.ProjectionJSON != c.Expect.Projection {
			t.Errorf("%s: projection\n got %s\nwant %s", c.ID, got.ProjectionJSON, c.Expect.Projection)
		}
		if got.OutputDigest != c.Expect.OutputDigest {
			t.Errorf("%s: digest %s, want %s", c.ID, got.OutputDigest, c.Expect.OutputDigest)
		}
	}
	if accepted != 6 || refused != 19 || parseRefused != 2 {
		t.Fatalf("accepted %d refused %d parse_refused %d, want 6, 19 and 2", accepted, refused, parseRefused)
	}
}

func TestMaterializeKeyedNeedsADocumentThatParsePoCDocumentRead(t *testing.T) {
	f := loadKeyed(t)
	text := []byte(f.Schemas["keyed"])
	compiled, err := CompileSchema(SchemaInput{Bytes: text, SHA256: SHA256Hex(text), Grammar: f.Grammar, Surface: "config_surface"})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []*PoCDocument{nil, {}} {
		_, err := MaterializeKeyed(d, compiled.Root, f.AccessKeys, map[string]string{})
		me, ok := err.(*MaterializeError)
		if !ok || me.Reason != MaterializeNoDocument {
			t.Fatalf("got %v", err)
		}
	}
}

func TestMaterializeFlatKeepsRefusingAKeyedListAfterTheKeyedEntryPointExists(t *testing.T) {
	f := loadKeyed(t)
	text := []byte(f.Schemas["keyed"])
	compiled, err := CompileSchema(SchemaInput{Bytes: text, SHA256: SHA256Hex(text), Grammar: f.Grammar, Surface: "config_surface"})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := Parse("type: t\n")
	if err != nil {
		t.Fatal(err)
	}
	_, err = MaterializeFlat(doc, compiled.Root, f.AccessKeys, map[string]string{"type": "implemented"})
	me, ok := err.(*MaterializeError)
	if !ok || me.Reason != MaterializeNotFlat || me.Field != "routes" {
		t.Fatalf("got %v", err)
	}
}

// The completeness proof: the key set is derived from the schema and the authored document, so a materializer that loses a field does not lose it from the
// key set too. For every accepted shared case and every one of its fields: with that field removed after the build, the key set is unchanged and the check
// refuses with incomplete_object at that key.
func TestAFieldLostAfterTheBuildIsRefusedAndTheKeySetDoesNotMoveWithIt(t *testing.T) {
	f := loadKeyed(t)
	checked := 0
	for _, c := range f.Cases {
		if c.Expect.Projection == "" {
			continue
		}
		text := []byte(f.Schemas[c.Schema])
		compiled, err := CompileSchema(SchemaInput{Bytes: text, SHA256: SHA256Hex(text), Grammar: f.Grammar, Surface: "config_surface"})
		if err != nil {
			t.Fatal(err)
		}
		doc, err := ParsePoCDocument(c.YAML)
		if err != nil {
			t.Fatal(err)
		}
		whole, err := materializeKeyed(doc, compiled.Root, f.AccessKeys, c.Capabilities, nil)
		if err != nil {
			t.Fatalf("%s: %v", c.ID, err)
		}
		if !slices.Equal(whole.ExpectedKeys, c.Expect.ExpectedKeys) {
			t.Fatalf("%s: expected keys %v, want %v", c.ID, whole.ExpectedKeys, c.Expect.ExpectedKeys)
		}
		for _, key := range whole.ExpectedKeys {
			_, err := materializeKeyed(doc, compiled.Root, f.AccessKeys, c.Capabilities, func(k string) bool { return k == key })
			me, ok := err.(*MaterializeError)
			if !ok || me.Reason != MaterializeIncomplete || me.Field != key {
				t.Errorf("%s: field %q removed: got %v", c.ID, key, err)
			}
			checked++
		}
	}
	if checked != 28 {
		t.Fatalf("checked %d removed fields, want 28", checked)
	}
}
