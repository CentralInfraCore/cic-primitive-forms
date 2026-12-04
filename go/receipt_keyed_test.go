package forms

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The keyed receipt: the evidence is bound to the object and the receipt, and it is checked by recomputation from the schema and the authored document.

// keyedReceiptFor makes the keyed receipt of the shared case id and returns it with what the verifier needs.
func keyedReceiptFor(t *testing.T, id string) (*KeyedReceipt, Shape, *PoCDocument, []string) {
	t.Helper()
	f := loadKeyed(t)
	for _, c := range f.Cases {
		if c.ID != id {
			continue
		}
		text := []byte(f.Schemas[c.Schema])
		in := SchemaInput{Bytes: text, SHA256: SHA256Hex(text), Grammar: f.Grammar, Surface: "config_surface"}
		compiled, err := CompileSchema(in)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := ParsePoCDocument(c.YAML)
		if err != nil {
			t.Fatal(err)
		}
		digest := "sha256:" + strings.Repeat("a", 64)
		release := ReleaseFixture{PrimitiveRelease: "r", PrimitiveSourceCommit: "c", PrimitiveBuildHash: digest, GrammarSHA256: digest, GrammarSchemaSHA256: digest}
		kr, err := ReceiptKeyedFixture(in, doc, f.AccessKeys, c.Capabilities, release, EngineIdentity{Identity: "forms-go", Version: "0"})
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		return kr, compiled.Root, doc, f.AccessKeys
	}
	t.Fatalf("no case %s", id)
	return nil, Shape{}, nil, nil
}

func TestAKeyedReceiptVerifiesAndTheEvidenceHoldsTheElementDefaults(t *testing.T) {
	kr, root, doc, a := keyedReceiptFor(t, "keyed.list-two-elements")
	if e := VerifyKeyedReceipt(kr, kr.Receipt.Materialized, root, doc, a); e != nil {
		t.Fatal(e)
	}
	want := []string{`$.routes[{to="10.0.0.0/8"}].metric`, `$.routes[{to="192.168.0.0/16"}].metric`}
	var got []string
	for _, e := range kr.Evidence.Applied {
		got = append(got, e.Path)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("evidence paths %v, want %v", got, want)
	}
	if len(kr.Receipt.Binding) != 1 { // the top-level label only
		t.Fatalf("binding %v", kr.Receipt.Binding)
	}
}

func TestAKeyedReceiptIsRefusedWhenItDoesNotBelongToTheObject(t *testing.T) {
	good, root, doc, a := keyedReceiptFor(t, "keyed.list-two-elements")
	other, _, _, _ := keyedReceiptFor(t, "keyed.minimal-omits-the-optional-fields-with-no-default")
	rewrite := func(f func(kr *KeyedReceipt)) *KeyedReceipt {
		kr := *good
		ev := *good.Evidence
		ev.Applied = slices.Clone(good.Evidence.Applied)
		kr.Evidence = &ev
		f(&kr)
		return &kr
	}
	resign := func(kr *KeyedReceipt) {
		kr.Evidence.Document, kr.Evidence.Digest, _ = evidenceDocument(kr.Evidence.OutputDigest, kr.Evidence.ReceiptDigest, kr.Evidence.Applied)
	}
	cases := []struct {
		name, reason, field string
		kr                  *KeyedReceipt
	}{
		{"receipt of another object", EvidenceReceiptObject, "", &KeyedReceipt{Receipt: other.Receipt, Evidence: good.Evidence}},
		{"evidence of another object", EvidenceObject, "", rewrite(func(kr *KeyedReceipt) { kr.Evidence = other.Evidence })},
		{"evidence of another receipt", EvidenceReceipt, "", rewrite(func(kr *KeyedReceipt) { kr.Evidence.ReceiptDigest = other.Receipt.Digest })},
		{"an entry is missing", EvidenceMissing, `$.routes[{to="192.168.0.0/16"}].metric`, rewrite(func(kr *KeyedReceipt) { kr.Evidence.Applied = kr.Evidence.Applied[:1]; resign(kr) })},
		{"all entries are missing", EvidenceMissing, `$.routes[{to="10.0.0.0/8"}].metric`, rewrite(func(kr *KeyedReceipt) { kr.Evidence.Applied = nil; resign(kr) })},
		{"an extra entry", EvidenceExtra, `$.routes[{to="10.0.0.0/8"}].via`, rewrite(func(kr *KeyedReceipt) {
			kr.Evidence.Applied = append(kr.Evidence.Applied, EvidenceEntry{Path: `$.routes[{to="10.0.0.0/8"}].via`, ValueDigest: kr.Evidence.Applied[0].ValueDigest})
			slices.SortFunc(kr.Evidence.Applied, func(x, y EvidenceEntry) int { return strings.Compare(x.Path, y.Path) })
			resign(kr)
		})},
		{"a wrong value digest", EvidenceValue, `$.routes[{to="10.0.0.0/8"}].metric`, rewrite(func(kr *KeyedReceipt) {
			kr.Evidence.Applied[0].ValueDigest = "sha256:" + strings.Repeat("0", 64)
			resign(kr)
		})},
		{"entries out of order", EvidenceOrder, `$.routes[{to="10.0.0.0/8"}].metric`, rewrite(func(kr *KeyedReceipt) {
			kr.Evidence.Applied[0], kr.Evidence.Applied[1] = kr.Evidence.Applied[1], kr.Evidence.Applied[0]
			resign(kr)
		})},
		{"a tampered evidence text", EvidenceDigest, "", rewrite(func(kr *KeyedReceipt) { kr.Evidence.Document += " " })},
	}
	for _, c := range cases {
		e := VerifyKeyedReceipt(c.kr, good.Receipt.Materialized, root, doc, a)
		if e == nil || e.Reason != c.reason || e.Field != c.field {
			t.Errorf("%s: got %v, want %s (%s)", c.name, e, c.reason, c.field)
		}
	}
}

// The cross-language golden of the keyed receipts (testdata/p5/receipt-keyed-golden.json): the digests of the receipt document, of the evidence and of the object
// for every accepted shared case. Go writes it (CIC_UPDATE_GOLDEN=1) and both languages check it, so the two peers make byte-identical receipts; it is a
// parity check, not an independent derivation (the independent ones are the shared materialization cases).
func TestKeyedReceiptsMatchTheCrossLanguageGolden(t *testing.T) {
	f := loadKeyed(t)
	got := map[string][3]string{}
	for _, c := range f.Cases {
		if c.Expect.Projection == "" {
			continue
		}
		kr, _, _, _ := keyedReceiptFor(t, c.ID)
		got[c.ID] = [3]string{kr.Receipt.Digest, kr.Evidence.Digest, kr.Receipt.Materialized.OutputDigest}
	}
	root := os.Getenv("CIC_FORMS_ROOT")
	if root == "" {
		root = ".."
	}
	path := filepath.Join(root, "testdata", "p5", "receipt-keyed-golden.json")
	if os.Getenv("CIC_UPDATE_GOLDEN") != "" {
		b, _ := json.MarshalIndent(got, "", "  ")
		if err := os.WriteFile(path, append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var want map[string][3]string
	if err := json.Unmarshal(b, &want); err != nil {
		t.Fatal(err)
	}
	if len(want) != 7 || len(got) != 7 {
		t.Fatalf("golden %d, computed %d, want 7", len(want), len(got))
	}
	for id, g := range got {
		if want[id] != g {
			t.Errorf("%s: got %v, golden %v", id, g, want[id])
		}
	}
}
