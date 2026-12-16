package gates

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/VBenevides/Ouro/internal/config"
)

func coverageAvailabilityOutcome(t *testing.T, properties, measures string, goCoverage bool) SonarOutcome {
	t.Helper()
	root := t.TempDir()
	if properties != "" {
		path := filepath.Join(root, "sonar-project.properties")
		if err := os.WriteFile(path, []byte(properties), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.SonarConfig{Mode: "managed-local", URL: "http://localhost:9000", ProjectKey: "ouro", TokenEnv: "SONAR_TOKEN"}
	if goCoverage {
		cfg.GoCoveragePath = filepath.Join(root, "coverage.out")
		if err := os.WriteFile(cfg.GoCoveragePath, []byte("mode: set\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	client := sonarHTTPClient(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path == "/api/measures/component" {
			return sonarResponse(measures), nil
		}
		return managedLocalSonarResponse(t, request)
	})
	t.Setenv("SONAR_TOKEN", "token")
	outcome, err := RunSonar(context.Background(), root, cfg, &sonarBranchRunner{branch: "main"}, client)
	if err != nil {
		t.Fatal(err)
	}
	return outcome
}

func TestSonarCoverageAvailabilityIsDistinctFromMeasuredZero(t *testing.T) {
	zero := `{"component":{"measures":[{"metric":"coverage","value":"0.0"},{"metric":"lines_to_cover","value":"10"},{"metric":"uncovered_lines","value":"10"}]}}`
	unmeasured := `{"component":{"measures":[{"metric":"coverage","value":"0.0"},{"metric":"lines_to_cover","value":"4981"},{"metric":"uncovered_lines","value":"4981"}]}}`
	missing := `{"component":{"measures":[{"metric":"ncloc","value":"100"}]}}`
	nonzero := `{"component":{"measures":[{"metric":"coverage","value":"75.0"},{"metric":"lines_to_cover","value":"10"},{"metric":"uncovered_lines","value":"2"}]}}`
	emptyDenominator := `{"component":{"measures":[{"metric":"lines_to_cover","value":"0"},{"metric":"uncovered_lines","value":"0"}]}}`
	for _, tc := range []struct {
		name, properties, measures string
		goCoverage                 bool
		want, forbidden            []string
	}{
		{"no report", "", unmeasured, false, []string{"Not measured (no coverage report configured)"}, []string{"0.0%", "4981"}},
		{"zero report", "sonar.go.coverage.reportPaths=coverage.out\n", zero, false, []string{"0.0%", "10"}, []string{"Not measured"}},
		{"generated report", "", zero, true, []string{"0.0%", "10"}, []string{"Not measured"}},
		{"nonzero report", "sonar.javascript.lcov.reportPaths=lcov.info\n", nonzero, false, []string{"75.0%", "8"}, []string{"Not measured"}},
		{"empty denominator", "sonar.go.coverage.reportPaths=coverage.out\n", emptyDenominator, false, []string{"Unavailable"}, []string{"Not measured", "| Coverage | 0.0%"}},
		{"missing metric", "sonar.go.coverage.reportPaths=coverage.out\n", missing, false, []string{"coverage report was configured, but Sonar returned no coverage measure; the import is unverified"}, []string{"Not measured"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			outcome := coverageAvailabilityOutcome(t, tc.properties, tc.measures, tc.goCoverage)
			markdown := SonarReportMarkdown(outcome.Report)
			for _, want := range tc.want {
				if !strings.Contains(markdown, want) {
					t.Fatalf("report missing %q:\n%s", want, markdown)
				}
			}
			for _, forbidden := range tc.forbidden {
				if strings.Contains(markdown, forbidden) {
					t.Fatalf("report contains %q:\n%s", forbidden, markdown)
				}
			}
			if outcome.Result.Status != Pass {
				t.Fatalf("coverage availability changed gate policy: %+v", outcome.Result)
			}
		})
	}
}

func TestSonarMissingMetricsKeepWarningWithoutChangingCoverageClaim(t *testing.T) {
	report := SonarReport{CoverageInput: SonarCoverageNotConfigured, Warnings: []string{"overall code metrics unavailable: failed"}}
	markdown := SonarReportMarkdown(report)
	if !strings.Contains(markdown, "overall code metrics unavailable: failed") || !strings.Contains(markdown, "| Overall metrics | Unavailable |") {
		t.Fatalf("missing metrics uncertainty was hidden:\n%s", markdown)
	}
}
