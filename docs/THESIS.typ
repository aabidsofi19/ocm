// Thesis (Typst)
// Operational Complexity Meter (OCM)
// Quantifying Operational Complexity in Kubernetes-Based Distributed Systems

// Template base: TypXidian
#import "@preview/typxidian:1.1.1" as tx

// Diagrams: fletcher
#import "@preview/fletcher:0.5.8" as f

// Abbreviations used by TypXidian's acronym/index support.
#let abbreviations = (
  "OCM": "Operational Complexity Meter",
  "CSA": "Configuration Surface Area",
  "DD": "Dependency Depth",
  "DB": "Dependency Breadth",
  "CV": "Change Volatility",
  "FE": "Failure Exposure",
  "CDR": "Configuration Drift Risk",
  "SCC": "Strongly Connected Component",
  "DAG": "Directed Acyclic Graph",
  "SRE": "Site Reliability Engineering",
)

// Local style knobs.
#let font_sizes = (
  chapter: 22pt,
  section: 16pt,
  subsection: 14pt,
  subsubsection: 12pt,
  subsubsubsection: 11pt,
  body: 11pt,
)

#let chapter_supplement = "Chapter"
#let chapter_alignment = left
#let chapter_color = rgb("3b3b3b")

// =====================================================
// Local Template Wrapper
// =====================================================
// TypXidian's built-in `template` intentionally inserts blank pages (odd-page chapters,
// front-matter separators). For this thesis, we keep the TypXidian look/cover but
// remove those blank-page insertions.
#let ocm_template(
  title: none,
  subtitle: none,
  authors: (),
  supervisors: (),
  abstract: none,
  keywords: (),
  abbreviations: (),

  paper: "a4",
  binding: left,
  margin: (inside: 2.54cm, outside: 3.04cm),

  font: "Nimbus Roman",
  math-font: "STIX Two Math",
  lang: "en",

  chapter-supplement: chapter_supplement,
  chapter-alignment: chapter_alignment,
  chapter-color: chapter_color,
  font-sizes: font_sizes,

  doc,
) = {
  tx.init-acronyms(abbreviations)

  set page(paper: paper, binding: binding, margin: margin, numbering: none, number-align: center)
  set document(title: title, keywords: keywords)
  set text(lang: lang, font: font)
  show math.equation: set text(font: math-font)

  set par(first-line-indent: (amount: 1em, all: true), spacing: 0.65em, justify: true)
  set heading(numbering: "1.")

  // Chapter headings: new page, but no odd-page forcing.
  show heading.where(level: 1): it => context {
    // Keep numbering resets coherent across chapters.
    counter(figure.where(kind: image)).update(0)
    counter(figure.where(kind: table)).update(0)
    counter(math.equation).update(0)

    // Start chapters on a new page, but avoid double page breaks.
    pagebreak(weak: true)

    if it.supplement == [toc] {
      align(center, text(size: font-sizes.chapter, weight: 800)[#it.body])
      v(1em)
    } else if it.numbering != none {
      let ch = counter(heading).get().first()
      align(chapter-alignment, stack(
        spacing: 0.35em,
        text(size: font-sizes.subsection, fill: chapter-color, weight: 700)[#upper(chapter-supplement) #ch],
        text(size: font-sizes.chapter, weight: 800)[#it.body],
      ))
      v(0.8em)
    } else {
      align(chapter-alignment, text(size: font-sizes.chapter, weight: 800)[#it.body])
      v(0.8em)
    }
  }

  // Cover (TypXidian)
  tx.cover(
    title: title,
    subtitle: subtitle,
    authors: authors,
    supervisors: supervisors,
    course: none,
    department: none,
    university: none,
    academic-year: none,
    // Do not render the template's default logo.
    logo: [],
    logo-width: 110pt,
    title-size: font-sizes.chapter,
    is-thesis: supervisors.len() > 0,
    thesis-type: none,
  )

  // Front matter: roman numbering, no blank separator pages.
  set page(numbering: "i")
  counter(page).update(1)

  if abstract != none {
    heading(level: 1, numbering: none)[Abstract]
    abstract
  }

  pagebreak()
  heading(level: 1, numbering: none, supplement: "toc")[Table of Contents]
  outline(depth: 2, indent: auto, title: none)

  // Body: arabic numbering.
  pagebreak()
  set page(numbering: "1")
  counter(page).update(1)
  set text(size: font-sizes.body)

  doc
}

// Figure styling (slightly more polished than defaults).
#show figure: set block(above: 1.2em, below: 1.2em)
#show figure.caption: set text(size: 9pt, fill: luma(60))

// Diagram styling (shared across all fletcher diagrams).
#let diag_style = (
  node-stroke: 0.9pt + luma(160),
  node-fill: luma(252),
  edge-stroke: 0.9pt + luma(130),
)

// ---------- Diagrams (fletcher) ----------

#let pipeline_diagram() = f.diagram(
  cell-size: 9mm,
  spacing: 1.9em,
  ..diag_style,

  f.node((0, 0), align(center)[Repo artifacts\ (YAML, dirs, Git)], corner-radius: 4pt),
  f.node((0, 1), align(center)[Parser\ and fact extraction], corner-radius: 4pt),
  f.node((0, 2), align(center)[Metric engine\ (CSA, DD, DB, CV, FE, CDR)], corner-radius: 4pt),
  f.node((0, 3), align(center)[Normalization\ and weights], corner-radius: 4pt),
  f.node((0, 4), align(center)[SQLite\ time series + evidence], corner-radius: 4pt),
  f.node((0, 5), align(center)[HTTP API\ and dashboard], corner-radius: 4pt),

  f.edge((0, 0), (0, 1), "-|>"),
  f.edge((0, 1), (0, 2), "-|>"),
  f.edge((0, 2), (0, 3), "-|>"),
  f.edge((0, 3), (0, 4), "-|>"),
  f.edge((0, 4), (0, 5), "-|>"),
)

#let scc_diagram() = f.diagram(
  cell-size: 9mm,
  spacing: 2.4em,
  ..diag_style,

  f.node((0, 0), align(center)[
    *Cyclic Dependency Graph*
    #linebreak()
    #text(size: 9pt, fill: luma(90))[Example: A -> B -> C -> A, and C -> D]
  ], corner-radius: 4pt),
  f.node((2, 0), align(center)[
    *SCC-Condensed DAG*
    #linebreak()
    #text(size: 9pt, fill: luma(90))[SCC(A,B,C) -> D; longest path is well-defined]
  ], corner-radius: 4pt),
  f.edge((0, 0), (2, 0), "-|>"),
)

#let storage_schema_diagram() = f.diagram(
  cell-size: 8.5mm,
  spacing: 2.2em,
  ..diag_style,

  f.node((0, 1), align(center)[
    *services*
    #linebreak()
    #text(size: 9pt, fill: luma(90))[id, name, repository]
  ], corner-radius: 4pt),
  f.node((3, 0), align(center)[
    *metrics*
    #linebreak()
    #text(size: 9pt, fill: luma(90))[service_id, metric_type, metric_value, timestamp]
  ], corner-radius: 4pt),
  f.node((3, 1), align(center)[
    *composite_scores*
    #linebreak()
    #text(size: 9pt, fill: luma(90))[service_id, ocm_score, timestamp]
  ], corner-radius: 4pt),
  f.node((3, 2), align(center)[
    *metric_evidence*
    #linebreak()
    #text(size: 9pt, fill: luma(90))[service_id, metric_type, component, key/value, source, timestamp]
  ], corner-radius: 4pt),

  f.edge((0, 1), (3, 0), "-|>"),
  f.edge((0, 1), (3, 1), "-|>"),
  f.edge((0, 1), (3, 2), "-|>"),
)

// =====================================================
// Document Setup (TypXidian)
// =====================================================

#show: ocm_template.with(
  title: [Operational Complexity Meter (OCM)],
  subtitle: [(Quantifying Operational Complexity in Kubernetes-Based Distributed Systems)],

  authors: ((name: "Aabid Ali Sofi", num: "Student ID: 2023EBCS041"),),
  supervisors: ("Dr. Vasavi",),

  // Fonts available in this environment.
  font: "Nimbus Roman",
  math-font: "STIX Two Math",

  abbreviations: abbreviations,

  abstract: [
    Modern distributed systems often fail not because of algorithmic defects in code, but because the operational surface area of deploying and running many services becomes difficult to reason about: configuration sprawl, deep dependency chains, frequent change, external exposure, and drift between environments. This thesis presents the Operational Complexity Meter (OCM), a single-binary Go tool that analyzes a repository of Kubernetes YAML manifests and Git history, computes a set of service-level operational complexity metrics, normalizes them across the repository cohort, and aggregates them into a composite OCM score. OCM persists results as time series in SQLite and exposes a local HTTP JSON API and dashboard with metric drill-down and evidence traceability. The central claim is not that operational complexity is fully captured by static artifacts, but that a transparent, evidence-backed approximation can provide actionable ranking, trend tracking, and a systematic starting point for improving operability.

    #parbreak()
    *Keywords:* operational complexity; Kubernetes; microservices; configuration analysis; dependency graphs; Git mining; composite scoring; evidence traceability.
  ],
)

// =====================================================
// 1. Introduction
// =====================================================

= Introduction

== Problem Statement

Distributed systems increase operational burden through:

+ Large and rapidly changing configuration surfaces.
+ Non-trivial dependency graphs (including cycles).
+ Frequent configuration changes.
+ Increased external exposure (Ingress, load balancers, host ports, external integrations).
+ Divergence between environments (configuration drift).

Engineering teams commonly measure code-centric complexity (e.g., cyclomatic complexity) but often lack a lightweight, artifact-driven approach to quantify *operational* complexity at the service level.

== Motivation

Operational incidents and toil are strongly influenced by configuration, dependencies, deployment topology, and change process rather than code structure alone. A service that is easy to implement can be difficult to operate if it has many configurable knobs, depends on many other services, changes frequently, or is exposed to external failure modes.

OCM is intended to help teams:

+ Compare services and identify complexity hotspots.
+ Track complexity trends across time.
+ Make complexity drivers explainable with evidence.
+ Support prioritization (refactoring, standardization, guardrails) using measurable signals.

== Contributions

This thesis contributes:

+ A concrete operational complexity model operationalized as six service-level metrics.
+ Deterministic dependency analysis under cycles via SCC condensation and DAG longest-path computation.
+ An end-to-end single-binary implementation (Go + embedded SQLite + embedded dashboard).
+ An evidence-first computation approach that records auditable, source-linked items per metric.

== Research Questions

RQ1: Can operational complexity be approximated from static deployment artifacts (Kubernetes YAML) and repository signals (Git history) in a way that produces stable, service-level measurements?

RQ2: Can the approximation be made explainable such that each metric value is traceable to specific evidence (files, manifest kinds/names, and keys), enabling debugging and iterative refinement?

RQ3: Do the resulting metric breakdowns and composite scores provide actionable differentiation across services (hotspot identification and trend tracking) within a repository cohort?

== Thesis Outline

Section 2 summarizes relevant background and adjacent work. Sections 3 and 4 describe OCM's goals, architecture, data model, service identity, and evidence model. Sections 5 to 7 define the measurement methodology, metric definitions, and composite scoring. Sections 8 and 9 describe algorithms, persistence, and the presentation layer. Sections 10 to 13 cover evaluation, limitations, comparisons, and conclusions.

// =====================================================
// 2. Background and Related Work
// =====================================================

= Background and Related Work

== Operational vs Code Complexity

Classical software complexity metrics focus on program structure (control flow or operators/operands) and are effective for reasoning about code comprehension and defect proneness. Examples include cyclomatic complexity and software science metrics. However, they do not directly measure the difficulty of deploying, configuring, and operating services.

OCM targets artifact-level operational drivers that appear in Kubernetes manifests and Git history, complementing rather than replacing code metrics.

== Reliability Engineering Context

SRE emphasizes operational reliability and practices such as change management, incident response, and risk reduction [4]. DORA popularized process and reliability metrics (deployment frequency, lead time, MTTR, change failure rate) [3], but these are organizational/process outcomes rather than *static artifact-derived complexity*.

OCM is intentionally offline and repository-centric: it can run on a local checkout without production access.

== Configuration Management and Drift

Configuration management recognizes that consistency and controlled change are central to system reliability. Configuration drift is a recurring risk when environments diverge, creating non-reproducible behavior [5]. OCM's CDR metric approximates drift risk by detecting environment-specific override patterns in repository structures.

== Dependency Graphs and Algorithms

Dependency analysis naturally maps to directed graphs. Strongly connected components (SCCs) provide a principled way to handle cycles when computing path-based measures. SCC condensation converts a cyclic graph into a DAG, enabling deterministic longest-path computation [1, 2].

== Mining Version Control

Change frequency and churn are widely used proxies for risk. OCM uses a minimal form of repository mining: it counts commits touching configuration-like files within a lookback window to approximate configuration change volatility.

// =====================================================
// 3. System Overview
// =====================================================

= System Overview

== Goals and Non-Goals

Goals:

+ Repository-centric analysis without requiring production access.
+ Service-level metrics that support comparison and trend tracking.
+ Explainability: metric values must be auditable via evidence.
+ Deterministic execution on unchanged inputs.

Non-goals (current scope):

+ Predicting incidents directly or providing a probabilistic reliability model.
+ Runtime observation and live-cluster drift detection.
+ Automated remediation.

== Architecture

#figure(
  pipeline_diagram(),
  caption: [End-to-end OCM pipeline (as implemented).],
)

In addition to the logical pipeline above, the implementation is packaged as a single executable that embeds the HTTP server, dashboard assets, and SQLite persistence.

== Implemented System Behavior

OCM scans a repository directory and:

+ Discovers Kubernetes YAML manifests (`*.yml`, `*.yaml`).
+ Groups artifacts into services using a deterministic service-key strategy (`--service-key dir|manifest`).
+ Parses YAML to extract normalized facts and evidence.
+ Computes six metrics per service: CSA, DD, DB, CV, FE, CDR.
+ Normalizes metric values across the service cohort (min-max).
+ Computes a composite OCM score as a weighted sum of normalized metrics.
+ Persists metrics, scores, and evidence to SQLite as time series.
+ Serves a local HTTP JSON API and an embedded dashboard.

// =====================================================
// 4. Data Model and Service Identification
// =====================================================

= Data Model and Service Identification

== Service Identity

Because repositories vary in structure, OCM supports two deterministic strategies:

+ `dir` (default): service name is the first directory segment under `--repo` containing the YAML file.
+ `manifest`: service name derived (best-effort) from `metadata.name` seen in manifests.

This directly affects metrics that need file-to-service mapping (notably CV and CDR).

== Evidence Traceability

Evidence items are stored per service and metric type, typically including:

+ Component label (e.g., `env`, `resource`, `ingress_endpoint`, `commit`, `env_override`).
+ Key/value (e.g., env var name/value, dependency name, commit hash).
+ Optional manifest context (kind/name) and source path.

Evidence is used for dashboard drill-down and for debugging metric validity.

== Analysis Run Model and Reproducibility

An analysis run is identified by its UTC timestamp (`runAt`) and the analyzed repository path (`--repo`). For reproducibility, the following settings materially affect outputs and should be recorded:

+ Service identity strategy: `--service-key dir|manifest`.
+ CV lookback window: `--cv-window <days>`.
+ Repository revision: commit hash (if the analyzed directory is a Git repository).

Determinism goal: repeated runs on unchanged inputs should produce identical metric values and evidence, modulo the `runAt` timestamp and the CV time window boundary.

// =====================================================
// 5. Methodology
// =====================================================

= Methodology

== Measurement Approach

OCM treats operational complexity as a latent construct that cannot be measured directly. It therefore defines measurable proxies (metrics) derived from:

+ Static deployment artifacts (Kubernetes YAML manifests).
+ Repository history signals (Git commits that change configuration files).
+ Repository structure (environment-specific overlays and naming patterns).

Each metric is designed to be computable offline and to produce evidence items that can be inspected for false positives/negatives.

== Unit of Analysis and Cohort

Unit of analysis: a "service", identified via `--service-key`.

Cohort: all services discovered in a single analysis run for the given repository path. Normalization and composite scoring are defined with respect to this cohort.

== Metric Semantics

Each metric is defined by a rationale, an operational definition, and evidence semantics. This supports explainability and makes heuristic choices explicit.

// =====================================================
// 6. Metrics
// =====================================================

= Metrics: Rationale, Definitions, and Computation

OCM computes six service-level metrics in each analysis run.

== CSA: Configuration Surface Area

*Rationale:* More configuration knobs increase cognitive load, testing surface, and misconfiguration risk.

*Spec-level definition:* `CSA = (# configurable parameters + # environment variables + # resource specifications + # replica configurations)`.

*Implementation (Kubernetes YAML heuristics):*

+ Add `len(spec)` for the manifest's top-level `spec` keys.
+ Add 1 per `spec.replicas` if present.
+ Add 1 per container env var entry.
+ Add 1 per container port entry.
+ Add 1 per leaf key under `resources` (requests/limits leaf paths).

*Evidence:* One evidence item per counted element including `sourcePath`, `manifestKind`, and `manifestName`.

== DD: Dependency Depth

*Rationale:* Deep dependency chains lengthen failure propagation paths and reduce deployability.

*Definition:* `DD = longest path length (edge count) in the service dependency graph`.

*Dependency extraction (best-effort):*

+ Infer dependencies from env var name suffixes (`_SERVICE`, `_HOST`, `_URL`, `_ENDPOINT`, etc.).
+ Detect service references in values via `hostname:port` and `.svc.cluster.local` patterns.

*Cycle handling:* Compute SCCs, condense to a DAG, then compute the longest path length on the DAG.

#figure(
  scc_diagram(),
  caption: [Conceptual SCC condensation for deterministic dependency depth.],
)

== DB: Dependency Breadth

*Rationale:* Many relationships increase coordination and integration surface.

*Definition:* `DB = in-degree(service) + out-degree(service)`.

== CV: Change Volatility

*Rationale:* Frequent configuration changes correlate with operational churn and regression risk.

*Definition:* `CV = number of unique commits affecting service configuration files within a time window`.

*Computation:* Parse `git log` within a configurable lookback window; filter to config-like extensions; map changed files to services.

== FE: Failure Exposure

*Rationale:* External exposure increases failure modes and attack surface.

*Definition:* `FE = count of failure-exposure events inferred from manifests`.

In the current implementation, exposed endpoints and external integrations both contribute +1 to a single FE counter; evidence differentiates the category.

*Rules (documented):*

+ Service with `spec.type=LoadBalancer` or `NodePort`: 1 per port; if zero ports, count 1 for the service itself.
+ Ingress: 1 per rule/path (or 1 if rules are empty).
+ Service with `spec.type=ExternalName`: 1 external integration.
+ Container `hostPort`: 1 each.
+ Env var values starting with `http(s)://` and not containing `.svc.cluster.local`: 1 each.

== CDR: Configuration Drift Risk

*Rationale:* Environment divergence increases the probability of rollout surprises and complicates debugging.

*Definition:* `CDR = count of environment-specific overrides across recognized environments`.

*Computation (filesystem heuristics):* Recognize environment tokens in paths; for each service, group YAML files by basename across environments; if a basename appears in N>1 environments, contribute N-1 overrides.

// =====================================================
// 7. Composite Score
// =====================================================

= Composite Score: Normalization, Weights, and Computation

== Normalization

Each metric is normalized to `[0, 1]` using min-max normalization across the run cohort:

$ "norm"(v) = (v - "min") / ("max" - "min") $

If `max == min`, OCM defines `norm(v) = 0`.

== Weights and Aggregation

Composite score:

$ "OCM" = sum_(m in M) w_m * "norm"_m $

Default weights are equal: `w_m = 1/6`.

== Missing Metrics Policy

Missing metrics are treated as normalized 0 and the full weight vector is still applied. This is deterministic, but may bias scores downward when extraction fails; warnings and evidence are intended to make gaps visible.

// =====================================================
// 8. Algorithms and Implementation Details
// =====================================================

= Algorithms and Implementation Details

== YAML Parsing and Fact Extraction

OCM uses `gopkg.in/yaml.v3` to decode YAML documents, including multi-document YAML. Each document is treated as a generic tree (maps/sequences/scalars). OCM then performs a targeted traversal focused on common Kubernetes shapes:

+ `metadata` (kind/name context for evidence)
+ `spec` (configuration surface, resources, replicas)
+ Pod template container lists (env vars and ports)

Algorithmically, this is a linear walk over the decoded YAML node graph.

Choice rationale: parsing into generic maps (rather than strict Kubernetes API types) maximizes robustness across heterogeneous repositories and avoids heavy Kubernetes client dependencies.

Tradeoff: generic traversal loses schema validation and can miscount on uncommon structures. OCM mitigates this by storing per-metric evidence items (source path + manifest context + key path) so extraction behavior is auditable.

== Dependency Inference Heuristics

Dependencies are inferred from env-var name suffixes and from value patterns, producing a directed edge `A -> B` meaning "service A depends on service B".

Rules (high-level):

+ Candidate keys: suffix patterns such as `_SERVICE`, `_HOST`, `_URL`, `_ENDPOINT`.
+ Candidate values: patterns such as `hostname:port` and `.svc.cluster.local`.
+ Filters: reject numeric-only values and localhost-like references.

Output: a best-effort dependency graph plus evidence describing which manifest key/value triggered each inferred edge.

== SCC Condensation and Longest-Path DP (DD)

Let the inferred dependency graph be a directed graph `G = (V, E)` where vertices are services and edges represent inferred dependencies.

1. Compute SCCs of `G` using Tarjan's algorithm.
2. Build the SCC condensation graph `G'` where each SCC is a node and edges connect SCCs if any dependency edge exists between their members.
3. Because `G'` is a DAG, compute longest-path length (in edges) via dynamic programming (DFS + memoization).

DP recurrence (informal): `dp[x] = 0` if `x` has no outgoing edges, otherwise `dp[x] = 1 + max(dp[y])` over all outgoing edges `x -> y`.

This yields deterministic, finite DD values even when cycles exist: cycles are collapsed into SCC nodes, so looping does not increase depth.

=== Do We Use Shortest Paths?

No. OCM does not compute shortest paths in the dependency graph.

Reason: shortest paths answer "what is the minimum hop distance from A to B?". For operational complexity, DD is explicitly a worst-case proxy: the longest dependency chain better represents maximum troubleshooting/coordination depth and the potential length of cascading failure propagation.

Shortest paths can understate complexity when shortcut edges exist alongside long alternative chains: a single shortcut collapses the shortest distance even though the system still contains deep chains that matter operationally.

=== Floyd-Warshall vs. OCM's Approach

Floyd-Warshall computes all-pairs shortest paths in `O(n^3)` time for `n` services. OCM does not use it for three reasons:

+ Metric intent mismatch: DD is a longest-chain measure, not an all-pairs minimum-distance measure.
+ Data mismatch: dependency edges are inferred (best-effort) and unweighted; APSP implies a strong "distance" interpretation between every pair that is not justified.
+ Cost vs benefit: even if APSP were computed, OCM would still need a separate policy to convert APSP output into a single per-service complexity value.

If future work introduces weighted edges (e.g., based on reliability or criticality), shortest-path computations could become meaningful for different questions. That is a different measurement goal than DD as defined here.

=== Other Graph Algorithms Considered (Not Used)

+ Transitive closure / reachability counts: less directly interpretable than depth/breadth and more sensitive to noisy/incomplete inference.
+ Centrality measures (PageRank, betweenness): introduce additional modeling assumptions and are harder to justify from static manifest artifacts alone.
+ General longest path on cyclic graphs: NP-hard in the general case; SCC condensation reduces the computation to a DAG where longest path is linear-time.

== Degree Counting (DB)

DB is computed by counting unique in-degree and out-degree in the dependency graph. Edges are deduplicated so multiple evidence triggers for the same relationship do not inflate breadth.

== Git Log Parsing (CV)

CV is computed by invoking `git log` with a structured `--format` marker and streaming/parsing the output to identify commits that touch configuration-like files in a lookback window.

Why shelling out to Git (and not a Git library): it reuses Git's own history traversal, keeps dependencies small, and is compatible with typical developer environments.

Tradeoff: spawning Git can be slower on very large repositories; the configurable lookback window bounds work.

== Drift Detection by Environment Tagging (CDR)

CDR is computed via filesystem heuristics: detect environment tokens in path components and count repeated basenames across environments.

Why heuristics (and not semantic per-environment diffs): semantic diffing usually requires resolving Helm/Kustomize overlays, which increases toolchain dependencies and complexity. The current approach is conservative and explainable via evidence.

== Summary of Algorithms Used (End-to-End)

+ YAML decoding and tree traversal for fact extraction.
+ Pattern-based dependency inference producing a directed graph.
+ Tarjan SCC decomposition and SCC condensation to a DAG.
+ Longest-path dynamic programming on the condensed DAG for DD.
+ In-degree/out-degree counting with edge deduplication for DB.
+ Streaming parse of `git log` output for CV (bounded by a time window).
+ Environment-token grouping and basename counting for CDR.
+ Min-max normalization and weighted sum aggregation for the composite score.

// =====================================================
// 9. Persistence, API, and Dashboard
// =====================================================

= Persistence, API, and Dashboard

== SQLite Persistence

OCM stores time-series metric points and composite scores per service per run, plus evidence for drill-down.

#figure(
  storage_schema_diagram(),
  caption: [SQLite persistence model (conceptual).],
)

== API

The embedded HTTP API exposes health, service listing, overview aggregates, per-service score series, per-service metric series, and evidence endpoints.

== Dashboard

The dashboard is served as embedded static assets and provides per-service drill-down with evidence.

// Optional: include the Phase-2 architecture figure as an additional visual.
#figure(
  image("./system-arch-phase2.png", width: 100%),
  caption: [Phase-2 architecture diagram (image asset).],
)

// =====================================================
// 10. Evaluation and Validation
// =====================================================

= Evaluation and Validation

== Correctness and Determinism

OCM includes unit and integration tests for parsing, graph computations, normalization edge cases, Git log parsing, and SQLite round-trips.

== Metric Plausibility (Empirical)

This thesis distinguishes engineering correctness from empirical validity.

Planned evaluations (to be completed with a concrete dataset):

+ Face-validity review: inspect top-N services per metric and validate evidence plausibility.
+ Sensitivity analysis: vary weight vectors and small heuristic rules; observe stability.
+ Stability analysis: repeated runs on unchanged inputs; controlled edits that should affect only one dimension.

Suggested minimal protocol:

1. Select a repository with multiple services and non-trivial manifests.
2. Run OCM with fixed `--service-key` and `--cv-window`; record the analyzed commit hash.
3. Inspect top-5 services per metric; validate that evidence matches plausible drivers.
4. Compare composite top-5 to per-metric top-5 unions to check dominance.
5. Perform controlled edits (Ingress rule, environment overlays) and verify expected deltas.

TODO: Insert concrete repositories analyzed, run configurations, and summary figures/tables.

// =====================================================
// 11. Discussion
// =====================================================

= Discussion: Tradeoffs, Limitations, and Threats to Validity

== Key Tradeoffs

+ Heuristics vs completeness: static YAML does not encode all operational reality.
+ Cohort-relative scoring: improves within-repo interpretability but limits cross-repo comparability.
+ Equal weights: neutral default without labeled ground truth.
+ Single-binary design: simplifies distribution, constrains heavy processing.

== Limitations

+ Helm template rendering is not implemented; charts should be rendered before analysis.
+ Dependency inference relies on naming conventions and value patterns.
+ CV depends on Git availability and history.
+ FE cannot detect exposure mediated by gateways not represented in manifests.
+ CDR depends on repository naming conventions.

== Threats to Validity

+ Construct validity: metrics are proxies and may not capture all facets of complexity.
+ External validity: repository conventions differ widely.
+ Measurement error: heuristic extraction can under/overcount.

Evidence traceability mitigates these risks by making metric computations auditable.

// =====================================================
// 12. Comparison
// =====================================================

= Comparison to Other Tools

OCM overlaps partially with code-quality platforms, service catalogs, GitOps drift tools, and security scanners, but differs by producing per-service, artifact-derived complexity metrics with evidence-backed explainability and a cohort-relative composite score.

// =====================================================
// 13. Conclusion
// =====================================================

= Conclusion and Future Work

OCM demonstrates that a repository-centric, evidence-backed metric engine can approximate multiple dimensions of operational complexity for Kubernetes-based distributed systems. The implementation computes six metrics, normalizes them, aggregates them into a composite score, persists time-series data, and provides both an API and a dashboard.

Future work:

+ Helm-native analysis (render templates via Helm SDK).
+ Improved dependency extraction using Service selectors, Ingress backends, and DNS names.
+ Weight calibration using incident/toil datasets and sensitivity analysis.
+ Cross-repo calibration via stable bounds or reference cohorts.
+ Incremental re-analysis and parallel parsing for very large repositories.

// =====================================================
// References
// =====================================================

= References

[1] R. Tarjan. "Depth-First Search and Linear Graph Algorithms." *SIAM Journal on Computing*, 1972.

[2] T. H. Cormen, C. E. Leiserson, R. L. Rivest, and C. Stein. *Introduction to Algorithms* (SCCs, DAG longest path). MIT Press.

[3] N. Forsgren, J. Humble, and G. Kim. *Accelerate: The Science of Lean Software and DevOps*. IT Revolution Press, 2018.

[4] B. Beyer, C. Jones, J. Petoff, and N. R. Murphy (eds.). *Site Reliability Engineering: How Google Runs Production Systems*. O'Reilly, 2016.

[5] NIST. *SP 800-128: Guide for Security-Focused Configuration Management of Information Systems*. National Institute of Standards and Technology, 2011.

[6] Kubernetes Documentation. "Services," "Ingress," and core workload APIs. https://kubernetes.io/docs/

[7] M. Fowler. "Microservices." https://martinfowler.com/articles/microservices.html

[8] Kustomize Documentation (base/overlay patterns). https://kubectl.docs.kubernetes.io/

[9] S. McConnell. *Code Complete*. Microsoft Press.

[10] T. J. McCabe. "A Complexity Measure." *IEEE Transactions on Software Engineering*, 1976.

[11] M. H. Halstead. *Elements of Software Science*. Elsevier, 1977.
