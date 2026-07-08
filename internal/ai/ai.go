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

const (
	PromptVersionExplain   = "explain-v2"
	PromptVersionRecommend = "recommend-v2"
)

var ErrDisabled = errors.New("ai provider disabled")

// ErrNoAPIKey signals that the provider is configured but has no credentials.
// The key is sourced from the environment only, so this is not fixable from the
// settings UI.
var ErrNoAPIKey = errors.New("ai provider api key is not configured")

type Provider interface {
	GenerateExplain(ctx context.Context, input ExplainInput) (ExplainOutput, string, error)
	GenerateRecommend(ctx context.Context, input ExplainInput) (RecommendOutput, string, error)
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
	// Contributions is the weighted contribution of each metric to the
	// composite score (DefaultWeights[m] * normalized[m]).
	Contributions map[string]float64 `json:"contributions,omitempty"`
	// Percentiles is each metric's cohort percentile rank (0..100).
	Percentiles map[string]int `json:"percentiles,omitempty"`
	Score       float64        `json:"score"`
}

type Evidence struct {
	Component string `json:"component"`
	Detail    string `json:"detail"`
}

type ExplainOutput struct {
	Headline   string          `json:"headline"`
	Summary    string          `json:"summary,omitempty"`
	Drivers    []ExplainDriver `json:"drivers"`
	Evidence   stringList      `json:"evidence,omitempty"`
	Confidence string          `json:"confidence"`
}

// stringList decodes from either a JSON array of strings or a single JSON
// string (or scalar), tolerating models that emit a bare value where the
// contract asks for a list. It marshals back as a normal JSON array.
type stringList []string

func (s *stringList) UnmarshalJSON(b []byte) error {
	trimmed := strings.TrimSpace(string(b))
	if trimmed == "" || trimmed == "null" {
		*s = nil
		return nil
	}
	switch trimmed[0] {
	case '[':
		var arr []string
		if err := json.Unmarshal(b, &arr); err == nil {
			*s = arr
			return nil
		}
		// Fallback: array of non-string values — stringify each element.
		var raw []any
		if err := json.Unmarshal(b, &raw); err != nil {
			return err
		}
		out := make([]string, 0, len(raw))
		for _, v := range raw {
			out = append(out, strings.TrimSpace(fmt.Sprint(v)))
		}
		*s = out
		return nil
	case '"':
		var one string
		if err := json.Unmarshal(b, &one); err != nil {
			return err
		}
		*s = []string{one}
		return nil
	default:
		// Scalar (number/bool/object): coerce to a single string element.
		*s = []string{trimmed}
		return nil
	}
}

type ExplainDriver struct {
	Metric     string  `json:"metric"`
	Normalized float64 `json:"normalized"`
	// Contribution is the metric's share of the composite score (0..1),
	// set authoritatively by the server rather than the model.
	Contribution float64 `json:"contribution,omitempty"`
	// Percentile is the metric's cohort percentile (0..100), server-set.
	Percentile *int   `json:"percentile,omitempty"`
	Why        string `json:"why"`
}

// RecommendOutput is the strict contract for the "recommend" insight kind:
// prioritized, evidence-grounded remediation actions for reducing a service's
// operational complexity.
type RecommendOutput struct {
	Headline        string           `json:"headline"`
	Recommendations []Recommendation `json:"recommendations"`
	Confidence      string           `json:"confidence"`
}

type Recommendation struct {
	Title          string     `json:"title"`
	Metric         string     `json:"metric"`
	Priority       string     `json:"priority"`
	Effort         string     `json:"effort,omitempty"`
	Rationale      string     `json:"rationale"`
	Steps          stringList `json:"steps,omitempty"`
	ExpectedImpact stringList `json:"expectedImpact,omitempty"`
	Evidence       stringList `json:"evidence,omitempty"`
}

func BuildExplainInput(serviceID int64, serviceName string, runAt time.Time, score float64, raw map[model.MetricType]float64, normalized map[model.MetricType]float64, percentiles map[model.MetricType]int, evidence map[model.MetricType][]model.EvidenceItem) ExplainInput {
	in := ExplainInput{
		Service: ExplainService{
			ID:   serviceID,
			Name: serviceName,
		},
		RunAt: runAt.UTC(),
		Metrics: ExplainMetrics{
			Raw:           map[string]float64{},
			Normalized:    map[string]float64{},
			Contributions: map[string]float64{},
			Percentiles:   map[string]int{},
			Score:         clamp01(score),
		},
		Evidence: map[string][]Evidence{},
	}

	for _, mt := range model.AllMetrics {
		key := string(mt)
		n := clamp01(normalized[mt])
		in.Metrics.Raw[key] = raw[mt]
		in.Metrics.Normalized[key] = n
		in.Metrics.Contributions[key] = model.DefaultWeights[mt] * n
		if percentiles != nil {
			if p, ok := percentiles[mt]; ok {
				in.Metrics.Percentiles[key] = p
			}
		}
		if items := summarizeEvidence(mt, evidence[mt]); len(items) > 0 {
			in.Evidence[key] = items
		}
	}

	return in
}

// EnrichExplainOutput overwrites each driver's quantitative fields with
// authoritative server-computed values (normalized, share of score, cohort
// percentile) so the displayed numbers never depend on the model, and orders
// drivers by descending contribution.
func EnrichExplainOutput(out ExplainOutput, in ExplainInput) ExplainOutput {
	score := in.Metrics.Score
	for i := range out.Drivers {
		m := strings.ToUpper(strings.TrimSpace(out.Drivers[i].Metric))
		out.Drivers[i].Metric = m
		if v, ok := in.Metrics.Normalized[m]; ok {
			out.Drivers[i].Normalized = clamp01(v)
		}
		if c, ok := in.Metrics.Contributions[m]; ok && score > 0 {
			out.Drivers[i].Contribution = clamp01(c / score)
		}
		if p, ok := in.Metrics.Percentiles[m]; ok {
			pp := p
			out.Drivers[i].Percentile = &pp
		}
	}
	sort.SliceStable(out.Drivers, func(i, j int) bool {
		return out.Drivers[i].Contribution > out.Drivers[j].Contribution
	})
	return out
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

	out.Summary = strings.TrimSpace(out.Summary)
	if len(out.Summary) > 320 {
		out.Summary = out.Summary[:320]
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
		out.Drivers[i].Contribution = clamp01(out.Drivers[i].Contribution)
		if out.Drivers[i].Percentile != nil {
			p := *out.Drivers[i].Percentile
			if p < 0 {
				p = 0
			}
			if p > 100 {
				p = 100
			}
			out.Drivers[i].Percentile = &p
		}
		out.Drivers[i].Why = strings.TrimSpace(out.Drivers[i].Why)
		if out.Drivers[i].Why == "" {
			return ExplainOutput{}, fmt.Errorf("driver rationale is required")
		}
		if len(out.Drivers[i].Why) > 240 {
			out.Drivers[i].Why = out.Drivers[i].Why[:240]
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

func ValidateRecommendOutput(out RecommendOutput) (RecommendOutput, error) {
	out.Headline = strings.TrimSpace(out.Headline)
	if out.Headline == "" {
		return RecommendOutput{}, fmt.Errorf("headline is required")
	}
	if len(out.Headline) > 140 {
		out.Headline = out.Headline[:140]
	}

	if len(out.Recommendations) == 0 {
		return RecommendOutput{}, fmt.Errorf("at least one recommendation is required")
	}
	if len(out.Recommendations) > 5 {
		out.Recommendations = out.Recommendations[:5]
	}
	for i := range out.Recommendations {
		r := &out.Recommendations[i]

		r.Title = strings.TrimSpace(r.Title)
		if r.Title == "" {
			return RecommendOutput{}, fmt.Errorf("recommendation title is required")
		}
		if len(r.Title) > 120 {
			r.Title = r.Title[:120]
		}

		r.Metric = strings.ToUpper(strings.TrimSpace(r.Metric))
		if !isAllowedMetric(r.Metric) {
			return RecommendOutput{}, fmt.Errorf("invalid recommendation metric %q", r.Metric)
		}

		r.Priority = strings.ToLower(strings.TrimSpace(r.Priority))
		switch r.Priority {
		case "low", "medium", "high":
		default:
			return RecommendOutput{}, fmt.Errorf("invalid recommendation priority %q", r.Priority)
		}

		// Effort is optional; clear it rather than failing if out of range.
		r.Effort = strings.ToLower(strings.TrimSpace(r.Effort))
		switch r.Effort {
		case "low", "medium", "high", "":
		default:
			r.Effort = ""
		}

		r.Rationale = strings.TrimSpace(r.Rationale)
		if r.Rationale == "" {
			return RecommendOutput{}, fmt.Errorf("recommendation rationale is required")
		}
		if len(r.Rationale) > 300 {
			r.Rationale = r.Rationale[:300]
		}

		for j := range r.Steps {
			r.Steps[j] = strings.TrimSpace(r.Steps[j])
		}
		r.Steps = compactStrings(r.Steps, 5)

		r.ExpectedImpact = normalizeMetricList(r.ExpectedImpact)

		for j := range r.Evidence {
			r.Evidence[j] = strings.TrimSpace(r.Evidence[j])
		}
		r.Evidence = compactStrings(r.Evidence, 4)
	}

	out.Confidence = strings.ToLower(strings.TrimSpace(out.Confidence))
	switch out.Confidence {
	case "low", "medium", "high":
	default:
		return RecommendOutput{}, fmt.Errorf("invalid confidence %q", out.Confidence)
	}

	return out, nil
}

// normalizeMetricList upper-cases, allowlists, and de-duplicates a list of
// metric codes, capping it to a small number of entries.
func normalizeMetricList(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, raw := range in {
		// Tolerate comma/space-joined entries like "FE, OCM".
		for _, tok := range strings.FieldsFunc(raw, func(r rune) bool {
			return r == ',' || r == ' ' || r == '\t' || r == '/' || r == '|'
		}) {
			m := strings.ToUpper(strings.TrimSpace(tok))
			if m == "" || !isAllowedMetric(m) || seen[m] {
				continue
			}
			seen[m] = true
			out = append(out, m)
			if len(out) >= 6 {
				return out
			}
		}
	}
	return out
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
