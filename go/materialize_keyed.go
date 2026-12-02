package forms

import (
	"slices"
	"strings"
)

// MaterializeKeyed (WP-4 C and D; owner decisions of 2026-12-02: docs/wp4/wp4-owner-decisions.md items 1, 2, 2b, 4). A separate entry point next to
// MaterializeFlat, whose historic contract (a composite, a list or a declared list is not_flat) is unchanged. The Rust peer is rust/src/materialize_keyed.rs;
// the shared cases are testdata/p5/materialize-keyed.json, whose expectations are computed by tools/p5/materialize_keyed_cases.py and not by this package.
//
// What it adds over MaterializeFlat:
//
//   - The input is a *PoCDocument, a type only ParsePoCDocument makes: the numeric profile of the token text was checked when the document was read, so a
//     caller cannot hand a document that Parse read (decision 4, fail closed).
//   - A declared list (keyed list of records) is materialized element by element. The key of a field is its ADR 0006 canonical path: "$.name" for a
//     top-level scalar, `$.routes[{to="10.0.0.0/8"}].via` for a field of a list element (decision 2b). The projection and the digest are those of
//     MaterializeFlat with these keys.
//   - An optional field the document leaves out (with no default) is NOT materialized and is not in ExpectedKeys: omission is "not declared", never an
//     authored absence. This replaces the omitted_optional refusal of MaterializeFlat.
//   - Authored absence is declared by the document-level marker `authored_absent: [name, ...]` (decision 1), a grammar element and not a field of the
//     schema. A marked field is materialized with the provenance authored and NO value (the engine's Authored(None)), and is in ExpectedKeys. The marker
//     carries no deletion or execution meaning.
//
// What it refuses, each as a *MaterializeError (never a guess):
//
//   - not_flat / set: as MaterializeFlat for a composite, a plain list or a set position; also a field of a list element that is not a scalar, and a written
//     value that is a mapping or a sequence (an expanded Access wrapper is such a mapping: its access members are not part of the digested claim).
//   - empty_list: a declared list the document writes as empty. A list is materialized only through its elements, and a list with none leaves nothing in
//     the key set: the claim "this list is empty" has no representation in the engine's flat key set (UNVERIFIED there), so it is refused, not dropped.
//   - reserved_name: the schema declares a top-level field named authored_absent.
//   - authored_absent_syntax (the marker is not a non-empty sequence of strings), authored_absent_unknown (a name the schema does not declare at the top
//     level), authored_absent_duplicate, authored_absent_mandatory, authored_absent_defaulted (the field has a schema default: ADR 0003 has no rule for a
//     declared absence of a defaulted field, so it is refused until one exists), authored_absent_and_value (the field is also written).
//   - capability_*: the capability map is keyed by the materialized key. A key without an entry is capability_missing, a spelling that is not
//     implemented, not_implemented or deprecated is capability_unknown, and an entry for a key that is not materialized is capability_undeclared.
//
// The order of the checks is part of the contract (the two languages give the same first reason): the schema (fields in schema order), the document (none,
// then a nil node), the marker (syntax, then each name in marker order: unknown, duplicate, mandatory, defaulted, written), the validation and the defaults,
// the fields (top-level fields in schema order, a list's elements in document order), the capability map (undeclared keys in byte order, then the keys in
// byte order), then the canonical bytes.
//
// ExpectedKeys is derived from the schema, the authored document (without the marker) and the marker, by expectedKeyedKeys, which does not look at the
// fields that were built: the schema's declared fields are walked, a field is expected when it is written, has a schema default, is mandatory or is marked,
// and a list's elements are walked in the authored document. The built fields are then compared to it, and a difference is incomplete_object at the first
// differing key (after the fields, before the capability map). A field lost on the way is therefore not lost twice.

// AuthoredAbsentMarker is the reserved top-level name of the document-level authored absence marker.
const AuthoredAbsentMarker = "authored_absent"

// The reasons that only MaterializeKeyed gives.
const (
	// MaterializeIncomplete: the built fields and the key set derived from the schema and the authored document differ; Field is the first differing key.
	MaterializeIncomplete = "incomplete_object"
	// MaterializeEmptyList: a declared list the document writes as an empty sequence.
	MaterializeEmptyList = "empty_list"
	// MaterializeReservedName: the schema declares a top-level field named like the marker.
	MaterializeReservedName = "reserved_name"
	// MaterializeAbsentSyntax: the marker is not a non-empty sequence of strings.
	MaterializeAbsentSyntax = "authored_absent_syntax"
	// MaterializeAbsentUnknown: the marker names a field the schema does not declare at the top level.
	MaterializeAbsentUnknown = "authored_absent_unknown"
	// MaterializeAbsentDuplicate: the marker names a field twice.
	MaterializeAbsentDuplicate = "authored_absent_duplicate"
	// MaterializeAbsentMandatory: the marker names a mandatory field.
	MaterializeAbsentMandatory = "authored_absent_mandatory"
	// MaterializeAbsentDefaulted: the marker names a field that has a schema default.
	MaterializeAbsentDefaulted = "authored_absent_defaulted"
	// MaterializeAbsentAndValue: the marker names a field the document also writes.
	MaterializeAbsentAndValue = "authored_absent_and_value"
)

// PoCDocument is a document read under the PoC numeric profile. Only ParsePoCDocument makes one.
type PoCDocument struct{ root *Node }

// ParsePoCDocument reads text as ParsePoC does and keeps the result as a PoCDocument.
func ParsePoCDocument(text string) (*PoCDocument, error) {
	n, err := ParsePoC(text)
	if err != nil {
		return nil, err
	}
	return &PoCDocument{root: n}, nil
}

// MaterializeKeyed materializes a PoC document, which may hold keyed lists and authored absences, against root. a and capabilities are as for MaterializeFlat,
// except that capabilities is keyed by the materialized key (the canonical path).
func MaterializeKeyed(doc *PoCDocument, root Shape, a []string, capabilities map[string]string) (*Materialized, error) {
	return materializeKeyed(doc, root, a, capabilities, nil)
}

// materializeKeyed is MaterializeKeyed with a seam for the completeness proof: drop, when it is not nil, removes the built fields whose key it accepts,
// after they are built and before the completeness check, which stands for a materializer that loses a field. Only the tests give one.
func materializeKeyed(doc *PoCDocument, root Shape, a []string, capabilities map[string]string, drop func(key string) bool) (*Materialized, error) {
	if root.Kind != ShapeComposite {
		return nil, &MaterializeError{MaterializeNotFlat, ""}
	}
	declared := root.Fields
	for _, f := range declared {
		switch f.Shape.Kind {
		case ShapeComposite, ShapeList:
			return nil, &MaterializeError{MaterializeNotFlat, f.Name}
		case ShapeSet:
			return nil, &MaterializeError{MaterializeSet, f.Name}
		case ShapeDeclaredList:
			if f.Shape.Elements == nil || !listElementsAreScalar(f.Shape.Elements) {
				return nil, &MaterializeError{MaterializeNotFlat, f.Name}
			}
		}
		if f.Name == AuthoredAbsentMarker {
			return nil, &MaterializeError{MaterializeReservedName, f.Name}
		}
	}
	if doc == nil || doc.root == nil {
		return nil, &MaterializeError{MaterializeNoDocument, ""}
	}
	if hasNilNode(doc.root) {
		return nil, &MaterializeError{MaterializeNilNode, ""}
	}
	authored, marked, err := splitMarker(doc.root, declared)
	if err != nil {
		return nil, err
	}
	defaulted, derr := ApplyDefaults(authored, root, a)
	if derr != nil {
		return nil, &MaterializeError{MaterializeUnsupported, ""}
	}
	if defaulted.Document == nil {
		return nil, &MaterializeError{MaterializeInvalidDocument, ""}
	}
	origin := make(map[string]string, len(defaulted.Origins))
	for _, o := range defaulted.Origins {
		origin[o.Path] = o.Origin
	}
	provenanceOf := func(path string) string {
		if origin[path] == ValueOriginDefault {
			return provenanceSchemaDefault
		}
		return provenanceAuthored
	}
	var fields []MaterializedField
	add := func(path []seg, v *Node) *MaterializeError {
		if v.Kind == KindMap || v.Kind == KindSeq {
			return &MaterializeError{MaterializeNotFlat, path[0].field}
		}
		key := logicalPath(path)
		if key == "" {
			return &MaterializeError{MaterializeUnsupported, path[0].field}
		}
		fields = append(fields, MaterializedField{Key: key, Provenance: provenanceOf(key), Value: v})
		return nil
	}
	for _, f := range declared {
		if slices.Contains(marked, f.Name) {
			key := logicalPath([]seg{{field: f.Name}})
			if key == "" {
				return nil, &MaterializeError{MaterializeUnsupported, f.Name}
			}
			fields = append(fields, MaterializedField{Key: key, Provenance: provenanceAuthored})
			continue
		}
		value := lookup(defaulted.Document, f.Name)
		if value == nil {
			continue // an optional field that is left out: not declared
		}
		if f.Shape.Kind != ShapeDeclaredList {
			if e := add([]seg{{field: f.Name}}, value); e != nil {
				return nil, e
			}
			continue
		}
		if value.Kind != KindSeq {
			return nil, &MaterializeError{MaterializeNotFlat, f.Name}
		}
		if len(value.Items) == 0 {
			return nil, &MaterializeError{MaterializeEmptyList, f.Name}
		}
		for _, rec := range value.Items {
			c, id, code, _ := identify(rec, f.Shape.Elements, a)
			if code != "" || c == nil {
				return nil, &MaterializeError{MaterializeInvalidDocument, f.Name}
			}
			for _, cf := range c.Fields {
				v := lookup(rec, cf.Name)
				if v == nil {
					continue
				}
				if e := add([]seg{{field: f.Name}, {item: id, isItem: true}, {field: cf.Name}}, v); e != nil {
					return nil, e
				}
			}
		}
	}
	if drop != nil {
		fields = slices.DeleteFunc(fields, func(f MaterializedField) bool { return drop(f.Key) })
	}
	slices.SortFunc(fields, func(x, y MaterializedField) int { return strings.Compare(x.Key, y.Key) })
	// the key set the object must be complete against is derived from the schema and the authored document, not from the fields that were built
	expected := expectedKeyedKeys(declared, authored, marked, a)
	built := make([]string, 0, len(fields))
	for _, f := range fields {
		built = append(built, f.Key)
	}
	if k, differs := firstDifference(expected, built); differs {
		return nil, &MaterializeError{MaterializeIncomplete, k}
	}
	given := make([]string, 0, len(capabilities))
	for k := range capabilities {
		given = append(given, k)
	}
	slices.Sort(given)
	for _, k := range given {
		if _, ok := slices.BinarySearch(expected, k); !ok {
			return nil, &MaterializeError{MaterializeCapabilityUndeclared, k}
		}
	}
	for i := range fields {
		c, ok := capabilities[fields[i].Key]
		if !ok {
			return nil, &MaterializeError{MaterializeCapabilityMissing, fields[i].Key}
		}
		if !slices.Contains(materializeCapabilities, c) {
			return nil, &MaterializeError{MaterializeCapabilityUnknown, fields[i].Key}
		}
		fields[i].Capability = c
	}
	bytes, cerr := CanonicalBytes(projectionNode(fields))
	if cerr != nil {
		reason := MaterializeUnsupported
		if ce, ok := cerr.(*CanonicalError); ok {
			reason = ce.Reason
		}
		return nil, &MaterializeError{reason, ""}
	}
	return &Materialized{Fields: fields, ExpectedKeys: expected, ProjectionJSON: string(bytes), OutputDigest: CanonicalDigest(bytes)}, nil
}

// listElementsAreScalar reports whether every field of every case of a declared list is a scalar position.
func listElementsAreScalar(els *Elements) bool {
	for _, c := range els.Cases {
		for _, f := range c.Fields {
			switch f.Shape.Kind {
			case ShapeComposite, ShapeList, ShapeDeclaredList, ShapeSet:
				return false
			}
		}
	}
	return true
}

// splitMarker returns the document without the marker entry, and the names the marker declares absent (in marker order). It checks the marker against
// the schema fields, in the order of the comment of MaterializeKeyed. A document with no marker is returned as it is.
func splitMarker(doc *Node, declared []NamedShape) (*Node, []string, *MaterializeError) {
	m := lookup(doc, AuthoredAbsentMarker)
	if m == nil {
		return doc, nil, nil
	}
	if m.Kind != KindSeq || len(m.Items) == 0 {
		return nil, nil, &MaterializeError{MaterializeAbsentSyntax, ""}
	}
	for _, it := range m.Items {
		if it.Kind != KindStr {
			return nil, nil, &MaterializeError{MaterializeAbsentSyntax, ""}
		}
	}
	var names []string
	for _, it := range m.Items {
		name := it.Str
		i := slices.IndexFunc(declared, func(f NamedShape) bool { return f.Name == name })
		switch {
		case i < 0:
			return nil, nil, &MaterializeError{MaterializeAbsentUnknown, name}
		case slices.Contains(names, name):
			return nil, nil, &MaterializeError{MaterializeAbsentDuplicate, name}
		case declared[i].Shape.Presence == Mandatory:
			return nil, nil, &MaterializeError{MaterializeAbsentMandatory, name}
		case declared[i].Shape.Default != nil:
			return nil, nil, &MaterializeError{MaterializeAbsentDefaulted, name}
		case lookup(doc, name) != nil:
			return nil, nil, &MaterializeError{MaterializeAbsentAndValue, name}
		}
		names = append(names, name)
	}
	rest := *doc
	rest.Entries = nil
	for _, e := range doc.Entries {
		if e.Key != AuthoredAbsentMarker {
			rest.Entries = append(rest.Entries, e)
		}
	}
	return &rest, names, nil
}

// expectedKeyedKeys is the key set a materialization of authored must hold, in byte order, from the schema fields, the authored document (marker removed) and
// the marked names. It reads neither the defaulted document nor any built field. An element or field it cannot place (the validation has refused those
// documents before this runs) is left out, which the comparison then reports.
func expectedKeyedKeys(declared []NamedShape, authored *Node, marked []string, a []string) []string {
	var keys []string
	add := func(path []seg) {
		if k := logicalPath(path); k != "" {
			keys = append(keys, k)
		}
	}
	expected := func(s Shape, written bool) bool { return written || s.Default != nil || s.Presence == Mandatory }
	for _, f := range declared {
		if slices.Contains(marked, f.Name) {
			add([]seg{{field: f.Name}})
			continue
		}
		v := lookup(authored, f.Name)
		if f.Shape.Kind != ShapeDeclaredList {
			if expected(f.Shape, v != nil) {
				add([]seg{{field: f.Name}})
			}
			continue
		}
		if v == nil || f.Shape.Elements == nil {
			continue
		}
		for _, rec := range v.Items {
			c, id, code, _ := identify(rec, f.Shape.Elements, a)
			if code != "" || c == nil {
				continue
			}
			for _, cf := range c.Fields {
				if expected(cf.Shape, lookup(rec, cf.Name) != nil) {
					add([]seg{{field: f.Name}, {item: id, isItem: true}, {field: cf.Name}})
				}
			}
		}
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}

// firstDifference is the smallest key that is in one of the two sorted key sets and not in the other.
func firstDifference(x, y []string) (string, bool) {
	i, j := 0, 0
	for i < len(x) || j < len(y) {
		switch {
		case i == len(x):
			return y[j], true
		case j == len(y):
			return x[i], true
		case x[i] == y[j]:
			i++
			j++
		case x[i] < y[j]:
			return x[i], true
		default:
			return y[j], true
		}
	}
	return "", false
}
