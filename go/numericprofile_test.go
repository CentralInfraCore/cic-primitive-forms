package forms_test

// The PoC numeric profile (cic-poc-numeric/1) on its normative corpus, testdata/p5/numeric-profile-vectors.json (a pinned copy of the Engine file named in
// numeric-profile-vectors.pin): the ORIGINAL tokens, as text, each in every block-style wrapper. The Engine applies the same file to profile_ok; the Rust
// peer is rust/tests/numeric_profile.rs.

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	forms "github.com/CentralInfraCore/cic-primitive-forms/go"
)

type profileCorpus struct {
	Contract     string   `json:"contract"`
	Limit        int64    `json:"limit"`
	WrappersYAML []string `json:"wrappers_yaml"`
	Tokens       []struct {
		ID     string `json:"id"`
		Token  string `json:"token"`
		Expect string `json:"expect"`
	} `json:"tokens"`
}

func loadProfileCorpus(t *testing.T) profileCorpus {
	t.Helper()
	b, err := os.ReadFile("../testdata/p5/numeric-profile-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var c profileCorpus
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	if c.Contract != "cic-poc-numeric/1" || c.Limit != forms.NumericProfileLimit || len(c.Tokens) < 30 || len(c.WrappersYAML) < 4 {
		t.Fatalf("not the pinned corpus: contract %q, limit %d, %d tokens, %d wrappers", c.Contract, c.Limit, len(c.Tokens), len(c.WrappersYAML))
	}
	return c
}

// A token alone, and the token in every wrapper, is accepted or refused as the corpus says; a refusal is an ErrProfile error with the profile's code, never
// the general parse's own refusal, and an accepted token reads as the integer it is written as.
func TestNumericProfileTokensInEveryWrapper(t *testing.T) {
	c := loadProfileCorpus(t)
	for _, tok := range c.Tokens {
		want := tok.Expect == "accept"
		if got := forms.NumericProfileToken(tok.Token); got != want {
			t.Errorf("%s: NumericProfileToken(%q) = %v, want %v", tok.ID, tok.Token, got, want)
		}
		for _, w := range c.WrappersYAML {
			text := strings.ReplaceAll(w, "$T", tok.Token)
			_, err := forms.ParsePoC(text)
			var fe *forms.Error
			switch {
			case want && err != nil:
				t.Errorf("%s: %q refused: %v", tok.ID, text, err)
			case !want && err == nil:
				t.Errorf("%s: %q accepted, the profile refuses %q", tok.ID, text, tok.Token)
			case !want && (!errors.As(err, &fe) || fe.Kind != forms.ErrProfile || fe.Code() != forms.NumericProfileCode):
				t.Errorf("%s: %q refused with %v, want %s", tok.ID, text, err, forms.NumericProfileCode)
			}
		}
	}
}

// The general model is not narrowed: Parse reads what it read before, including an integer the profile refuses.
func TestTheGeneralParseIsNotNarrowedByTheProfile(t *testing.T) {
	for _, in := range []string{"n: 9007199254740992\n", "n: -9223372036854775808\n", "n: +1\n", "n: -0\n"} {
		n, err := forms.Parse(in)
		if err != nil || n.Entries[0].Value.Kind != forms.KindInt {
			t.Errorf("Parse(%q) = %v, %v: the general model changed", in, n, err)
		}
		if _, perr := forms.ParsePoC(in); perr == nil {
			t.Errorf("ParsePoC(%q) accepted a token the profile refuses", in)
		}
	}
}

// Only a plain number is a number: a quoted scalar is a string, a mapping key is its text, and number-like words stay words.
func TestTheProfileOnlyChecksPlainNumbers(t *testing.T) {
	for _, in := range []string{"s: \"9007199254740993\"\n", "s: '1.5'\n", "9007199254740993: x\n", "1.5: x\n", "s: v1.5\n", "s: 1e9x\n", "s: abc\n"} {
		if _, err := forms.ParsePoC(in); err != nil {
			t.Errorf("ParsePoC(%q) refused: %v", in, err)
		}
	}
}

// A node built from another source is checked by its value: an integer outside the profile, or a number the model does not carry, is refused.
func TestCheckNumericProfileOnANodeTree(t *testing.T) {
	ok := &forms.Node{Kind: forms.KindMap, Entries: []forms.Entry{{Key: "a", Value: &forms.Node{Kind: forms.KindSeq, Items: []*forms.Node{
		{Kind: forms.KindInt, Int: forms.NumericProfileLimit}, {Kind: forms.KindInt, Int: -forms.NumericProfileLimit}, {Kind: forms.KindStr, Str: "1.5"}}}}}}
	if err := forms.CheckNumericProfile(ok); err != nil {
		t.Errorf("inside the profile, refused: %v", err)
	}
	for name, bad := range map[string]*forms.Node{
		"above":       {Kind: forms.KindInt, Int: forms.NumericProfileLimit + 1},
		"below":       {Kind: forms.KindInt, Int: -forms.NumericProfileLimit - 1},
		"int64 min":   {Kind: forms.KindInt, Int: -1 << 63},
		"unsupported": {Kind: forms.KindUnsupported, Str: "1.5"},
		"nested": {Kind: forms.KindMap, Entries: []forms.Entry{{Key: "a", Value: &forms.Node{Kind: forms.KindSeq, Items: []*forms.Node{
			{Kind: forms.KindInt, Int: forms.NumericProfileLimit + 1}}}}}},
	} {
		err := forms.CheckNumericProfile(bad)
		var fe *forms.Error
		if !errors.As(err, &fe) || fe.Code() != forms.NumericProfileCode {
			t.Errorf("%s: got %v, want %s", name, err, forms.NumericProfileCode)
		}
	}
}

// A refusal names where the number stands; a node without a position says nothing about one.
func TestTheProfileRefusalNamesThePosition(t *testing.T) {
	_, err := forms.ParsePoC("a: 1\nb: 1.5\n")
	var fe *forms.Error
	if !errors.As(err, &fe) || !strings.Contains(fe.Detail, "line 2, column 4") || !strings.Contains(fe.Detail, `"1.5"`) {
		t.Errorf("got %v", err)
	}
	err = forms.CheckNumericProfile(&forms.Node{Kind: forms.KindInt, Int: forms.NumericProfileLimit + 1})
	if !errors.As(err, &fe) || strings.Contains(fe.Detail, "line") {
		t.Errorf("a node without a position: %v", err)
	}
	if err := forms.CheckNumericProfile(nil); err != nil {
		t.Errorf("no node, no refusal: got %v", err)
	}
}

// A refused number later in a sequence or a mapping is found, whatever stands before it.
func TestACheckFindsARefusedNumberAfterAcceptedOnes(t *testing.T) {
	ok, bad := &forms.Node{Kind: forms.KindInt, Int: 1}, &forms.Node{Kind: forms.KindInt, Int: forms.NumericProfileLimit + 1}
	seq := &forms.Node{Kind: forms.KindSeq, Items: []*forms.Node{ok, ok, bad}}
	mp := &forms.Node{Kind: forms.KindMap, Entries: []forms.Entry{{Key: "a", Value: ok}, {Key: "b", Value: bad}}}
	for name, n := range map[string]*forms.Node{"sequence": seq, "mapping": mp} {
		if err := forms.CheckNumericProfile(n); err == nil {
			t.Errorf("%s: the refused number after accepted ones was not found", name)
		}
	}
}

// Text that is not a number at all is not within the profile, and an empty or sign-only text does not panic.
func TestNumericProfileTokenRefusesWhatIsNotANumber(t *testing.T) {
	for _, tok := range []string{"", "-", "--1", "a1", ":1", "1a", "1_000", "1 ", " 1", "-+1", "1-", "١", "0x10"} {
		if forms.NumericProfileToken(tok) {
			t.Errorf("NumericProfileToken(%q) accepted", tok)
		}
	}
}

// A hexadecimal or octal writing is refused by the profile with the profile's own code, not by the general parse.
func TestARadixNumberIsRefusedByTheProfile(t *testing.T) {
	for _, in := range []string{"n: 0x10\n", "n: 0o7\n", "n: 0xFF\n"} {
		_, err := forms.ParsePoC(in)
		var fe *forms.Error
		if !errors.As(err, &fe) || fe.Kind != forms.ErrProfile {
			t.Errorf("ParsePoC(%q) = %v, want %s", in, err, forms.NumericProfileCode)
		}
	}
}

// The refusal of a value names the number in decimal, whichever side of the range it is on.
func TestTheRefusalOfAValueNamesTheNumber(t *testing.T) {
	for in, want := range map[int64]string{forms.NumericProfileLimit + 1: "9007199254740992", -forms.NumericProfileLimit - 1: "-9007199254740992", 1<<62 + 5: "4611686018427387909"} {
		err := forms.CheckNumericProfile(&forms.Node{Kind: forms.KindInt, Int: in})
		var fe *forms.Error
		if !errors.As(err, &fe) || !strings.Contains(fe.Detail, `"`+want+`"`) {
			t.Errorf("%d: got %v, want the number %s named", in, err, want)
		}
	}
}
