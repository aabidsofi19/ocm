package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
)

const (
	defaultOpenRouterBaseURL     = "https://openrouter.ai/api/v1"
	defaultOpenRouterModel       = "meta-llama/llama-3.3-70b-instruct"
	defaultOpenRouterTemperature = 0.2
)

type OpenRouterConfig struct {
	APIKey  string
	Model   string
	BaseURL string
	// Temperature is the sampling temperature for completions. Zero is a
	// meaningful value, so leave Temperature nil to take the default.
	Temperature *float64
	// Timeout bounds a single completion request. Ignored when HTTPClient is
	// supplied. Defaults to 25s.
	Timeout    time.Duration
	HTTPClient *http.Client
}

type OpenRouterProvider struct {
	apiKey      string
	model       string
	baseURL     string
	temperature float64
	httpClient  *http.Client
}

func NewOpenRouterProvider(cfg OpenRouterConfig) (*OpenRouterProvider, error) {
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, fmt.Errorf("openrouter api key is required")
	}
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		model = defaultOpenRouterModel
	}
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		baseURL = defaultOpenRouterBaseURL
	}
	temperature := defaultOpenRouterTemperature
	if cfg.Temperature != nil {
		if *cfg.Temperature < 0 || *cfg.Temperature > 2 {
			return nil, fmt.Errorf("openrouter temperature must be between 0 and 2")
		}
		temperature = *cfg.Temperature
	}
	httpClient := cfg.HTTPClient
	if httpClient == nil {
		timeout := cfg.Timeout
		if timeout <= 0 {
			timeout = 25 * time.Second
		}
		httpClient = &http.Client{Timeout: timeout}
	}
	return &OpenRouterProvider{
		apiKey:      cfg.APIKey,
		model:       model,
		baseURL:     baseURL,
		temperature: temperature,
		httpClient:  httpClient,
	}, nil
}

// ModelInfo is a single entry from the provider's model catalog, trimmed to
// what the settings UI needs to let a user pick a model per feature.
type ModelInfo struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	ContextLength int    `json:"contextLength,omitempty"`
	// PromptPrice and CompletionPrice are USD per token, as strings, exactly as
	// the provider reports them.
	PromptPrice     string `json:"promptPrice,omitempty"`
	CompletionPrice string `json:"completionPrice,omitempty"`
}

// ListOpenRouterModels fetches the available model catalog. OpenRouter serves
// this endpoint without authentication; apiKey is sent when present because
// keyed requests get the caller's model visibility.
func ListOpenRouterModels(ctx context.Context, baseURL, apiKey string, client *http.Client) ([]ModelInfo, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = defaultOpenRouterBaseURL
	}
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/models", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if strings.TrimSpace(apiKey) != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var body struct {
		Data []struct {
			ID            string `json:"id"`
			Name          string `json:"name"`
			ContextLength int    `json:"context_length"`
			Pricing       struct {
				Prompt     string `json:"prompt"`
				Completion string `json:"completion"`
			} `json:"pricing"`
		} `json:"data"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error,omitempty"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		if body.Error != nil && strings.TrimSpace(body.Error.Message) != "" {
			return nil, fmt.Errorf("openrouter: %s", body.Error.Message)
		}
		return nil, fmt.Errorf("openrouter model list failed with status %d", resp.StatusCode)
	}

	out := make([]ModelInfo, 0, len(body.Data))
	for _, m := range body.Data {
		id := strings.TrimSpace(m.ID)
		if id == "" {
			continue
		}
		name := strings.TrimSpace(m.Name)
		if name == "" {
			name = id
		}
		out = append(out, ModelInfo{
			ID:              id,
			Name:            name,
			ContextLength:   m.ContextLength,
			PromptPrice:     m.Pricing.Prompt,
			CompletionPrice: m.Pricing.Completion,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

const explainSystemPrompt = `You explain a Kubernetes service's OCM operational-complexity score to an engineer. Return ONLY a JSON object: {"headline": string, "summary": string, "drivers": [...], "evidence": [...], "confidence": "low"|"medium"|"high"}. No markdown, no text outside the JSON.

You are given the service's raw and normalized OCM metrics, each metric's weighted contribution to the composite score, each metric's cohort percentile (0-100), the composite score, and redacted evidence. OCM metrics: CSA configuration surface area, DD dependency depth, DB dependency breadth, CV change volatility, FE failure exposure, CDR configuration drift risk. Higher values mean more operationally complex.

Rules:
- Use ONLY the provided numbers and evidence. Never invent services, files, keys, or values.
- headline: a short phrase (<=12 words) capturing why the score is what it is.
- summary: 1-2 plain-language sentences a reviewer can grasp in five seconds, comparing this service to its cohort using the percentiles (e.g. "among the most externally exposed services in the repo").
- drivers: the 1-3 metrics with the HIGHEST contribution to the score. Each driver = {metric, normalized, why}. "why" must explain, grounded in the specific evidence and the percentile, why that metric is high — or note explicitly when a metric is actually low and not a concern. Reference concrete evidence items.
- evidence: up to 4 short strings, condensed from the provided evidence, that best support the explanation. Use [] if there is none.
- confidence: low when evidence is sparse or ambiguous, higher when the metrics and evidence clearly agree.

Do not worry about exact numeric precision in "normalized"; the system overrides it with authoritative values. Focus on a correct, evidence-grounded narrative.`

const recommendSystemPrompt = `You are a senior Kubernetes platform and SRE engineer. Given a service's OCM operational-complexity metrics and redacted evidence, propose CONCRETE, ACTIONABLE remediations that would actually lower the service's operational complexity. Do NOT merely restate the metrics ("reduce environment variables", "minimize dependencies" are forbidden). Every recommendation must read like a task a reviewer could open a pull request for.

Return ONLY a JSON object: {"headline": string, "recommendations": [...], "confidence": "low"|"medium"|"high"}. No markdown, no prose outside the JSON.

Rules:
- Use ONLY the provided metrics and evidence. Never invent service names, files, env keys, ports, or values; reference the REAL ones from the evidence.
- Each recommendation must name concrete Kubernetes constructs (ConfigMap, Secret, envFrom, Ingress, NetworkPolicy, Service type ClusterIP/NodePort/LoadBalancer, Kustomize base/overlay, Helm values, probes, resource requests/limits, timeouts/retries, etc.) and tie them to the specific evidence items.
- Provide 1-5 recommendations, most impactful first.

Each recommendation object:
- title: a short, specific imperative referencing the real evidence (e.g. "Move CACHE_ADDR and DB_SERVICE_HOST into a ConfigMap and load via envFrom").
- metric: the primary OCM metric it reduces (CSA, DD, DB, CV, FE, or CDR).
- priority: low|medium|high (operational impact).
- effort: low|medium|high (rough implementation effort).
- rationale: 1-2 sentences tying the action to the evidence and why it lowers complexity.
- steps: a JSON array of 2-4 concrete implementation steps.
- expectedImpact: a JSON array of OCM metric codes the action should reduce.
- evidence: a JSON array of the specific evidence strings this action addresses.
Use [] for empty arrays; never put a bare string where an array is required.

Remediation playbook (guidance — adapt to the actual evidence):
- CSA (configuration surface): externalize env vars into a ConfigMap/Secret and load via envFrom; delete unused or duplicated keys; move tunables into Helm values with sane defaults; consolidate ports; set resource requests/limits once in a Kustomize base.
- FE (failure exposure): replace NodePort/LoadBalancer with ClusterIP behind an Ingress with TLS and auth; remove hostPort; add a NetworkPolicy restricting ingress; route external integrations through an internal gateway; hide external URLs behind a config indirection.
- DD / DB (dependency depth/breadth): remove dependencies that are no longer needed; break synchronous chains with async/event-driven or cached access; add timeouts, retries with backoff, and circuit breakers; collapse multi-hop chains behind a facade.
- CDR (configuration drift): consolidate dev/staging/prod into a Kustomize base with minimal overlays; eliminate duplicated keys that diverge across environments; keep per-environment differences small and explicit; add CI that diffs overlays.
- CV (change volatility): split frequently-changed config from stable config; add schema/admission validation and CI gates; template repetitive config to cut churn.

OCM metrics: CSA configuration surface area, DD dependency depth, DB dependency breadth, CV change volatility, FE failure exposure, CDR configuration drift risk. Confidence must be low, medium, or high.`

// chat performs a single JSON-mode chat completion and returns the trimmed
// message content plus the model that actually served the response.
func (p *OpenRouterProvider) chat(ctx context.Context, systemPrompt, userPayload string) (string, string, error) {
	reqBody := map[string]any{
		"model":           p.model,
		"temperature":     p.temperature,
		"response_format": map[string]string{"type": "json_object"},
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": userPayload},
		},
	}
	rawReq, err := json.Marshal(reqBody)
	if err != nil {
		return "", "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/chat/completions", bytes.NewReader(rawReq))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Authorization", "Bearer "+p.apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Title", "OCM")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()

	var orResp struct {
		Model string `json:"model"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error,omitempty"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&orResp); err != nil {
		return "", "", err
	}
	if resp.StatusCode >= 400 {
		if orResp.Error != nil && strings.TrimSpace(orResp.Error.Message) != "" {
			return "", "", fmt.Errorf("openrouter: %s", orResp.Error.Message)
		}
		return "", "", fmt.Errorf("openrouter request failed with status %d", resp.StatusCode)
	}
	if len(orResp.Choices) == 0 {
		return "", "", fmt.Errorf("openrouter returned no choices")
	}

	modelName := strings.TrimSpace(orResp.Model)
	if modelName == "" {
		modelName = p.model
	}
	return strings.TrimSpace(orResp.Choices[0].Message.Content), modelName, nil
}

func (p *OpenRouterProvider) GenerateExplain(ctx context.Context, input ExplainInput) (ExplainOutput, string, error) {
	payload, err := json.Marshal(input)
	if err != nil {
		return ExplainOutput{}, "", err
	}
	content, modelName, err := p.chat(ctx, explainSystemPrompt, string(payload))
	if err != nil {
		return ExplainOutput{}, "", err
	}

	var out ExplainOutput
	dec := json.NewDecoder(strings.NewReader(content))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		return ExplainOutput{}, "", fmt.Errorf("decode explain output: %w", err)
	}
	if out, err = ValidateExplainOutput(out); err != nil {
		return ExplainOutput{}, "", err
	}
	return out, modelName, nil
}

func (p *OpenRouterProvider) GenerateRecommend(ctx context.Context, input ExplainInput) (RecommendOutput, string, error) {
	payload, err := json.Marshal(input)
	if err != nil {
		return RecommendOutput{}, "", err
	}
	content, modelName, err := p.chat(ctx, recommendSystemPrompt, string(payload))
	if err != nil {
		return RecommendOutput{}, "", err
	}

	var out RecommendOutput
	dec := json.NewDecoder(strings.NewReader(content))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		return RecommendOutput{}, "", fmt.Errorf("decode recommend output: %w", err)
	}
	if out, err = ValidateRecommendOutput(out); err != nil {
		return RecommendOutput{}, "", err
	}
	return out, modelName, nil
}
