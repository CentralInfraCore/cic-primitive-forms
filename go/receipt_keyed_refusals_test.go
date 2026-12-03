package forms

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
)

// The refusals of the keyed receipt that are not about the binding of the evidence: what makes no receipt at all, the text helpers, and the nil and
// malformed inputs of the verifier.

// keyedBase is the inputs of the keyed receipt of one shared case, each of which a test may change.
type keyedBase struct {
	schema, yaml string
	f            keyedFile
	caps         map[string]string
	release      ReleaseFixture
	engine       EngineIdentity
}

func newKeyedBase(t *testing.T) *keyedBase {
	t.Helper()
	f := loadKeyed(t)
	for _, c := range f.Cases {
		if c.ID == "keyed.list-two-elements" {
			digest := "sha256:" + strings.Repeat("a", 64)
			return &keyedBase{
				schema: f.Schemas[c.Schema], yaml: c.YAML, f: f, caps: maps.Clone(c.Capabilities),
				release: ReleaseFixture{PrimitiveRelease: "r", PrimitiveSourceCommit: "c", PrimitiveBuildHash: digest, GrammarSHA256: digest, GrammarSchemaSHA256: digest},
				engine:  EngineIdentity{Identity: "forms-go", Version: "0"},
			}
		}
	}
	t.Fatal("no case")
	return nil
}

func (b *keyedBase) run(t *testing.T) (*KeyedReceipt, error) {
	t.Helper()
	return b.runWith(t, b.schema, &b.yaml)
}

func (b *keyedBase) runWith(t *testing.T, schema string, yaml *string) (*KeyedReceipt, error) {
	t.Helper()
	var doc *PoCDocument
	if yaml != nil {
		var err error
		if doc, err = ParsePoCDocument(*yaml); err != nil {
			t.Fatal(err)
		}
	}
	text := []byte(schema)
	return ReceiptKeyedFixture(SchemaInput{Bytes: text, SHA256: SHA256Hex(text), Grammar: b.f.Grammar, Surface: "config_surface"}, doc, b.f.AccessKeys, b.caps, b.release, b.engine)
}

func TestAKeyedReceiptIsNotMadeFromASchemaThatIsNotThePinnedBytes(t *testing.T) {
	b := newKeyedBase(t)
	altered := []byte(strings.Replace(b.schema, "kind: Demo", "kind: Demx", 1))
	doc, _ := ParsePoCDocument(b.yaml)
	_, err := ReceiptKeyedFixture(SchemaInput{Bytes: altered, SHA256: SHA256Hex([]byte(b.schema)), Grammar: b.f.Grammar, Surface: "config_surface"}, doc, b.f.AccessKeys, b.caps, b.release, b.engine)
	if reason, _ := refusalOf(t, err); reason != ReceiptIdentity {
		t.Fatalf("reason %s", reason)
	}
	bad := strings.Replace(b.schema, `namespace: "cic:demo"`, `namespace: "cic::demo"`, 1)
	_, err = b.runWith(t, bad, &b.yaml)
	var ierr *SchemaIdentityError
	if !errors.As(err, &ierr) {
		t.Fatalf("%v", err)
	}
	if reason, _ := refusalOf(t, err); reason != ReceiptIdentity {
		t.Fatalf("reason %s", reason)
	}
}

func TestAKeyedReceiptIsNotMadeWithoutASchemaVersion(t *testing.T) {
	b := newKeyedBase(t)
	for _, schema := range []string{
		strings.Replace(b.schema, "version: v1.0.0", `version: ""`, 1),
		strings.Replace(b.schema, "    version: v1.0.0\n", "", 1),
	} {
		_, err := b.runWith(t, schema, &b.yaml)
		if reason, field := refusalOf(t, err); reason != ReceiptSchemaVersionEmpty || field != "schema_version" {
			t.Fatalf("%s %s", reason, field)
		}
	}
}

func TestEveryReleaseAndEngineFieldOfAKeyedReceiptIsRequiredAndTheDigestsHaveTheirForm(t *testing.T) {
	digestOK := "sha256:" + strings.Repeat("a", 64)
	edits := []struct {
		name, reason string
		digest       bool
		set          func(*keyedBase, string)
	}{
		{"primitive_release", ReceiptReleaseField, false, func(b *keyedBase, v string) { b.release.PrimitiveRelease = v }},
		{"primitive_source_commit", ReceiptReleaseField, false, func(b *keyedBase, v string) { b.release.PrimitiveSourceCommit = v }},
		{"primitive_build_hash", ReceiptReleaseField, true, func(b *keyedBase, v string) { b.release.PrimitiveBuildHash = v }},
		{"grammar_sha256", ReceiptReleaseField, true, func(b *keyedBase, v string) { b.release.GrammarSHA256 = v }},
		{"grammar_schema_sha256", ReceiptReleaseField, true, func(b *keyedBase, v string) { b.release.GrammarSchemaSHA256 = v }},
		{"engine_identity", ReceiptEngineField, false, func(b *keyedBase, v string) { b.engine.Identity = v }},
		{"engine_version", ReceiptEngineField, false, func(b *keyedBase, v string) { b.engine.Version = v }},
	}
	for _, e := range edits {
		b := newKeyedBase(t)
		e.set(b, "")
		_, err := b.run(t)
		if reason, field := refusalOf(t, err); reason != e.reason || field != e.name {
			t.Fatalf("%s empty: %s %s", e.name, reason, field)
		}
		for _, bad := range []string{strings.ToUpper(digestOK[:6]) + digestOK[6:], digestOK[len("sha256:"):], "sha256:" + strings.Repeat("a", 63)} {
			b := newKeyedBase(t)
			e.set(b, bad)
			_, err := b.run(t)
			if e.digest {
				if reason, field := refusalOf(t, err); reason != e.reason || field != e.name {
					t.Fatalf("%s form: %s %s", e.name, reason, field)
				}
			} else if err != nil {
				t.Fatalf("%s: a free-form text is not a digest: %v", e.name, err)
			}
		}
		b = newKeyedBase(t)
		e.set(b, digestOK)
		if _, err := b.run(t); err != nil {
			t.Fatalf("%s: a well-formed value: %v", e.name, err)
		}
	}
}

func TestAKeyedReceiptNeedsADocumentAndItsMaterialization(t *testing.T) {
	b := newKeyedBase(t)
	var me *MaterializeError
	_, err := b.runWith(t, b.schema, nil)
	if reason, _ := refusalOf(t, err); reason != ReceiptMaterialize || !errors.As(err, &me) || me.Reason != MaterializeNoDocument {
		t.Fatalf("no document: %v", err)
	}
	text := []byte(b.schema)
	in := SchemaInput{Bytes: text, SHA256: SHA256Hex(text), Grammar: b.f.Grammar, Surface: "config_surface"}
	_, err = ReceiptKeyedFixture(in, &PoCDocument{}, b.f.AccessKeys, b.caps, b.release, b.engine)
	if reason, _ := refusalOf(t, err); reason != ReceiptMaterialize || !errors.As(err, &me) || me.Reason != MaterializeNoDocument {
		t.Fatalf("a document with no root: %v", err)
	}
	delete(b.caps, "routes")
	_, err = b.run(t)
	if reason, _ := refusalOf(t, err); reason != ReceiptMaterialize || !errors.As(err, &me) || me.Reason != MaterializeCapabilityMissing || me.Field != "routes" {
		t.Fatalf("a refusal of the materializer comes through: %v", err)
	}
	b = newKeyedBase(t)
	bad := "type: t\nauthored_absent: x\n"
	_, err = b.runWith(t, b.schema, &bad)
	if reason, _ := refusalOf(t, err); reason != ReceiptMaterialize || !errors.As(err, &me) || me.Reason != MaterializeAbsentSyntax {
		t.Fatalf("a malformed marker: %v", err)
	}
}

func TestAFieldNameThatIsNotOnePlainSegmentMakesNoKeyedReceipt(t *testing.T) {
	for _, name := range []string{"a.b", "a[0]", "a{b", "a=b", "a,b", `a\b`, "a]"} {
		b := newKeyedBase(t)
		quoted := strings.ReplaceAll(name, `\`, `\\`)
		schema := strings.Replace(b.schema, "      - name: type\n",
			"      - name: \""+quoted+"\"\n        shape_type: scalar\n        scalar_type: string\n        optional: true\n      - name: type\n", 1)
		delete(b.caps, "routes") // the document writes no list
		b.caps[name] = "implemented"
		yaml := "\"" + quoted + "\": v\ntype: t\n"
		_, err := b.runWith(t, schema, &yaml)
		if reason, field := refusalOf(t, err); reason != ReceiptPathNotOneSegment || field != name {
			t.Fatalf("%q: %s %s (%v)", name, reason, field, err)
		}
	}
}

func TestAKeyedReceiptErrorSaysItsReasonAndItsField(t *testing.T) {
	if got := (&KeyedReceiptError{Reason: EvidenceMissing}).Error(); got != "keyed receipt: evidence_missing" {
		t.Errorf("%q", got)
	}
	if got := (&KeyedReceiptError{Reason: EvidenceExtra, Field: "$.x"}).Error(); got != "keyed receipt: evidence_extra ($.x)" {
		t.Errorf("%q", got)
	}
}

func TestReceiptOutputDigestIsTheMemberOfTheDocumentOrNothing(t *testing.T) {
	for _, c := range []struct{ doc, want string }{
		{`{"output_digest":"sha256:ab"}`, "sha256:ab"},
		{`"output_digest":"x"`, "x"},
		{`{"output_digest":""}`, ""},
		{`{"a":"b"}`, ""},
		{``, ""},
		{`{"output_digest":"unterminated`, ""},
		{`{"output_digest":"a","x":"b"}`, "a"},
	} {
		if got := receiptOutputDigest(c.doc); got != c.want {
			t.Errorf("%q: got %q, want %q", c.doc, got, c.want)
		}
	}
}

func TestTheEvidenceTextOfAnUnwritableDigestIsAnError(t *testing.T) {
	if _, _, err := evidenceDocument("\xff", "sha256:x", nil); err == nil {
		t.Fatal("a digest that is not valid text has no canonical form")
	}
	text, digest, err := evidenceDocument("sha256:o", "sha256:r", []EvidenceEntry{{Path: "$.p", ValueDigest: "sha256:v"}})
	if err != nil || !strings.Contains(text, `"path":"$.p"`) || !strings.Contains(text, `"rule":"schema-default"`) || digest != CanonicalDigest([]byte(text)) {
		t.Fatalf("%q %q %v", text, digest, err)
	}
}

func TestTheExpectedEvidenceSkipsWhatHasNoIdentityAndRefusesWhatCannotBeWritten(t *testing.T) {
	_, root := keyedRoot(t)
	a := []string{"value"}
	authoredOf := func(items ...*Node) *Node {
		return &Node{Kind: KindMap, Entries: []Entry{{Key: "routes", Value: &Node{Kind: KindSeq, Items: items}}}}
	}
	got, err := expectedElementEvidence(root, authoredOf(record("via", "no key"), record("to", "a")), a)
	if err != nil || len(got) != 1 || got[0].Path != `$.routes[{to="a"}].metric` {
		t.Fatalf("an element with no identity is left out: %v %v", got, err)
	}
	got, err = expectedElementEvidence(root, authoredOf(record("to", "b"), record("to", "a")), a)
	if err != nil || len(got) != 2 || got[0].Path > got[1].Path {
		t.Fatalf("the entries are in byte order of the path: %v %v", got, err)
	}
	if got, err = expectedElementEvidence(root, &Node{Kind: KindMap}, a); err != nil || len(got) != 0 {
		t.Fatalf("no list written: %v %v", got, err)
	}
	// a default with no canonical form
	cases := slices.Clone(listElements(root.Fields, "routes").Cases)
	cases[0].Fields = slices.Clone(cases[0].Fields)
	for i := range cases[0].Fields {
		if cases[0].Fields[i].Shape.Default != nil {
			cases[0].Fields[i].Shape.Default = &Node{Kind: KindUnsupported}
		}
	}
	broken := Shape{Kind: ShapeComposite, Fields: []NamedShape{{Name: "routes", Shape: Shape{Kind: ShapeDeclaredList, Elements: &Elements{Cases: cases}}}}}
	_, err = expectedElementEvidence(broken, authoredOf(record("to", "a")), a)
	var ke *KeyedReceiptError
	if !errors.As(err, &ke) || ke.Reason != EvidenceValue {
		t.Fatalf("a default that cannot be written: %v", err)
	}
	// a key whose name cannot be written as a path
	badKey := listOf("routes", NamedShape{Name: "metric", Shape: Shape{Kind: ShapeScalar, Scalar: ScalarInteger, Default: &Node{Kind: KindInt, Int: 1}}})
	badKey.Shape.Elements.Cases[0].Fields[0].Name = "to\x01"
	badKey.Shape.Elements.Cases[0].Key = []string{"to\x01"}
	_, err = expectedElementEvidence(Shape{Kind: ShapeComposite, Fields: []NamedShape{badKey}}, authoredOf(record("to\x01", "a")), a)
	if !errors.As(err, &ke) || ke.Reason != EvidenceValue {
		t.Fatalf("a path that cannot be written: %v", err)
	}
}

func TestTheVerifierRefusesWhatItCannotCheck(t *testing.T) {
	good, root, doc, a := keyedReceiptFor(t, "keyed.list-two-elements")
	object := good.Receipt.Materialized
	for _, c := range []struct {
		name string
		call func() *KeyedReceiptError
	}{
		{"no receipt at all", func() *KeyedReceiptError { return VerifyKeyedReceipt(nil, object, root, doc, a) }},
		{"no engine-form receipt", func() *KeyedReceiptError {
			return VerifyKeyedReceipt(&KeyedReceipt{Evidence: good.Evidence}, object, root, doc, a)
		}},
		{"no object", func() *KeyedReceiptError { return VerifyKeyedReceipt(good, nil, root, doc, a) }},
		{"no evidence", func() *KeyedReceiptError {
			return VerifyKeyedReceipt(&KeyedReceipt{Receipt: good.Receipt}, object, root, doc, a)
		}},
		{"no document", func() *KeyedReceiptError { return VerifyKeyedReceipt(good, object, root, nil, a) }},
		{"a document with no root", func() *KeyedReceiptError { return VerifyKeyedReceipt(good, object, root, &PoCDocument{}, a) }},
	} {
		if e := c.call(); e == nil || e.Reason != EvidenceObject {
			t.Errorf("%s: got %v", c.name, e)
		}
	}
	if e := VerifyKeyedReceipt(good, object, root, doc, a); e != nil {
		t.Fatalf("the good one verifies: %v", e)
	}
	absent, err := ParsePoCDocument("type: t\nauthored_absent: x\n")
	if err != nil {
		t.Fatal(err)
	}
	if e := VerifyKeyedReceipt(good, object, root, absent, a); e == nil || e.Reason != EvidenceMissing || e.Field != MaterializeAbsentSyntax {
		t.Errorf("a malformed marker in the document: %v", e)
	}
	unwritable, err := ParsePoCDocument("type: t\nroutes:\n  - to: a\n")
	if err != nil {
		t.Fatal(err)
	}
	broken := Shape{Kind: ShapeComposite, Fields: []NamedShape{listOf("routes", NamedShape{Name: "metric", Shape: Shape{Kind: ShapeScalar, Scalar: ScalarInteger, Default: &Node{Kind: KindUnsupported}}})}}
	if e := VerifyKeyedReceipt(good, object, broken, unwritable, a); e == nil || e.Reason != EvidenceValue {
		t.Errorf("a default that cannot be written: %v", e)
	}
	twice := *good
	ev := *good.Evidence
	ev.Applied = []EvidenceEntry{good.Evidence.Applied[0], good.Evidence.Applied[0]}
	ev.Document, ev.Digest, _ = evidenceDocument(ev.OutputDigest, ev.ReceiptDigest, ev.Applied)
	twice.Evidence = &ev
	if e := VerifyKeyedReceipt(&twice, object, root, doc, a); e == nil || e.Reason != EvidenceOrder || e.Field != good.Evidence.Applied[0].Path {
		t.Errorf("the same entry twice is not in strictly increasing order: %v", e)
	}
}
