package forms

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// With CIC_KEYED_DUMP set to a file name, writes one JSON line per accepted shared keyed case for the Engine-side receipt measurement: the engine-form receipt
// document, the canonical authored input, the object projection, the key set and the path binding. Without it the test is skipped.
func TestDumpKeyedReceiptsForTheEngineMeasurement(t *testing.T) {
	path := os.Getenv("CIC_KEYED_DUMP")
	if path == "" {
		if os.Getenv("CIC_ENGINE_REQUIRED") != "" {
			t.Fatal("CIC_ENGINE_REQUIRED is set and CIC_KEYED_DUMP names no file: the L2 gate does not skip")
		}
		t.Skip("CIC_KEYED_DUMP is not set")
	}
	f := loadKeyed(t)
	var out strings.Builder
	for _, c := range f.Cases {
		if c.Expect.Projection == "" {
			continue
		}
		kr, _, _, _ := keyedReceiptFor(t, c.ID)
		line, err := json.Marshal(map[string]any{
			"id": c.ID, "receipt": kr.Receipt.Document, "authored": kr.Receipt.AuthoredInput, "projection": kr.Receipt.Materialized.ProjectionJSON,
			"keys": kr.Receipt.Materialized.ExpectedKeys, "binding": kr.Receipt.Binding, "evidence_entries": len(kr.Evidence.Applied),
		})
		if err != nil {
			t.Fatal(err)
		}
		out.Write(line)
		out.WriteByte('\n')
	}
	if err := os.WriteFile(path, []byte(out.String()), 0o600); err != nil {
		t.Fatal(err)
	}
}
