package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"ocm/internal/ai"
	"ocm/internal/settings"
	"ocm/internal/storage"

	_ "modernc.org/sqlite"
)

// newSettingsTestStores builds a storage and a settings store over one database
// so handlers see a consistent view.
func newSettingsTestStores(t *testing.T) (*storage.Store, *settings.Store) {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	st, err := storage.New(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	set, err := settings.NewStore(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := set.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	return st, set
}

// recordingFactory captures which model each feature asked for.
type recordingFactory struct {
	mu       sync.Mutex
	models   []string
	provider ai.Provider
}

func (r *recordingFactory) build(_ settings.AI, modelName string) (ai.Provider, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.models = append(r.models, modelName)
	return r.provider, nil
}

func (r *recordingFactory) seen() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.models...)
}

func enableAI(t *testing.T, set *settings.Store, mutate func(*settings.Settings)) {
	t.Helper()
	cfg := settings.Defaults()
	cfg.AI.Provider = settings.ProviderOpenRouter
	if mutate != nil {
		mutate(&cfg)
	}
	if _, err := set.Save(context.Background(), cfg); err != nil {
		t.Fatalf("save settings: %v", err)
	}
}

func TestGetSettingsNeverExposesAPIKey(t *testing.T) {
	st, set := newSettingsTestStores(t)
	h := New(Dependencies{
		Store:        st,
		Settings:     set,
		AIKeyPresent: func() bool { return true },
	})

	req := httptest.NewRequest(http.MethodGet, "/settings", nil)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s, want 200", rr.Code, rr.Body.String())
	}
	body := rr.Body.String()
	for _, forbidden := range []string{"apiKey\"", "OPENROUTER_API_KEY=", "sk-"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("settings response leaked credentials (%q): %s", forbidden, body)
		}
	}

	var resp struct {
		Meta struct {
			APIKeyPresent bool `json:"apiKeyPresent"`
			Features      []struct {
				Key   string `json:"key"`
				Model string `json:"model"`
			} `json:"features"`
		} `json:"meta"`
	}
	if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !resp.Meta.APIKeyPresent {
		t.Fatal("apiKeyPresent=false, want true")
	}
	if len(resp.Meta.Features) != len(settings.Features) {
		t.Fatalf("features=%d, want %d", len(resp.Meta.Features), len(settings.Features))
	}
	for _, f := range resp.Meta.Features {
		if f.Model == "" {
			t.Fatalf("feature %q resolved to an empty model", f.Key)
		}
	}
}

func TestPutSettingsPersistsAndRejectsInvalid(t *testing.T) {
	st, set := newSettingsTestStores(t)
	h := New(Dependencies{Store: st, Settings: set})

	body := `{"ai":{"provider":"openrouter","defaultModel":"a/b","featureModels":{"recommend":"c/d"}},"detection":{"outlierZ":2.5}}`
	req := httptest.NewRequest(http.MethodPut, "/settings", strings.NewReader(body))
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s, want 200", rr.Code, rr.Body.String())
	}

	got, err := set.Get(context.Background())
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.AI.Provider != settings.ProviderOpenRouter || got.AI.DefaultModel != "a/b" {
		t.Fatalf("AI settings not persisted: %+v", got.AI)
	}
	if got.AI.FeatureModels[settings.FeatureRecommend] != "c/d" {
		t.Fatalf("feature override not persisted: %+v", got.AI.FeatureModels)
	}
	if got.Detection.OutlierZ != 2.5 {
		t.Fatalf("OutlierZ=%v, want 2.5", got.Detection.OutlierZ)
	}
	// Fields the body omitted keep their defaults rather than zeroing out.
	if got.Analysis.CVWindowDays != settings.Defaults().Analysis.CVWindowDays {
		t.Fatalf("CVWindowDays=%d, want the default to survive a partial update", got.Analysis.CVWindowDays)
	}

	// An invalid value is rejected and leaves the stored document untouched.
	bad := httptest.NewRequest(http.MethodPut, "/settings", strings.NewReader(`{"ai":{"provider":"openai"}}`))
	badRR := httptest.NewRecorder()
	h.ServeHTTP(badRR, bad)
	if badRR.Code != http.StatusBadRequest {
		t.Fatalf("status=%d, want 400 for an unsupported provider", badRR.Code)
	}
	after, err := set.Get(context.Background())
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if after.AI.Provider != settings.ProviderOpenRouter {
		t.Fatalf("a rejected update changed stored settings: %+v", after.AI)
	}
}

func TestInsightsUsePerFeatureModel(t *testing.T) {
	st, set := newSettingsTestStores(t)
	serviceID := seedInsightService(t, st)
	enableAI(t, set, func(s *settings.Settings) {
		s.AI.DefaultModel = "default/model"
		s.AI.FeatureModels = map[string]string{settings.FeatureRecommend: "strong/model"}
	})

	factory := &recordingFactory{provider: fakeAIProvider{
		output: ai.ExplainOutput{
			Headline:   "High exposure",
			Drivers:    []ai.ExplainDriver{{Metric: "FE", Normalized: 0.9, Why: "Ingress exposure dominates."}},
			Confidence: "medium",
		},
		recommend: ai.RecommendOutput{
			Headline: "Reduce exposure",
			Recommendations: []ai.Recommendation{{
				Title: "Move the Service behind an Ingress", Metric: "FE",
				Priority: "high", Rationale: "NodePort exposes the service directly.",
			}},
			Confidence: "medium",
		},
	}}

	now := time.Date(2026, 6, 10, 12, 5, 0, 0, time.UTC)
	h := New(Dependencies{
		Store:     st,
		Settings:  set,
		AIFactory: factory.build,
		Now:       func() time.Time { return now },
	})

	for _, kind := range []string{"explain", "recommend"} {
		req := httptest.NewRequest(http.MethodPost, "/services/"+itoa(serviceID)+"/insights:generate?kind="+kind, nil)
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		if rr.Code != http.StatusCreated {
			t.Fatalf("%s: status=%d body=%s, want 201", kind, rr.Code, rr.Body.String())
		}
		var resp insightResponse
		if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
			t.Fatalf("%s: decode: %v", kind, err)
		}
		want := "default/model"
		if kind == "recommend" {
			want = "strong/model"
		}
		if resp.Model != want {
			t.Fatalf("%s: model=%q, want %q", kind, resp.Model, want)
		}
	}

	// Each feature must have been built against its own model, not one shared
	// provider frozen at startup.
	got := factory.seen()
	if len(got) != 2 || got[0] != "default/model" || got[1] != "strong/model" {
		t.Fatalf("factory saw models %v, want [default/model strong/model]", got)
	}
}

func TestGetInsightIsScopedToTheCurrentFeatureModel(t *testing.T) {
	st, set := newSettingsTestStores(t)
	serviceID := seedInsightService(t, st)
	enableAI(t, set, func(s *settings.Settings) { s.AI.DefaultModel = "first/model" })

	factory := &recordingFactory{provider: fakeAIProvider{output: ai.ExplainOutput{
		Headline:   "High exposure",
		Drivers:    []ai.ExplainDriver{{Metric: "FE", Normalized: 0.9, Why: "Ingress exposure dominates."}},
		Confidence: "medium",
	}}}
	now := time.Date(2026, 6, 10, 12, 5, 0, 0, time.UTC)
	dep := Dependencies{Store: st, Settings: set, AIFactory: factory.build, Now: func() time.Time { return now }}
	h := New(dep)

	gen := httptest.NewRequest(http.MethodPost, "/services/"+itoa(serviceID)+"/insights:generate?kind=explain", nil)
	genRR := httptest.NewRecorder()
	h.ServeHTTP(genRR, gen)
	if genRR.Code != http.StatusCreated {
		t.Fatalf("generate status=%d body=%s, want 201", genRR.Code, genRR.Body.String())
	}

	// The cached insight belongs to first/model, so pointing the feature at a
	// different model must not surface it as that model's output.
	enableAI(t, set, func(s *settings.Settings) { s.AI.DefaultModel = "second/model" })

	get := httptest.NewRequest(http.MethodGet, "/services/"+itoa(serviceID)+"/insights?kind=explain", nil)
	getRR := httptest.NewRecorder()
	h.ServeHTTP(getRR, get)
	if getRR.Code != http.StatusOK {
		t.Fatalf("get status=%d, want 200", getRR.Code)
	}
	var resp insightResponse
	if err := json.NewDecoder(getRR.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Explanation != nil {
		t.Fatalf("returned another model's cached insight: %+v", resp.Explanation)
	}
	if resp.Model != "second/model" {
		t.Fatalf("model=%q, want second/model", resp.Model)
	}
	if resp.Status != "empty" {
		t.Fatalf("status=%q, want empty", resp.Status)
	}
}

func TestInsightsDisabledWhenProviderOff(t *testing.T) {
	st, set := newSettingsTestStores(t)
	serviceID := seedInsightService(t, st)
	// Defaults have the provider off.
	h := New(Dependencies{Store: st, Settings: set, AIFactory: (&recordingFactory{}).build})

	req := httptest.NewRequest(http.MethodGet, "/services/"+itoa(serviceID)+"/insights?kind=explain", nil)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	var resp insightResponse
	if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Enabled || resp.Status != "disabled" {
		t.Fatalf("expected disabled insight state, got %+v", resp)
	}

	gen := httptest.NewRequest(http.MethodPost, "/services/"+itoa(serviceID)+"/insights:generate?kind=explain", nil)
	genRR := httptest.NewRecorder()
	h.ServeHTTP(genRR, gen)
	if genRR.Code != http.StatusNotImplemented {
		t.Fatalf("generate status=%d, want 501 when AI is off", genRR.Code)
	}
}

func TestInsightsReportMissingAPIKey(t *testing.T) {
	st, set := newSettingsTestStores(t)
	serviceID := seedInsightService(t, st)
	enableAI(t, set, nil)

	h := New(Dependencies{
		Store:        st,
		Settings:     set,
		AIKeyPresent: func() bool { return false },
		AIFactory: func(settings.AI, string) (ai.Provider, error) {
			return nil, ai.ErrNoAPIKey
		},
	})

	req := httptest.NewRequest(http.MethodGet, "/services/"+itoa(serviceID)+"/insights?kind=explain", nil)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	var resp insightResponse
	if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Enabled {
		t.Fatal("insights should not be enabled without an API key")
	}
	if !strings.Contains(resp.Message, "OPENROUTER_API_KEY") {
		t.Fatalf("message=%q, want it to name the missing environment variable", resp.Message)
	}
}

func TestOverviewUsesConfiguredDetectionLimits(t *testing.T) {
	st, set := newSettingsTestStores(t)
	seedInsightService(t, st)

	cfg := settings.Defaults()
	cfg.Detection.MoversLimit = 1
	cfg.Detection.AlertsLimit = 1
	if _, err := set.Save(context.Background(), cfg); err != nil {
		t.Fatalf("save: %v", err)
	}

	h := New(Dependencies{Store: st, Settings: set})
	req := httptest.NewRequest(http.MethodGet, "/overview", nil)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s, want 200", rr.Code, rr.Body.String())
	}
	var resp struct {
		BiggestMovers []map[string]any `json:"biggestMovers"`
		TrendAlerts   []map[string]any `json:"trendAlerts"`
	}
	if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(resp.BiggestMovers) > 1 {
		t.Fatalf("movers=%d, want the configured limit of 1 to apply", len(resp.BiggestMovers))
	}
	if len(resp.TrendAlerts) > 1 {
		t.Fatalf("alerts=%d, want the configured limit of 1 to apply", len(resp.TrendAlerts))
	}
}
