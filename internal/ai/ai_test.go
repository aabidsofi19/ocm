package ai

import (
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
