// Checks the engine-form receipts of the keyed materialization (WP-4, go/receipt_keyed.go) against the REAL engine verifier, at the consumer boundary: the
// input is the dump that the Forms Go test writes (CIC_KEYED_DUMP) from the accepted shared keyed cases. Measured here, and nothing else:
//
//   - the engine accepts the engine-form receipt of every case, with the object built from the projection (an authored absence is Authored(None));
//   - the engine refuses the receipt of ANOTHER object (at the input binding, which it checks first), the object digest of another object (R-RECEIPT-BINDS-OUTPUT) and a changed input or output digest, and, where there are top-level defaults,
//     a removed entry;
//   - BLIND SPOT, asserted so that it cannot change unnoticed: for every case whose element evidence is not empty, the engine accepts the receipt although it
//     holds no element evidence at all. The element evidence is checked by the Forms verifier (VerifyKeyedReceipt / verify_keyed_receipt), which recomputes
//     from the schema and the authored document. That is a Forms-side check and this program does not claim it as the engine's.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/CentralInfraCore/cic-primitive-engine/go/materialized"
	"github.com/CentralInfraCore/cic-primitive-engine/go/receipt"
)

// dumpCase is one line of the dump: the engine-form receipt document, the canonical authored input, the object projection, its key set and the path binding.
type dumpCase struct {
	ID              string            `json:"id"`
	Receipt         string            `json:"receipt"`
	Authored        string            `json:"authored"`
	Projection      string            `json:"projection"`
	Keys            []string          `json:"keys"`
	Binding         map[string]string `json:"binding"`
	EvidenceEntries int               `json:"evidence_entries"`
}

// fail prints the message and ends the program with a non-zero status.
func fail(format string, a ...interface{}) {
	fmt.Fprintf(os.Stderr, "engine-keyed: "+format+"\n", a...)
	os.Exit(1)
}

// decode reads a JSON text with numbers kept exact.
func decode(s string) interface{} {
	d := json.NewDecoder(strings.NewReader(s))
	d.UseNumber()
	var v interface{}
	if err := d.Decode(&v); err != nil {
		fail("%v", err)
	}
	return v
}

// conv turns every json.Number into an int64 (the profile has no other number).
func conv(v interface{}) interface{} {
	switch x := v.(type) {
	case json.Number:
		i, err := x.Int64()
		if err != nil {
			fail("%v", err)
		}
		return i
	case []interface{}:
		for i := range x {
			x[i] = conv(x[i])
		}
	case map[string]interface{}:
		for k := range x {
			x[k] = conv(x[k])
		}
	}
	return v
}

// objectOf builds the engine's MaterializedObject of a projection under the key set.
func objectOf(c dumpCase) materialized.MaterializedObject {
	raw, ok := decode(c.Projection).(map[string]interface{})
	if !ok {
		fail("%s: the projection is not an object", c.ID)
	}
	fields := map[string]materialized.MaterializedField{}
	for _, f := range raw["fields"].([]interface{}) {
		m := f.(map[string]interface{})
		var ie materialized.IntentEvidence
		v, has := m["value"]
		switch {
		case !has:
			ie = materialized.NewAuthoredIntentEvidence(nil, false)
		case m["provenance"] == "schema_default":
			ie = materialized.NewSchemaDefaultIntentEvidence(conv(v))
		default:
			ie = materialized.NewAuthoredIntentEvidence(conv(v), true)
		}
		fields[m["key"].(string)] = materialized.MaterializedField{Capability: materialized.Capability(m["capability"].(string)), Evidence: materialized.NewIntentFieldEvidence(ie)}
	}
	keys := map[string]struct{}{}
	for _, k := range c.Keys {
		keys[k] = struct{}{}
	}
	o, err := materialized.NewMaterializedObject(fields, keys)
	if err != nil {
		fail("%s: the engine refused the object: %v", c.ID, err)
	}
	return o
}

// verdict is the engine's code and rule of a refusal, empty strings for an acceptance.
type verdict struct{ code, rule string }

// verify runs the engine's receipt parse and verification of the receipt document against the object, the authored input and the binding.
func verify(doc interface{}, o materialized.MaterializedObject, authored interface{}, binding map[string]string) verdict {
	rc, err := receipt.Parse(doc)
	if err == nil {
		err = receipt.Verify(rc, o, authored, receipt.PathBinding(binding))
	}
	if err == nil {
		return verdict{}
	}
	var re *receipt.Error
	if !errors.As(err, &re) {
		fail("not an engine error: %v", err)
	}
	return verdict{re.Code, re.Rule}
}

// body is the "materialization" member of a decoded receipt document.
func body(d interface{}) map[string]interface{} {
	return d.(map[string]interface{})["materialization"].(map[string]interface{})
}

// clone copies a decoded JSON value.
func clone(v interface{}) interface{} {
	b, _ := json.Marshal(v)
	return decode(string(b))
}

// main reads the dump named by the first argument and runs the checks.
func main() {
	b, err := os.ReadFile(os.Args[1])
	if err != nil {
		fail("%v", err)
	}
	var cases []dumpCase
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var c dumpCase
		if err := json.Unmarshal([]byte(line), &c); err != nil {
			fail("%v", err)
		}
		cases = append(cases, c)
	}
	if len(cases) != 7 {
		fail("%d cases in the dump, want 7", len(cases))
	}
	accepted, refused, blind := 0, 0, 0
	expect := func(id, what string, got, want verdict) {
		if got != want {
			fail("%s: %s: got %v, want %v", id, what, got, want)
		}
		refused++
	}
	for i, c := range cases {
		o := objectOf(c)
		doc, authored := decode(c.Receipt), decode(c.Authored)
		if v := verify(doc, o, authored, c.Binding); v != (verdict{}) {
			fail("%s: the engine refused the receipt: %v", c.ID, v)
		}
		accepted++
		// another object: the next case whose object digest differs (the list-order case is the same object as the two-element case, by design)
		var other dumpCase
		for k := 1; k < len(cases); k++ {
			cand := cases[(i+k)%len(cases)]
			if body(decode(cand.Receipt))["output_digest"] != body(doc)["output_digest"] {
				other = cand
				break
			}
		}
		if other.ID == "" {
			fail("%s: the dump has no other object", c.ID)
		}
		// measured: the engine checks the input binding first, so the whole receipt of another object is refused at the input; the object binding is isolated
		// by giving the receipt the object digest of the other case
		expect(c.ID, "the receipt of another object", verify(decode(other.Receipt), o, authored, c.Binding), verdict{receipt.CodeReceiptMismatch, "R-RECEIPT-BINDS-INPUT"})
		d := clone(doc)
		body(d)["output_digest"] = body(decode(other.Receipt))["output_digest"]
		expect(c.ID, "the object digest of another object", verify(d, o, authored, c.Binding), verdict{receipt.CodeReceiptMismatch, "R-RECEIPT-BINDS-OUTPUT"})
		d = clone(doc)
		body(d)["input_digest"] = "sha256:" + strings.Repeat("0", 64)
		expect(c.ID, "a changed input digest", verify(d, o, authored, c.Binding), verdict{receipt.CodeReceiptMismatch, "R-RECEIPT-BINDS-INPUT"})
		d = clone(doc)
		body(d)["output_digest"] = "sha256:" + strings.Repeat("0", 64)
		expect(c.ID, "a changed output digest", verify(d, o, authored, c.Binding), verdict{receipt.CodeReceiptMismatch, "R-RECEIPT-BINDS-OUTPUT"})
		if list := body(doc)["applied_defaults"].([]interface{}); len(list) > 0 {
			d = clone(doc)
			body(d)["applied_defaults"] = list[1:]
			expect(c.ID, "a top-level default entry removed", verify(d, o, authored, c.Binding), verdict{receipt.CodeReceiptMismatch, "R-RECEIPT-EVIDENCE-MEMBERSHIP"})
		}
		if c.EvidenceEntries > 0 {
			// the engine-form receipt of a case with element defaults was accepted above with no element evidence in it: the engine cannot see it
			blind++
		}
	}
	if blind != 3 {
		fail("%d cases have element evidence that the engine cannot see, want 3 (a change here is a change of the engine verifier or of the cases: read it)", blind)
	}
	fmt.Printf("engine (keyed): %d engine-form receipts accepted; %d altered or foreign ones refused with the engine's code and rule; %d cases carry element evidence that the engine verifier does not see (checked by the Forms verifier only)\n", accepted, refused, blind)
}
