package workflow

import (
	"context"
	"testing"

	"github.com/VBenevides/Ouro/internal/gates"
	"github.com/VBenevides/Ouro/internal/quality"
)

func TestPlannedQualityStatus(t *testing.T) {
	for _, tc := range []struct {
		name     string
		required bool
		results  []gates.Result
		err      error
		want     string
	}{
		{name: "required omission", required: true, want: "BLOCKED"},
		{name: "advisory omission", want: "PASS_WITH_WARNINGS"},
		{name: "cancelled", required: true, err: context.Canceled, want: "CANCELLED"},
		{name: "unavailable", required: true, results: []gates.Result{{Name: "test", Level: "complete", Status: gates.Skipped, Required: true, Fresh: true}}, want: "BLOCKED"},
		{name: "stale", required: true, results: []gates.Result{{Name: "test", Level: "complete", Status: gates.Pass, Required: true, Stale: true}}, want: "STALE"},
		{name: "failed", required: true, results: []gates.Result{{Name: "test", Level: "complete", Status: gates.Fail, Required: true, Fresh: true}}, want: "FAIL"},
		{name: "passed", required: true, results: []gates.Result{{Name: "test", Level: "complete", Status: gates.Pass, Required: true, Fresh: true}}, want: "PASS"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := quality.Plan{Gates: []quality.GatePlan{{Name: "test", Stage: "complete", Required: tc.required, Reason: "No test suite source or test-runner configuration was detected"}}}
			if got := plannedQualityReportStatus(t.TempDir(), plan, tc.results, tc.err); got != tc.want {
				t.Fatalf("got %s want %s", got, tc.want)
			}
		})
	}
	if got := plannedQualityReportStatus(t.TempDir(), quality.Plan{}, nil, nil); got != "NOT_CONFIGURED" {
		t.Fatal(got)
	}
}
