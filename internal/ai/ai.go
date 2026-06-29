package ai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"ocm/internal/model"
)

const PromptVersionExplain = "explain-v1"

var ErrDisabled = errors.New("ai provider disabled")

type Provider interface {
	GenerateExplain(ctx context.Context, input ExplainInput) (ExplainOutput, string, error)
}

type ExplainInput struct {
	Service  ExplainService        `json:"service"`
	RunAt    time.Time             `json:"runAt"`
	Metrics  ExplainMetrics        `json:"metrics"`
	Evidence map[string][]Evidence `json:"evidence,omitempty"`
}

type ExplainService struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type ExplainMetrics struct {
	Raw        map[string]float64 `json:"raw"`
	Normalized map[string]float64 `json:"normalized"`
	Score      float64            `json:"score"`
}

type Evidence struct {
	Component string `json:"component"`
	Detail    string `json:"detail"`
}

type ExplainOutput struct {
	Headline   string          `json:"headline"`
	Drivers    []ExplainDriver `json:"drivers"`
	Evidence   []string        `json:"evidence,omitempty"`
	Confidence string          `json:"confidence"`
}

type ExplainDriver struct {
	Metric     string  `json:"metric"`
	Normalized float64 `json:"normalized"`
	Why        string  `json:"why"`
}

func BuildExplainInput(serviceID int64, serviceName string, runAt time.Time, score float64, raw map[model.MetricType]float64, normalized map[model.MetricType]float64, evidence map[model.MetricType][]model.EvidenceItem) ExplainInput {
	in := ExplainInput{
		Service: ExplainService{
			ID:   serviceID,
			Name: serviceName,
		},
		RunAt: runAt.UTC(),
		Metrics: ExplainMetrics{
			Raw:        map[string]float64{},
			Normalized: map[string]float64{},
			Score:      clamp01(score),
		},
		Evidence: map[string][]Evidence{},
	}

	for _, mt := range model.AllMetrics {
		in.Metrics.Raw[string(mt)] = raw[mt]
		in.Metrics.Normalized[string(mt)] = clamp01(normalized[mt])
		if items := summarizeEvidence(mt, evidence[mt]); len(items) > 0 {
			in.Evidence[string(mt)] = items
		}
	}

	return in
}

func InputHash(in ExplainInput) (string, error) {
	b, err := json.Marshal(in)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

func ValidateExplainOutput(out ExplainOutput) (ExplainOutput, error) {
	out.Headline = strings.TrimSpace(out.Headline)
	if out.Headline == "" {
		return ExplainOutput{}, fmt.Errorf("headline is required")
	}
	if len(out.Headline) > 140 {
		out.Headline = out.Headline[:140]
	}

	if len(out.Drivers) == 0 {
		return ExplainOutput{}, fmt.Errorf("at least one driver is required")
	}
	if len(out.Drivers) > 3 {
		out.Drivers = out.Drivers[:3]
	}
	for i := range out.Drivers {
		out.Drivers[i].Metric = strings.ToUpper(strings.TrimSpace(out.Drivers[i].Metric))
		if !isAllowedMetric(out.Drivers[i].Metric) {
			return ExplainOutput{}, fmt.Errorf("invalid driver metric %q", out.Drivers[i].Metric)
		}
		out.Drivers[i].Normalized = clamp01(out.Drivers[i].Normalized)
		out.Drivers[i].Why = strings.TrimSpace(out.Drivers[i].Why)
		if out.Drivers[i].Why == "" {
			return ExplainOutput{}, fmt.Errorf("driver rationale is required")
		}
		if len(out.Drivers[i].Why) > 220 {
			out.Drivers[i].Why = out.Drivers[i].Why[:220]
		}
	}

	for i := range out.Evidence {
		out.Evidence[i] = strings.TrimSpace(out.Evidence[i])
	}
	out.Evidence = compactStrings(out.Evidence, 4)

	out.Confidence = strings.ToLower(strings.TrimSpace(out.Confidence))
	switch out.Confidence {
	case "low", "medium", "high":
	default:
		return ExplainOutput{}, fmt.Errorf("invalid confidence %q", out.Confidence)
	}

	return out, nil
}

func summarizeEvidence(metric model.MetricType, items []model.EvidenceItem) []Evidence {
	if len(items) == 0 {
		return nil
	}

	if metric == model.MetricCV {
		return []Evidence{{
			Component: "commit_activity",
			Detail:    fmt.Sprintf("Recent config commits observed: %d", len(items)),
		}}
	}

	out := make([]Evidence, 0, len(items))
	for _, item := range items {
		ev, ok := redactEvidence(metric, item)
		if !ok {
			continue
		}
		out = append(out, ev)
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Component == out[j].Component {
			return out[i].Detail < out[j].Detail
		}
		return out[i].Component < out[j].Component
	})
	if len(out) > 4 {
		out = out[:4]
	}
	return out
}

func redactEvidence(metric model.MetricType, item model.EvidenceItem) (Evidence, bool) {
	component := strings.TrimSpace(item.Component)
	key := redactText(item.Key)
	value := redactText(item.Value)
	name := redactText(item.ManifestName)
	basename := basenameOnly(item.SourcePath)

	switch metric {
	case model.MetricCSA:
		switch component {
		case "env":
			if key == "" {
				return Evidence{}, false
			}
			return Evidence{Component: component, Detail: "Environment key: " + key}, true
		case "port":
			if key != "" {
				return Evidence{Component: component, Detail: "Port setting: " + key}, true
			}
			if value != "" {
				return Evidence{Component: component, Detail: "Port setting: " + value}, true
			}
		case "resource":
			if key == "" {
				return Evidence{}, false
			}
			return Evidence{Component: component, Detail: "Resource setting: " + key}, true
		case "replica":
			if value == "" {
				return Evidence{}, false
			}
			return Evidence{Component: component, Detail: "Replica count: " + value}, true
		case "spec_key":
			if key == "" {
				return Evidence{}, false
			}
			return Evidence{Component: component, Detail: "Spec key: " + key}, true
		}
	case model.MetricDD, model.MetricDB:
		switch component {
		case "dep_chain", "downstream_dep", "upstream_dep", "direct_dep":
			detail := firstNonEmpty(value, key)
			if detail == "" {
				return Evidence{}, false
			}
			return Evidence{Component: component, Detail: detail}, true
		}
	case model.MetricFE:
		switch component {
		case "exposed_service":
			detail := firstNonEmpty(name, key, value)
			if detail == "" {
				return Evidence{}, false
			}
			return Evidence{Component: component, Detail: "Externally exposed service: " + detail}, true
		case "exposed_port":
			detail := firstNonEmpty(key, name, value)
			if detail == "" {
				return Evidence{}, false
			}
			return Evidence{Component: component, Detail: "Exposed port: " + detail}, true
		case "external_integration":
			detail := firstNonEmpty(name, key, value)
			if detail == "" {
				return Evidence{}, false
			}
			return Evidence{Component: component, Detail: "External integration: " + detail}, true
		case "ingress_endpoint":
			detail := firstNonEmpty(name, key)
			if detail == "" {
				return Evidence{}, false
			}
			return Evidence{Component: component, Detail: "Ingress endpoint: " + detail}, true
		case "host_port":
			detail := firstNonEmpty(value, key)
			if detail == "" {
				return Evidence{}, false
			}
			return Evidence{Component: component, Detail: "Host port: " + detail}, true
		case "external_url":
			if key == "" {
				return Evidence{}, false
			}
			return Evidence{Component: component, Detail: "External URL configured in env key: " + key}, true
		}
	case model.MetricCDR:
		if component == "env_override" {
			detail := firstNonEmpty(key, basename)
			if detail == "" {
				return Evidence{}, false
			}
			if value != "" {
				detail += " — " + value
			}
			return Evidence{Component: component, Detail: detail}, true
		}
	}

	return Evidence{}, false
}

func basenameOnly(path string) string {
	path = strings.ReplaceAll(strings.TrimSpace(path), "\\", "/")
	if path == "" {
		return ""
	}
	parts := strings.Split(path, "/")
	return parts[len(parts)-1]
}

func redactText(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	s = redactLongTokens(s)
	s = stripURLQuery(s)
	if len(s) > 180 {
		s = s[:180]
	}
	return s
}

func redactLongTokens(s string) string {
	parts := strings.Fields(s)
	for i, part := range parts {
		clean := strings.Trim(part, `"'(),`)
		if len(clean) >= 32 && looksSensitiveToken(clean) {
			parts[i] = strings.Replace(part, clean, "[redacted]", 1)
		}
	}
	return strings.Join(parts, " ")
}

func stripURLQuery(s string) string {
	if !strings.Contains(s, "://") {
		return s
	}
	if i := strings.IndexAny(s, "?#"); i >= 0 {
		return s[:i]
	}
	return s
}

func looksSensitiveToken(s string) bool {
	hasAlpha := false
	hasDigit := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			hasAlpha = true
		}
		if r >= '0' && r <= '9' {
			hasDigit = true
		}
		if !(r == '-' || r == '_' || r == '.' || r == '/' || r == '+' || r == '=') &&
			!((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')) {
			return false
		}
	}
	return hasAlpha && hasDigit
}

func compactStrings(in []string, limit int) []string {
	out := make([]string, 0, len(in))
	for _, item := range in {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if len(item) > 180 {
			item = item[:180]
		}
		out = append(out, item)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

func firstNonEmpty(parts ...string) string {
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			return part
		}
	}
	return ""
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func isAllowedMetric(metric string) bool {
	switch metric {
	case "CSA", "DD", "DB", "CV", "FE", "CDR", "OCM":
		return true
	default:
		return false
	}
}
