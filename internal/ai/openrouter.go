package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const defaultOpenRouterBaseURL = "https://openrouter.ai/api/v1"

type OpenRouterConfig struct {
	APIKey     string
	Model      string
	BaseURL    string
	HTTPClient *http.Client
}

type OpenRouterProvider struct {
	apiKey     string
	model      string
	baseURL    string
	httpClient *http.Client
}

func NewOpenRouterProvider(cfg OpenRouterConfig) (*OpenRouterProvider, error) {
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, fmt.Errorf("openrouter api key is required")
	}
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		model = "meta-llama/llama-3.3-70b-instruct"
	}
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		baseURL = defaultOpenRouterBaseURL
	}
	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 25 * time.Second}
	}
	return &OpenRouterProvider{
		apiKey:     cfg.APIKey,
		model:      model,
		baseURL:    baseURL,
		httpClient: httpClient,
	}, nil
}

func (p *OpenRouterProvider) GenerateExplain(ctx context.Context, input ExplainInput) (ExplainOutput, string, error) {
	payload, err := json.Marshal(input)
	if err != nil {
		return ExplainOutput{}, "", err
	}

	reqBody := map[string]any{
		"model":           p.model,
		"temperature":     0.2,
		"response_format": map[string]string{"type": "json_object"},
		"messages": []map[string]string{
			{
				"role":    "system",
				"content": "You explain OCM scores. Return only a JSON object with keys headline, drivers, evidence, confidence. Do not add markdown. Use only the provided metrics and evidence. Keep drivers to 1-3 items. Each driver must include metric, normalized, why. Confidence must be low, medium, or high.",
			},
			{
				"role":    "user",
				"content": string(payload),
			},
		},
	}
	rawReq, err := json.Marshal(reqBody)
	if err != nil {
		return ExplainOutput{}, "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/chat/completions", bytes.NewReader(rawReq))
	if err != nil {
		return ExplainOutput{}, "", err
	}
	req.Header.Set("Authorization", "Bearer "+p.apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Title", "OCM")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return ExplainOutput{}, "", err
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
		return ExplainOutput{}, "", err
	}
	if resp.StatusCode >= 400 {
		if orResp.Error != nil && strings.TrimSpace(orResp.Error.Message) != "" {
			return ExplainOutput{}, "", fmt.Errorf("openrouter: %s", orResp.Error.Message)
		}
		return ExplainOutput{}, "", fmt.Errorf("openrouter request failed with status %d", resp.StatusCode)
	}
	if len(orResp.Choices) == 0 {
		return ExplainOutput{}, "", fmt.Errorf("openrouter returned no choices")
	}

	var out ExplainOutput
	dec := json.NewDecoder(strings.NewReader(strings.TrimSpace(orResp.Choices[0].Message.Content)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		return ExplainOutput{}, "", fmt.Errorf("decode explain output: %w", err)
	}
	if out, err = ValidateExplainOutput(out); err != nil {
		return ExplainOutput{}, "", err
	}

	modelName := strings.TrimSpace(orResp.Model)
	if modelName == "" {
		modelName = p.model
	}
	return out, modelName, nil
}
