package ai

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"ocm/internal/model"
)

func TestBuildExplainInput_RedactsSensitiveEvidence(t *testing.T) {
	in := BuildExplainInput(
		7,
		"payments",
		time.Date(2026, 6, 10, 10, 0, 0, 0, time.UTC),
		0.72,
		map[model.MetricType]float64{
			model.MetricFE:  5,
			model.MetricCDR: 2,
		},
		map[model.MetricType]float64{
			model.MetricFE:  0.92,
			model.MetricCDR: 0.81,
		},
		map[model.MetricType]int{
			model.MetricFE:  88,
			model.MetricCDR: 75,
		},
		map[model.MetricType][]model.EvidenceItem{
			model.MetricFE: {
				{MetricType: model.MetricFE, Component: "external_url", Key: "PAYMENTS_URL", Value: "https://api.example.com?token=supersecret123"},
				{MetricType: model.MetricFE, Component: "host_port", Value: "8443"},
			},
			model.MetricCV: {
				{MetricType: model.MetricCV, Component: "commit", Key: "abcdef1234567890", Value: "commit abcdef12"},
				{MetricType: model.MetricCV, Component: "commit", Key: "0123456789abcdef", Value: "commit 01234567"},
			},
		},
	)

	if got := len(in.Evidence["FE"]); got != 2 {
		t.Fatalf("FE evidence len=%d, want 2", got)
	}
	if detail := in.Evidence["FE"][0].Detail + " " + in.Evidence["FE"][1].Detail; strings.Contains(detail, "supersecret123") {
		t.Fatalf("sensitive token leaked in FE evidence: %q", detail)
	}
	if got := in.Evidence["CV"]; len(got) != 1 || got[0].Detail != "Recent config commits observed: 2" {
		t.Fatalf("unexpected CV evidence summary: %+v", got)
	}
}

func TestEnrichExplainOutput_AuthoritativeNumbers(t *testing.T) {
	in := BuildExplainInput(
		1, "api",
		time.Date(2026, 6, 11, 9, 0, 0, 0, time.UTC),
		0.6,
		map[model.MetricType]float64{model.MetricFE: 4, model.MetricCDR: 2},
		map[model.MetricType]float64{model.MetricFE: 0.9, model.MetricCDR: 0.6},
		map[model.MetricType]int{model.MetricFE: 88, model.MetricCDR: 50},
		nil,
	)

	// Model returns CDR first with a wrong normalized value; enrichment must
	// correct the numbers and reorder by contribution (FE > CDR).
	out := EnrichExplainOutput(ExplainOutput{
		Headline: "h",
		Drivers: []ExplainDriver{
			{Metric: "cdr", Normalized: 0.99, Why: "drift"},
			{Metric: "FE", Normalized: 0.1, Why: "exposure"},
		},
		Confidence: "medium",
	}, in)

	if out.Drivers[0].Metric != "FE" {
		t.Fatalf("expected FE first after contribution sort, got %q", out.Drivers[0].Metric)
	}
	if out.Drivers[0].Normalized != 0.9 {
		t.Fatalf("FE normalized=%v, want authoritative 0.9", out.Drivers[0].Normalized)
	}
	if out.Drivers[0].Percentile == nil || *out.Drivers[0].Percentile != 88 {
		t.Fatalf("FE percentile=%v, want 88", out.Drivers[0].Percentile)
	}
	// Contribution share = (1/6 * 0.9) / 0.6 = 0.25.
	if got := out.Drivers[0].Contribution; got < 0.24 || got > 0.26 {
		t.Fatalf("FE contribution share=%v, want ~0.25", got)
	}
	if out.Drivers[1].Metric != "CDR" || out.Drivers[1].Normalized != 0.6 {
		t.Fatalf("CDR driver not corrected: %+v", out.Drivers[1])
	}
}

func TestValidateExplainOutput(t *testing.T) {
	out, err := ValidateExplainOutput(ExplainOutput{
		Headline: "High exposure and drift risk",
		Drivers: []ExplainDriver{
			{Metric: "fe", Normalized: 1.2, Why: "Externally exposed via ingress and host ports."},
		},
		Evidence:   []string{"Ingress endpoint: payments", "", "Host port: 8443"},
		Confidence: "MEDIUM",
	})
	if err != nil {
		t.Fatalf("ValidateExplainOutput: %v", err)
	}
	if out.Drivers[0].Metric != "FE" {
		t.Fatalf("metric=%q, want FE", out.Drivers[0].Metric)
	}
	if out.Drivers[0].Normalized != 1 {
		t.Fatalf("normalized=%v, want 1", out.Drivers[0].Normalized)
	}
	if len(out.Evidence) != 2 {
		t.Fatalf("evidence len=%d, want 2", len(out.Evidence))
	}
	if out.Confidence != "medium" {
		t.Fatalf("confidence=%q, want medium", out.Confidence)
	}
}

func TestValidateRecommendOutput(t *testing.T) {
	out, err := ValidateRecommendOutput(RecommendOutput{
		Headline: "Reduce exposure and drift",
		Recommendations: []Recommendation{
			{
				Title:          "Route through Ingress instead of NodePort",
				Metric:         "fe",
				Priority:       "HIGH",
				Effort:         "Medium",
				Rationale:      "Direct exposure widens the failure surface.",
				Steps:          []string{"Change Service type to ClusterIP", " Add an Ingress with TLS ", ""},
				ExpectedImpact: []string{"fe", "FE", "ocm", "bogus"},
				Evidence:       []string{"Externally exposed service: payments", ""},
			},
		},
		Confidence: "Medium",
	})
	if err != nil {
		t.Fatalf("ValidateRecommendOutput: %v", err)
	}
	r := out.Recommendations[0]
	if r.Metric != "FE" {
		t.Fatalf("metric=%q, want FE", r.Metric)
	}
	if r.Priority != "high" {
		t.Fatalf("priority=%q, want high", r.Priority)
	}
	if r.Effort != "medium" {
		t.Fatalf("effort=%q, want medium", r.Effort)
	}
	if len(r.Steps) != 2 || r.Steps[0] != "Change Service type to ClusterIP" || r.Steps[1] != "Add an Ingress with TLS" {
		t.Fatalf("steps=%v, want 2 trimmed steps", r.Steps)
	}
	// expectedImpact upper-cased, de-duplicated, and bogus metric dropped.
	if len(r.ExpectedImpact) != 2 || r.ExpectedImpact[0] != "FE" || r.ExpectedImpact[1] != "OCM" {
		t.Fatalf("expectedImpact=%v, want [FE OCM]", r.ExpectedImpact)
	}
	if len(r.Evidence) != 1 {
		t.Fatalf("evidence len=%d, want 1", len(r.Evidence))
	}
	if out.Confidence != "medium" {
		t.Fatalf("confidence=%q, want medium", out.Confidence)
	}

	// Invalid metric must be rejected.
	if _, err := ValidateRecommendOutput(RecommendOutput{
		Headline:        "x",
		Recommendations: []Recommendation{{Title: "t", Metric: "XYZ", Priority: "low", Rationale: "r"}},
		Confidence:      "low",
	}); err == nil {
		t.Fatal("expected error for invalid recommendation metric")
	}

	// Empty recommendation list must be rejected.
	if _, err := ValidateRecommendOutput(RecommendOutput{Headline: "x", Confidence: "low"}); err == nil {
		t.Fatal("expected error for empty recommendations")
	}
}

func TestRecommendOutput_TolerantDecode(t *testing.T) {
	// A model that emits `evidence` and `expectedImpact` as bare strings
	// (instead of arrays) must still decode and validate.
	raw := `{
		"headline": "Reduce exposure",
		"recommendations": [
			{"title": "Use ClusterIP", "metric": "FE", "priority": "high",
			 "rationale": "Direct exposure is risky.",
			 "expectedImpact": "FE, OCM",
			 "evidence": "Externally exposed service: payments"}
		],
		"confidence": "medium"
	}`
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	var out RecommendOutput
	if err := dec.Decode(&out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	validated, err := ValidateRecommendOutput(out)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	r := validated.Recommendations[0]
	if len(r.Evidence) != 1 || r.Evidence[0] != "Externally exposed service: payments" {
		t.Fatalf("evidence=%v, want one element", r.Evidence)
	}
	if len(r.ExpectedImpact) != 2 || r.ExpectedImpact[0] != "FE" || r.ExpectedImpact[1] != "OCM" {
		t.Fatalf("expectedImpact=%v, want [FE OCM]", r.ExpectedImpact)
	}

	// Marshalling must round-trip back to JSON arrays.
	b, err := json.Marshal(validated)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(b), `"evidence":["Externally exposed service: payments"]`) {
		t.Fatalf("evidence did not marshal as array: %s", b)
	}
}
