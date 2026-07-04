package settings

import (
	"context"
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	st, err := NewStore(db)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	if err := st.Migrate(context.Background()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return st
}

func TestModelForFallsBackToDefault(t *testing.T) {
	t.Parallel()

	cfg := AI{
		DefaultModel:  "default/model",
		FeatureModels: map[string]string{FeatureRecommend: "strong/model"},
	}
	if got := cfg.ModelFor(FeatureExplain); got != "default/model" {
		t.Fatalf("ModelFor(explain)=%q, want the default model", got)
	}
	if got := cfg.ModelFor(FeatureRecommend); got != "strong/model" {
		t.Fatalf("ModelFor(recommend)=%q, want the override", got)
	}

	// An empty override is "use default", not an empty model name.
	cfg.FeatureModels[FeatureRecommend] = "   "
	if got := cfg.ModelFor(FeatureRecommend); got != "default/model" {
		t.Fatalf("ModelFor(recommend)=%q, want the default model for a blank override", got)
	}

	// With nothing configured at all, callers still get a usable model.
	empty := AI{}
	if got := empty.ModelFor(FeatureExplain); got != DefaultModel {
		t.Fatalf("ModelFor on empty config=%q, want %q", got, DefaultModel)
	}
}

func TestValidateNormalizesAndRejects(t *testing.T) {
	t.Parallel()

	t.Run("blank fields fall back to defaults", func(t *testing.T) {
		s := Settings{}
		if err := s.Validate(); err != nil {
			t.Fatalf("Validate: %v", err)
		}
		def := Defaults()
		if s.AI.Provider != def.AI.Provider || s.AI.BaseURL != def.AI.BaseURL {
			t.Fatalf("blank AI settings not defaulted: %+v", s.AI)
		}
		if s.Analysis.CVWindowDays != def.Analysis.CVWindowDays {
			t.Fatalf("CVWindowDays=%d, want %d", s.Analysis.CVWindowDays, def.Analysis.CVWindowDays)
		}
		if s.Detection.OutlierZ != def.Detection.OutlierZ {
			t.Fatalf("OutlierZ=%v, want %v", s.Detection.OutlierZ, def.Detection.OutlierZ)
		}
	})

	t.Run("redundant feature override is dropped", func(t *testing.T) {
		s := Defaults()
		s.AI.DefaultModel = "same/model"
		s.AI.FeatureModels = map[string]string{
			FeatureExplain:   "same/model", // same as default — not an override
			FeatureRecommend: "other/model",
		}
		if err := s.Validate(); err != nil {
			t.Fatalf("Validate: %v", err)
		}
		if _, ok := s.AI.FeatureModels[FeatureExplain]; ok {
			t.Fatal("override matching the default model should be dropped")
		}
		if s.AI.FeatureModels[FeatureRecommend] != "other/model" {
			t.Fatalf("recommend override lost: %+v", s.AI.FeatureModels)
		}
	})

	t.Run("temperature of zero is preserved", func(t *testing.T) {
		s := Defaults()
		s.AI.Temperature = 0
		if err := s.Validate(); err != nil {
			t.Fatalf("Validate: %v", err)
		}
		if s.AI.Temperature != 0 {
			t.Fatalf("Temperature=%v, want 0 to survive validation", s.AI.Temperature)
		}
	})

	for _, tc := range []struct {
		name  string
		mutMe func(*Settings)
	}{
		{"bad provider", func(s *Settings) { s.AI.Provider = "openai" }},
		{"bad base URL", func(s *Settings) { s.AI.BaseURL = "openrouter.ai" }},
		{"unknown feature", func(s *Settings) { s.AI.FeatureModels = map[string]string{"summarize": "m"} }},
		{"temperature too high", func(s *Settings) { s.AI.Temperature = 2.5 }},
		{"timeout too low", func(s *Settings) { s.AI.TimeoutSeconds = 1 }},
		{"bad service key", func(s *Settings) { s.Analysis.ServiceKeyStrategy = "pod" }},
		{"cv window too long", func(s *Settings) { s.Analysis.CVWindowDays = 100000 }},
		{"outlier z too high", func(s *Settings) { s.Detection.OutlierZ = 50 }},
		{"movers limit too high", func(s *Settings) { s.Detection.MoversLimit = 500 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := Defaults()
			tc.mutMe(&s)
			if err := s.Validate(); err == nil {
				t.Fatalf("Validate accepted invalid settings (%s)", tc.name)
			}
		})
	}
}

func TestSeedDoesNotOverwriteSavedSettings(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()

	first := Defaults()
	first.AI.DefaultModel = "seeded/model"
	if err := st.Seed(ctx, first); err != nil {
		t.Fatalf("seed: %v", err)
	}

	saved := Defaults()
	saved.AI.Provider = ProviderOpenRouter
	saved.AI.DefaultModel = "user/model"
	if _, err := st.Save(ctx, saved); err != nil {
		t.Fatalf("save: %v", err)
	}

	// A later startup re-seeds from flags; the user's choice must survive.
	if err := st.Seed(ctx, first); err != nil {
		t.Fatalf("re-seed: %v", err)
	}
	got, err := st.Get(ctx)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.AI.DefaultModel != "user/model" || got.AI.Provider != ProviderOpenRouter {
		t.Fatalf("seed overwrote saved settings: %+v", got.AI)
	}
}

func TestSaveRoundTripsThroughSQLite(t *testing.T) {
	ctx := context.Background()

	db, err := sql.Open("sqlite", "file:roundtrip?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	st, err := NewStore(db)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	in := Defaults()
	in.AI.Provider = ProviderOpenRouter
	in.AI.FeatureModels = map[string]string{FeatureRecommend: "strong/model"}
	in.Detection.OutlierZ = 2.5
	if _, err := st.Save(ctx, in); err != nil {
		t.Fatalf("save: %v", err)
	}

	// A second store over the same database reads through to SQLite rather
	// than the writer's cache.
	fresh, err := NewStore(db)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	got, err := fresh.Get(ctx)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.AI.Provider != ProviderOpenRouter {
		t.Fatalf("Provider=%q, want %q", got.AI.Provider, ProviderOpenRouter)
	}
	if got.AI.FeatureModels[FeatureRecommend] != "strong/model" {
		t.Fatalf("FeatureModels=%+v, want the recommend override", got.AI.FeatureModels)
	}
	if got.Detection.OutlierZ != 2.5 {
		t.Fatalf("OutlierZ=%v, want 2.5", got.Detection.OutlierZ)
	}
}

func TestGetRepairsCorruptDocument(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()

	// A document from an older build may hold values this build rejects.
	if _, err := st.db.ExecContext(ctx,
		`INSERT INTO app_settings(id, doc, updated_at) VALUES(1, ?, 'now')`,
		`{"ai":{"provider":"bogus","temperature":99}}`); err != nil {
		t.Fatalf("insert: %v", err)
	}

	got, err := st.Get(ctx)
	if err != nil {
		t.Fatalf("Get on a corrupt document should fall back, got error: %v", err)
	}
	if got.AI.Provider != Defaults().AI.Provider {
		t.Fatalf("Provider=%q, want the default", got.AI.Provider)
	}
}
