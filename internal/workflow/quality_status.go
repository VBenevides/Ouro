package workflow

import (
	"github.com/VBenevides/Ouro/internal/gates"
	"github.com/VBenevides/Ouro/internal/quality"
)

// plannedQualityReportStatus preserves execution failures before considering omissions.
func plannedQualityReportStatus(root string, plan quality.Plan, results []gates.Result, runErr error) string {
	status := qualityReportStatus(results, runErr)
	switch status {
	case "PASS", "PASS_WITH_WARNINGS", "NOT_CONFIGURED":
	default:
		return status
	}
	advisoryOmitted := false
	for _, result := range structuredGateResults(plan, results, root) {
		if result.Status != quality.GateNotRun {
			continue
		}
		if result.Required {
			return "BLOCKED"
		}
		advisoryOmitted = true
	}
	if advisoryOmitted {
		return "PASS_WITH_WARNINGS"
	}
	return status
}
