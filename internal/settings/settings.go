// Package settings holds the runtime-configurable knobs that used to be fixed
// at startup by CLI flags or hardcoded constants. Settings are persisted as a
// single JSON document in SQLite and cached in memory, so the dashboard can
// change AI, analysis, and detection behaviour without a restart.
package settings

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Feature names an AI-backed capability that can be pointed at its own model.
const (
	FeatureExplain   = "explain"
	FeatureRecommend = "recommend"
)

// Features lists every AI feature that supports a per-feature model override,
// in display order.
var Features = []string{FeatureExplain, FeatureRecommend}

// FeatureLabels gives each feature a human-readable name for the UI.
var FeatureLabels = map[string]string{
	FeatureExplain:   "Explain score",
	FeatureRecommend: "Recommend fixes",
}

// Providers lists the supported AI providers.
const (
	ProviderOff        = "off"
	ProviderOpenRouter = "openrouter"
)

// DefaultModel is the model used when nothing else is configured.
const DefaultModel = "meta-llama/llama-3.3-70b-instruct"

// DefaultBaseURL is the OpenRouter API root.
const DefaultBaseURL = "https://openrouter.ai/api/v1"

type Settings struct {
	AI        AI        `json:"ai"`
	Analysis  Analysis  `json:"analysis"`
	Detection Detection `json:"detection"`
}

// AI configures the insight provider. The API key is deliberately absent: it is
// read from the OPENROUTER_API_KEY environment variable only, never stored here.
type AI struct {
	Provider     string `json:"provider"`
	BaseURL      string `json:"baseUrl"`
	DefaultModel string `json:"defaultModel"`
	// FeatureModels overrides DefaultModel per feature. An empty or missing
	// value means "use the default model".
	FeatureModels  map[string]string `json:"featureModels"`
	Temperature    float64           `json:"temperature"`
	TimeoutSeconds int               `json:"timeoutSeconds"`
}

// Analysis configures the metric pipeline. Changes apply on the next recompute.
type Analysis struct {
	ServiceKeyStrategy string `json:"serviceKeyStrategy"`
	CVWindowDays       int    `json:"cvWindowDays"`
}

// Detection configures the cohort-anomaly and trend-alert thresholds used by
// the overview endpoint.
type Detection struct {
	// OutlierZ is the robust z-score above which a latest value is flagged as
	// a cohort outlier.
	OutlierZ float64 `json:"outlierZ"`
	// TrendZ is the robust z-score above which a service's latest OCM is
	// flagged against its own rolling baseline.
	TrendZ float64 `json:"trendZ"`
	// TrendBaselineK is how many prior points form the rolling baseline.
	TrendBaselineK int `json:"trendBaselineK"`
	// TrendMinPoints is the minimum series length (including the latest point)
	// required before a service is eligible for trend alerting.
	TrendMinPoints int `json:"trendMinPoints"`
	MoversLimit    int `json:"moversLimit"`
	AlertsLimit    int `json:"alertsLimit"`
}

// Defaults returns the built-in settings, matching the behaviour OCM had when
// these values were CLI flags and hardcoded constants.
func Defaults() Settings {
	return Settings{
		AI: AI{
			Provider:       ProviderOff,
			BaseURL:        DefaultBaseURL,
			DefaultModel:   DefaultModel,
			FeatureModels:  map[string]string{},
			Temperature:    0.2,
			TimeoutSeconds: 25,
		},
		Analysis: Analysis{
			ServiceKeyStrategy: "dir",
			CVWindowDays:       30,
		},
		Detection: Detection{
			OutlierZ:       3.5,
			TrendZ:         3.0,
			TrendBaselineK: 8,
			TrendMinPoints: 6,
			MoversLimit:    8,
			AlertsLimit:    10,
		},
	}
}

// ModelFor returns the model that should serve a feature, falling back to the
// default model when the feature has no override.
func (a AI) ModelFor(feature string) string {
	if m := strings.TrimSpace(a.FeatureModels[feature]); m != "" {
		return m
	}
	if m := strings.TrimSpace(a.DefaultModel); m != "" {
		return m
	}
	return DefaultModel
}

// Enabled reports whether AI insight generation is turned on.
func (a AI) Enabled() bool { return a.Provider == ProviderOpenRouter }

// Timeout returns the per-request AI timeout.
func (a AI) Timeout() time.Duration { return time.Duration(a.TimeoutSeconds) * time.Second }

// CVWindow returns the Change Volatility lookback as a duration.
func (a Analysis) CVWindow() time.Duration {
	return time.Duration(a.CVWindowDays) * 24 * time.Hour
}

// Validate normalizes s in place and rejects values that cannot be repaired
// safely. Blank fields fall back to defaults; out-of-range numbers are an error
// rather than a silent clamp, so the UI can explain what went wrong.
func (s *Settings) Validate() error {
	def := Defaults()

	s.AI.Provider = strings.ToLower(strings.TrimSpace(s.AI.Provider))
	switch s.AI.Provider {
	case "":
		s.AI.Provider = def.AI.Provider
	case ProviderOff, ProviderOpenRouter:
	default:
		return fmt.Errorf("unsupported ai provider %q (want %q or %q)", s.AI.Provider, ProviderOff, ProviderOpenRouter)
	}

	s.AI.BaseURL = strings.TrimRight(strings.TrimSpace(s.AI.BaseURL), "/")
	if s.AI.BaseURL == "" {
		s.AI.BaseURL = def.AI.BaseURL
	} else if !strings.HasPrefix(s.AI.BaseURL, "http://") && !strings.HasPrefix(s.AI.BaseURL, "https://") {
		return fmt.Errorf("ai base URL must start with http:// or https://")
	}

	s.AI.DefaultModel = strings.TrimSpace(s.AI.DefaultModel)
	if s.AI.DefaultModel == "" {
		s.AI.DefaultModel = def.AI.DefaultModel
	}

	// Keep only known features, and drop overrides that just restate the
	// default so "use default" round-trips cleanly through the UI.
	cleaned := map[string]string{}
	for _, f := range Features {
		m := strings.TrimSpace(s.AI.FeatureModels[f])
		if m == "" || m == s.AI.DefaultModel {
			continue
		}
		cleaned[f] = m
	}
	for f := range s.AI.FeatureModels {
		if !isKnownFeature(f) {
			return fmt.Errorf("unknown ai feature %q", f)
		}
	}
	s.AI.FeatureModels = cleaned

	if s.AI.Temperature < 0 || s.AI.Temperature > 2 {
		return fmt.Errorf("ai temperature must be between 0 and 2")
	}
	if s.AI.TimeoutSeconds == 0 {
		s.AI.TimeoutSeconds = def.AI.TimeoutSeconds
	}
	if s.AI.TimeoutSeconds < 5 || s.AI.TimeoutSeconds > 300 {
		return fmt.Errorf("ai timeout must be between 5 and 300 seconds")
	}

	s.Analysis.ServiceKeyStrategy = strings.ToLower(strings.TrimSpace(s.Analysis.ServiceKeyStrategy))
	switch s.Analysis.ServiceKeyStrategy {
	case "":
		s.Analysis.ServiceKeyStrategy = def.Analysis.ServiceKeyStrategy
	case "dir", "manifest":
	default:
		return fmt.Errorf("service key strategy must be \"dir\" or \"manifest\"")
	}
	if s.Analysis.CVWindowDays == 0 {
		s.Analysis.CVWindowDays = def.Analysis.CVWindowDays
	}
	if s.Analysis.CVWindowDays < 1 || s.Analysis.CVWindowDays > 3650 {
		return fmt.Errorf("CV window must be between 1 and 3650 days")
	}

	if s.Detection.OutlierZ == 0 {
		s.Detection.OutlierZ = def.Detection.OutlierZ
	}
	if s.Detection.OutlierZ < 0.5 || s.Detection.OutlierZ > 20 {
		return fmt.Errorf("outlier z-score must be between 0.5 and 20")
	}
	if s.Detection.TrendZ == 0 {
		s.Detection.TrendZ = def.Detection.TrendZ
	}
	if s.Detection.TrendZ < 0.5 || s.Detection.TrendZ > 20 {
		return fmt.Errorf("trend z-score must be between 0.5 and 20")
	}
	if s.Detection.TrendBaselineK == 0 {
		s.Detection.TrendBaselineK = def.Detection.TrendBaselineK
	}
	if s.Detection.TrendBaselineK < 2 || s.Detection.TrendBaselineK > 200 {
		return fmt.Errorf("trend baseline points must be between 2 and 200")
	}
	if s.Detection.TrendMinPoints == 0 {
		s.Detection.TrendMinPoints = def.Detection.TrendMinPoints
	}
	if s.Detection.TrendMinPoints < 2 || s.Detection.TrendMinPoints > 200 {
		return fmt.Errorf("trend minimum points must be between 2 and 200")
	}
	if s.Detection.MoversLimit == 0 {
		s.Detection.MoversLimit = def.Detection.MoversLimit
	}
	if s.Detection.MoversLimit < 1 || s.Detection.MoversLimit > 100 {
		return fmt.Errorf("movers limit must be between 1 and 100")
	}
	if s.Detection.AlertsLimit == 0 {
		s.Detection.AlertsLimit = def.Detection.AlertsLimit
	}
	if s.Detection.AlertsLimit < 1 || s.Detection.AlertsLimit > 100 {
		return fmt.Errorf("alerts limit must be between 1 and 100")
	}

	return nil
}

func isKnownFeature(f string) bool {
	for _, known := range Features {
		if known == f {
			return true
		}
	}
	return false
}

// Store persists a single settings document and serves it from memory.
type Store struct {
	db *sql.DB

	mu     sync.RWMutex
	cached Settings
	loaded bool
}

func NewStore(db *sql.DB) (*Store, error) {
	if db == nil {
		return nil, fmt.Errorf("db is nil")
	}
	return &Store{db: db}, nil
}

func (s *Store) Migrate(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS app_settings(
		id INTEGER PRIMARY KEY CHECK(id = 1),
		doc TEXT NOT NULL,
		updated_at TEXT NOT NULL
	);`)
	return err
}

// Seed writes in as the initial document if none exists yet, letting CLI flags
// establish the first-run defaults. It never overwrites saved settings.
func (s *Store) Seed(ctx context.Context, in Settings) error {
	if err := in.Validate(); err != nil {
		return err
	}
	doc, err := json.Marshal(in)
	if err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO app_settings(id, doc, updated_at) VALUES(1, ?, ?) ON CONFLICT(id) DO NOTHING`,
		string(doc), time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return err
	}
	_, err = s.Get(ctx)
	return err
}

// Get returns the current settings, reading through to SQLite once and serving
// from cache thereafter.
func (s *Store) Get(ctx context.Context) (Settings, error) {
	s.mu.RLock()
	if s.loaded {
		out := s.cached
		s.mu.RUnlock()
		return out, nil
	}
	s.mu.RUnlock()

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loaded {
		return s.cached, nil
	}

	var doc string
	err := s.db.QueryRowContext(ctx, `SELECT doc FROM app_settings WHERE id = 1`).Scan(&doc)
	switch {
	case err == sql.ErrNoRows:
		s.cached = Defaults()
	case err != nil:
		return Settings{}, err
	default:
		out := Defaults()
		if err := json.Unmarshal([]byte(doc), &out); err != nil {
			return Settings{}, fmt.Errorf("decode stored settings: %w", err)
		}
		// A document written by an older build may be missing fields or hold
		// values a newer build rejects; fall back rather than break the app.
		if err := out.Validate(); err != nil {
			out = Defaults()
		}
		s.cached = out
	}
	s.loaded = true
	return s.cached, nil
}

// Save validates and persists in, returning the normalized document.
func (s *Store) Save(ctx context.Context, in Settings) (Settings, error) {
	if err := in.Validate(); err != nil {
		return Settings{}, err
	}
	doc, err := json.Marshal(in)
	if err != nil {
		return Settings{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO app_settings(id, doc, updated_at) VALUES(1, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET doc = excluded.doc, updated_at = excluded.updated_at`,
		string(doc), time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return Settings{}, err
	}
	s.cached = in
	s.loaded = true
	return in, nil
}
