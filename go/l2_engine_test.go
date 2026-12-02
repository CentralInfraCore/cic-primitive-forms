package forms

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// The Forms to Engine round trip (L2) of the keyed materialization: the ACTUAL Forms output (not a hand-built fixture) is the intent of a protocol 2
// request to the real evaluator, and the verdict is read. It runs only when CIC_ENGINE_BIN names an evaluator binary built from the pinned Engine commit; the
// CI of this repository has none, so it is skipped there (the Relay gate engine-cross-repo-v2 is the CI that runs the binary).

// nodeJSON is a node as the evaluator's request carries it.
func nodeJSON(n *Node) any {
	switch n.Kind {
	case KindStr:
		return n.Str
	case KindInt:
		return n.Int
	case KindBool:
		return n.Bool
	case KindNull:
		return nil
	case KindSeq:
		out := make([]any, 0, len(n.Items))
		for _, it := range n.Items {
			out = append(out, nodeJSON(it))
		}
		return out
	case KindMap:
		out := map[string]any{}
		for _, e := range n.Entries {
			out[e.Key] = nodeJSON(e.Value)
		}
		return out
	}
	return nil
}

// intentOf is the evaluator's intent object of a materialization: the top-level field name and its value; an authored absence has no value member and is not in it.
func intentOf(m *Materialized) map[string]any {
	out := map[string]any{}
	for _, f := range m.Fields {
		if f.Value != nil {
			out[f.Key] = nodeJSON(f.Value)
		}
	}
	return out
}

// routePath is the ADR 0006 path of a member of the element of routes that has the key to: the key is written in double quotes, with a backslash before a
// backslash and before a double quote.
func routePath(to, member string) string {
	return "$.routes[{to=" + `"` + strings.ReplaceAll(strings.ReplaceAll(to, `\`, `\\`), `"`, `\"`) + `"` + "}]." + member
}

// evaluate runs one protocol 2 request and returns the verdict members; the keyed schema of the shared cases is the plan: the scalars type, label and note and the
// collection routes keyed by to.
func evaluate(t *testing.T, bin string, intent, observed map[string]any) (object string, fields map[string]string) {
	t.Helper()
	var paths []string
	scalars := []map[string]any{}
	for _, n := range []string{"type", "label", "note"} {
		if _, ok := intent[n]; ok {
			scalars = append(scalars, map[string]any{"path": "$." + n, "compare": "exact"})
			paths = append(paths, "$."+n)
		}
	}
	seen := map[string]bool{}
	for _, side := range []map[string]any{intent, observed} {
		rs, _ := side["routes"].([]any)
		for _, r := range rs {
			rec := r.(map[string]any)
			for _, member := range []string{"via", "metric"} {
				p := routePath(rec["to"].(string), member)
				if !seen[p] {
					seen[p] = true
					paths = append(paths, p)
				}
			}
		}
	}
	obs := []map[string]string{}
	for _, p := range paths {
		obs = append(obs, map[string]string{"path": p, "coverage": "observed"})
	}
	req := map[string]any{
		"protocol": 2, "path_scheme": "cic-path/1", "identity_scheme": "cic-elemid/1", "profile": "cic-poc-numeric/1",
		"intent": intent, "observed": observed, "observation": obs,
		"plan": map[string]any{
			"scalars": scalars,
			"collections": []map[string]any{{
				"path": "$.routes", "keys": []map[string]string{{"name": "to", "type": "string"}},
				"elements": []map[string]string{{"path": "$.via", "compare": "exact"}, {"path": "$.metric", "compare": "exact"}},
			}},
		},
	}
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin)
	cmd.Stdin = bytes.NewReader(body)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the evaluator refused the request: %v %s %s", err, stdout.String(), stderr.String())
	}
	var resp struct {
		Verdict struct {
			Object string            `json:"object"`
			Fields map[string]string `json:"fields"`
		} `json:"verdict"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	return resp.Verdict.Object, resp.Verdict.Fields
}

func TestTheKeyedMaterializationOfTheSharedCasesIsEvaluatedByTheRealEngine(t *testing.T) {
	bin := os.Getenv("CIC_ENGINE_BIN")
	if bin == "" {
		if os.Getenv("CIC_ENGINE_REQUIRED") != "" {
			t.Fatal("CIC_ENGINE_REQUIRED is set and CIC_ENGINE_BIN names no evaluator binary: the L2 gate does not skip")
		}
		t.Skip("CIC_ENGINE_BIN names no evaluator binary")
	}
	f := loadKeyed(t)
	evaluated, withElements := 0, 0
	for _, c := range f.Cases {
		if c.Expect.Projection == "" {
			continue
		}
		text := []byte(f.Schemas[c.Schema])
		compiled, err := CompileSchema(SchemaInput{Bytes: text, SHA256: SHA256Hex(text), Grammar: f.Grammar, Surface: "config_surface"})
		if err != nil {
			t.Fatal(err)
		}
		doc, err := ParsePoCDocument(c.YAML)
		if err != nil {
			t.Fatal(err)
		}
		m, err := MaterializeKeyed(doc, compiled.Root, f.AccessKeys, c.Capabilities)
		if err != nil {
			t.Fatalf("%s: %v", c.ID, err)
		}
		intent := intentOf(m)
		raw, _ := json.Marshal(intent)
		var observed map[string]any
		_ = json.Unmarshal(raw, &observed)
		object, fields := evaluate(t, bin, intent, observed)
		if object != "CONFORMANT" {
			t.Errorf("%s: the same state observed: object %s fields %v", c.ID, object, fields)
		}
		evaluated++
		rs, _ := intent["routes"].([]any)
		if len(rs) == 0 {
			continue
		}
		withElements++
		// control: the gate can fail. One element field of the observed state differs: the verdict must name that path and not be conformant.
		var drifted map[string]any
		_ = json.Unmarshal(raw, &drifted)
		first := drifted["routes"].([]any)[0].(map[string]any)
		first["metric"] = float64(first["metric"].(float64) + 1)
		object, fields = evaluate(t, bin, intent, drifted)
		changed := routePath(first["to"].(string), "metric")
		if object == "CONFORMANT" || fields[changed] == "CONFORMANT" || fields[changed] == "" {
			t.Errorf("%s: a changed element field was not seen: object %s field %q is %q", c.ID, object, changed, fields[changed])
		}
	}
	if evaluated != 7 || withElements != 4 {
		t.Fatalf("evaluated %d cases, %d with elements; want 7 and 4", evaluated, withElements)
	}
}
