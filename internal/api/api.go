package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"ocm/internal/ai"
	"ocm/internal/model"
	"ocm/internal/settings"
	"ocm/internal/storage"
)

// featureInfo describes one AI-backed feature and the model currently serving
// it, so the settings UI can render selectors without hardcoding the list.
type featureInfo struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Model    string `json:"model"`
	Override bool   `json:"override"`
}

// settingsPayload wraps the settings document with read-only context the UI
// needs: whether credentials exist, and what each feature resolves to.
func settingsPayload(dep Dependencies, cfg settings.Settings) map[string]any {
	features := make([]featureInfo, 0, len(settings.Features))
	for _, f := range settings.Features {
		_, override := cfg.AI.FeatureModels[f]
		features = append(features, featureInfo{
			Key:      f,
			Label:    settings.FeatureLabels[f],
			Model:    cfg.AI.ModelFor(f),
			Override: override,
		})
	}
	keyPresent := false
	if dep.AIKeyPresent != nil {
		keyPresent = dep.AIKeyPresent()
	}
	return map[string]any{
		"settings": cfg,
		"meta": map[string]any{
			"apiKeyPresent": keyPresent,
			"apiKeySource":  "OPENROUTER_API_KEY environment variable",
			"features":      features,
			"providers":     []string{settings.ProviderOff, settings.ProviderOpenRouter},
			"defaults":      settings.Defaults(),
		},
	}
}

type Dependencies struct {
	Store *storage.Store
	// AI is a fixed provider used when Settings is nil. Settings takes
	// precedence: with a settings store configured, providers are built per
	// request so model changes apply without a restart.
	AI ai.Provider
	// AIModel identifies the configured model name used for cache keys and UI metadata.
	AIModel string
	// Settings, when provided, is the source of truth for AI, analysis, and
	// detection configuration.
	Settings *settings.Store
	// AIFactory builds a provider for a resolved model. Required for AI to be
	// usable when Settings is set. It returns ai.ErrNoAPIKey when credentials
	// are absent.
	AIFactory func(cfg settings.AI, model string) (ai.Provider, error)
	// AIKeyPresent reports whether provider credentials are available. The key
	// itself is never exposed through the API.
	AIKeyPresent func() bool
	// ListModels returns the provider's model catalog for the settings UI.
	ListModels func(ctx context.Context, cfg settings.AI) ([]ai.ModelInfo, error)
	// Now is used for deterministic timestamps in generated insight records.
	Now func() time.Time
	// Recompute, when provided, runs a fresh analysis and persists it.
	// The dashboard uses this for an on-demand "refresh results" action.
	Recompute func(ctx context.Context) (model.AnalysisResult, error)
}

// resolvedAI is the provider and model that should serve one insight request.
type resolvedAI struct {
	Provider ai.Provider
	Model    string
	// Reason explains why Provider is nil, for display in the UI.
	Reason string
}

// resolveAI picks the provider and model for a feature. With a settings store
// it honours the per-feature model override and builds a provider on the spot;
// without one it falls back to the fixed provider wired into Dependencies.
func resolveAI(ctx context.Context, dep Dependencies, feature string) (resolvedAI, error) {
	if dep.Settings == nil {
		if dep.AI == nil {
			return resolvedAI{Reason: "AI insight generation is disabled. Start OCM with --ai=openrouter to enable it."}, nil
		}
		modelName := strings.TrimSpace(dep.AIModel)
		if modelName == "" {
			modelName = "openrouter"
		}
		return resolvedAI{Provider: dep.AI, Model: modelName}, nil
	}

	cfg, err := dep.Settings.Get(ctx)
	if err != nil {
		return resolvedAI{}, err
	}
	if !cfg.AI.Enabled() {
		return resolvedAI{Reason: "AI insight generation is turned off. Enable it in Settings → AI."}, nil
	}
	modelName := cfg.AI.ModelFor(feature)
	if dep.AIFactory == nil {
		return resolvedAI{Reason: "AI is enabled in settings but no provider factory is configured."}, nil
	}
	provider, err := dep.AIFactory(cfg.AI, modelName)
	if err != nil {
		if errors.Is(err, ai.ErrNoAPIKey) {
			return resolvedAI{Model: modelName, Reason: "OPENROUTER_API_KEY is not set. Add it to the environment and restart OCM."}, nil
		}
		return resolvedAI{}, err
	}
	return resolvedAI{Provider: provider, Model: modelName}, nil
}

type trendAlert struct {
	ServiceID int64   `json:"serviceId"`
	Name      string  `json:"name"`
	Metric    string  `json:"metric"`    // currently only OCM
	Direction string  `json:"direction"` // high|low
	Z         float64 `json:"z"`
	Latest    float64 `json:"latest"`
	Baseline  float64 `json:"baseline"`
	Count     int     `json:"count"` // points used in baseline
}

type ruleSummary struct {
	Headline string   `json:"headline"`
	Bullets  []string `json:"bullets"`
}

type insightResponse struct {
	ServiceID       int64               `json:"serviceId"`
	Kind            string              `json:"kind"`
	Enabled         bool                `json:"enabled"`
	Cached          bool                `json:"cached"`
	Status          string              `json:"status"`
	Message         string              `json:"message,omitempty"`
	Model           string              `json:"model,omitempty"`
	PromptVersion   string              `json:"promptVersion,omitempty"`
	RunAt           *time.Time          `json:"runAt,omitempty"`
	CreatedAt       *time.Time          `json:"createdAt,omitempty"`
	Explanation     *ai.ExplainOutput   `json:"explanation,omitempty"`
	Recommendations *ai.RecommendOutput `json:"recommendations,omitempty"`
}

func New(dep Dependencies) http.Handler {
	if dep.Now == nil {
		dep.Now = time.Now
	}
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		_ = r
		writeJSON(w, http.StatusOK, map[string]string{"ok": "true"})
	})

	mux.HandleFunc("POST /recompute", func(w http.ResponseWriter, r *http.Request) {
		if dep.Recompute == nil {
			writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "recompute not enabled"})
			return
		}
		res, err := dep.Recompute(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":           true,
			"runAt":        res.RunAt,
			"serviceCount": len(res.Services),
			"warnings":     res.Warnings,
		})
	})

	mux.HandleFunc("GET /settings", func(w http.ResponseWriter, r *http.Request) {
		if dep.Settings == nil {
			writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "settings are not enabled"})
			return
		}
		cfg, err := dep.Settings.Get(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, settingsPayload(dep, cfg))
	})

	mux.HandleFunc("PUT /settings", func(w http.ResponseWriter, r *http.Request) {
		if dep.Settings == nil {
			writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "settings are not enabled"})
			return
		}
		// Start from the stored document so a partial body only changes what it
		// names, and unknown fields are rejected rather than silently dropped.
		cfg, err := dep.Settings.Get(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&cfg); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid settings body: " + err.Error()})
			return
		}
		saved, err := dep.Settings.Save(r.Context(), cfg)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, settingsPayload(dep, saved))
	})

	mux.HandleFunc("GET /settings/defaults", func(w http.ResponseWriter, r *http.Request) {
		_ = r
		writeJSON(w, http.StatusOK, settings.Defaults())
	})

	mux.HandleFunc("GET /settings/models", func(w http.ResponseWriter, r *http.Request) {
		if dep.Settings == nil || dep.ListModels == nil {
			writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "model catalog is not available"})
			return
		}
		cfg, err := dep.Settings.Get(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		models, err := dep.ListModels(r.Context(), cfg.AI)
		if err != nil {
			// A catalog fetch failure must not block the settings page; the UI
			// falls back to free-text model entry.
			writeJSON(w, http.StatusOK, map[string]any{
				"models":  []ai.ModelInfo{},
				"warning": err.Error(),
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"models": models})
	})

	mux.HandleFunc("GET /services", func(w http.ResponseWriter, r *http.Request) {
		svcs, err := dep.Store.ListServices(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, svcs)
	})

	mux.HandleFunc("GET /overview", func(w http.ResponseWriter, r *http.Request) {
		svcs, err := dep.Store.ListServices(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}

		detection := settings.Defaults().Detection
		if dep.Settings != nil {
			cfg, err := dep.Settings.Get(r.Context())
			if err != nil {
				writeError(w, http.StatusInternalServerError, err)
				return
			}
			detection = cfg.Detection
		}

		// Per-metric aggregates.
		type metricAgg struct {
			Sum   float64  `json:"sum"`
			Count int      `json:"count"`
			Avg   *float64 `json:"avg"`
		}
		metricAggs := map[string]*metricAgg{}
		for _, mt := range model.AllMetrics {
			metricAggs[string(mt)] = &metricAgg{}
		}

		ocmSum := 0.0
		ocmCount := 0

		// Per-service latest values for the service breakdown table.
		type svcSummary struct {
			ID      int64              `json:"id"`
			Name    string             `json:"name"`
			Metrics map[string]float64 `json:"metrics"`
			OCM     *float64           `json:"ocm"`
			// Percentiles are 0..100 (inclusive) computed across the latest-run cohort.
			Percentiles map[string]*int `json:"percentiles,omitempty"`
			// Outliers flags robust cohort anomalies for the latest values.
			// Z is a robust z-score (median+MAD when possible, otherwise a fallback).
			Outliers []outlier `json:"outliers,omitempty"`
			// SimilarServices are nearest neighbors by normalized metric vector.
			SimilarServices []neighbor `json:"similarServices,omitempty"`
		}
		var svcSummaries []svcSummary

		// Keep latest values around so we can compute percentiles and movers.
		latestMetricByService := map[int64]map[string]float64{}
		latestScoreByService := map[int64]float64{}
		hasScoreByService := map[int64]bool{}
		// Per-service deltas between last two points.
		deltaScoreByService := map[int64]float64{}
		hasDeltaScoreByService := map[int64]bool{}

		for _, s := range svcs {
			ss := svcSummary{ID: s.ID, Name: s.Name, Metrics: map[string]float64{}}
			latestMetricByService[s.ID] = map[string]float64{}

			for _, mt := range model.AllMetrics {
				series, err := dep.Store.GetMetricSeries(r.Context(), s.ID, mt)
				if err != nil {
					writeError(w, http.StatusInternalServerError, err)
					return
				}
				if len(series) > 0 {
					v := series[len(series)-1].Value
					agg := metricAggs[string(mt)]
					agg.Sum += v
					agg.Count++
					ss.Metrics[string(mt)] = v
					latestMetricByService[s.ID][string(mt)] = v
				}
			}

			scores, err := dep.Store.GetScoreSeries(r.Context(), s.ID)
			if err != nil {
				writeError(w, http.StatusInternalServerError, err)
				return
			}
			if len(scores) > 0 {
				v := scores[len(scores)-1].Score
				ocmSum += v
				ocmCount++
				ss.OCM = &v
				latestScoreByService[s.ID] = v
				hasScoreByService[s.ID] = true
				if len(scores) >= 2 {
					prev := scores[len(scores)-2].Score
					deltaScoreByService[s.ID] = v - prev
					hasDeltaScoreByService[s.ID] = true
				}
			}
			svcSummaries = append(svcSummaries, ss)
		}

		// Compute percentiles (latest run cohort) for each metric and OCM.
		metricPercentileByService := map[int64]map[string]int{}
		normMetricByService := map[int64]map[string]float64{}
		for _, mt := range model.AllMetrics {
			key := string(mt)
			vals := make([]struct {
				id  int64
				val float64
			}, 0, len(svcs))
			for _, s := range svcs {
				v, ok := latestMetricByService[s.ID][key]
				if !ok {
					continue
				}
				vals = append(vals, struct {
					id  int64
					val float64
				}{id: s.ID, val: v})
			}
			sort.Slice(vals, func(i, j int) bool { return vals[i].val < vals[j].val })
			minV, maxV := minMaxSorted(vals)
			for i, x := range vals {
				if metricPercentileByService[x.id] == nil {
					metricPercentileByService[x.id] = map[string]int{}
				}
				metricPercentileByService[x.id][key] = percentileRank(i, len(vals))
				if normMetricByService[x.id] == nil {
					normMetricByService[x.id] = map[string]float64{}
				}
				normMetricByService[x.id][key] = minMaxNormalize(x.val, minV, maxV)
			}
		}
		ocmPercentileByService := map[int64]int{}
		ocmVals := make([]struct {
			id  int64
			val float64
		}, 0, len(svcs))
		{
			for _, s := range svcs {
				if !hasScoreByService[s.ID] {
					continue
				}
				ocmVals = append(ocmVals, struct {
					id  int64
					val float64
				}{id: s.ID, val: latestScoreByService[s.ID]})
			}
			sort.Slice(ocmVals, func(i, j int) bool { return ocmVals[i].val < ocmVals[j].val })
			for i, x := range ocmVals {
				ocmPercentileByService[x.id] = percentileRank(i, len(ocmVals))
			}
		}

		// Cross-sectional outliers (cohort anomaly flags) for metrics + OCM.
		outliersByService := map[int64][]outlier{}
		for _, mt := range model.AllMetrics {
			key := string(mt)
			vals := make([]float64, 0, len(svcs))
			byID := map[int64]float64{}
			for _, s := range svcs {
				v, ok := latestMetricByService[s.ID][key]
				if !ok {
					continue
				}
				vals = append(vals, v)
				byID[s.ID] = v
			}
			sort.Float64s(vals)
			if len(vals) < 3 {
				continue
			}
			med := medianSorted(vals)
			mad := madSorted(vals, med)
			meanAbsDev := meanAbsDevFromMedian(vals, med)
			for id, v := range byID {
				z := robustZ(v, med, mad, meanAbsDev)
				if math.IsNaN(z) || math.IsInf(z, 0) {
					continue
				}
				if math.Abs(z) < detection.OutlierZ {
					continue
				}
				dir := "high"
				if z < 0 {
					dir = "low"
				}
				outliersByService[id] = append(outliersByService[id], outlier{Metric: key, Direction: dir, Z: z, Value: v})
			}
		}
		{
			vals := make([]float64, 0, len(ocmVals))
			byID := map[int64]float64{}
			for _, x := range ocmVals {
				vals = append(vals, x.val)
				byID[x.id] = x.val
			}
			sort.Float64s(vals)
			if len(vals) >= 3 {
				med := medianSorted(vals)
				mad := madSorted(vals, med)
				meanAbsDev := meanAbsDevFromMedian(vals, med)
				for id, v := range byID {
					z := robustZ(v, med, mad, meanAbsDev)
					if math.IsNaN(z) || math.IsInf(z, 0) {
						continue
					}
					if math.Abs(z) < 3.5 {
						continue
					}
					dir := "high"
					if z < 0 {
						dir = "low"
					}
					outliersByService[id] = append(outliersByService[id], outlier{Metric: "OCM", Direction: dir, Z: z, Value: v})
				}
			}
		}
		for id := range outliersByService {
			sort.Slice(outliersByService[id], func(i, j int) bool {
				return math.Abs(outliersByService[id][i].Z) > math.Abs(outliersByService[id][j].Z)
			})
			if len(outliersByService[id]) > 3 {
				outliersByService[id] = outliersByService[id][:3]
			}
		}

		// Similar services (nearest neighbors by normalized metric vector).
		neighborsByService := map[int64][]neighbor{}
		if len(svcs) >= 2 {
			// Guardrail: avoid quadratic work if cohort is huge.
			if len(svcs) > 1500 {
				// Skip; callers can still use percentiles/movers/outliers.
			} else {
				const k = 5
				for _, a := range svcs {
					best := make([]neighbor, 0, k)
					for _, b := range svcs {
						if a.ID == b.ID {
							continue
						}
						d2 := 0.0
						for _, mt := range model.AllMetrics {
							key := string(mt)
							va := normMetricByService[a.ID][key]
							vb := normMetricByService[b.ID][key]
							d := va - vb
							d2 += d * d
						}
						dist := math.Sqrt(d2 / float64(len(model.AllMetrics)))
						if math.IsNaN(dist) || math.IsInf(dist, 0) {
							continue
						}
						n := neighbor{ServiceID: b.ID, Name: b.Name, Distance: dist}
						n.Diffs = topMetricDiffs(normMetricByService[a.ID], normMetricByService[b.ID])
						best = append(best, n)
					}
					sort.Slice(best, func(i, j int) bool { return best[i].Distance < best[j].Distance })
					if len(best) > k {
						best = best[:k]
					}
					neighborsByService[a.ID] = best
				}
			}
		}

		for i := range svcSummaries {
			id := svcSummaries[i].ID
			p := map[string]*int{}
			if mp, ok := metricPercentileByService[id]; ok {
				for _, mt := range model.AllMetrics {
					key := string(mt)
					if v, ok := mp[key]; ok {
						vv := v
						p[key] = &vv
					}
				}
			}
			if v, ok := ocmPercentileByService[id]; ok {
				vv := v
				p["OCM"] = &vv
			}
			if len(p) > 0 {
				svcSummaries[i].Percentiles = p
			}
			if outs, ok := outliersByService[id]; ok && len(outs) > 0 {
				svcSummaries[i].Outliers = outs
			}
			if neigh, ok := neighborsByService[id]; ok && len(neigh) > 0 {
				svcSummaries[i].SimilarServices = neigh
			}
		}

		// Biggest movers (OCM delta between the last two points).
		type mover struct {
			ServiceID int64   `json:"serviceId"`
			Name      string  `json:"name"`
			DeltaOCM  float64 `json:"deltaOCM"`
			PrevOCM   float64 `json:"prevOCM"`
			NextOCM   float64 `json:"nextOCM"`
		}
		movers := make([]mover, 0, len(svcs))
		for _, s := range svcs {
			if !hasDeltaScoreByService[s.ID] {
				continue
			}
			next := latestScoreByService[s.ID]
			delta := deltaScoreByService[s.ID]
			prev := next - delta
			if math.IsNaN(delta) || math.IsInf(delta, 0) {
				continue
			}
			movers = append(movers, mover{ServiceID: s.ID, Name: s.Name, DeltaOCM: delta, PrevOCM: prev, NextOCM: next})
		}
		sort.Slice(movers, func(i, j int) bool { return math.Abs(movers[i].DeltaOCM) > math.Abs(movers[j].DeltaOCM) })
		if len(movers) > detection.MoversLimit {
			movers = movers[:detection.MoversLimit]
		}

		// Trend anomalies: per-service OCM alerting vs its own history.
		// Rolling baseline over the last K points excluding the latest.
		// Use robust z-score (median+MAD, with fallback) and require at least
		// TrendMinPoints total points including the latest.
		var (
			baselineK  = detection.TrendBaselineK
			minPoints  = detection.TrendMinPoints
			zThreshold = detection.TrendZ
		)
		var alerts []trendAlert
		for _, s := range svcs {
			series, err := dep.Store.GetScoreTail(r.Context(), s.ID, baselineK+1)
			if err != nil {
				writeError(w, http.StatusInternalServerError, err)
				return
			}
			if len(series) < minPoints {
				continue
			}
			latest := series[len(series)-1].Score
			baselinePts := series[:len(series)-1]
			vals := make([]float64, 0, len(baselinePts))
			for _, pt := range baselinePts {
				vals = append(vals, pt.Score)
			}
			sort.Float64s(vals)
			med := medianSorted(vals)
			mad := madSorted(vals, med)
			meanAbsDev := meanAbsDevFromMedian(vals, med)
			z := robustZ(latest, med, mad, meanAbsDev)
			if math.IsNaN(z) || math.IsInf(z, 0) {
				continue
			}
			if math.Abs(z) < zThreshold {
				continue
			}
			dir := "high"
			if z < 0 {
				dir = "low"
			}
			alerts = append(alerts, trendAlert{
				ServiceID: s.ID,
				Name:      s.Name,
				Metric:    "OCM",
				Direction: dir,
				Z:         z,
				Latest:    latest,
				Baseline:  med,
				Count:     len(vals),
			})
		}
		sort.Slice(alerts, func(i, j int) bool { return math.Abs(alerts[i].Z) > math.Abs(alerts[j].Z) })
		if len(alerts) > detection.AlertsLimit {
			alerts = alerts[:detection.AlertsLimit]
		}

		// Rule-based summary: deterministic narrative for each service.
		// Driven by top normalized contributors (weights) + percentile labels.
		summaryByService := map[int64]ruleSummary{}
		for _, s := range svcs {
			// Need normalized cohort values and percentiles already computed above.
			if normMetricByService[s.ID] == nil {
				continue
			}
			// Compute contributions by metric.
			type contrib struct {
				Metric string
				Score  float64
				Norm   float64
				Pct    *int
			}
			var cs []contrib
			for _, mt := range model.AllMetrics {
				k := string(mt)
				n := normMetricByService[s.ID][k]
				sc := model.DefaultWeights[mt] * n
				if sc <= 1e-9 {
					continue
				}
				var pct *int
				if metricPercentileByService[s.ID] != nil {
					if v, ok := metricPercentileByService[s.ID][k]; ok {
						vv := v
						pct = &vv
					}
				}
				cs = append(cs, contrib{Metric: k, Score: sc, Norm: n, Pct: pct})
			}
			sort.Slice(cs, func(i, j int) bool { return cs[i].Score > cs[j].Score })
			if len(cs) == 0 {
				continue
			}
			if len(cs) > 3 {
				cs = cs[:3]
			}

			head := "Primary drivers: " + cs[0].Metric
			if len(cs) >= 2 {
				head += ", " + cs[1].Metric
			}
			var bullets []string
			for _, c := range cs {
				pctLabel := ""
				if c.Pct != nil {
					pctLabel = fmt.Sprintf(" (p%d)", *c.Pct)
				}
				switch c.Metric {
				case "FE":
					bullets = append(bullets, fmt.Sprintf("FE%s is a top contributor; service appears externally exposed or integrated (norm=%.2f).", pctLabel, clamp01(c.Norm)))
				case "CDR":
					bullets = append(bullets, fmt.Sprintf("CDR%s is elevated; environment-specific overrides may increase drift risk (norm=%.2f).", pctLabel, clamp01(c.Norm)))
				case "CV":
					bullets = append(bullets, fmt.Sprintf("CV%s is high; configuration changes frequently within the lookback window (norm=%.2f).", pctLabel, clamp01(c.Norm)))
				case "DD":
					bullets = append(bullets, fmt.Sprintf("DD%s is a major driver; long dependency chains can increase blast radius (norm=%.2f).", pctLabel, clamp01(c.Norm)))
				case "DB":
					bullets = append(bullets, fmt.Sprintf("DB%s is notable; many direct dependencies amplify coordination overhead (norm=%.2f).", pctLabel, clamp01(c.Norm)))
				case "CSA":
					bullets = append(bullets, fmt.Sprintf("CSA%s is substantial; many configuration knobs increase operational surface area (norm=%.2f).", pctLabel, clamp01(c.Norm)))
				}
			}
			// Clamp bullets length.
			if len(bullets) > 3 {
				bullets = bullets[:3]
			}
			summaryByService[s.ID] = ruleSummary{Headline: head, Bullets: bullets}
		}

		// Compute averages.
		for _, agg := range metricAggs {
			if agg.Count > 0 {
				v := agg.Sum / float64(agg.Count)
				agg.Avg = &v
			}
		}
		var ocmAvg *float64
		if ocmCount > 0 {
			v := ocmSum / float64(ocmCount)
			ocmAvg = &v
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"serviceCount":    len(svcs),
			"servicesWithOCM": ocmCount,
			"ocmSum":          ocmSum,
			"ocmAvg":          ocmAvg,
			"metrics":         metricAggs,
			"services":        svcSummaries,
			"biggestMovers":   movers,
			"trendAlerts":     alerts,
			"ruleSummaries":   summaryByService,
		})
	})

	mux.HandleFunc("/services/", func(w http.ResponseWriter, r *http.Request) {
		// /services/{id}/metrics/{metricType}
		// /services/{id}/metrics/{metricType}/evidence
		// /services/{id}/scores
		// /services/{id}/insights
		// /services/{id}/insights:generate
		path := strings.TrimPrefix(r.URL.Path, "/services/")
		parts := strings.Split(strings.Trim(path, "/"), "/")
		if len(parts) < 2 {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
			return
		}
		id, err := strconv.ParseInt(parts[0], 10, 64)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid service id"})
			return
		}
		switch parts[1] {
		case "scores":
			if r.Method != http.MethodGet {
				writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
				return
			}
			series, err := dep.Store.GetScoreSeries(r.Context(), id)
			if err != nil {
				writeError(w, http.StatusInternalServerError, err)
				return
			}
			writeJSON(w, http.StatusOK, series)
			return
		case "metrics":
			if r.Method != http.MethodGet {
				writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
				return
			}
			if len(parts) == 3 {
				mt := model.MetricType(parts[2])
				series, err := dep.Store.GetMetricSeries(r.Context(), id, mt)
				if err != nil {
					writeError(w, http.StatusInternalServerError, err)
					return
				}
				writeJSON(w, http.StatusOK, series)
				return
			}
			if len(parts) == 4 && parts[3] == "evidence" {
				mt := model.MetricType(parts[2])
				evs, err := dep.Store.ListEvidenceLatest(r.Context(), id, mt)
				if err != nil {
					writeError(w, http.StatusInternalServerError, err)
					return
				}
				writeJSON(w, http.StatusOK, evs)
				return
			}
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "expected /services/{id}/metrics/{type} or /services/{id}/metrics/{type}/evidence"})
			return
		case "insights":
			if r.Method != http.MethodGet || len(parts) != 2 {
				writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
				return
			}
			resp, err := getInsight(r.Context(), dep, id, r.URL.Query().Get("kind"))
			if err != nil {
				writeInsightError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, resp)
			return
		case "insights:generate":
			if r.Method != http.MethodPost || len(parts) != 2 {
				writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
				return
			}
			resp, status, err := generateInsight(r.Context(), dep, id, r.URL.Query().Get("kind"))
			if err != nil {
				writeInsightErrorWithStatus(w, status, err)
				return
			}
			writeJSON(w, status, resp)
			return
		default:
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
			return
		}
	})

	return mux
}

func getInsight(ctx context.Context, dep Dependencies, serviceID int64, kind string) (insightResponse, error) {
	kind, err := normalizeInsightKind(kind)
	if err != nil {
		return insightResponse{}, err
	}
	if _, err := dep.Store.GetService(ctx, serviceID); err != nil {
		return insightResponse{}, err
	}

	res, err := resolveAI(ctx, dep, kind)
	if err != nil {
		return insightResponse{}, err
	}

	resp := insightResponse{
		ServiceID: serviceID,
		Kind:      kind,
		Enabled:   res.Provider != nil,
		Status:    "empty",
	}

	score, ok, err := dep.Store.GetLatestScore(ctx, serviceID)
	if err != nil {
		return insightResponse{}, err
	}
	if ok {
		runAt := score.Timestamp
		resp.RunAt = &runAt
	}
	if res.Provider == nil {
		resp.Status = "disabled"
		resp.Message = res.Reason
		return resp, nil
	}
	if !ok {
		resp.Message = "No analysis run is available for this service yet."
		return resp, nil
	}

	// Look up the cache for the model this feature is currently pointed at, so
	// switching a feature's model surfaces that model's insight rather than
	// whichever one happened to run last.
	rec, err := dep.Store.GetAIInsightForModel(ctx, serviceID, score.Timestamp, kind, res.Model)
	if err != nil {
		return insightResponse{}, err
	}
	if rec == nil {
		resp.Message = "No cached AI insight yet for " + res.Model + "."
		resp.Model = res.Model
		resp.PromptVersion = promptVersionForKind(kind)
		return resp, nil
	}
	return responseFromRecord(rec)
}

func generateInsight(ctx context.Context, dep Dependencies, serviceID int64, kind string) (insightResponse, int, error) {
	kind, err := normalizeInsightKind(kind)
	if err != nil {
		return insightResponse{}, http.StatusBadRequest, err
	}
	res, err := resolveAI(ctx, dep, kind)
	if err != nil {
		return insightResponse{}, http.StatusInternalServerError, err
	}
	if res.Provider == nil {
		if res.Reason != "" {
			return insightResponse{}, http.StatusNotImplemented, fmt.Errorf("%s", res.Reason)
		}
		return insightResponse{}, http.StatusNotImplemented, ai.ErrDisabled
	}
	modelName := res.Model

	input, err := buildInsightInput(ctx, dep, serviceID)
	if err != nil {
		return insightResponse{}, insightHTTPStatus(err), err
	}
	inputHash, err := ai.InputHash(input)
	if err != nil {
		return insightResponse{}, http.StatusInternalServerError, err
	}

	exact, err := dep.Store.GetAIInsightByFingerprint(ctx, serviceID, input.RunAt, kind, modelName, promptVersionForKind(kind), inputHash)
	if err != nil {
		return insightResponse{}, http.StatusInternalServerError, err
	}
	if exact != nil {
		resp, err := responseFromRecord(exact)
		if err != nil {
			return insightResponse{}, http.StatusInternalServerError, err
		}
		resp.Cached = true
		return resp, http.StatusOK, nil
	}

	outputJSON, err := generateInsightJSON(ctx, res.Provider, kind, input)
	if err != nil {
		return insightResponse{}, http.StatusBadGateway, err
	}
	record := storage.AIInsightRecord{
		ServiceID:     serviceID,
		RunTimestamp:  input.RunAt,
		Kind:          kind,
		Model:         modelName,
		PromptVersion: promptVersionForKind(kind),
		InputHash:     inputHash,
		OutputJSON:    outputJSON,
		CreatedAt:     dep.Now().UTC(),
	}
	if err := dep.Store.SaveAIInsight(ctx, record); err != nil {
		return insightResponse{}, http.StatusInternalServerError, err
	}

	rec, err := dep.Store.GetAIInsightByFingerprint(ctx, serviceID, input.RunAt, kind, modelName, promptVersionForKind(kind), inputHash)
	if err != nil {
		return insightResponse{}, http.StatusInternalServerError, err
	}
	if rec == nil {
		rec = &record
	}
	resp, err := responseFromRecord(rec)
	if err != nil {
		return insightResponse{}, http.StatusInternalServerError, err
	}
	resp.Cached = false
	return resp, http.StatusCreated, nil
}

func buildInsightInput(ctx context.Context, dep Dependencies, serviceID int64) (ai.ExplainInput, error) {
	svc, err := dep.Store.GetService(ctx, serviceID)
	if err != nil {
		return ai.ExplainInput{}, err
	}
	score, ok, err := dep.Store.GetLatestScore(ctx, serviceID)
	if err != nil {
		return ai.ExplainInput{}, err
	}
	if !ok {
		return ai.ExplainInput{}, fmt.Errorf("service %d has no score history", serviceID)
	}

	raw := map[model.MetricType]float64{}
	norm := map[model.MetricType]float64{}
	pcts := map[model.MetricType]int{}
	evByMetric := map[model.MetricType][]model.EvidenceItem{}
	for _, mt := range model.AllMetrics {
		pt, ok, err := dep.Store.GetLatestMetricValue(ctx, serviceID, mt)
		if err != nil {
			return ai.ExplainInput{}, err
		}
		if ok {
			raw[mt] = pt.Value
		}

		cohort, err := dep.Store.GetLatestMetricValues(ctx, mt)
		if err != nil {
			return ai.ExplainInput{}, err
		}
		if ok {
			minV, maxV := minMaxLatestMetricValues(cohort)
			norm[mt] = minMaxNormalize(pt.Value, minV, maxV)
			pcts[mt] = cohortPercentile(cohort, pt.Value)
		}

		evs, err := dep.Store.ListEvidenceLatest(ctx, serviceID, mt)
		if err != nil {
			return ai.ExplainInput{}, err
		}
		if len(evs) > 0 {
			evByMetric[mt] = evs
		}
	}

	return ai.BuildExplainInput(serviceID, svc.Name, score.Timestamp, score.Score, raw, norm, pcts, evByMetric), nil
}

// cohortPercentile returns the percentile rank (0..100) of value v within the
// latest-run cohort, using the count of strictly-smaller values as the rank.
func cohortPercentile(cohort []storage.LatestMetricValue, v float64) int {
	n := len(cohort)
	if n <= 1 {
		return 100
	}
	less := 0
	for _, item := range cohort {
		if item.Value < v {
			less++
		}
	}
	return percentileRank(less, n)
}

func responseFromRecord(rec *storage.AIInsightRecord) (insightResponse, error) {
	runAt := rec.RunTimestamp
	createdAt := rec.CreatedAt
	resp := insightResponse{
		ServiceID:     rec.ServiceID,
		Kind:          rec.Kind,
		Enabled:       true,
		Cached:        true,
		Status:        "ready",
		Model:         rec.Model,
		PromptVersion: rec.PromptVersion,
		RunAt:         &runAt,
		CreatedAt:     &createdAt,
	}

	switch rec.Kind {
	case "recommend":
		var out ai.RecommendOutput
		dec := json.NewDecoder(strings.NewReader(rec.OutputJSON))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&out); err != nil {
			return insightResponse{}, err
		}
		validated, err := ai.ValidateRecommendOutput(out)
		if err != nil {
			return insightResponse{}, err
		}
		resp.Recommendations = &validated
	default:
		var out ai.ExplainOutput
		dec := json.NewDecoder(strings.NewReader(rec.OutputJSON))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&out); err != nil {
			return insightResponse{}, err
		}
		validated, err := ai.ValidateExplainOutput(out)
		if err != nil {
			return insightResponse{}, err
		}
		resp.Explanation = &validated
	}

	return resp, nil
}

// generateInsightJSON calls the appropriate provider method for the insight
// kind and returns the validated output marshalled to JSON for caching.
func generateInsightJSON(ctx context.Context, provider ai.Provider, kind string, input ai.ExplainInput) (string, error) {
	switch kind {
	case "recommend":
		out, _, err := provider.GenerateRecommend(ctx, input)
		if err != nil {
			return "", err
		}
		b, err := json.Marshal(out)
		return string(b), err
	default:
		out, _, err := provider.GenerateExplain(ctx, input)
		if err != nil {
			return "", err
		}
		// Replace model-supplied driver numbers with authoritative
		// server-computed values (normalized, contribution share, percentile).
		out = ai.EnrichExplainOutput(out, input)
		b, err := json.Marshal(out)
		return string(b), err
	}
}

func normalizeInsightKind(kind string) (string, error) {
	kind = strings.TrimSpace(kind)
	if kind == "" {
		kind = "explain"
	}
	switch kind {
	case "explain", "recommend":
		return kind, nil
	default:
		return "", fmt.Errorf("unsupported insight kind %q", kind)
	}
}

func promptVersionForKind(kind string) string {
	if kind == "recommend" {
		return ai.PromptVersionRecommend
	}
	return ai.PromptVersionExplain
}

func minMaxLatestMetricValues(items []storage.LatestMetricValue) (float64, float64) {
	if len(items) == 0 {
		return 0, 0
	}
	minV, maxV := items[0].Value, items[0].Value
	for i := 1; i < len(items); i++ {
		if items[i].Value < minV {
			minV = items[i].Value
		}
		if items[i].Value > maxV {
			maxV = items[i].Value
		}
	}
	return minV, maxV
}

func insightHTTPStatus(err error) int {
	if err == nil {
		return http.StatusOK
	}
	if errors.Is(err, sql.ErrNoRows) {
		return http.StatusNotFound
	}
	if errors.Is(err, context.Canceled) {
		return 499
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "unsupported insight kind"):
		return http.StatusBadRequest
	case strings.Contains(msg, "has no score history"):
		return http.StatusNotFound
	default:
		return http.StatusInternalServerError
	}
}

func writeInsightError(w http.ResponseWriter, err error) {
	writeInsightErrorWithStatus(w, insightHTTPStatus(err), err)
}

func writeInsightErrorWithStatus(w http.ResponseWriter, status int, err error) {
	if errors.Is(err, ai.ErrDisabled) {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": err.Error()})
		return
	}
	writeError(w, status, err)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, err error) {
	if errors.Is(err, context.Canceled) {
		// Non-standard, but commonly used for client-canceled requests.
		writeJSON(w, 499, map[string]string{"error": "request canceled"})
		return
	}
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func percentileRank(index, n int) int {
	if n <= 1 {
		return 100
	}
	if index < 0 {
		index = 0
	}
	if index > n-1 {
		index = n - 1
	}
	// Map [0..n-1] -> [0..100] inclusive.
	p := int(math.Round(float64(index) * 100.0 / float64(n-1)))
	if p < 0 {
		return 0
	}
	if p > 100 {
		return 100
	}
	return p
}

type outlier struct {
	Metric    string  `json:"metric"`
	Direction string  `json:"direction"` // high|low
	Z         float64 `json:"z"`
	Value     float64 `json:"value"`
}

type metricDiff struct {
	Metric string  `json:"metric"`
	Delta  float64 `json:"delta"` // this service - neighbor (normalized)
}

type neighbor struct {
	ServiceID int64        `json:"serviceId"`
	Name      string       `json:"name"`
	Distance  float64      `json:"distance"` // 0..1-ish (avg Euclidean over normalized metrics)
	Diffs     []metricDiff `json:"diffs,omitempty"`
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func minMaxSorted(vals []struct {
	id  int64
	val float64
}) (minV, maxV float64) {
	if len(vals) == 0 {
		return 0, 0
	}
	return vals[0].val, vals[len(vals)-1].val
}

func minMaxNormalize(v, minV, maxV float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	if maxV == minV {
		return 0
	}
	n := (v - minV) / (maxV - minV)
	if n < 0 {
		return 0
	}
	if n > 1 {
		return 1
	}
	return n
}

func medianSorted(vals []float64) float64 {
	n := len(vals)
	if n == 0 {
		return 0
	}
	if n%2 == 1 {
		return vals[n/2]
	}
	return (vals[n/2-1] + vals[n/2]) / 2
}

func madSorted(vals []float64, med float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	dev := make([]float64, 0, len(vals))
	for _, v := range vals {
		d := math.Abs(v - med)
		dev = append(dev, d)
	}
	sort.Float64s(dev)
	return medianSorted(dev)
}

func meanAbsDevFromMedian(vals []float64, med float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	sum := 0.0
	for _, v := range vals {
		sum += math.Abs(v - med)
	}
	return sum / float64(len(vals))
}

func robustZ(x, med, mad, meanAbsDev float64) float64 {
	// 0.6745 makes MAD comparable to stddev for normal distributions.
	const c = 0.6745
	if mad > 0 {
		return c * (x - med) / mad
	}
	// Common case: many identical values (e.g. lots of zeros). MAD becomes 0.
	// Fall back to mean absolute deviation from median to still surface strong outliers,
	// while avoiding division-by-zero.
	if meanAbsDev > 0 {
		return c * (x - med) / meanAbsDev
	}
	return 0
}

func topMetricDiffs(a, b map[string]float64) []metricDiff {
	// Return the top 2 metric diffs by absolute delta.
	// Keys come from model.AllMetrics; missing values are treated as 0.
	diffs := make([]metricDiff, 0, 2)
	all := make([]metricDiff, 0, len(model.AllMetrics))
	for _, mt := range model.AllMetrics {
		k := string(mt)
		da := 0.0
		if a != nil {
			da = a[k]
		}
		db := 0.0
		if b != nil {
			db = b[k]
		}
		all = append(all, metricDiff{Metric: k, Delta: da - db})
	}
	sort.Slice(all, func(i, j int) bool { return math.Abs(all[i].Delta) > math.Abs(all[j].Delta) })
	for i := 0; i < minInt(2, len(all)); i++ {
		if math.Abs(all[i].Delta) < 1e-9 {
			continue
		}
		diffs = append(diffs, all[i])
	}
	return diffs
}

func clamp01(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
