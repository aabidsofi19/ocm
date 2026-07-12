package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"ocm/internal/ai"
	"ocm/internal/model"
	"ocm/internal/storage"

	_ "modernc.org/sqlite"
)

func TestPercentileRank(t *testing.T) {
	t.Parallel()

	// n<=1 is a degenerate cohort: everything is at the top by definition.
	if got := percentileRank(0, 0); got != 100 {
		t.Fatalf("percentileRank(0,0)=%d, want 100", got)
	}
	if got := percentileRank(0, 1); got != 100 {
		t.Fatalf("percentileRank(0,1)=%d, want 100", got)
	}

	// For n=2, endpoints should map to 0 and 100.
	if got := percentileRank(0, 2); got != 0 {
		t.Fatalf("percentileRank(0,2)=%d, want 0", got)
	}
	if got := percentileRank(1, 2); got != 100 {
		t.Fatalf("percentileRank(1,2)=%d, want 100", got)
	}

	// For n=5, indices should map approximately evenly.
	// 0 -> 0, 1 -> 25, 2 -> 50, 3 -> 75, 4 -> 100.
	want := []int{0, 25, 50, 75, 100}
	for i, w := range want {
		if got := percentileRank(i, 5); got != w {
			t.Fatalf("percentileRank(%d,5)=%d, want %d", i, got, w)
		}
	}

	// Index clamps.
	if got := percentileRank(-10, 5); got != 0 {
		t.Fatalf("percentileRank(-10,5)=%d, want 0", got)
	}
	if got := percentileRank(999, 5); got != 100 {
		t.Fatalf("percentileRank(999,5)=%d, want 100", got)
	}
}

func TestRobustZ(t *testing.T) {
	t.Parallel()

	// With non-zero MAD, robust z should behave reasonably.
	if z := robustZ(10, 0, 2, 0); z <= 0 {
		t.Fatalf("robustZ with MAD: got %v, want > 0", z)
	}
	if z := robustZ(-10, 0, 2, 0); z >= 0 {
		t.Fatalf("robustZ with MAD: got %v, want < 0", z)
	}

	// With zero MAD, fall back to mean absolute deviation.
	if z := robustZ(10, 0, 0, 1); z <= 0 {
		t.Fatalf("robustZ with meanAbsDev: got %v, want > 0", z)
	}
	if z := robustZ(10, 0, 0, 0); z != 0 {
		t.Fatalf("robustZ with zero spread: got %v, want 0", z)
	}
}

func TestTopMetricDiffs(t *testing.T) {
	t.Parallel()

	a := map[string]float64{"CSA": 0.9, "DD": 0.1, "DB": 0.0, "CV": 0.0, "FE": 0.0, "CDR": 0.0}
	b := map[string]float64{"CSA": 0.2, "DD": 0.8, "DB": 0.0, "CV": 0.0, "FE": 0.0, "CDR": 0.0}

	d := topMetricDiffs(a, b)
	if len(d) == 0 || len(d) > 2 {
		t.Fatalf("topMetricDiffs len=%d, want 1..2", len(d))
	}

	// The largest absolute deltas are CSA (+0.7) and DD (-0.7).
	seenCSA := false
	seenDD := false
	for _, x := range d {
		switch x.Metric {
		case "CSA":
			seenCSA = true
			if x.Delta < 0.69 || x.Delta > 0.71 {
				t.Fatalf("CSA delta=%v, want ~0.7", x.Delta)
			}
		case "DD":
			seenDD = true
			if x.Delta > -0.69 || x.Delta < -0.71 {
				t.Fatalf("DD delta=%v, want ~-0.7", x.Delta)
			}
		}
	}
	if !seenCSA || !seenDD {
		t.Fatalf("expected CSA and DD diffs, got %+v", d)
	}
}

type fakeAIProvider struct {
	output    ai.ExplainOutput
	recommend ai.RecommendOutput
}

func (f fakeAIProvider) GenerateExplain(_ context.Context, _ ai.ExplainInput) (ai.ExplainOutput, string, error) {
	return f.output, "fake-model", nil
}

func (f fakeAIProvider) GenerateRecommend(_ context.Context, _ ai.ExplainInput) (ai.RecommendOutput, string, error) {
	return f.recommend, "fake-model", nil
}

func newTestStore(t *testing.T) *storage.Store {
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
	return st
}

func seedInsightService(t *testing.T, st *storage.Store) int64 {
	t.Helper()
	runAt := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)
	err := st.SaveRun(context.Background(), storage.SaveRunInput{
		RunAt: runAt,
		Services: []model.AnalysisServiceResult{
			{
				Name:       "payments",
				Repository: "/tmp/repo",
				Metrics: map[model.MetricType]float64{
					model.MetricCSA: 5,
					model.MetricDD:  2,
					model.MetricDB:  3,
					model.MetricCV:  4,
					model.MetricFE:  6,
					model.MetricCDR: 1,
				},
				Score: 0.66,
				Evidence: map[model.MetricType][]model.EvidenceItem{
					model.MetricFE: {
						{MetricType: model.MetricFE, Component: "ingress_endpoint", Key: "Ingress/payments", Value: "/api", ManifestName: "payments-ing"},
					},
					model.MetricCDR: {
						{MetricType: model.MetricCDR, Component: "env_override", Key: "deployment.yaml", Value: "found in 2 envs: dev, prod"},
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	svcs, err := st.ListServices(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(svcs) != 1 {
		t.Fatalf("services len=%d, want 1", len(svcs))
	}
	return svcs[0].ID
}

func TestInsightsGetWhenDisabled(t *testing.T) {
	st := newTestStore(t)
	serviceID := seedInsightService(t, st)
	h := New(Dependencies{Store: st})

	req := httptest.NewRequest(http.MethodGet, "/services/"+itoa(serviceID)+"/insights?kind=explain", nil)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status=%d, want 200", rr.Code)
	}
	var resp insightResponse
	if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Enabled {
		t.Fatal("expected insights to be disabled")
	}
	if resp.Status != "disabled" {
		t.Fatalf("status=%q, want disabled", resp.Status)
	}
}

func TestGenerateExplainInsight(t *testing.T) {
	st := newTestStore(t)
	serviceID := seedInsightService(t, st)
	now := time.Date(2026, 6, 10, 12, 5, 0, 0, time.UTC)
	h := New(Dependencies{
		Store:   st,
		AI:      fakeAIProvider{output: ai.ExplainOutput{Headline: "High exposure and drift risk", Drivers: []ai.ExplainDriver{{Metric: "FE", Normalized: 0.9, Why: "Ingress exposure is the strongest driver."}}, Evidence: []string{"Ingress endpoint: payments-ing", "deployment.yaml — found in 2 envs: dev, prod"}, Confidence: "medium"}},
		AIModel: "fake-model",
		Now:     func() time.Time { return now },
	})

	req := httptest.NewRequest(http.MethodPost, "/services/"+itoa(serviceID)+"/insights:generate?kind=explain", nil)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s, want 201", rr.Code, rr.Body.String())
	}

	var created insightResponse
	if err := json.NewDecoder(rr.Body).Decode(&created); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	if created.Explanation == nil || created.Explanation.Headline == "" {
		t.Fatalf("missing explanation in create response: %+v", created)
	}
	if created.Cached {
		t.Fatal("expected first generation not to be marked cached")
	}

	getReq := httptest.NewRequest(http.MethodGet, "/services/"+itoa(serviceID)+"/insights?kind=explain", nil)
	getRR := httptest.NewRecorder()
	h.ServeHTTP(getRR, getReq)
	if getRR.Code != http.StatusOK {
		t.Fatalf("get status=%d, want 200", getRR.Code)
	}

	var cached insightResponse
	if err := json.NewDecoder(getRR.Body).Decode(&cached); err != nil {
		t.Fatalf("decode get: %v", err)
	}
	if !cached.Cached || cached.Explanation == nil {
		t.Fatalf("expected cached explanation, got %+v", cached)
	}
}

func TestGenerateRecommendInsight(t *testing.T) {
	st := newTestStore(t)
	serviceID := seedInsightService(t, st)
	now := time.Date(2026, 6, 10, 12, 5, 0, 0, time.UTC)
	h := New(Dependencies{
		Store: st,
		AI: fakeAIProvider{recommend: ai.RecommendOutput{
			Headline: "Reduce external exposure and configuration drift",
			Recommendations: []ai.Recommendation{
				{Title: "Replace NodePort with ClusterIP behind Ingress", Metric: "FE", Priority: "high", Rationale: "The service is directly exposed; routing through Ingress shrinks the exposure surface.", ExpectedImpact: []string{"FE", "OCM"}, Evidence: []string{"Externally exposed service: payments"}},
				{Title: "Consolidate per-environment overrides", Metric: "CDR", Priority: "medium", Rationale: "Multiple environment overrides increase drift risk.", ExpectedImpact: []string{"CDR"}},
			},
			Confidence: "medium",
		}},
		AIModel: "fake-model",
		Now:     func() time.Time { return now },
	})

	req := httptest.NewRequest(http.MethodPost, "/services/"+itoa(serviceID)+"/insights:generate?kind=recommend", nil)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s, want 201", rr.Code, rr.Body.String())
	}

	var created insightResponse
	if err := json.NewDecoder(rr.Body).Decode(&created); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	if created.Kind != "recommend" {
		t.Fatalf("kind=%q, want recommend", created.Kind)
	}
	if created.Recommendations == nil || len(created.Recommendations.Recommendations) != 2 {
		t.Fatalf("missing recommendations in create response: %+v", created)
	}
	if created.Explanation != nil {
		t.Fatalf("recommend response should not carry an explanation: %+v", created)
	}
	if created.Cached {
		t.Fatal("expected first generation not to be marked cached")
	}

	// Second generation should hit the cache and be marked cached.
	dupReq := httptest.NewRequest(http.MethodPost, "/services/"+itoa(serviceID)+"/insights:generate?kind=recommend", nil)
	dupRR := httptest.NewRecorder()
	h.ServeHTTP(dupRR, dupReq)
	if dupRR.Code != http.StatusOK {
		t.Fatalf("dup status=%d, want 200", dupRR.Code)
	}
	var dup insightResponse
	if err := json.NewDecoder(dupRR.Body).Decode(&dup); err != nil {
		t.Fatalf("decode dup: %v", err)
	}
	if !dup.Cached || dup.Recommendations == nil {
		t.Fatalf("expected cached recommendations, got %+v", dup)
	}

	// The recommend insight is retrievable via GET.
	getReq := httptest.NewRequest(http.MethodGet, "/services/"+itoa(serviceID)+"/insights?kind=recommend", nil)
	getRR := httptest.NewRecorder()
	h.ServeHTTP(getRR, getReq)
	if getRR.Code != http.StatusOK {
		t.Fatalf("get status=%d, want 200", getRR.Code)
	}
	var cached insightResponse
	if err := json.NewDecoder(getRR.Body).Decode(&cached); err != nil {
		t.Fatalf("decode get: %v", err)
	}
	if cached.Status != "ready" || cached.Recommendations == nil {
		t.Fatalf("expected ready cached recommendations, got %+v", cached)
	}
}

func itoa(v int64) string {
	return strconv.FormatInt(v, 10)
}
