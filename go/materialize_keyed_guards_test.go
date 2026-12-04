package forms

import (
	"slices"
	"strings"
	"testing"
)

// The guards of the keyed materializer that a document cannot reach (the validation refuses it first) and the helpers behind the three-level completeness
// check, tested directly with hand-built shapes and nodes.

// keyedRoot compiles the shared "keyed" schema and returns its root.
func keyedRoot(t *testing.T) (keyedFile, Shape) {
	t.Helper()
	f := loadKeyed(t)
	text := []byte(f.Schemas["keyed"])
	compiled, err := CompileSchema(SchemaInput{Bytes: text, SHA256: SHA256Hex(text), Grammar: f.Grammar, Surface: "config_surface"})
	if err != nil {
		t.Fatal(err)
	}
	return f, compiled.Root
}

func scalarShape() Shape { return Shape{Kind: ShapeScalar, Scalar: ScalarString} }

// listOf is a declared list named name whose single case has a string key "to" and the given further fields.
func listOf(name string, more ...NamedShape) NamedShape {
	fields := append([]NamedShape{{Name: "to", Shape: scalarShape()}}, more...)
	return NamedShape{Name: name, Shape: Shape{Kind: ShapeDeclaredList, Presence: Optional, Elements: &Elements{Cases: []Case{{Name: "c", Fields: fields, Key: []string{"to"}}}}}}
}

func record(pairs ...string) *Node {
	n := &Node{Kind: KindMap}
	for i := 0; i < len(pairs); i += 2 {
		n.Entries = append(n.Entries, Entry{Key: pairs[i], Value: textNode(pairs[i+1])})
	}
	return n
}

func TestIsScalarNodeIsEveryKindButMappingAndSequence(t *testing.T) {
	for kind, want := range map[Kind]bool{KindNull: true, KindBool: true, KindInt: true, KindStr: true, KindUnsupported: true, KindMap: false, KindSeq: false} {
		if got := isScalarNode(&Node{Kind: kind}); got != want {
			t.Errorf("kind %v: %v, want %v", kind, got, want)
		}
	}
}

func TestFirstDifferenceIsTheSmallestKeyInOneSetOnly(t *testing.T) {
	for _, c := range []struct {
		name string
		x, y []string
		key  string
		diff bool
	}{
		{"equal", []string{"a", "b"}, []string{"a", "b"}, "", false},
		{"both empty", nil, nil, "", false},
		{"x is longer", []string{"a", "b", "c"}, []string{"a", "b"}, "c", true},
		{"y is longer", []string{"a"}, []string{"a", "b"}, "b", true},
		{"y is empty", []string{"a"}, nil, "a", true},
		{"x is empty", nil, []string{"a"}, "a", true},
		{"x has the smaller", []string{"a", "b"}, []string{"a", "c"}, "b", true},
		{"y has the smaller", []string{"a", "c"}, []string{"a", "b"}, "b", true},
		{"the first differs", []string{"b"}, []string{"a"}, "a", true},
	} {
		if k, d := firstDifference(c.x, c.y); k != c.key || d != c.diff {
			t.Errorf("%s: got %q %v, want %q %v", c.name, k, d, c.key, c.diff)
		}
	}
}

func TestKeyedListValueRefusesWhatTheValidationWouldHaveRefused(t *testing.T) {
	_, root := keyedRoot(t)
	els := listElements(root.Fields, "routes")
	a := []string{"value"}
	seq := func(items ...*Node) *Node { return &Node{Kind: KindSeq, Items: items} }
	withEntry := func(key string, v *Node) *Node {
		r := record("to", "a")
		r.Entries = append(r.Entries, Entry{Key: key, Value: v})
		return r
	}
	for _, c := range []struct {
		name   string
		value  *Node
		reason string
	}{
		{"a scalar for a list", textNode("x"), MaterializeNotFlat},
		{"a mapping for a list", record("to", "a"), MaterializeNotFlat},
		{"a mapping inside an element", seq(withEntry("via", record("k", "v"))), MaterializeNotFlat},
		{"a sequence inside an element", seq(withEntry("via", seq(textNode("x")))), MaterializeNotFlat},
		{"an element without its key", seq(record("via", "g")), MaterializeInvalidDocument},
	} {
		_, err := keyedListValue(c.value, "routes", els, a)
		if err == nil || err.Reason != c.reason || err.Field != "routes" {
			t.Errorf("%s: got %v, want %s at routes", c.name, err, c.reason)
		}
	}
	badKey := &Elements{Cases: []Case{{Fields: []NamedShape{{Name: "k\x01", Shape: scalarShape()}}, Key: []string{"k\x01"}}}}
	if _, err := keyedListValue(seq(record("k\x01", "a")), "routes", badKey, a); err == nil || err.Reason != MaterializeUnsupported || err.Field != "routes" {
		t.Errorf("a key name that cannot be written in a path: got %v", err)
	}
	got, err := keyedListValue(seq(record("to", "b"), record("to", "a")), "routes", els, a)
	if err != nil || len(got.Items) != 2 || lookup(got.Items[0], "to").Str != "a" {
		t.Fatalf("the elements are in the byte order of their path: %v %v", got, err)
	}
}

func TestListElementsAreScalarRefusesEveryNonScalarKind(t *testing.T) {
	for kind, want := range map[ShapeKind]bool{ShapeScalar: true, ShapeOpaque: true, ShapeComposite: false, ShapeList: false, ShapeDeclaredList: false, ShapeSet: false} {
		els := &Elements{Cases: []Case{{Fields: []NamedShape{{Name: "x", Shape: scalarShape()}, {Name: "y", Shape: Shape{Kind: kind}}}}}}
		if got := listElementsAreScalar(els); got != want {
			t.Errorf("kind %v: %v, want %v", kind, got, want)
		}
	}
	second := &Elements{Cases: []Case{{Fields: []NamedShape{{Name: "x", Shape: scalarShape()}}}, {Fields: []NamedShape{{Name: "y", Shape: Shape{Kind: ShapeComposite}}}}}}
	if listElementsAreScalar(second) {
		t.Error("a case other than the first is checked too")
	}
}

func TestMaterializeKeyedRefusesAShapeItCannotHold(t *testing.T) {
	doc, err := ParsePoCDocument("type: t\n")
	if err != nil {
		t.Fatal(err)
	}
	typeField := NamedShape{Name: "type", Shape: Shape{Kind: ShapeScalar, Scalar: ScalarString, Presence: Mandatory}}
	caps := map[string]string{"type": "implemented"}
	composite := NamedShape{Name: "x", Shape: Shape{Kind: ShapeComposite}}
	for _, c := range []struct {
		name, field, reason string
		root                Shape
	}{
		{"a declared list with no elements", "l", MaterializeNotFlat, Shape{Kind: ShapeComposite, Fields: []NamedShape{typeField, {Name: "l", Shape: Shape{Kind: ShapeDeclaredList}}}}},
		{"a declared list of a non-scalar field", "l", MaterializeNotFlat, Shape{Kind: ShapeComposite, Fields: []NamedShape{typeField, listOf("l", composite)}}},
		{"a field name that cannot be a path", "a\x01", MaterializeUnsupported, Shape{Kind: ShapeComposite, Fields: []NamedShape{typeField, {Name: "a\x01", Shape: Shape{Kind: ShapeScalar, Scalar: ScalarString, Presence: Optional}}}}},
		{"a root that is not a composite", "", MaterializeNotFlat, Shape{Kind: ShapeScalar}},
		{"a composite field", "x", MaterializeNotFlat, Shape{Kind: ShapeComposite, Fields: []NamedShape{typeField, composite}}},
		{"a plain list field", "x", MaterializeNotFlat, Shape{Kind: ShapeComposite, Fields: []NamedShape{typeField, {Name: "x", Shape: Shape{Kind: ShapeList}}}}},
		{"a set field", "x", MaterializeSet, Shape{Kind: ShapeComposite, Fields: []NamedShape{typeField, {Name: "x", Shape: Shape{Kind: ShapeSet}}}}},
	} {
		_, err := MaterializeKeyed(doc, c.root, []string{"value"}, caps)
		me, ok := err.(*MaterializeError)
		if !ok || me.Reason != c.reason || me.Field != c.field {
			t.Errorf("%s: got %v, want %s at %q", c.name, err, c.reason, c.field)
		}
	}
}

func TestExpectedKeyedPathsAreDerivedFromTheSchemaAndTheAuthoredDocument(t *testing.T) {
	mandatory := Shape{Kind: ShapeScalar, Scalar: ScalarString, Presence: Mandatory}
	defaulted := Shape{Kind: ShapeScalar, Scalar: ScalarString, Presence: Optional, Default: textNode("d")}
	optional := Shape{Kind: ShapeScalar, Scalar: ScalarString, Presence: Optional}
	declared := []NamedShape{
		{Name: "m", Shape: mandatory}, {Name: "d", Shape: defaulted}, {Name: "o", Shape: optional}, {Name: "w", Shape: optional}, {Name: "gone", Shape: optional},
		listOf("l", NamedShape{Name: "em", Shape: mandatory}, NamedShape{Name: "ed", Shape: defaulted}, NamedShape{Name: "eo", Shape: optional}, NamedShape{Name: "ew", Shape: optional}),
		listOf("unwritten"),
	}
	authored := &Node{Kind: KindMap, Entries: []Entry{
		{Key: "w", Value: textNode("x")},
		{Key: "l", Value: &Node{Kind: KindSeq, Items: []*Node{record("to", "k", "ew", "x"), record("ew", "no key")}}},
	}}
	got := expectedKeyedPaths(declared, authored, []string{"gone"}, []string{"value"})
	want := []string{
		`$.d`, `$.gone`, `$.l`, `$.l[{to="k"}]`, `$.l[{to="k"}].ed`, `$.l[{to="k"}].em`, `$.l[{to="k"}].ew`, `$.l[{to="k"}].to`, `$.m`, `$.w`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got\n%v\nwant\n%v", got, want)
	}
}

func TestBuiltKeyedPathsNameWhatWasBuiltAndMarkARecordWithNoIdentity(t *testing.T) {
	declared := []NamedShape{{Name: "s", Shape: scalarShape()}, listOf("l"), listOf("absent")}
	fields := []MaterializedField{
		{Key: "absent"}, // declared absent: no value
		{Key: "l", Value: &Node{Kind: KindSeq, Items: []*Node{record("to", "k"), record("via", "no key")}}},
		{Key: "s", Value: textNode("x")},
	}
	got := builtKeyedPaths(fields, declared, []string{"value"})
	want := []string{`$.absent`, `$.l`, `$.l[{to="k"}]`, `$.l[{to="k"}].to`, `$.l[~unidentified:1]`, `$.s`}
	if !slices.Equal(got, want) {
		t.Fatalf("got\n%v\nwant\n%v", got, want)
	}
	if !strings.HasPrefix(got[4], got[1]) {
		t.Fatal("an unidentified record is written under its field")
	}
}

func TestSplitMarkerRefusesAMalformedMarkerInTheOrderOfTheContract(t *testing.T) {
	mandatory := Shape{Kind: ShapeScalar, Scalar: ScalarString, Presence: Mandatory}
	defaulted := Shape{Kind: ShapeScalar, Scalar: ScalarString, Presence: Optional, Default: textNode("d")}
	optional := Shape{Kind: ShapeScalar, Scalar: ScalarString, Presence: Optional}
	declared := []NamedShape{{Name: "m", Shape: mandatory}, {Name: "d", Shape: defaulted}, {Name: "o", Shape: optional}, {Name: "p", Shape: optional}}
	marker := func(items ...*Node) Entry {
		return Entry{Key: AuthoredAbsentMarker, Value: &Node{Kind: KindSeq, Items: items}}
	}
	doc := func(es ...Entry) *Node { return &Node{Kind: KindMap, Entries: es} }
	for _, c := range []struct {
		name, reason, field string
		doc                 *Node
	}{
		{"not a sequence", MaterializeAbsentSyntax, "", doc(Entry{Key: AuthoredAbsentMarker, Value: textNode("o")})},
		{"an empty sequence", MaterializeAbsentSyntax, "", doc(marker())},
		{"an item that is not a string", MaterializeAbsentSyntax, "", doc(marker(&Node{Kind: KindInt, Int: 1}))},
		{"a later item that is not a string", MaterializeAbsentSyntax, "", doc(marker(textNode("zzz"), &Node{Kind: KindInt, Int: 1}))},
		{"an unknown name", MaterializeAbsentUnknown, "nope", doc(marker(textNode("nope")))},
		{"a duplicate", MaterializeAbsentDuplicate, "o", doc(marker(textNode("o"), textNode("o")))},
		{"a mandatory field", MaterializeAbsentMandatory, "m", doc(marker(textNode("m")))},
		{"a defaulted field", MaterializeAbsentDefaulted, "d", doc(marker(textNode("d")))},
		{"a field that is also written", MaterializeAbsentAndValue, "o", doc(marker(textNode("o")), Entry{Key: "o", Value: textNode("x")})},
	} {
		_, _, err := splitMarker(c.doc, declared)
		if err == nil || err.Reason != c.reason || err.Field != c.field {
			t.Errorf("%s: got %v, want %s (%q)", c.name, err, c.reason, c.field)
		}
	}
	rest, names, err := splitMarker(doc(Entry{Key: "x", Value: textNode("1")}, marker(textNode("o"), textNode("p")), Entry{Key: "y", Value: textNode("2")}), declared)
	if err != nil || !slices.Equal(names, []string{"o", "p"}) || len(rest.Entries) != 2 || rest.Entries[0].Key != "x" || rest.Entries[1].Key != "y" {
		t.Fatalf("got %v %v %v", rest, names, err)
	}
	same, none, err := splitMarker(doc(Entry{Key: "x", Value: textNode("1")}), declared)
	if err != nil || none != nil || len(same.Entries) != 1 {
		t.Fatalf("no marker: %v %v %v", same, none, err)
	}
}
