package workflow

import (
	"fmt"
	"testing"

	"github.com/VBenevides/Ouro/internal/findings"
	"github.com/VBenevides/Ouro/internal/quality"
)

// BenchmarkStructuredFindingOccurrences measures matching current analyzer
// findings against the previous run. A group of findings that share the same
// source, rule, and path (for example many hits of one rule in one file) is the
// expensive case: every candidate match has to recover its occurrence index.
func BenchmarkStructuredFindingOccurrences(b *testing.B) {
	for _, count := range []int{50, 100} {
		b.Run(fmt.Sprintf("findings-%d", count), func(b *testing.B) {
			current := make([]findings.Finding, count)
			previous := quality.RunResult{Findings: make([]quality.Finding, count)}
			for index := range current {
				current[index] = findings.Finding{ID: "same-rule", Source: "lint", Severity: "warning", Description: "message", Location: "main.go:4"}
				previous.Findings[index] = structuredFindingOccurrence("old-run", current[index], index)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if occurrences := structuredFindingOccurrences(current, previous.Findings, true); len(occurrences) != count {
					b.Fatalf("occurrences = %d, want %d", len(occurrences), count)
				}
			}
		})
	}
}
