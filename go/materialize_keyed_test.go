package forms

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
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
	if accepted != 7 || refused != 18 || parseRefused != 2 {
		t.Fatalf("accepted %d refused %d parse_refused %d, want 7, 18 and 2", accepted, refused, parseRefused)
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

// The completeness proof at three levels: the expected paths are derived from the schema and the authored document, so a materializer that loses something
// does not lose it from the expectation too. For every accepted shared case and every expected path (a field, an element of a list, a field of an element):
// with that one thing removed after the build, the expected paths are unchanged and the check refuses with incomplete_object at that path. A removed key
// component leaves a record with no identity: that is reported at the element, not at the field.
func TestAThingLostAfterTheBuildIsRefusedAtThatPathAndTheExpectationDoesNotMoveWithIt(t *testing.T) {
	f := loadKeyed(t)
	checked := map[string]int{}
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
		for _, path := range whole.ExpectedPaths {
			_, err := materializeKeyed(doc, compiled.Root, f.AccessKeys, c.Capabilities, losing(compiled.Root.Fields, f.AccessKeys, func(p string) bool { return p == path }))
			me, ok := err.(*MaterializeError)
			level := "field"
			switch {
			case strings.HasSuffix(path, "}]"):
				level = "element"
			case strings.Contains(path, "}]."):
				level = "element field"
			}
			want := path
			if level == "element field" && strings.HasSuffix(path, ".to") { // the key component: the element has no identity any more
				want = path[:strings.LastIndex(path, "}].")+2]
				level = "element key"
			}
			if !ok || me.Reason != MaterializeIncomplete || me.Field != want {
				t.Errorf("%s: %s %q removed: got %v, want incomplete_object at %q", c.ID, level, path, err, want)
			}
			checked[level]++
		}
	}
	if checked["field"] != 21 || checked["element"] != 6 || checked["element field"] != 8 || checked["element key"] != 6 {
		t.Fatalf("checked %v, want field 21, element 6, element field 8, element key 6", checked)
	}
}

// losing is the test seam of the completeness proof: it gives materializeKeyed a hook that removes from the built fields what drop accepts (a whole field
// `$.name`, an element `$.name[{..}]`, or one field of an element `$.name[{..}].field`), which stands for a materializer that loses something.
func losing(declared []NamedShape, a []string, drop func(string) bool) func([]MaterializedField) []MaterializedField {
	return func(fields []MaterializedField) []MaterializedField {
		var out []MaterializedField
		for _, f := range fields {
			if drop(logicalPath([]seg{{field: f.Key}})) {
				continue
			}
			els := listElements(declared, f.Key)
			if f.Value != nil && f.Value.Kind == KindSeq && els != nil {
				list := &Node{Kind: KindSeq}
				for _, rec := range f.Value.Items {
					_, id, code, _ := identify(rec, els, a)
					if code != "" {
						list.Items = append(list.Items, rec)
						continue
					}
					if drop(logicalPath([]seg{{field: f.Key}, {item: id, isItem: true}})) {
						continue
					}
					kept := &Node{Kind: KindMap}
					for _, e := range rec.Entries {
						if !drop(logicalPath([]seg{{field: f.Key}, {item: id, isItem: true}, {field: e.Key}})) {
							kept.Entries = append(kept.Entries, e)
						}
					}
					list.Items = append(list.Items, kept)
				}
				f.Value = list
			}
			out = append(out, f)
		}
		return out
	}
}
