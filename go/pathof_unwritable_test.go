package forms_test

// PathOf refuses what it cannot write (WP-4a): a declared key name that is empty or holds a control character is a declaration error, found before any
// element is read, and the smaller code wins whatever the order of the keys and of the cases; a field name that cannot be written is refused too, never
// answered with an empty path. The Rust peer is rust/tests/pathof_unwritable.rs.

import (
	"errors"
	"testing"

	forms "github.com/CentralInfraCore/cic-primitive-forms/go"
)

// declShape is {tags: [...]} whose list has one case per key list given (a choice when there is more than one case).
func declShape(cases ...[]string) forms.Shape {
	var cs []forms.Case
	for i, keys := range cases {
		c := forms.Case{Name: string(rune('a' + i)), Key: keys}
		for _, k := range keys {
			c.Fields = append(c.Fields, forms.NamedShape{Name: k, Shape: forms.Shape{Kind: forms.ShapeScalar, Scalar: forms.ScalarString}})
		}
		cs = append(cs, c)
	}
	list := forms.Shape{Kind: forms.ShapeDeclaredList, Elements: &forms.Elements{Choice: len(cs) > 1, Cases: cs}}
	return forms.Shape{Kind: forms.ShapeComposite, Fields: []forms.NamedShape{{Name: "tags", Shape: list}}}
}

func askTag(shape forms.Shape, rec *forms.Node) (string, error) {
	doc := &forms.Node{Kind: forms.KindMap, Entries: []forms.Entry{{Key: "tags", Value: &forms.Node{Kind: forms.KindSeq, Items: []*forms.Node{rec}}}}}
	return forms.PathOf(doc, shape, accessKeys, []forms.Step{{Field: "tags"}, {Index: 0, IsIndex: true}})
}

func codeOf(t *testing.T, err error) string {
	t.Helper()
	var fe *forms.Error
	if !errors.As(err, &fe) || len(fe.Violations) == 0 {
		t.Fatalf("want a contract error, got %v", err)
	}
	return fe.Violations[0].Code
}

func TestADeclarationErrorIsFoundBeforeAnyElementAndTheSmallerCodeWins(t *testing.T) {
	empty, ctl := "", "a\x01b"
	for name, tc := range map[string]struct {
		cases [][]string
		want  string
	}{
		"control character":            {[][]string{{ctl}}, forms.CodeSyntax},
		"U+001F is a control":          {[][]string{{"a\x1fb"}}, forms.CodeSyntax},
		"DEL is a control":             {[][]string{{"a\x7fb"}}, forms.CodeSyntax},
		"empty":                        {[][]string{{empty}}, forms.CodeEmptyName},
		"empty then control":           {[][]string{{empty, ctl}}, forms.CodeEmptyName},
		"control then empty":           {[][]string{{ctl, empty}}, forms.CodeEmptyName},
		"two cases, empty second":      {[][]string{{ctl}, {empty}}, forms.CodeEmptyName},
		"two cases, empty first":       {[][]string{{empty}, {ctl}}, forms.CodeEmptyName},
		"a bad case after a good one":  {[][]string{{"ok"}, {ctl}}, forms.CodeSyntax},
		"a bad case before a good one": {[][]string{{ctl}, {"ok"}}, forms.CodeSyntax},
	} {
		// a record that holds none of the keys: the declaration error must win over PATH_KEY_MISSING and PATH_CASE_NONE
		_, err := askTag(declShape(tc.cases...), &forms.Node{Kind: forms.KindMap})
		if got := codeOf(t, err); got != tc.want {
			t.Errorf("%s: got %s, want %s", name, got, tc.want)
		}
	}
}

func TestNamesThatCanBeWrittenAreNotADeclarationError(t *testing.T) {
	for _, name := range []string{"ok", "a b", "a\x7eb", "é", "a.b", "a]b", "a\x20b"} {
		rec := &forms.Node{Kind: forms.KindMap, Entries: []forms.Entry{{Key: name, Value: &forms.Node{Kind: forms.KindStr, Str: "x"}}}}
		if p, err := askTag(declShape([]string{name}), rec); err != nil || p == "" || p == "$" {
			t.Errorf("name %q: got %q, %v", name, p, err)
		}
	}
}

func TestAFieldNameThatCannotBeWrittenIsRefusedNotAnEmptyPath(t *testing.T) {
	for _, name := range []string{"a\x01b", "a\x7fb", ""} {
		shape := forms.Shape{Kind: forms.ShapeComposite, Fields: []forms.NamedShape{{Name: name, Shape: forms.Shape{Kind: forms.ShapeScalar, Scalar: forms.ScalarString}}}}
		doc := &forms.Node{Kind: forms.KindMap, Entries: []forms.Entry{{Key: name, Value: &forms.Node{Kind: forms.KindStr, Str: "x"}}}}
		p, err := forms.PathOf(doc, shape, accessKeys, []forms.Step{{Field: name}})
		var fe *forms.Error
		if p != "" || !errors.As(err, &fe) || fe.Kind != forms.ErrUnsupported {
			t.Errorf("field %q: got %q, %v: want an Unsupported refusal", name, p, err)
		}
	}
	// the root itself is still "$"
	if p, err := forms.PathOf(&forms.Node{Kind: forms.KindMap}, forms.Shape{Kind: forms.ShapeComposite}, accessKeys, nil); err != nil || p != "$" {
		t.Errorf("the root: got %q, %v", p, err)
	}
}
