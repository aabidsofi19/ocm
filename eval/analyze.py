#!/usr/bin/env python3
"""Compute every number reported in the paper's evaluation.

usage: analyze.py WORKDIR RUNNER [BASELINE.json NAME]...

WORKDIR is the output of prepare.py, RUNNER the binary built from ./eval/run.
Extra pairs are result files from earlier extractor versions (for the ablation).
Writes WORKDIR/summary.json and prints it.
"""
import collections, copy, glob, hashlib, itertools, json, os, re, shutil, subprocess, sys, tempfile
import networkx as nx, numpy as np, yaml
from scipy import stats

WORK, RUNNER = os.path.abspath(sys.argv[1]), os.path.abspath(sys.argv[2])
M = ["CSA", "DD", "DB", "CV", "FE", "CDR"]
WORKLOADS = {"Deployment", "StatefulSet", "DaemonSet", "Job", "CronJob"}
load = lambda n: json.load(open(f"{WORK}/{n}"))
rng = np.random.default_rng(20260101)
yaml.SafeLoader.add_constructor("tag:yaml.org,2002:value", lambda l, n: n.value)


def run(jobs):
    p = subprocess.run([RUNNER], input=json.dumps(jobs), text=True, capture_output=True, check=True)
    return json.loads(p.stdout)


def matrix(services):
    return np.array([[s["metrics"][m] for m in M] for s in services], float)


def minmax(x):
    lo, hi = x.min(0), x.max(0)
    return np.where(hi > lo, (x - lo) / np.where(hi > lo, hi - lo, 1), 0.0)


def ranknorm(x):
    return np.column_stack([(stats.rankdata(c) - 1) / (len(c) - 1) if np.ptp(c) else np.zeros(len(c)) for c in x.T])


def zscore(x):
    sd = x.std(0)
    return np.where(sd > 0, (x - x.mean(0)) / np.where(sd > 0, sd, 1), 0.0)


def tau(a, b):
    return float(stats.kendalltau(a, b).statistic)


def spearman(a, b):
    return float(stats.spearmanr(a, b).statistic) if np.ptp(a) and np.ptp(b) else None


def units(job):
    """file -> unit, workload flag and size, using the pipeline's own identity rule."""
    out = collections.defaultdict(lambda: {"loc": 0, "workloads": 0})
    for f in sorted(glob.glob(job["path"] + "/**/*.y*ml", recursive=True)):
        text = open(f).read()
        docs = [d for d in yaml.safe_load_all(text) if isinstance(d, dict)]
        names = [(d.get("metadata") or {}).get("name") for d in docs]
        kinds = [d.get("kind") for d in docs]
        name = os.path.relpath(f, job["path"]).split("/")[0]
        if job["strategy"] == "manifest":
            name = next((n for n, k in zip(names, kinds) if n and k in WORKLOADS), next((n for n in names if n), None))
        if name:
            out[name]["loc"] += sum(1 for l in text.splitlines() if l.strip() and not l.strip().startswith("#"))
            out[name]["workloads"] += sum(k in WORKLOADS for k in kinds)
    return out


# ---------------------------------------------------------------- RQ1 extraction
def accuracy(services, truth, unit_names):
    # Earlier versions can misname units, so the edge universe comes from the truth.
    names = {s["name"] for s in services} | truth.keys() | {b for a in truth if a in unit_names for b in truth[a] if b in unit_names}
    pred = {(s["name"], d) for s in services for d in s.get("dependencies") or [] if d in names and d != s["name"]}
    gold = {(a, b) for a, bs in truth.items() for b in bs if a in unit_names and b in unit_names}
    return {"tp": len(pred & gold), "pred": len(pred), "gold": len(gold), "fp": sorted(pred - gold)}


def rates(a):
    p = a["tp"] / a["pred"] if a["pred"] else None
    r = a["tp"] / a["gold"]
    return {**a, "precision": p, "recall": r}


def graph_metrics(names, edges):
    g = nx.DiGraph()
    g.add_nodes_from(names)
    g.add_edges_from(e for e in edges if e[0] != e[1])
    c = nx.condensation(g)
    depth = {}
    for n in reversed(list(nx.topological_sort(c))):
        depth[n] = max((1 + depth[m] for m in c.successors(n)), default=0)
    return {n: (depth[c.graph["mapping"][n]], g.in_degree(n) + g.out_degree(n)) for n in names}


# ---------------------------------------------------------------- RQ2 behaviour
def mutate(kind, docs):
    w = next(d for d in docs if d.get("kind") in WORKLOADS)
    spec = w["spec"]
    pod = (spec.get("jobTemplate", {}).get("spec") or spec)["template"]["spec"]
    c = pod["containers"][0]
    env = lambda n, v: c.__setitem__("env", (c.get("env") or []) + [{"name": n, "value": v}])
    port = lambda p: c.__setitem__("ports", (c.get("ports") or []) + [p])
    if kind == "env var":
        env("OCM_PROBE", "on")
    elif kind == "container port":
        port({"containerPort": 19999})
    elif kind == "resource limit":
        c.setdefault("resources", {}).setdefault("limits", {})["example.com/probe"] = "1"
    elif kind == "host port":
        port({"containerPort": 19999, "hostPort": 19999})
    elif kind == "external URL":
        env("OCM_PROBE", "https://probe.example.com/v1")
    elif kind == "in-cluster URL":
        env("OCM_PROBE_URL", "http://ocm-probe:8080/v1")
    elif kind == "ingress path":
        docs.append({"apiVersion": "networking.k8s.io/v1", "kind": "Ingress", "metadata": {"name": "ocm-probe"},
                     "spec": {"rules": [{"host": "p.example.com", "http": {"paths": [{"path": "/", "pathType": "Prefix"}]}}]}})
    elif kind == "load balancer":
        docs.append({"apiVersion": "v1", "kind": "Service", "metadata": {"name": "ocm-probe"},
                     "spec": {"type": "LoadBalancer", "ports": [{"port": 80}]}})


EXPECT = {"env var": {"CSA": 1}, "container port": {"CSA": 1}, "resource limit": {"CSA": 1},
          "host port": {"CSA": 1, "FE": 1}, "external URL": {"CSA": 1, "FE": 1},
          "in-cluster URL": {"CSA": 1, "DB": 1, "DD": "max1"}, "ingress path": {"CSA": 1, "FE": 1},
          "load balancer": {"CSA": 2, "FE": 1}, "overlay file": {"CDR": 1}}


def controlled_edits(jobs):
    tmp = tempfile.mkdtemp(prefix="ocm-edits-")
    plan, batch = [], []
    for j in jobs:
        base = f"{tmp}/{j['name']}/base"
        shutil.copytree(j["path"], base, ignore=shutil.ignore_patterns(".git"))
        batch.append({**j, "name": f"{j['name']}|base", "path": base})
        targets = {}
        for f in sorted(glob.glob(base + "/**/*.y*ml", recursive=True)):
            docs = [d for d in yaml.safe_load_all(open(f)) if isinstance(d, dict)]
            w = [d["metadata"]["name"] for d in docs if d.get("kind") in WORKLOADS]
            if w:
                rel = os.path.relpath(f, base)
                targets.setdefault(rel.split("/")[0] if j["strategy"] == "dir" else w[0], (rel, docs))
        for unit, (rel, docs) in targets.items():
            for kind in EXPECT:
                d = f"{tmp}/{j['name']}/{len(plan)}"
                shutil.copytree(base, d)
                if kind == "overlay file":
                    cm = {"kind": "ConfigMap", "metadata": {"name": unit}, "data": {"A": "1"}}
                    for e in ("dev", "prod"):
                        p = f"{d}/{unit if j['strategy'] == 'dir' else 'overlays'}/{e}"
                        os.makedirs(p, exist_ok=True)
                        yaml.safe_dump(cm, open(f"{p}/ocm-probe.yaml", "w"))
                else:
                    new = copy.deepcopy(docs)
                    mutate(kind, new)
                    yaml.safe_dump_all(new, open(f"{d}/{rel}", "w"))
                plan.append((j["name"], unit, kind))
                batch.append({**j, "name": f"{j['name']}|{len(plan) - 1}", "path": d})
    res = {r["name"]: {s["name"]: s["metrics"] for s in r["services"]} for r in run(batch)}
    shutil.rmtree(tmp)
    ok = collections.Counter(); total = collections.Counter(); fails = []
    for i, (sysname, unit, kind) in enumerate(plan):
        before, after = res[f"{sysname}|base"], res[f"{sysname}|{i}"]
        want = {u: dict(v) for u, v in before.items()}
        for m, dv in EXPECT[kind].items():
            want[unit][m] = max(want[unit][m], 1) if dv == "max1" else want[unit][m] + dv
        if kind == "in-cluster URL":  # callers of `unit` may legitimately get deeper
            same = {u: {m: x for m, x in v.items() if m != "DD" or u == unit} for u, v in after.items()}
            want = {u: {m: x for m, x in v.items() if m != "DD" or u == unit} for u, v in want.items()}
        else:
            same = after
        total[kind] += 1
        if same == want:
            ok[kind] += 1
        else:
            fails.append((sysname, unit, kind))
    return {"passed": dict(ok), "total": dict(total), "failures": fails[:10]}


def volatility_edit(fixture):
    """k commits to one service's manifest must raise only its CV, by exactly k."""
    tmp = tempfile.mkdtemp(prefix="ocm-cv-")
    d = f"{tmp}/r"
    shutil.copytree(fixture["path"], d)
    env = {**os.environ, "GIT_AUTHOR_DATE": "2026-11-20T00:00:00Z", "GIT_COMMITTER_DATE": "2026-11-20T00:00:00Z",
           "GIT_CONFIG_GLOBAL": "/dev/null"}
    g = lambda *a, **k: subprocess.run(["git", "-C", d, "-c", "user.name=x", "-c", "user.email=x@example.com", *a],
                                       check=True, capture_output=True, env={**env, **k})
    g("init", "-q"); g("add", "."); g("commit", "-qm", "import", GIT_COMMITTER_DATE="2020-01-01T00:00:00Z")
    for i in range(5):
        open(f"{d}/cart/base/deployment.yaml", "a").write(f"# {i}\n")
        g("commit", "-qam", str(i))
    cv = {s["name"]: s["metrics"]["CV"] for s in run([{**fixture, "path": d}])[0]["services"]}
    shutil.rmtree(tmp)
    return cv


# ---------------------------------------------------------------- RQ3 robustness
def robustness(x):
    n = minmax(x)
    base = n.mean(1)
    order = np.argsort(-base, kind="stable")
    top1, top3 = order[0], set(order[:3])
    w = rng.dirichlet(np.ones(len(M)), 2000)
    taus, t1, t3 = [], 0, 0.0
    for s in w @ n.T:
        taus.append(tau(base, s))
        o = np.argsort(-s, kind="stable")
        t1 += o[0] == top1
        t3 += len(top3 & set(o[:3])) / 3
    taus = np.array(taus)
    rev = pairs = 0
    for drop in range(len(x)):
        keep = [i for i in range(len(x)) if i != drop]
        s = minmax(x[keep]).mean(1)
        b = base[keep]
        for i, j in itertools.combinations(range(len(keep)), 2):
            pairs += 1
            rev += (b[i] - b[j]) * (s[i] - s[j]) < -1e-12
    return {"weights_tau_median": float(np.median(taus)), "weights_tau_p5": float(np.percentile(taus, 5)),
            "top1_kept": t1 / len(w), "top3_overlap": t3 / len(w),
            "tau_rank_norm": tau(base, ranknorm(x).mean(1)), "tau_zscore": tau(base, zscore(x).mean(1)),
            "drop_one_reversal_rate": rev / pairs,
            "active_metrics": [m for m, c in zip(M, x.T) if np.ptp(c)],
            "drop_metric_tau": {m: tau(base, np.delete(n, k, 1).mean(1)) for k, m in enumerate(M) if np.ptp(x[:, k])}}


# ---------------------------------------------------------------- history
def history(results):
    by = collections.defaultdict(dict)
    for r in results:
        name, i = r["name"].split("@")
        by[name][int(i)] = {s["name"]: s for s in r["services"]}
    size = {j["name"]: units(j) for j in load("history.json")}
    rows, per = [], collections.defaultdict(list)
    for name, snaps in by.items():
        for i in sorted(snaps, reverse=True):
            if i - 1 not in snaps:
                continue
            now, nxt = snaps[i], snaps[i - 1]
            common = sorted(u for u in set(now) & set(nxt) if size[f"{name}@{i:02d}"][u]["workloads"])
            if len(common) < 5:
                continue
            x = matrix([now[u] for u in common])
            y = np.array([nxt[u]["metrics"]["CV"] for u in common], float)
            if not np.ptp(y):
                continue
            n = minmax(x)
            loc = np.array([size[f"{name}@{i:02d}"][u]["loc"] for u in common], float)
            preds = {"OCM": n.mean(1), "OCM without CV": np.delete(n, 3, 1).mean(1), "CV": x[:, 3], "CSA": x[:, 0], "LOC": loc}
            rows.append({"system": name, "snapshot": i, **{k: spearman(v, y) for k, v in preds.items()}})
    out = {}
    for k in ["OCM", "OCM without CV", "CV", "CSA", "LOC"]:
        # A constant predictor carries no ranking information: count it as rho = 0.
        v = np.array([r[k] if r[k] is not None else 0.0 for r in rows])
        # Windows of one system are not independent, so resample whole systems.
        groups = [v[[r["system"] == g for r in rows]] for g in sorted({r["system"] for r in rows})]
        boot = [np.mean(np.concatenate([groups[i] for i in rng.integers(len(groups), size=len(groups))])) for _ in range(5000)]
        out[k] = {"mean_rho": float(v.mean()), "ci95": [float(q) for q in np.percentile(boot, [2.5, 97.5])],
                  "positive": int((v > 0).sum()),
                  "by_system": [float(g.mean()) for g in groups]}
    traj = {n: [{"i": i, "services": len(s), "scores": {u: v["score"] for u, v in s.items()},
                 "cv_total": sum(v["metrics"]["CV"] for v in s.values())} for i, s in sorted(sn.items(), reverse=True)]
            for n, sn in by.items()}
    stab = {}
    for name, snaps in by.items():
        ts = []
        for i in snaps:
            if i - 1 in snaps:
                c = sorted(set(snaps[i]) & set(snaps[i - 1]))
                a, b = [snaps[i][u]["score"] for u in c], [snaps[i - 1][u]["score"] for u in c]
                if len(c) > 4 and np.ptp(a) and np.ptp(b):
                    ts.append(tau(a, b))
        stab[name] = {"snapshots": len(snaps), "median_tau": float(np.median(ts)), "min_tau": float(min(ts))}
    return {"windows": len(rows), "by_system": dict(collections.Counter(r["system"] for r in rows)),
            "future_commits": out, "rows": rows, "stability": stab, "trajectories": traj}


def scaling():
    """Replicate the fixture's nine services k times; median of 3 runs."""
    fixture = load("jobs.json")[0]
    tmp = tempfile.mkdtemp(prefix="ocm-scale-")
    out = []
    for k in (1, 10, 50, 100, 200, 400):
        d = f"{tmp}/{k}"
        for i in range(k):
            for svc in os.listdir(fixture["path"]):
                shutil.copytree(f"{fixture['path']}/{svc}", f"{d}/{svc}{i}")
        files = sum(len(f) for _, _, f in os.walk(d))
        secs = sorted(r["seconds"] for r in run([{**fixture, "path": d}] * 3))[1]
        out.append({"services": 9 * k, "files": files, "seconds": secs})
    shutil.rmtree(tmp)
    return out


# ================================================================ main
jobs, results, truth = load("jobs.json"), load("results.json"), load("edges.json")
real = [r for r in results if r["name"] in truth]
S = {}

extraction = {}
cohort = {r["name"]: {s["name"] for s in r["services"]} for r in results}
versions = {"current": results, **{n: json.load(open(p)) for p, n in zip(sys.argv[3::2], sys.argv[4::2])}}
for v, rs in versions.items():
    acc = {r["name"]: rates(accuracy(r["services"], truth[r["name"]], cohort[r["name"]])) for r in rs if r["name"] in truth}
    pool = {k: sum(a[k] for a in acc.values()) for k in ("tp", "pred", "gold")}
    acc["pooled"] = rates({**pool, "fp": []})
    acc["macro_recall"] = float(np.mean([a["recall"] for n, a in acc.items() if n != "pooled"]))
    acc["FE_total"] = {r["name"]: sum(s["metrics"]["FE"] for s in r["services"]) for r in rs}
    acc["dependency_names"] = {r["name"]: sum(len(s.get("dependencies") or []) for s in r["services"]) for r in rs}
    extraction[v] = acc
S["extraction"] = extraction

S["units"] = {}
for j, r in zip(jobs, results):
    u = units(j)
    assert {s["name"] for s in r["services"]} == set(u), j["name"]
    S["units"][j["name"]] = {"units": len(u), "workloads": sum(v["workloads"] for v in u.values()),
                             "without_workload": [n for n, v in u.items() if not v["workloads"]],
                             "loc": sum(v["loc"] for v in u.values())}

S["graph_substitution"] = {}
for r in real:
    svcs = r["services"]
    names = [s["name"] for s in svcs]
    inferred = [(s["name"], d) for s in svcs for d in s.get("dependencies") or []]
    outside = [e for e in inferred if e[1] not in names]
    x = matrix(svcs)
    check = graph_metrics(names, inferred)
    assert all(check[s["name"]] == (s["metrics"]["DD"], s["metrics"]["DB"]) for s in svcs), r["name"]
    t = graph_metrics(names, [(a, b) for a, bs in truth[r["name"]].items() for b in bs if a in names and b in names] + outside)
    x2 = x.copy()
    x2[:, 1], x2[:, 2] = [t[n][0] for n in names], [t[n][1] for n in names]
    a, b = minmax(x).mean(1), minmax(x2).mean(1)
    S["graph_substitution"][r["name"]] = {
        "tau": tau(a, b), "top1_before": names[int(a.argmax())], "top1_after": names[int(b.argmax())],
        "top3_overlap": len(set(np.argsort(-a, kind="stable")[:3]) & set(np.argsort(-b, kind="stable")[:3])),
        "mean_DD": [float(x[:, 1].mean()), float(x2[:, 1].mean())], "max_DD": [float(x[:, 1].max()), float(x2[:, 1].max())]}

S["edits"] = controlled_edits(jobs[:1] + [j for j in jobs if j["name"] in truth and j["name"] != "train-ticket"])
S["volatility_edit"] = volatility_edit(jobs[0])
digests = {hashlib.sha256(json.dumps([r["services"] for r in run(jobs)]).encode()).hexdigest() for _ in range(20)}
S["distinct_outputs_in_20_runs"] = len(digests)

S["robustness"] = {r["name"]: robustness(matrix(r["services"])) for r in results}

# Correlations: rank within system, then pool, so that system-level differences do not leak in.
size = {j["name"]: units(j) for j in jobs}
cols = collections.defaultdict(list)
for r in real:
    x = matrix(r["services"])
    loc = [size[r["name"]][s["name"]]["loc"] for s in r["services"]]
    feats = {**dict(zip(M, x.T)), "OCM": minmax(x).mean(1), "LOC": np.array(loc, float)}
    for k, v in feats.items():
        cols[k] += list((stats.rankdata(v) - (len(v) + 1) / 2) / len(v))
S["correlation"] = {a: {b: (float(np.corrcoef(cols[a], cols[b])[0, 1]) if np.ptp(cols[a]) and np.ptp(cols[b]) else None)
                        for b in cols} for a in cols}
S["loc_by_system"] = {r["name"]: spearman(np.array([s["score"] for s in r["services"]]),
                      np.array([size[r["name"]][s["name"]]["loc"] for s in r["services"]], float)) for r in real}

S["history"] = history(load("history_results.json"))
S["scaling"] = scaling()
json.dump(S, open(f"{WORK}/summary.json", "w"), indent=1)
