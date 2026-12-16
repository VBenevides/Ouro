package quality

import (
	"strings"
	"testing"
)

func TestCommandSummaryNamesRequiredOmissions(t *testing.T) {
	result := historyFixture(t, "001-quality-fast")
	result.Status = StatusBlocked
	result.Plan.Gates[0].Reason = "No test suite source\nor test-runner configuration was detected"
	result.Gates[0].Status = GateNotRun
	result.Gates[0].Required = true
	result.Summary.RequiredBlocks = 1
	summary := Summarize(result)
	for _, part := range []string{"BLOCKED:", "required blocks=1", result.Plan.Gates[0].Name, "NOT_RUN", "No test suite source or test-runner configuration was detected"} {
		if !strings.Contains(summary, part) {
			t.Fatalf("missing %q in %q", part, summary)
		}
	}
	if strings.Contains(summary, "\n") {
		t.Fatal(summary)
	}
	result.Gates[0].Required = false
	if strings.Contains(Summarize(result), "NOT_RUN") {
		t.Fatal("advisory listed as required")
	}
}
