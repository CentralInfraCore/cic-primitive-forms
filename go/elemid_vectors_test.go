package forms_test

// The shared element-identity vectors of the Engine (cic-elemid/1, testdata/p5/elemid-vectors.json, copied from the Engine commit named in
// testdata/p5/elemid-vectors.pin) applied to the Forms element identity (PathOf, ADR 0006). Every vector is run under every permutation of
// its elements. The Rust peer is rust/tests/elemid_vectors.rs and reads the same file.
//
// A vector either agrees, or it is listed in elemidKnownDivergence with the reason; the test fails on an unlisted evDivergence AND on a listed
// one that now agrees, so the list can neither hide a new break nor go stale.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"

	forms "github.com/CentralInfraCore/cic-primitive-forms/go"
)

type elemidVector struct {
	ID       string            `json:"id"`
	Keys     []elemidKey       `json:"keys"`
	Elements []json.RawMessage `json:"elements"`
	Expect   struct {
		Identities []string `json:"identities"`
		Error      string   `json:"error"`
	} `json:"expect"`
}

type elemidKey struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// elemidKnownDivergence: vector id -> why the Forms outcome differs from the Engine's. Filled from the measured run.
var elemidKnownDivergence = map[string]string{
	"N07": "the Forms parse refuses a float (UNSUPPORTED_SYNTAX) before an identity is asked for; the Engine refuses with PATH_KEY_TYPE. Both refuse, the code differs",
	"N08": "as N07, for 100.5",
	"N13": "the Forms parse refuses an integer beyond int64 (UNSUPPORTED_SYNTAX); the Engine refuses with E_NUMERIC_PROFILE. Both refuse, the code differs",
}

// elemidPhase is the order of the Engine's checks (docs/ELEMENT-IDENTITY.md): the lowest phase anywhere in the list decides the code.
var elemidPhase = map[string]int{
	"PATH_EMPTY_NAME": 2, "PATH_SYNTAX": 2, "PATH_KEY_UNSUPPORTED": 2, "UNSUPPORTED_SYNTAX": 3, "PATH_KEY_MISSING": 4,
	"PATH_KEY_TYPE": 5, "PATH_INTEGER_RANGE": 7, "E_NUMERIC_PROFILE": 7, "PATH_DUPLICATE_IDENTITY": 9,
}

// evNodeOf reads one JSON value into a document node; ok is false for a number the document model does not carry (a float or an integer
// beyond int64), which the Forms parse refuses before an identity is ever asked for.
func evNodeOf(raw json.RawMessage) (*forms.Node, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, false
	}
	return evNodeFrom(v)
}

func evNodeFrom(v any) (*forms.Node, bool) {
	switch x := v.(type) {
	case nil:
		return &forms.Node{Kind: forms.KindNull}, true
	case bool:
		return &forms.Node{Kind: forms.KindBool, Bool: x}, true
	case string:
		return &forms.Node{Kind: forms.KindStr, Str: x}, true
	case json.Number:
		var i int64
		if _, err := fmt.Sscan(x.String(), &i); err != nil || fmt.Sprint(i) != x.String() {
			return nil, false
		}
		return &forms.Node{Kind: forms.KindInt, Int: i}, true
	case []any:
		n := &forms.Node{Kind: forms.KindSeq}
		for _, e := range x {
			c, ok := evNodeFrom(e)
			if !ok {
				return nil, false
			}
			n.Items = append(n.Items, c)
		}
		return n, true
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		n := &forms.Node{Kind: forms.KindMap}
		for _, k := range keys {
			c, ok := evNodeFrom(x[k])
			if !ok {
				return nil, false
			}
			n.Entries = append(n.Entries, forms.Entry{Key: k, Value: c})
		}
		return n, true
	}
	return nil, false
}

// evListShape is the schema of a document {tags: [...]}: a declared list whose one case has the given key.
func evListShape(keys []elemidKey) forms.Shape {
	var fields []forms.NamedShape
	var names []string
	for _, k := range keys {
		sc := forms.ScalarString
		switch k.Type {
		case "integer":
			sc = forms.ScalarInteger
		case "boolean":
			sc = forms.ScalarBoolean
		}
		fields = append(fields, forms.NamedShape{Name: k.Name, Shape: forms.Shape{Kind: forms.ShapeScalar, Scalar: sc}})
		names = append(names, k.Name)
	}
	list := forms.Shape{Kind: forms.ShapeDeclaredList, Elements: &forms.Elements{Cases: []forms.Case{{Name: "", Fields: fields, Key: names}}}}
	return forms.Shape{Kind: forms.ShapeComposite, Fields: []forms.NamedShape{{Name: "tags", Shape: list}}}
}

// evOutcome is the Forms answer for one ordering of the elements: the identities (selector text) per element, or the list-level code.
type evOutcome struct {
	ids  []string
	code string
}

func evRunForms(v elemidVector, order []int) evOutcome {
	var items []*forms.Node
	for _, idx := range order {
		n, ok := evNodeOf(v.Elements[idx])
		if !ok {
			return evOutcome{code: "UNREPRESENTABLE"}
		}
		items = append(items, n)
	}
	doc := &forms.Node{Kind: forms.KindMap, Entries: []forms.Entry{{Key: "tags", Value: &forms.Node{Kind: forms.KindSeq, Items: items}}}}
	shape := evListShape(v.Keys)
	out := evOutcome{ids: make([]string, len(items))}
	best, bestPhase := "", 1<<30
	for i := range items {
		p, err := forms.PathOf(doc, shape, accessKeys, []forms.Step{{Field: "tags"}, {Index: i, IsIndex: true}})
		code := ""
		if err == nil {
			// the PoC numeric profile (cic-poc-numeric/1) is phase 7 of the Engine's order: after the key checks, before the duplicate check
			if perr := forms.CheckNumericProfile(items[i]); perr == nil {
				out.ids[i] = strings.TrimPrefix(p, "$.tags")
				continue
			}
			code = forms.NumericProfileCode
		} else {
			code = "ERR:" + err.Error()
			var fe *forms.Error
			if errors.As(err, &fe) {
				switch {
				case fe.Kind == forms.ErrUnsupported:
					code = "UNSUPPORTED_SYNTAX"
				case len(fe.Violations) > 0:
					code = fe.Violations[0].Code
				}
			}
		}
		ph, known := elemidPhase[code]
		if !known {
			ph = 99
		}
		if ph < bestPhase || (ph == bestPhase && code < best) {
			best, bestPhase = code, ph
		}
	}
	out.code = best
	return out
}

func evPermutations(n int) [][]int {
	if n == 0 {
		return [][]int{{}}
	}
	var out [][]int
	for _, rest := range evPermutations(n - 1) {
		for i := 0; i <= len(rest); i++ {
			p := append(append(append([]int{}, rest[:i]...), n-1), rest[i:]...)
			out = append(out, p)
		}
	}
	return out
}

// evDivergence returns "" when Forms agrees with the Engine's expectation under every permutation, else the first difference.
func evDivergence(v elemidVector) string {
	for _, order := range evPermutations(len(v.Elements)) {
		got := evRunForms(v, order)
		if v.Expect.Error != "" {
			if got.code != v.Expect.Error {
				return fmt.Sprintf("order %v: want refusal %s, Forms gave code=%q ids=%q", order, v.Expect.Error, got.code, got.ids)
			}
			continue
		}
		if got.code != "" {
			return fmt.Sprintf("order %v: want identities %q, Forms refused %s", order, v.Expect.Identities, got.code)
		}
		for pos, idx := range order {
			if got.ids[pos] != v.Expect.Identities[idx] {
				return fmt.Sprintf("order %v: element %d: want %q, Forms gave %q", order, idx, v.Expect.Identities[idx], got.ids[pos])
			}
		}
	}
	return ""
}

func TestSharedElementIdentityVectors(t *testing.T) {
	b, err := os.ReadFile("../testdata/p5/elemid-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Contract string         `json:"contract"`
		Cases    []elemidVector `json:"cases"`
	}
	if err := json.Unmarshal(b, &file); err != nil {
		t.Fatal(err)
	}
	if file.Contract != "cic-elemid/1" || len(file.Cases) != 60 {
		t.Fatalf("the vector file is not the pinned one: contract %q, %d cases", file.Contract, len(file.Cases))
	}
	passed, diverged := 0, 0
	for _, v := range file.Cases {
		d := evDivergence(v)
		reason, listed := elemidKnownDivergence[v.ID]
		switch {
		case d == "" && listed:
			t.Errorf("%s: listed as a known evDivergence (%s) but now agrees: remove it from the list", v.ID, reason)
		case d == "":
			passed++
		case !listed:
			t.Errorf("%s: unlisted evDivergence: %s", v.ID, d)
		default:
			diverged++
		}
	}
	for id := range elemidKnownDivergence {
		found := false
		for _, v := range file.Cases {
			found = found || v.ID == id
		}
		if !found {
			t.Errorf("known evDivergence %s names no vector", id)
		}
	}
	t.Logf("%d agree, %d listed divergences, of %d vectors", passed, diverged, len(file.Cases))
}
