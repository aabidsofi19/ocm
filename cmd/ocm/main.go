package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/joho/godotenv"
	_ "modernc.org/sqlite"

	"ocm/internal/ai"
	"ocm/internal/api"
	"ocm/internal/dashboard"
	"ocm/internal/model"
	"ocm/internal/pipeline"
	"ocm/internal/settings"
	"ocm/internal/storage"
)

func main() {
	log.SetFlags(0)
	_ = godotenv.Load()

	var (
		repoPath   = flag.String("repo", ".", "Path to repo/workspace to analyze")
		dbPath     = flag.String("db", "ocm.sqlite", "SQLite DB file path")
		host       = flag.String("host", "127.0.0.1", "HTTP server host")
		port       = flag.Int("port", 8080, "HTTP server port")
		serviceKey = flag.String("service-key", "dir", "Service identity strategy: dir|manifest")
		cvWindow   = flag.Int("cv-window", 30, "Change Volatility lookback window in days")
		printJSON  = flag.Bool("print", false, "Print last run results as JSON")
		aiProvider = flag.String("ai", "off", "AI provider seed for first run: off|openrouter (afterwards set in Settings)")
		aiModel    = flag.String("ai-model", "", "Default model seed for first run (afterwards set in Settings)")
	)

	flag.Parse()

	absRepo, err := filepath.Abs(*repoPath)
	if err != nil {
		log.Fatal(err)
	}

	db, err := sql.Open("sqlite", *dbPath)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	st, err := storage.New(db)
	if err != nil {
		log.Fatal(err)
	}
	if err := st.Migrate(context.Background()); err != nil {
		log.Fatal(err)
	}

	settingsStore, err := settings.NewStore(db)
	if err != nil {
		log.Fatal(err)
	}
	if err := settingsStore.Migrate(context.Background()); err != nil {
		log.Fatal(err)
	}
	// CLI flags establish the first-run defaults. Once settings exist they are
	// the source of truth, so the dashboard can change them without a restart.
	if err := settingsStore.Seed(context.Background(), settingsFromFlags(*aiProvider, *aiModel, *serviceKey, *cvWindow)); err != nil {
		log.Fatal(err)
	}

	// Serialize recomputations so the UI can't trigger overlapping runs.
	var recomputeMu = make(chan struct{}, 1)
	recomputeMu <- struct{}{}

	// The pipeline is rebuilt per run so analysis settings saved in the UI take
	// effect on the next refresh.
	runPipeline := func(ctx context.Context) (model.AnalysisResult, error) {
		cfg, err := settingsStore.Get(ctx)
		if err != nil {
			return model.AnalysisResult{}, err
		}
		return pipeline.New(pipeline.Options{
			RepoPath:           absRepo,
			ServiceKeyStrategy: cfg.Analysis.ServiceKeyStrategy,
			CVWindow:           cfg.Analysis.CVWindow(),
			Now:                time.Now,
			Logger:             log.New(os.Stderr, "", 0),
		}).Run(ctx)
	}

	recompute := func(ctx context.Context) (model.AnalysisResult, error) {
		<-recomputeMu
		defer func() { recomputeMu <- struct{}{} }()

		res, err := runPipeline(ctx)
		if err != nil {
			return model.AnalysisResult{}, err
		}
		if err := st.SaveRun(ctx, storage.SaveRunInput{RunAt: res.RunAt, Services: res.Services}); err != nil {
			return model.AnalysisResult{}, err
		}
		return res, nil
	}

	res, err := recompute(context.Background())
	if err != nil {
		log.Fatal(err)
	}

	if *printJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(res)
	}

	addr := net.JoinHostPort(*host, fmt.Sprintf("%d", *port))

	// The API key is environment-only and never persisted or served back.
	apiKey := func() string { return strings.TrimSpace(os.Getenv("OPENROUTER_API_KEY")) }

	// A shared transport across per-request providers; the timeout is applied
	// per client so a settings change takes effect on the next request.
	aiTransport := http.DefaultTransport

	aiFactory := func(cfg settings.AI, modelName string) (ai.Provider, error) {
		key := apiKey()
		if key == "" {
			return nil, ai.ErrNoAPIKey
		}
		temperature := cfg.Temperature
		return ai.NewOpenRouterProvider(ai.OpenRouterConfig{
			APIKey:      key,
			Model:       modelName,
			BaseURL:     cfg.BaseURL,
			Temperature: &temperature,
			HTTPClient:  &http.Client{Timeout: cfg.Timeout(), Transport: aiTransport},
		})
	}

	listModels := func(ctx context.Context, cfg settings.AI) ([]ai.ModelInfo, error) {
		return ai.ListOpenRouterModels(ctx, cfg.BaseURL, apiKey(), &http.Client{Timeout: 15 * time.Second, Transport: aiTransport})
	}

	apiHandler := api.New(api.Dependencies{
		Store:        st,
		Settings:     settingsStore,
		AIFactory:    aiFactory,
		AIKeyPresent: func() bool { return apiKey() != "" },
		ListModels:   listModels,
		Now:          time.Now,
		Recompute:    recompute,
	})
	uiHandler := dashboard.New()

	mux := http.NewServeMux()
	mux.Handle("/api/", http.StripPrefix("/api", apiHandler))
	mux.Handle("/", uiHandler)

	srv := &http.Server{
		Addr:              addr,
		Handler:           withCORS(mux),
		ReadHeaderTimeout: 5 * time.Second,
	}

	log.Printf("ocm: analyzed %d services from %s", len(res.Services), absRepo)
	log.Printf("ocm: db=%s", *dbPath)
	if cfg, err := settingsStore.Get(context.Background()); err == nil {
		if cfg.AI.Enabled() && apiKey() == "" {
			log.Printf("ocm: warning: AI is enabled in settings but OPENROUTER_API_KEY is not set")
		}
		log.Printf("ocm: ai=%s model=%s (change in Settings)", cfg.AI.Provider, cfg.AI.DefaultModel)
	}
	log.Printf("ocm: http://%s", addr)

	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

// settingsFromFlags builds the first-run settings document from CLI flags,
// leaving everything else at its default.
func settingsFromFlags(aiProvider, aiModel, serviceKey string, cvWindowDays int) settings.Settings {
	out := settings.Defaults()
	if p := strings.ToLower(strings.TrimSpace(aiProvider)); p != "" {
		out.AI.Provider = p
	}
	if m := strings.TrimSpace(aiModel); m != "" {
		out.AI.DefaultModel = m
	}
	if k := strings.TrimSpace(serviceKey); k != "" {
		out.Analysis.ServiceKeyStrategy = k
	}
	if cvWindowDays > 0 {
		out.Analysis.CVWindowDays = cvWindowDays
	}
	return out
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET,POST,OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if strings.EqualFold(r.Method, http.MethodOptions) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
