# OCM — Operational Complexity Meter

**Quantifying Operational Complexity in Distributed Systems**

> Study/Capstone Project
> **Project Title:** Operational Complexity Meter (OCM)
> **Author:** Aabid Ali Sofi (2023EBCS041)
> **Advisor:** Dr Vasavi

OCM is a self-contained Go tool that scans a repository of Kubernetes
deployment artifacts, computes a set of operational complexity metrics for
every service it discovers, persists the results in a local SQLite
database, and serves an interactive web dashboard for exploring scores,
trends, and evidence.

## Abstract

Modern distributed systems accumulate complexity through configuration
sprawl, deep dependency chains, frequent config churn, wide external
exposure, and drift between environments. This complexity is rarely
measured directly, even though it is a major driver of operational risk
(outages, slow incident response, onboarding friction). OCM proposes a
practical, reproducible way to *measure* operational complexity: it
extracts structural and historical facts from Kubernetes manifests and
git history, converts them into six normalized sub-metrics, and combines
them into a single composite **OCM score** per service. Because every
metric value is backed by stored evidence (the exact config lines or
commits behind a number), scores are explainable rather than opaque —
and, optionally, an LLM (via OpenRouter) can turn that evidence into a
human-readable explanation and prioritized remediation plan.

## Motivation

- Teams intuitively "feel" that some services are harder to operate than
  others, but rarely have a number to back that intuition, track it over
  time, or compare it across services.
- Existing observability tools measure *runtime* behavior (latency,
  errors, traffic) but not the *structural* complexity of how a service is
  configured, deployed, and connected to its dependencies.
- A lightweight, static-analysis-based tool that runs against a repo
  checkout (no cluster access required) can give teams and reviewers fast,
  actionable feedback before problems reach production.

## Metrics

| Metric  | Name                        | Description                                             |
|---------|-----------------------------|----------------------------------------------------------|
| **CSA** | Configuration Surface Area  | Count of configurable knobs (env vars, ports, resources, replicas, spec keys) |
| **DD**  | Dependency Depth            | Longest path in the service dependency graph              |
| **DB**  | Dependency Breadth          | Total direct dependencies (in + out)                      |
| **CV**  | Change Volatility           | Config-affecting commits within a lookback window          |
| **FE**  | Failure Exposure            | Externally exposed endpoints and integrations              |
| **CDR** | Configuration Drift Risk    | Env-specific (dev/staging/prod) config overrides           |

Each metric is normalized to `[0, 1]` across the current cohort of
services (`(M - min) / (max - min)`), and the composite score is a
weighted sum:

```
OCM = w1·CSA + w2·DD + w3·DB + w4·CV + w5·FE + w6·CDR
```

Weights are configurable; the MVP/PoC implementation focuses on CSA and
DD first and expands to the full metric set incrementally (see
`docs/PHASE_2.md` and `docs/PHASE_3.typ` for the phased development
history).

## Architecture

```
Repo path (Kubernetes YAML, git history)
        │
        ▼
Parser & Normalization  (internal/parser)
        │  per-doc facts, inferred dependencies, evidence
        ▼
Pipeline / Metric Engine  (internal/pipeline)
        │  CSA · DD · DB · CV · FE · CDR
        ▼
Composite Scoring  (normalize + weighted sum)
        │
        ▼
SQLite persistence  (internal/storage)
        │  services · metrics · composite_scores · metric_evidence
        ▼
Embedded HTTP API  (internal/api)  ──▶  Web Dashboard  (internal/dashboard)
        │
        ▼ (optional)
AI Insights via OpenRouter  (internal/ai) — explain / recommend
```

Everything ships as a single Go binary: CLI + analysis pipeline + embedded
HTTP server + static dashboard assets, backed by an embedded SQLite
database (no external services required to run it).

## Project Structure

```
cmd/ocm/            CLI entrypoint — flags, pipeline run, server bootstrap
internal/parser/     Kubernetes YAML parsing & fact/evidence extraction
internal/pipeline/   Discovery → metric computation → composite scoring
internal/model/      Core domain types (services, metrics, evidence)
internal/gitlog/     Git history analysis (Change Volatility)
internal/storage/    SQLite schema migration & persistence
internal/settings/   Runtime-configurable settings (persisted in SQLite)
internal/ai/         OpenRouter-backed insight generation (explain/recommend)
internal/api/        JSON HTTP API handlers
internal/dashboard/  Embedded static dashboard (HTML/CSS/JS)
specs/               Phased design specs (data sources → dashboard)
docs/                Phase 2/3 study-project documents, diagrams, demos
testdata/            Fixtures used by Go tests
```

## Quick Start

Requirements: Go 1.22+, and optionally [`just`](https://github.com/casey/just)
for the provided task runner.

```bash
# Run directly against a repo of Kubernetes manifests
go run ./cmd/ocm --repo /path/to/repo --db ocm.sqlite --port 8080

# ...or via the justfile
just run REPO=/path/to/repo DB=ocm.sqlite PORT=8080
```

Then open `http://127.0.0.1:8080/` for the dashboard.

Other `just` recipes:

```bash
just test          # go test ./...
just build         # go build -o ocm ./cmd/ocm
just tidy          # go mod tidy
```

### Flags

```
--repo          Path to repo to analyze (default: .)
--db            SQLite DB file (default: ocm.sqlite)
--host          HTTP host (default: 127.0.0.1)
--port          HTTP port (default: 8080)
--service-key   Service identity: dir|manifest (default: dir)
--cv-window     CV lookback window in days (default: 30)
--print         Print results as JSON to stdout
--ai            AI provider: off|openrouter (default: off)
--ai-model      Default model for AI insights
```

`--service-key`, `--cv-window`, `--ai`, and `--ai-model` seed the settings on first run only. After that the values saved in **Settings** win, and the flags are ignored — change them in the dashboard instead.

### Settings

The dashboard's **Settings** page configures OCM at runtime; changes are stored in the OCM database and apply without a restart.

- **AI** — provider on/off, base URL, default model, a model per feature, temperature, and request timeout.
- **Analysis** — service identity strategy and the CV lookback window. Applies on the next **Refresh**.
- **Anomaly Detection** — cohort outlier and trend-alert z-score thresholds, baseline sizes, and how many movers/alerts the overview shows.

The `OPENROUTER_API_KEY` is read from the environment only. It is never written to the database and never sent to the browser; Settings shows only whether a key was found.

### OpenRouter-backed AI explanations

OCM supports two on-demand, cached AI insight kinds per service, both built from a redacted metric/evidence payload (no raw manifests are sent):

- **Explain This Score** (`kind=explain`) — a short, structured explanation of why a service's score is high, with drivers and evidence.
- **Recommend Fixes** (`kind=recommend`) — prioritized, concrete remediation actions to reduce the service's operational complexity. Each carries a target metric, priority and effort, a short rationale, concrete implementation `steps` (referencing real Kubernetes constructs and the service's own evidence), an expected metric impact, and the evidence it addresses. A built-in per-metric remediation playbook keeps suggestions specific rather than generic.

To enable:

1. Add `OPENROUTER_API_KEY=...` to `.env`.
2. In **Settings → AI**, set the provider to OpenRouter and pick a model.
3. Open a service in the dashboard and use **Explain This Score** or **Recommend Fixes**.

Each feature can run on its own model — for example a cheap, fast model for explanations and a stronger one for remediation. Set these under **Settings → AI → Model per feature**; a feature left on "Use default" follows the default model.

API:

- `GET  /api/services/{id}/insights?kind=explain|recommend` — fetch the cached insight (or status).
- `POST /api/services/{id}/insights:generate?kind=explain|recommend` — generate (or reuse cache).
- `GET  /api/settings`, `PUT /api/settings` — read and update settings.
- `GET  /api/settings/models` — the provider's model catalog, for the Settings UI.
- `GET  /api/settings/defaults` — the built-in defaults.

Outputs are strictly validated and content-addressed in SQLite by `(service, run, kind, model, promptVersion, inputHash)`, so switching models or prompt versions invalidates only the affected entries. Because the model is part of that key, each feature's model caches independently and pointing a feature at a new model never surfaces another model's output.

## Testing

```bash
go test ./...
```

Unit tests cover, among other things, deterministic Dependency Depth
computation on cyclic graphs (via SCC condensation) and normalization edge
cases (`max == min`). See `internal/pipeline/pipeline_test.go`.

## Evaluation

`eval/` reproduces the evaluation in the research paper: dependency-extraction
accuracy on seven open-source systems, controlled manifest edits, ranking
robustness, and historical snapshots. It needs git, network access, and Python.

```bash
python3 -m venv /tmp/ocm-venv && /tmp/ocm-venv/bin/pip install -r eval/requirements.txt
W=/tmp/ocm-eval
python3 eval/prepare.py $W                       # fetch pinned repositories
go build -o $W/run ./eval/run
$W/run < $W/jobs.json > $W/results.json
$W/run < $W/history.json > $W/history_results.json
/tmp/ocm-venv/bin/python eval/analyze.py $W $W/run   # writes $W/summary.json
```

The paper also compares against the extractor as it was before the evaluation
(commit `b3b1ee2`), which `eval/figures.py` needs:

```bash
git worktree add $W/original b3b1ee2 && cp -r eval $W/original/
(cd $W/original && go build -o ../run-original ./eval/run)
$W/run-original < $W/jobs.json > $W/original.json
/tmp/ocm-venv/bin/python eval/analyze.py $W $W/run $W/original.json original
/tmp/ocm-venv/bin/python eval/figures.py $W $W/figures
```

Published outputs are in `eval/results/`:

- `metrics.csv`: all metric values and scores, for both extractor versions
- `edges.json`: true dependency edges; `edge-evidence.csv` links each
  hand-collected edge to its source line (regenerate with `eval/check_edges.py $W`)
- `summary.json`: every statistic reported in the paper

## Screenshots & Demo

Dashboard screenshots and recorded demo walkthroughs (PoC and Phase 3) are
available under `docs/screenshots/`, including:

- `dashboard-overview*.png` — repo-level aggregates and cohort view
- `dashboard-service*.png` — per-service metric breakdown
- `dashboard-evidence.png` — evidence drill-down for a metric
- `dashboard-charts.png`, `dashboard-radar-bar.png` — trend/comparison views
- `poc-demo.mp4`, `phase3-demo.mp4` — recorded end-to-end demos

## Project Status & Roadmap

This is an active study/capstone project developed in phases:

- **Phase 1** — problem definition and literature review.
- **Phase 2** — system design and proof-of-concept (CSA + DD, dashboard,
  evidence drill-down). See `docs/PHASE_2.md`.
- **Phase 3** — expanded metric coverage (DB, CV, FE, CDR), anomaly
  detection, settings UI, and AI-assisted explanations/remediation. See
  `docs/PHASE_3.typ`.

Planned/possible future work: Helm chart rendering, Dockerfile parsing,
richer dependency inference (beyond naming heuristics), and multi-repo/
multi-run trend comparisons.

## Documentation

- `specs/` — module-level design specs (data sources, parser, metric
  engine, composite scoring, persistence, API, dashboard).
- `docs/PHASE_2.md`, `docs/PHASE_3.typ`/`docs/PHASE_3.pdf` — the formal
  study-project phase documents (requirements, architecture, PoC results,
  risks, outcomes).
- `docs/screenshots/` — dashboard screenshots and demo recordings.

## Author & Acknowledgements

Developed by **Aabid Ali Sofi** (2023EBCS041) as a study/capstone project,
under the supervision of **Dr Vasavi*.

## License

Released under the [MIT License](LICENSE).
