package quality

import (
	"context"
	"strings"
	"testing"

	"github.com/VBenevides/Ouro/internal/config"
)

func TestPlanExplainsSingleSourceComponents(t *testing.T) {
	root := t.TempDir()
	writePlanFixture(t, root, map[string]string{"hello.c": "int main(void){return 0;}\n"})
	cfg := config.Default(root)
	plan, err := BuildPlan(context.Background(), PlanOptions{Root: root, Config: cfg, Profile: "fast"})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Components) != 0 {
		t.Fatalf("a single C source became a component: %+v", plan.Components)
	}
	gap, ok := findPlanGap(plan, "component-needs-more-evidence")
	if !ok || gap.Language != "c" || !strings.Contains(gap.Reason, "two source files") {
		t.Fatalf("single C source was not explained: %+v", plan.CoverageGaps)
	}
	if !PlanIncomplete(plan) {
		t.Fatalf("unexplained coverage reported complete: %+v", plan.CoverageGaps)
	}

	writePlanFixture(t, root, map[string]string{"second.c": "int b(void){return 0;}\n"})
	plan, err = BuildPlan(context.Background(), PlanOptions{Root: root, Config: cfg, Profile: "fast"})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Components) != 1 || plan.Components[0].Language != "c" {
		t.Fatalf("two C sources did not become one component: %+v", plan.Components)
	}
	if _, ok := findPlanGap(plan, "component-needs-more-evidence"); ok {
		t.Fatalf("detected component still reported an omission: %+v", plan.CoverageGaps)
	}

	mixed := t.TempDir()
	writePlanFixture(t, mixed, map[string]string{
		"go.mod":  "module example.com/project\n",
		"main.go": "package main\n",
		"stray.c": "int main(void){return 0;}\n",
	})
	plan, err = BuildPlan(context.Background(), PlanOptions{Root: mixed, Config: config.Default(mixed), Profile: "fast"})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Components) == 0 {
		t.Fatalf("Go component missing: %+v", plan.CoverageGaps)
	}
	if _, ok := findPlanGap(plan, "component-needs-more-evidence"); ok {
		t.Fatalf("a stray source beside a detected component was reported: %+v", plan.CoverageGaps)
	}
}

func findPlanGap(plan Plan, code string) (CoverageGap, bool) {
	for _, gap := range plan.CoverageGaps {
		if gap.Code == code {
			return gap, true
		}
	}
	return CoverageGap{}, false
}
