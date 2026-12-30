package forms_test

import (
	"fmt"
	"strings"
	"testing"

	forms "github.com/CentralInfraCore/cic-primitive-forms/go"
)

// The check of a continued quoted scalar reads each quoted scalar; the time of a parse has to grow with the text, not with its square.
func BenchmarkParseQuotedScalars(b *testing.B) {
	for _, end := range []struct{ name, text string }{{"LF", "\n"}, {"CRLF", "\r\n"}} {
		for _, n := range []int{1000, 2000, 4000} {
			var doc strings.Builder
			for i := range n {
				fmt.Fprintf(&doc, "k%d: \"value %d\"%s", i, i, end.text)
			}
			text := doc.String()
			b.Run(fmt.Sprintf("%s/%d", end.name, n), func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if _, err := forms.Parse(text); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
