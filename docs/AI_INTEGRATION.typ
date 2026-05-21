#set document(
  title: "AI Integration (OCM)",
  author: "OCM",
)

#set page(margin: 1in)
#set text(font: "Nimbus Roman", size: 11pt)
#set par(leading: 0.65em)

= AI Integration (OCM)

This document expands the AI/ML integration plan into a concrete, buildable design that fits OCM's current architecture:

- A single Go binary analyzes once per run (`pipeline.Run`) and persists to SQLite (`storage.SaveRun`).
- The HTTP API is primarily read-only JSON today (`internal/api`), with an optional `POST /api/recompute` to trigger a new analysis run.
- The dashboard is static assets served by the binary (`internal/dashboard/static`).

The goal is to add high-signal, low-drama "AI" capabilities (interpretation, triage, querying) without turning the system into an opaque black box.

== Goals

- Reduce time-to-understanding: explain why a service's score is high and what to do next.
- Prioritize: surface outliers and sudden changes.
- Keep it safe: avoid leaking secrets; support offline mode.
- Keep it cheap: cache AI outputs; do not re-call models on every page view.

== Non-Goals (Initial)

- Training a large supervised model (no labels like incidents/outages).
- Replacing the deterministic metric engine with opaque ML.
- Real-time continuous scanning (OCM is run-driven today).

== Principles

1. Evidence-first, model-second: prefer deterministic derivations where possible; use an LLM to turn already-computed facts into useful language.
2. Offline-first and privacy-by-default: do not ship raw manifests or secret material to hosted models.
3. Cache everything expensive: AI outputs are content-addressed and persisted; the UI should not re-trigger generation on every page load.
4. Strict output contracts: LLM outputs must be machine-checkable JSON (no free-form text parsing).
5. Small surface area: introduce the fewest new concepts possible (a single insights table, a small provider interface).

== What OCM Already Has (Useful AI Inputs)

Per service, per run:

- Raw metric values for CSA, DD, DB, CV, FE, CDR (`metrics` table).
- Normalized metric vector and composite score (computed in memory, composite persisted via `composite_scores`).
- Evidence items per metric (`metric_evidence` table): `component`, `key`, `value`, plus optional `source_path`, `manifest_kind`, `manifest_name`.

This is already enough to generate actionable explanations and recommendations without sending YAML.

== Feature Set (What "AI Integration" Means Here)

=== 1) Deterministic Insights (No LLM)

These are "AI-ish" features that are valuable even with `--ai=off`.

The key idea: treat OCM's 6D metric vector plus evidence as a dataset you can query. Most of the value comes from ranking, comparing, and detecting changes.

Implemented in the current codebase (summary):

- Biggest movers are exposed in `GET /api/overview` as `biggestMovers` and rendered in the dashboard repo overview.
- Percentiles are exposed per service in `GET /api/overview` as `services[].percentiles` and rendered in the dashboard.
- Cross-sectional outliers are exposed per service in `GET /api/overview` as `services[].outliers` and rendered in the dashboard service view.
- Similar services are exposed per service in `GET /api/overview` as `services[].similarServices` and rendered in the dashboard service view.
- Trend anomalies are exposed in `GET /api/overview` as `trendAlerts` (rolling robust z-score over each service's OCM history) and rendered in the dashboard repo overview.
- Rule-based summaries are exposed in `GET /api/overview` as `ruleSummaries` (map: service id -> summary) and rendered in the dashboard service view.

Implementation references (actual code):

- API: `internal/api/api.go` (`GET /overview` handler)
  - `biggestMovers`: computed from `Store.GetScoreSeries` (latest two points per service)
  - `services[].percentiles`: computed from latest metric values across cohort (0..100)
  - `services[].outliers`: robust z-score vs cohort latest values (median + MAD; threshold |z| >= 3.5)
  - `services[].similarServices`: nearest neighbors using Euclidean distance over per-metric min-max normalized latest values
  - `trendAlerts`: rolling robust z-score for latest OCM vs the prior points from `Store.GetScoreTail`
  - `ruleSummaries`: top contributors by `weight(metric) * normalized(metric)` + percentile label
- UI: `internal/dashboard/static/app.js`
  - repo view cards: Biggest Movers + Trend Alerts
  - service view cards: Deterministic Summary + Cohort Outliers + Similar Services

==== 1.1 Biggest Movers (Run-to-run Change Detection)

What it answers: "What changed since the last run, and where should I look first?"

Definition:

- For each service, compute delta of composite score between the latest two runs:
  `delta_ocm = ocm(t_now) - ocm(t_prev)`.
- Optionally compute per-metric deltas for raw values and normalized values:
  `delta_norm(m) = norm_m(t_now) - norm_m(t_prev)`.

Outputs (repo-level):

- Top N by absolute `|delta_ocm|` (big movers).
- Top N increases and decreases.
- "Driver" attribution for each mover using deterministic contributions:
  `contrib(m) = weight(m) * norm_m(t_now)`.
  Show the top 2-3 metrics with biggest `delta_contrib`.

Implementation notes:

- Use `composite_scores` and `metrics` tables; pull the last two timestamps per service.
- Handle missing history: if only one point exists, exclude from movers or mark `delta = null`.

==== 1.2 Repo Percentiles (Peer Benchmarking)

What it answers: "Is this service unusually exposed/drifty/volatile compared to peers?"

Definition (latest run cohort):

- For each metric (and OCM), compute percentile rank across services:
  `p = rank(value) / (n - 1)` (or a standard quantile estimator).

Outputs (service view):

- `pXX` labels per metric: `FE p95`, `CDR p80`, etc.
- Optional bucket labels: `top 10%`, `top 25%`, `median`, `bottom 25%`.

Implementation notes:

- Use latest values only; percentiles should be recomputed per run.
- Prefer percentiles over z-scores for interpretability.

==== 1.3 Cross-sectional Outliers (Cohort Anomaly Flags)

What it answers: "Which services are extreme outliers right now?"

Recommended robust approach:

- For each metric across services at the latest run, compute median and MAD.
- Robust z-score:
  `rz = 0.6745 * (x - median) / MAD`.

Flags:

- `abs(rz) >= 3.5` as a strong outlier (common heuristic).
- Keep per-metric caps (avoid flag floods) and show top K outliers per metric.

Why robust: metrics can be heavy-tailed (a few services dominate).

==== 1.4 Trend Anomalies (Per-service Time-series Alerts)

What it answers: "Did this service behave unusually relative to itself?"

Approach:

- For each service and metric (including OCM), compute a rolling baseline over the last K runs.
- With small sample sizes (K < 5), avoid statistical claims; just show directional change.

Two pragmatic baselines:

- Rolling mean/std: `z = (x - mean) / std` (simple, but sensitive to outliers).
- Rolling median/MAD: robust z-score as above (recommended).

Thresholds:

- `|rz| >= 3.0` alert.
- Escalate if the alert persists for 2+ consecutive runs.

Outputs:

- Overview: `alerts` list: service, metric, severity, latest value, baseline.
- Service view: badge + sparkline with highlighted anomalous points.

Implementation status (in repo):

- Exposed via `GET /api/overview` as `trendAlerts` (currently metric=`OCM` only), computed from `internal/api/api.go` using the last points from `Store.GetScoreTail`.
- Rendered in the dashboard repo view as the "Trend Alerts" card (`internal/dashboard/static/index.html` + `internal/dashboard/static/app.js`).

==== 1.5 Similar Services (Nearest Neighbors in Metric Space)

What it answers: "What other services look like this one, and why?"

Vector:

- Use the 6D normalized vector `v = [CSA, DD, DB, CV, FE, CDR]` for the latest run.

Distance:

- Cosine similarity works well when you care about shape more than magnitude.
- Euclidean distance works well when all dimensions are normalized (they are).

Explanation:

- For the top K neighbors, show per-metric absolute differences to explain closeness:
  `diff(m) = |v_self(m) - v_neighbor(m)|`.

UX:

- Service detail: "Similar services" list with 2-3 dimension highlights.

Implementation status (in repo):

- Exposed per service via `GET /api/overview` as `services[].similarServices`.
- Rendered in the dashboard service view ("Similar Services" card).

==== 1.6 Lightweight Clustering (Optional)

What it answers: "Are there natural groups of services (high FE+CDR, high CV, etc.)?"

Use clustering primarily as a UI filter, not as a truth claim.

Options:

- K-means on normalized vectors (pick small `k` like 4-6).
- Hierarchical clustering (Ward) if you want stable dendrogram-based grouping.

Stability guidance:

- Seed deterministically (fixed seed or stable initialization) so clusters do not reshuffle on every run.
- Expose cluster centroid profiles (mean vector) so the group has a human-readable shape.

==== 1.7 Simple Forecasting (Optional)

What it answers: "If nothing changes, where is this heading?"

Avoid pretending you can predict incident risk. Keep it as a smoothing / projection.

Approach:

- Exponential smoothing on OCM time series per service:
  `s_t = alpha * x_t + (1 - alpha) * s_{t-1}`.

Outputs:

- Service trend chart: show smoothed line; optionally a 1-step projection.

==== 1.8 Rule-based Summary (Deterministic Narrative)

What it answers: "Give me a 10-second understanding without calling a model."

Build a small set of templates driven by:

- Top drivers by contribution: `weight * normalized`.
- High-signal evidence components (Ingress/NodePort for FE, env_override for CDR, etc.).

Example templates:

- If `FE` is top driver and evidence includes `ingress_path`: "Externally exposed via Ingress; review routes and auth boundaries."
- If `CDR` is high with multiple `env_override` items: "Multiple environment overrides detected; drift risk across dev/staging/prod."
- If `CV` is high: "Config changes frequently; consider stabilizing release cadence or tightening change controls."

This often captures 60-80% of the explanatory value of an LLM with zero privacy/cost risk.

Implementation status (in repo):

- Exposed via `GET /api/overview` as `ruleSummaries` (map: service id -> `{headline, bullets}`) computed from top contributors `weight(metric) * normalized(metric)`.
- Rendered in the dashboard service view as the "Deterministic Summary" card.

==== Implementation Guidance

- Start computed-on-the-fly: derive these in `/api/overview` (repo-level) and `GET /api/services/{id}/...` (service-level).
- Add caching only if needed. For deterministic features, caching is usually optional.
- Keep outputs small and structured so the dashboard can render them without complex logic.

=== 2) LLM-backed Explanations ("Explain This Score")

Given:

- Latest OCM + normalized metrics.
- A curated subset of evidence items.

Generate a short, structured explanation (JSON-only contract):

```json
{
  "headline": "High exposure and drift risk",
  "drivers": [
    {"metric": "FE", "normalized": 0.92, "why": "Externally reachable via Ingress paths and hostPorts"},
    {"metric": "CDR", "normalized": 0.81, "why": "Config is overridden across multiple environments"}
  ],
  "evidence": [
    "Ingress: payments-ing (2 paths)",
    "Overrides: deployment.yaml in dev, prod"
  ],
  "confidence": "medium"
}
```

The output must be small, stable, and dashboard-friendly.

=== 3) LLM-backed Recommendations ("What Should I Do Next?")

Take the same inputs, plus a lightweight remediation playbook, and produce cards like:

```json
{
  "recommendations": [
    {
      "title": "Reduce external exposure by removing NodePort",
      "rationale": "NodePort opens ports directly; consider ClusterIP + Ingress",
      "expectedImpact": {"FE": "down", "OCM": "down"},
      "linkedEvidence": [
        {"metric": "FE", "component": "nodeport", "key": "Service/payments:30080"}
      ]
    }
  ]
}
```

Recommendations are suggestions, not auto-remediations.

=== 4) "Chat With OCM" (Natural-language Querying)

The safe architecture is: LLM generates a restricted query plan, not SQL.

Example plan:

```json
{
  "filters": [
    {"field": "normalized.FE", "op": ">=", "value": 0.8},
    {"field": "normalized.CV", "op": ">=", "value": 0.7}
  ],
  "sort": [{"field": "score", "dir": "desc"}],
  "limit": 20,
  "select": ["service.name", "score", "normalized.FE", "normalized.CV"]
}
```

The server executes the plan with allowlisted fields and parameterized SQL.

== Architecture Additions

=== A) Provider Interface

Add a narrow interface that can be implemented by:

- Hosted providers (OpenAI/Anthropic/etc).
- Local providers (Ollama, LM Studio, llama.cpp HTTP servers).
- A no-op provider (`--ai=off`).

Key constraints:

- Inputs are already redacted.
- Outputs are JSON validated against a schema.
- Timeouts and budgets are enforced server-side.

=== B) Insight Input Contract

Build a single "insight input" struct from OCM's existing data. Keep it intentionally small.

Suggested shape (conceptual):

```json
{
  "service": {"id": 12, "name": "payments"},
  "runAt": "2026-05-09T12:34:56Z",
  "metrics": {
    "raw": {"CSA": 11, "DD": 3, "DB": 7, "CV": 9, "FE": 5, "CDR": 2},
    "normalized": {"CSA": 0.3, "DD": 0.6, "DB": 0.7, "CV": 0.9, "FE": 0.92, "CDR": 0.81},
    "score": 0.72
  },
  "evidence": {
    "FE": [{"component": "ingress_path", "key": "payments-ing:/api", "value": ""}],
    "CDR": [{"component": "env_override", "key": "deployment.yaml", "value": "found in 2 envs: dev, prod"}]
  },
  "repoContext": {"repository": "local", "pathHint": "(omitted)"}
}
```

Notes:

- Do not include full `source_path` by default; it's often sensitive and not necessary for a useful explanation.
- Prefer short, user-facing evidence strings ("Ingress: name (n paths)") over raw keys.

=== C) SQLite Cache for AI Outputs

Add a table that caches AI outputs per service and run.

Schema sketch:

```sql
CREATE TABLE IF NOT EXISTS ai_insights(
  id INTEGER PRIMARY KEY,
  service_id INTEGER NOT NULL,
  run_timestamp TEXT NOT NULL,
  kind TEXT NOT NULL,
  model TEXT NOT NULL,
  prompt_version TEXT NOT NULL,
  input_hash TEXT NOT NULL,
  output_json TEXT NOT NULL,
  created_at TEXT NOT NULL,
  FOREIGN KEY(service_id) REFERENCES services(id)
);
CREATE INDEX IF NOT EXISTS idx_ai_insights_lookup
  ON ai_insights(service_id, run_timestamp, kind);
CREATE UNIQUE INDEX IF NOT EXISTS idx_ai_insights_dedupe
  ON ai_insights(service_id, run_timestamp, kind, model, prompt_version, input_hash);
```

Guidance:

- Hash the redacted input; changing redaction rules should change the hash.
- Always store `prompt_version` explicitly so you can invalidate old outputs cleanly.
- Store `output_json` only (not raw model text) to keep the UI contract stable.

=== D) API Endpoints

Minimal API surface:

- `GET /api/services/{id}/insights?kind=explain|recommend` returns cached insights for the latest run (or empty).
- `POST /api/services/{id}/insights:generate` generates (or reuses cache) for the latest run.

=== E) Optional: Re-analysis Trigger From UI

OCM traditionally analyzes once on startup. If you want a real "Refresh" button (not just refetching existing API results), add an API-triggered re-analysis job.

Recommended API shape:

- `POST /api/analyze` starts a new analysis job.
- `GET /api/analyze/{jobId}` returns `{state: queued|running|done|error, runAt, error}`.

Guardrails:

- Only allow one active job at a time (return `409` if already running).
- Run asynchronously so the HTTP request returns quickly.
- Optional: require a token if exposed beyond localhost.

== Redaction and Privacy

=== Evidence Allowlist

Only send allowlisted components.

- FE: `lb_port`, `nodeport`, `host_port`, `ingress_path`, `external_url`, `external_integration`
- CDR: `env_override`
- DD/DB: `dep_chain`, `downstream_dep`, `upstream_dep`, `direct_dep`
- CSA: `env`, `port`, `resource`, `replica`, `spec_key`
- CV: commit counts and time windows; avoid full commit messages unless explicitly enabled

=== Value Redaction Rules

Apply redaction before any LLM call:

- Remove or truncate any env var values; keep keys only.
- Remove file system prefixes in paths; prefer basenames.
- Redact common secret formats: access keys, PEM blocks, long base64 strings, JWT-like tokens.

== Cost, Latency, and UX

1. Never block the dashboard on LLM generation by default.
2. Generate on demand, then cache.
3. Enforce budgets: max services per run, max evidence items per metric, max tokens per call.
4. Use hard timeouts and cancellation via request context.

== Output Validation

Treat model output as untrusted input.

- Require JSON-only output.
- Validate against a strict schema (or Go decoding with unknown-field rejection).
- Clamp and sanitize:
  - metric types must be one of `CSA|DD|DB|CV|FE|CDR|OCM`
  - normalized values must be in `[0, 1]`
  - evidence arrays must have size limits

== Evaluation and Testing

1. Golden tests: fixed redacted inputs should produce JSON that parses and passes validation.
2. Redaction tests: ensure secrets and paths are removed.
3. Cache tests: verify dedupe keys and prompt versioning.
4. Smoke tests: `go test ./...` and run against `testdata`.

Manual verification:

- Run `go run ./cmd/ocm --repo testdata --db /tmp/ocm.sqlite --port 8080`.
- Confirm the dashboard loads and insight endpoints respond.

== Phased Build Plan

1. Deterministic insights in `/api/overview` (movers, percentiles, outliers).
2. SQLite caching (`ai_insights`) and insight endpoints.
3. LLM explain (`kind=explain`) with strict JSON output.
4. LLM recommendations (`kind=recommend`).
 5. Query plans (`/api/query`) with allowlisted fields.

== Rollout Checklist

- Default `--ai=off`.
- Clearly label generated outputs and show `model` and `created_at`.
- Enforce max-cost safeguards (timeouts, evidence limits, token limits, rate limits).
- Log only metadata (not AI input payloads) when redaction is enabled.

== Optional: AI-Assisted Dependency Extraction (Future)

If DD/DB accuracy needs improvement beyond deterministic heuristics, first expand deterministic extraction (Service selectors, Ingress backends, DNS names). Only if ambiguity remains, consider an LLM "resolver" that outputs additional edges with confidence and a minimal explanation, stored as evidence.

== Appendix: Suggested Insight Kinds

- `explain`: why score is high/low (drivers + evidence)
- `recommend`: prioritized actions (cards)
- `compare`: "how does this service compare to peers?"
- `query`: stored outputs for user questions (optional)
