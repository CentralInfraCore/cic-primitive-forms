package forms

import (
	"slices"
	"strings"
)

// The keyed receipt (WP-4, decision 1b of docs/wp4/wp4-keyed-object-shape-brief.md). The Rust peer is not written yet.
//
// A keyed object has one provenance per top-level field, so a schema default INSIDE a list element has no home in the engine's receipt: the engine's verifier
// (cic-primitive-engine engine/src/receipt.rs, check_entry) binds an applied_defaults path to an object KEY and requires that field to have the schema_default
// provenance and its whole value to have the digest of the entry. A list field is authored, and its whole value is the list. This unit therefore does not
// put element-level defaults in the engine's receipt; it makes two documents:
//
//   - the engine-form receipt, which is exactly what the flat receipt is for the top-level scalar defaults: the engine verifies it unchanged (its
//     output_digest is the digest of the keyed object);
//   - the element evidence (ElementEvidence): the schema defaults of the fields of list elements, each as an ADR 0006 path, the rule schema-default and the
//     digest of the value, bound to the object by its output_digest and to the receipt by the digest of the receipt document.
//
// The binding is checked by recomputation, not by trust: VerifyKeyedReceipt rebuilds what the evidence must hold from the schema and the authored document (not
// from the object, not from the evidence) and compares. The binding is one way: the engine's receipt shape is closed and cannot commit to the evidence, so a
// different but internally consistent evidence for the same pair is detected only because the verifier has the schema and the authored input. That is a limit
// of this unit, stated here, and the reason the engine's receipt would need a path-addressed evidence form to carry it.
//
// What the verifier refuses (a *KeyedReceiptError, the first in this order): the receipt is of another object (evidence_receipt_object: the receipt's
// output_digest is not the object's), the evidence is of another object (evidence_object), of another receipt (evidence_receipt), the evidence lacks an entry
// the schema and the document require (evidence_missing), holds one they do not (evidence_extra), a value whose digest differs (evidence_value), is not in
// byte order of the path (evidence_order), or its own digest is not the digest of its text (evidence_digest).

// The reasons of a *KeyedReceiptError.
const (
	// EvidenceReceiptObject: the receipt's output_digest is not the digest of the object.
	EvidenceReceiptObject = "evidence_receipt_object"
	// EvidenceObject: the evidence's output_digest is not the digest of the object.
	EvidenceObject = "evidence_object"
	// EvidenceReceipt: the evidence's receipt_digest is not the digest of the receipt document.
	EvidenceReceipt = "evidence_receipt"
	// EvidenceMissing: an entry the schema and the authored document require is not in the evidence; Field is its path.
	EvidenceMissing = "evidence_missing"
	// EvidenceExtra: the evidence holds an entry the schema and the authored document do not require; Field is its path.
	EvidenceExtra = "evidence_extra"
	// EvidenceValue: an entry's value digest is not the digest of the schema default; Field is its path.
	EvidenceValue = "evidence_value"
	// EvidenceOrder: the entries are not in byte order of their path.
	EvidenceOrder = "evidence_order"
	// EvidenceDigest: the evidence's digest is not the digest of its canonical text.
	EvidenceDigest = "evidence_digest"
)

// EvidenceEntry is the schema default of one field of one list element.
type EvidenceEntry struct {
	// Path is the ADR 0006 path of the element field.
	Path string
	// ValueDigest is the digest of the canonical bytes of the value, in the receipt's digest form.
	ValueDigest string
}

// ElementEvidence is the element-level evidence of a keyed receipt.
type ElementEvidence struct {
	// OutputDigest is the output_digest of the object it is evidence for.
	OutputDigest string
	// ReceiptDigest is the digest of the receipt document it goes with.
	ReceiptDigest string
	// Applied are the schema defaults of element fields, in byte order of the path; the rule of every entry is schema-default.
	Applied []EvidenceEntry
	// Document is the canonical bytes of {"element_evidence": ...} as text, and Digest its digest.
	Document string
	Digest   string
}

// KeyedReceipt is the engine-form receipt of a keyed object, and the element evidence that goes with it.
type KeyedReceipt struct {
	// Receipt is the engine-form receipt: the top-level scalar defaults as the flat receipt lists them, and the output_digest of the keyed object.
	Receipt *FlatReceipt
	// Evidence is the schema defaults inside list elements.
	Evidence *ElementEvidence
}

// KeyedReceiptError says why a keyed receipt was not made or does not verify; Field is the path or the field the refusal is about.
type KeyedReceiptError struct {
	Reason string
	Field  string
}

// Error is "keyed receipt: " and the reason, with the field in parentheses when there is one.
func (e *KeyedReceiptError) Error() string {
	if e.Field == "" {
		return "keyed receipt: " + e.Reason
	}
	return "keyed receipt: " + e.Reason + " (" + e.Field + ")"
}

// evidenceDocument is the canonical text of the evidence and its digest.
func evidenceDocument(outputDigest, receiptDigest string, applied []EvidenceEntry) (string, string, error) {
	items := make([]*Node, 0, len(applied))
	for _, e := range applied {
		items = append(items, mapNode(
			Entry{Key: "path", Value: textNode(e.Path)},
			Entry{Key: "rule", Value: textNode("schema-default")},
			Entry{Key: "value_digest", Value: textNode(e.ValueDigest)},
		))
	}
	body := mapNode(
		Entry{Key: "evidence_schema_version", Value: intNode(1)},
		Entry{Key: "output_digest", Value: textNode(outputDigest)},
		Entry{Key: "receipt_digest", Value: textNode(receiptDigest)},
		Entry{Key: "applied_defaults", Value: &Node{Kind: KindSeq, Items: items}},
	)
	b, err := CanonicalBytes(mapNode(Entry{Key: "element_evidence", Value: body}))
	if err != nil {
		return "", "", err
	}
	return string(b), CanonicalDigest(b), nil
}

// expectedElementEvidence is what the evidence must hold: for every element of every written list of the authored document, every field of the element's case
// that the element does not write and the schema gives a default, at its path and with the digest of the default. It reads the schema and the authored document
// and nothing that was built or recorded.
func expectedElementEvidence(root Shape, authored *Node, a []string) ([]EvidenceEntry, error) {
	var out []EvidenceEntry
	for _, f := range root.Fields {
		if f.Shape.Kind != ShapeDeclaredList || f.Shape.Elements == nil {
			continue
		}
		v := lookup(authored, f.Name)
		if v == nil {
			continue
		}
		for _, rec := range v.Items {
			c, id, code, _ := identify(rec, f.Shape.Elements, a)
			if code != "" || c == nil {
				continue
			}
			for _, cf := range c.Fields {
				if cf.Shape.Default == nil || lookup(rec, cf.Name) != nil {
					continue
				}
				path := logicalPath([]seg{{field: f.Name}, {item: id, isItem: true}, {field: cf.Name}})
				bytes, err := CanonicalBytes(cf.Shape.Default)
				if err != nil || path == "" {
					return nil, &KeyedReceiptError{EvidenceValue, path}
				}
				out = append(out, EvidenceEntry{Path: path, ValueDigest: CanonicalDigest(bytes)})
			}
		}
	}
	slices.SortFunc(out, func(x, y EvidenceEntry) int { return strings.Compare(x.Path, y.Path) })
	return out, nil
}

// ReceiptKeyedFixture makes the keyed receipt of the PoC document doc against in, as a fixture (the comment of ReceiptFlatFixture applies to the release and
// the engine fields). a and capabilities are as for MaterializeKeyed.
func ReceiptKeyedFixture(in SchemaInput, doc *PoCDocument, a []string, capabilities map[string]string, release ReleaseFixture, engine EngineIdentity) (*KeyedReceipt, error) {
	compiled, err := CompileSchema(in)
	if err != nil {
		return nil, &ReceiptError{Reason: ReceiptIdentity, Cause: err}
	}
	claimed := "sha256:" + in.SHA256
	name, digest, ierr := BindSchemaIdentity(in.Bytes, &claimed, &compiled.Namespace, &compiled.Kind)
	if ierr != nil {
		return nil, &ReceiptError{Reason: ReceiptIdentity, Cause: ierr}
	}
	if compiled.Version == "" {
		return nil, refusedReceipt(ReceiptSchemaVersionEmpty, "schema_version")
	}
	for _, c := range []struct {
		reason, field, value string
		digest               bool
	}{
		{ReceiptReleaseField, "primitive_release", release.PrimitiveRelease, false},
		{ReceiptReleaseField, "primitive_source_commit", release.PrimitiveSourceCommit, false},
		{ReceiptReleaseField, "primitive_build_hash", release.PrimitiveBuildHash, true},
		{ReceiptReleaseField, "grammar_sha256", release.GrammarSHA256, true},
		{ReceiptReleaseField, "grammar_schema_sha256", release.GrammarSchemaSHA256, true},
		{ReceiptEngineField, "engine_identity", engine.Identity, false},
		{ReceiptEngineField, "engine_version", engine.Version, false},
	} {
		if c.value == "" || (c.digest && !isReceiptDigest(c.value)) {
			return nil, refusedReceipt(c.reason, c.field)
		}
	}
	if doc == nil || doc.root == nil {
		return nil, &ReceiptError{Reason: ReceiptMaterialize, Cause: &MaterializeError{MaterializeNoDocument, ""}}
	}
	materialized, err := MaterializeKeyed(doc, compiled.Root, a, capabilities)
	if err != nil {
		return nil, &ReceiptError{Reason: ReceiptMaterialize, Cause: err}
	}
	for _, f := range materialized.Fields {
		if !oneSegment(f.Key) {
			return nil, refusedReceipt(ReceiptPathNotOneSegment, f.Key)
		}
	}
	authoredBytes, err := CanonicalBytes(doc.root)
	if err != nil {
		return nil, &ReceiptError{Reason: ReceiptCanonical, Cause: err}
	}
	var applied []*Node
	binding := map[string]string{}
	for _, f := range materialized.Fields {
		if f.Provenance != provenanceSchemaDefault {
			continue
		}
		path := "$." + f.Key
		bytes, err := CanonicalBytes(f.Value)
		if err != nil {
			return nil, &ReceiptError{Reason: ReceiptCanonical, Cause: err}
		}
		applied = append(applied, mapNode(
			Entry{Key: "path", Value: textNode(path)},
			Entry{Key: "rule", Value: textNode("schema-default")},
			Entry{Key: "value_digest", Value: textNode(CanonicalDigest(bytes))},
		))
		binding[path] = f.Key
	}
	body := mapNode(
		Entry{Key: "receipt_schema_version", Value: intNode(1)},
		Entry{Key: "grammar_sha256", Value: textNode(release.GrammarSHA256)},
		Entry{Key: "grammar_schema_sha256", Value: textNode(release.GrammarSchemaSHA256)},
		Entry{Key: "primitive_release", Value: textNode(release.PrimitiveRelease)},
		Entry{Key: "primitive_source_commit", Value: textNode(release.PrimitiveSourceCommit)},
		Entry{Key: "primitive_build_hash", Value: textNode(release.PrimitiveBuildHash)},
		Entry{Key: "schema_name", Value: textNode(name)},
		Entry{Key: "schema_version", Value: textNode(compiled.Version)},
		Entry{Key: "schema_digest", Value: textNode(digest)},
		Entry{Key: "engine_identity", Value: textNode(engine.Identity)},
		Entry{Key: "engine_version", Value: textNode(engine.Version)},
		Entry{Key: "input_digest", Value: textNode(CanonicalDigest(authoredBytes))},
		Entry{Key: "output_digest", Value: textNode(materialized.OutputDigest)},
		Entry{Key: "applied_defaults", Value: &Node{Kind: KindSeq, Items: applied}},
		Entry{Key: "derived_values", Value: &Node{Kind: KindSeq, Items: []*Node{}}},
	)
	rbytes, err := CanonicalBytes(mapNode(Entry{Key: "materialization", Value: body}))
	if err != nil {
		return nil, &ReceiptError{Reason: ReceiptCanonical, Cause: err}
	}
	receipt := &FlatReceipt{Document: string(rbytes), Digest: CanonicalDigest(rbytes), Binding: binding, AuthoredInput: string(authoredBytes), Materialized: materialized}
	authored, _, merr := splitMarker(doc.root, compiled.Root.Fields)
	if merr != nil {
		return nil, &ReceiptError{Reason: ReceiptMaterialize, Cause: merr}
	}
	entries, err := expectedElementEvidence(compiled.Root, authored, a)
	if err != nil {
		return nil, &ReceiptError{Reason: ReceiptCanonical, Cause: err}
	}
	text, edigest, err := evidenceDocument(materialized.OutputDigest, receipt.Digest, entries)
	if err != nil {
		return nil, &ReceiptError{Reason: ReceiptCanonical, Cause: err}
	}
	return &KeyedReceipt{Receipt: receipt, Evidence: &ElementEvidence{OutputDigest: materialized.OutputDigest, ReceiptDigest: receipt.Digest, Applied: entries, Document: text, Digest: edigest}}, nil
}

// receiptOutputDigest is the output_digest member of an engine-form receipt document, "" when the text has none.
func receiptOutputDigest(document string) string {
	const key = `"output_digest":"`
	i := strings.Index(document, key)
	if i < 0 {
		return ""
	}
	rest := document[i+len(key):]
	j := strings.IndexByte(rest, '"')
	if j < 0 {
		return ""
	}
	return rest[:j]
}

// VerifyKeyedReceipt checks the keyed receipt against the object the caller holds (object, made by MaterializeKeyed), the schema (root) and the authored document,
// and returns the first refusal in the order of the comment above, or nil. The object digest is the caller's, not the receipt's own, so a receipt of another
// object is refused; the evidence is compared to what is recomputed from root and doc, never to the object or to itself.
func VerifyKeyedReceipt(kr *KeyedReceipt, object *Materialized, root Shape, doc *PoCDocument, a []string) *KeyedReceiptError {
	if kr == nil || kr.Receipt == nil || object == nil || kr.Evidence == nil || doc == nil || doc.root == nil {
		return &KeyedReceiptError{Reason: EvidenceObject}
	}
	return verifyKeyedReceiptDigest(kr, object.OutputDigest, root, doc, a)
}

// verifyKeyedReceiptDigest is VerifyKeyedReceipt for an object known by its digest.
func verifyKeyedReceiptDigest(kr *KeyedReceipt, object string, root Shape, doc *PoCDocument, a []string) *KeyedReceiptError {
	if receiptOutputDigest(kr.Receipt.Document) != object {
		return &KeyedReceiptError{Reason: EvidenceReceiptObject}
	}
	ev := kr.Evidence
	if ev.OutputDigest != object {
		return &KeyedReceiptError{Reason: EvidenceObject}
	}
	if ev.ReceiptDigest != CanonicalDigest([]byte(kr.Receipt.Document)) {
		return &KeyedReceiptError{Reason: EvidenceReceipt}
	}
	authored, _, merr := splitMarker(doc.root, root.Fields)
	if merr != nil {
		return &KeyedReceiptError{Reason: EvidenceMissing, Field: merr.Reason}
	}
	want, err := expectedElementEvidence(root, authored, a)
	if err != nil {
		return err.(*KeyedReceiptError)
	}
	for i := 1; i < len(ev.Applied); i++ {
		if ev.Applied[i-1].Path >= ev.Applied[i].Path {
			return &KeyedReceiptError{Reason: EvidenceOrder, Field: ev.Applied[i].Path}
		}
	}
	for _, w := range want {
		i := slices.IndexFunc(ev.Applied, func(e EvidenceEntry) bool { return e.Path == w.Path })
		switch {
		case i < 0:
			return &KeyedReceiptError{Reason: EvidenceMissing, Field: w.Path}
		case ev.Applied[i].ValueDigest != w.ValueDigest:
			return &KeyedReceiptError{Reason: EvidenceValue, Field: w.Path}
		}
	}
	for _, e := range ev.Applied {
		if !slices.ContainsFunc(want, func(w EvidenceEntry) bool { return w.Path == e.Path }) {
			return &KeyedReceiptError{Reason: EvidenceExtra, Field: e.Path}
		}
	}
	text, digest, cerr := evidenceDocument(ev.OutputDigest, ev.ReceiptDigest, ev.Applied)
	if cerr != nil || text != ev.Document || digest != ev.Digest {
		return &KeyedReceiptError{Reason: EvidenceDigest}
	}
	return nil
}
