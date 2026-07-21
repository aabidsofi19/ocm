# OCM (Operational Complexity Meter)

Scans Kubernetes YAML repositories, computes 6 operational complexity metrics per service, stores results in SQLite, and serves a web dashboard.

## Metrics

| Metric | Description |
|--------|-------------|
| **CSA** | Configuration Surface Area -- configurable knobs count |
| **DD** | Dependency Depth -- longest dependency chain |
| **DB** | Dependency Breadth -- total direct dependencies (in + out) |
| **CV** | Change Volatility -- config commits in a time window |
| **FE** | Failure Exposure -- externally exposed endpoints |
| **CDR** | Configuration Drift Risk -- env-specific config overrides |

A composite OCM score (0-1) is computed as a weighted sum of all normalized metrics.

## Run

```bash
go run ./cmd/ocm --repo /path/to/repo --db ocm.sqlite --port 8080
```

Open `http://127.0.0.1:8080/`.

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

## Docs

- Specs: `specs/`
- Implementation notes: `docs/IMPLEMENTATION.md`
