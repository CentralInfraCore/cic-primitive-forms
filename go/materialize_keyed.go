package forms

import (
	"slices"
	"strconv"
	"strings"
)

// MaterializeKeyed (WP-4 C and D; owner decisions of 2026-12-02: docs/wp4/wp4-owner-decisions.md items 1, 2, 4 and the object-shape decision 1b of
// docs/wp4/wp4-keyed-object-shape-brief.md). A separate entry point next to MaterializeFlat, whose historic contract (a composite, a list or a declared list
// is not_flat) is unchanged. The Rust peer is rust/src/materialize_keyed.rs; the shared cases are testdata/p5/materialize-keyed.json, whose expectations are
// computed by tools/p5/materialize_keyed_cases.py and not by this package.
//
// The object (decision 1b). The addressing language (ADR 0006 paths) is not the storage form of the object. A field of the object is keyed by its TOP-LEVEL
// field name, exactly as MaterializeFlat does and as the engine's evaluation reads it; a declared list is ONE field whose value is the sequence of its
// records (each with the values of the declared fields it holds, schema defaults filled in). The sequence is in the byte order of the element identity path
// (`$.routes[{to="a"}]`), so the order the author wrote the elements in does not change the output digest. The provenance of a list field is authored: which
// element fields were filled by a schema default is the evidence of the keyed receipt (ReceiptKeyed), not of the object.
//
// What it adds over MaterializeFlat:
//
//   - The input is a *PoCDocument, a type only ParsePoCDocument makes: the numeric profile of the token text was checked when the document was read, so a
//     caller cannot hand a document that Parse read (decision 4, fail closed).
//   - An optional field the document leaves out (with no default) is NOT materialized and is not in the key set: omission is "not declared", never an
//     authored absence. This replaces the omitted_optional refusal of MaterializeFlat.
//   - A declared list the document writes as empty is materialized as the field with an empty sequence: the explicit empty collection is a different
//     statement from an omitted list (which is not in the key set) and from an authored absence.
//   - Authored absence is declared by the document-level marker `authored_absent: [name, ...]` (decision 1), a grammar element and not a field of the
//     schema. A marked field is materialized with the provenance authored and NO value (the engine's Authored(None)). The marker carries no deletion or
//     execution meaning.
//
// What it refuses, each as a *MaterializeError (never a guess):
//
//   - not_flat / set: as MaterializeFlat for a composite, a plain list or a set position; also a field of a list element that is not a scalar, and a written
//     value that is a mapping or a sequence (an expanded Access wrapper is such a mapping: its access members are not part of the digested claim).
//   - reserved_name: the schema declares a top-level field named authored_absent.
//   - authored_absent_syntax (the marker is not a non-empty sequence of strings), authored_absent_unknown (a name the schema does not declare at the top
//     level), authored_absent_duplicate, authored_absent_mandatory, authored_absent_defaulted (the field has a schema default: ADR 0003 has no rule for a
//     declared absence of a defaulted field, so it is refused until one exists), authored_absent_and_value (the field is also written).
//   - incomplete_object: the completeness check below failed.
//   - capability_*: the capability map is keyed by the top-level field name. A field without an entry is capability_missing, a spelling that is not
//     implemented, not_implemented or deprecated is capability_unknown, and an entry for a name that is not materialized is capability_undeclared.
//
// Completeness at three levels. ExpectedPaths is derived from the schema, the authored document (marker removed) and the marker, by expectedKeyedPaths, which
// reads neither the defaulted document nor any built field: the top-level fields, every element of every written list, and every field of every element.
// The built fields are walked the same way and compared; a difference is incomplete_object at the first differing path (ADR 0006 text: `$.name`,
// `$.name[{k=..}]`, `$.name[{k=..}].field`), so the loss of a whole field, of an element of a list, and of one field of an element are each recognized. A
// removed key component makes the element unidentifiable, and is then reported at the element. ExpectedKeys is the top-level part of it.
//
// The order of the checks is part of the contract (the two languages give the same first reason): the schema (fields in schema order), the document (none,
// then a nil node), the marker (syntax, then each name in marker order: unknown, duplicate, mandatory, defaulted, written), the validation and the defaults,
// the fields (top-level fields in schema order, a list's elements in document order), the completeness check, the capability map (undeclared names in byte
// order, then the names in byte order), then the canonical bytes.

// AuthoredAbsentMarker is the reserved top-level name of the document-level authored absence marker.
const AuthoredAbsentMarker = "authored_absent"

// The reasons that only MaterializeKeyed gives.
const (
	// MaterializeIncomplete: the built fields and the key set derived from the schema and the authored document differ; Field is the first differing key.
	MaterializeIncomplete = "incomplete_object"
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

// MaterializeKeyed materializes a PoC document, which may hold keyed lists and authored absences, against root. a is as for MaterializeFlat; capabilities is
// keyed by the top-level field name.
func MaterializeKeyed(doc *PoCDocument, root Shape, a []string, capabilities map[string]string) (*Materialized, error) {
	return materializeKeyed(doc, root, a, capabilities, nil)
}

// materializeKeyed is MaterializeKeyed with a seam for the completeness proof: drop, when it is not nil, removes from the built fields every path it accepts
// (a whole field `$.name`, an element `$.name[{..}]`, or one field of an element `$.name[{..}].field`), after they are built and before the completeness
// check, which stands for a materializer that loses something. Only the tests give one.
func materializeKeyed(doc *PoCDocument, root Shape, a []string, capabilities map[string]string, drop func(path string) bool) (*Materialized, error) {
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
	var fields []MaterializedField
	for _, f := range declared {
		path := logicalPath([]seg{{field: f.Name}})
		if path == "" {
			return nil, &MaterializeError{MaterializeUnsupported, f.Name}
		}
		if slices.Contains(marked, f.Name) {
			fields = append(fields, MaterializedField{Key: f.Name, Provenance: provenanceAuthored})
			continue
		}
		value := lookup(defaulted.Document, f.Name)
		if value == nil {
			continue // an optional field that is left out: not declared
		}
		if f.Shape.Kind != ShapeDeclaredList {
			if value.Kind == KindMap || value.Kind == KindSeq {
				return nil, &MaterializeError{MaterializeNotFlat, f.Name}
			}
			provenance := provenanceAuthored
			if origin[path] == ValueOriginDefault {
				provenance = provenanceSchemaDefault
			}
			fields = append(fields, MaterializedField{Key: f.Name, Provenance: provenance, Value: value})
			continue
		}
		list, rerr := keyedListValue(value, f.Name, f.Shape.Elements, a)
		if rerr != nil {
			return nil, rerr
		}
		fields = append(fields, MaterializedField{Key: f.Name, Provenance: provenanceAuthored, Value: list})
	}
	if drop != nil {
		fields = applyDrop(fields, declared, a, drop)
	}
	slices.SortFunc(fields, func(x, y MaterializedField) int { return strings.Compare(x.Key, y.Key) })
	// what the object must be complete against is derived from the schema and the authored document, not from the fields that were built
	expectedPaths := expectedKeyedPaths(declared, authored, marked, a)
	if k, differs := firstDifference(expectedPaths, builtKeyedPaths(fields, declared, a)); differs {
		return nil, &MaterializeError{MaterializeIncomplete, k}
	}
	expected := make([]string, 0, len(fields))
	for _, f := range fields {
		expected = append(expected, f.Key)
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
	return &Materialized{Fields: fields, ExpectedKeys: expected, ExpectedPaths: expectedPaths, ProjectionJSON: string(bytes), OutputDigest: CanonicalDigest(bytes)}, nil
}

// keyedListValue is the value of a declared list field: the records, in the byte order of their identity path. Every field a record holds must be a scalar.
func keyedListValue(value *Node, name string, els *Elements, a []string) (*Node, *MaterializeError) {
	if value.Kind != KindSeq {
		return nil, &MaterializeError{MaterializeNotFlat, name}
	}
	type item struct {
		path string
		rec  *Node
	}
	items := make([]item, 0, len(value.Items))
	for _, rec := range value.Items {
		_, id, code, _ := identify(rec, els, a)
		if code != "" {
			return nil, &MaterializeError{MaterializeInvalidDocument, name}
		}
		path := logicalPath([]seg{{field: name}, {item: id, isItem: true}})
		if path == "" {
			return nil, &MaterializeError{MaterializeUnsupported, name}
		}
		for _, e := range rec.Entries {
			if e.Value.Kind == KindMap || e.Value.Kind == KindSeq {
				return nil, &MaterializeError{MaterializeNotFlat, name}
			}
		}
		items = append(items, item{path, rec})
	}
	slices.SortFunc(items, func(x, y item) int { return strings.Compare(x.path, y.path) })
	out := &Node{Kind: KindSeq, Items: make([]*Node, 0, len(items))}
	for _, it := range items {
		out.Items = append(out.Items, it.rec)
	}
	return out, nil
}

// applyDrop is the test seam: it removes what drop accepts from the built fields (see materializeKeyed).
func applyDrop(fields []MaterializedField, declared []NamedShape, a []string, drop func(string) bool) []MaterializedField {
	var out []MaterializedField
	for _, f := range fields {
		top := logicalPath([]seg{{field: f.Key}})
		if drop(top) {
			continue
		}
		i := slices.IndexFunc(declared, func(d NamedShape) bool { return d.Name == f.Key })
		if f.Value != nil && f.Value.Kind == KindSeq && i >= 0 && declared[i].Shape.Elements != nil {
			list := &Node{Kind: KindSeq}
			for _, rec := range f.Value.Items {
				_, id, code, _ := identify(rec, declared[i].Shape.Elements, a)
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

// builtKeyedPaths walks the built fields as expectedKeyedPaths walks the authored document: every field, every element of a list, every field of an element,
// as ADR 0006 path texts in byte order. A record that has no identity (a key component was lost) is a path no expectation holds, and it is written so that it sorts after every real element path, so the comparison reports the element the expectation has and the built list does not.
func builtKeyedPaths(fields []MaterializedField, declared []NamedShape, a []string) []string {
	var paths []string
	for _, f := range fields {
		paths = append(paths, logicalPath([]seg{{field: f.Key}}))
		i := slices.IndexFunc(declared, func(d NamedShape) bool { return d.Name == f.Key })
		if f.Value == nil || f.Value.Kind != KindSeq || i < 0 || declared[i].Shape.Elements == nil {
			continue
		}
		for n, rec := range f.Value.Items {
			_, id, code, _ := identify(rec, declared[i].Shape.Elements, a)
			if code != "" {
				paths = append(paths, logicalPath([]seg{{field: f.Key}})+"[~unidentified:"+strconv.Itoa(n)+"]")
				continue
			}
			paths = append(paths, logicalPath([]seg{{field: f.Key}, {item: id, isItem: true}}))
			for _, e := range rec.Entries {
				paths = append(paths, logicalPath([]seg{{field: f.Key}, {item: id, isItem: true}, {field: e.Key}}))
			}
		}
	}
	slices.Sort(paths)
	return slices.Compact(paths)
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

// expectedKeyedPaths is what a materialization of authored must hold, as ADR 0006 path texts in byte order, from the schema fields, the authored document
// (marker removed) and the marked names: every top-level field that is written, has a schema default, is mandatory or is marked; every element of every
// written list; and every field of an element that is written, has a schema default or is mandatory. It reads neither the defaulted document nor any built
// field. An element it cannot place (the validation has refused those documents before this runs) is left out, which the comparison then reports.
func expectedKeyedPaths(declared []NamedShape, authored *Node, marked []string, a []string) []string {
	var paths []string
	add := func(path []seg) {
		if k := logicalPath(path); k != "" {
			paths = append(paths, k)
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
		add([]seg{{field: f.Name}})
		for _, rec := range v.Items {
			c, id, code, _ := identify(rec, f.Shape.Elements, a)
			if code != "" || c == nil {
				continue
			}
			add([]seg{{field: f.Name}, {item: id, isItem: true}})
			for _, cf := range c.Fields {
				if expected(cf.Shape, lookup(rec, cf.Name) != nil) {
					add([]seg{{field: f.Name}, {item: id, isItem: true}, {field: cf.Name}})
				}
			}
		}
	}
	slices.Sort(paths)
	return slices.Compact(paths)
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
