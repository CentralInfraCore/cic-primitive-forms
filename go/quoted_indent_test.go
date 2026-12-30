package forms_test

import (
	"errors"
	"testing"

	forms "github.com/CentralInfraCore/cic-primitive-forms/go"
)

// A quoted scalar that goes on to a following line has to stay indented as the block that holds it asks (#188). The expectations are the answers of the
// Rust parser (saphyr); rust/tests/quoted_indent.rs holds the same table.
func TestTheIndentationOfAContinuedQuotedScalar(t *testing.T) {
	refused := []string{
		"\uFEFFa: \"x\ny\"\n",
		"? k\n: \"x\ny\"\n",
		"p:\n  ? k\n  : \"x\n  y\"\n",
		"a: [{\"k\": }, \"x\ny\"]\n",
		"a: 1\nb: \"x\ny\"\n",
		"a: \"x\\\\\\\ny\"\n",
		"a: \"x\\\\\n\"\n",

		"a: \"x\\\n\n\"\n",
		"- -\n    [\"x\\\n\"]\n",
		"name: \"alph\ra\"\ncount: 3\n", "name: 'a\nlpha'\ncount: 3\n", "a: \"x\ny\"\n", "a: \"x\r\ny\"\n", "a: \"x\\\ny\"\n", "a: \"x\n\"\n", "a: \"x\n\ny\"\n",
		"p:\n  a: \"x\n  y\"\n", "p:\n  - \"x\n y\"\n", "- a: \"x\n  y\"\n", "- - \"x\n y\"\n", "a:\n  \"x\ny\"\n", "a: 1\n\"k\": \"x\ny\"\n",
		"a: [\"x\ny\"]\n", "a: {\"k\": \"x\ny\"}\n", "- [\"x\n\"]\n", "-\n  \"x\n\"\n", "a: \"x\ny\"\nb: 1\nb: 2\n", "a: 1\na: 2\nb: \"x\ny\"\n",
	}
	accepted := []string{
		"a: [\"x\\\n\"]\n",
		"\uFEFFa: \"x\n y\"\n",
		"? k\n: \"x\n y\"\n",
		"p:\n  ? k\n  : \"x\n   y\"\n",
		"a: 1\nb: \"x\n y\"\n",
		"a: [p, [\"x\ny\"]]\n",
		"a: [\"x\\\n\" ]\n",
		"a: \"x\\\\\\\n\"\n",
		"\"x\ny\"\n", "a: \"x\n y\"\n", "p:\n  a: \"x\n   y\"\n", "- \"x\ny\"\n", "p:\n  - \"x\n  y\"\n", "p:\n- \"x\ny\"\n", "a:\n    \"x\n y\"\n",
		"a: {b: \"x\ny\"}\n", "a: [b, \"x\ny\"]\n", "[\"x\ny\"]\n", "{a: \"x\ny\"}\n", "a: \"x\n\n y\"\n", "a:    'it''s\n that'\n", "a: {b: \"x\\\n\"}\n", "-\n  \"x\\\n\"\n", "a: \"x\\\r\n\"\n",
	}
	for _, text := range refused {
		var fe *forms.Error
		if _, err := forms.Parse(text); !errors.As(err, &fe) || fe.Kind != forms.ErrSyntax {
			t.Errorf("%q: a syntax error was expected, got %v", text, err)
		}
	}
	for _, text := range accepted {
		if _, err := forms.Parse(text); err != nil {
			t.Errorf("%q: %v", text, err)
		}
	}
}
