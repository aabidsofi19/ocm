#!/usr/bin/env python3
"""Fetch the pinned subject repositories and write the analysis jobs.

usage: prepare.py WORKDIR      (needs git and network access)

Creates WORKDIR/jobs.json (current snapshots), WORKDIR/history.json (quarterly
snapshots), and WORKDIR/edges.json (ground truth including train-ticket).
"""
import collections, concurrent.futures as cf, datetime as dt, glob, json, os, re, subprocess, sys

HERE = os.path.dirname(os.path.abspath(__file__))
WORK = os.path.abspath(sys.argv[1])
CFG = json.load(open(f"{HERE}/subjects.json"))
SNAPSHOTS, STEP = 24, dt.timedelta(days=CFG["cvDays"])


def git(repo, *args):
    return subprocess.run(["git", "-C", repo, *args], check=True, text=True, capture_output=True).stdout.strip()


def fetch(s):
    repo = f"{WORK}/repos/{s['name']}"
    if not os.path.isdir(repo):
        os.makedirs(f"{WORK}/repos", exist_ok=True)
        subprocess.run(["git", "clone", "-q", "--filter=blob:none", "--no-checkout", s["url"], repo], check=True)
    paths = [f"/{s['path']}/"] if "path" in s else [f"/{p}" for p in s["split"]]
    git(repo, "sparse-checkout", "set", "--no-cone", *paths, *s.get("sources", []))
    git(repo, "checkout", "-q", "--detach", s["commit"])
    when = dt.datetime.fromisoformat(git(repo, "log", "-1", "--format=%cI")).astimezone(dt.timezone.utc)
    path = f"{repo}/{s['path']}" if "path" in s else split(s, repo)
    history = snapshots(s, repo, paths, when) if s.get("history") else []
    return job(s, s["name"], path, when), history


def job(s, name, path, when):
    now = (when + dt.timedelta(seconds=1)).strftime("%Y-%m-%dT%H:%M:%SZ")
    return {"name": name, "path": path, "strategy": s["strategy"], "cvDays": CFG["cvDays"], "now": now}


def split(s, repo):
    """One file per named object group, for repos that keep every service in one file."""
    out = f"{WORK}/split/{s['name']}"
    os.makedirs(out, exist_ok=True)
    groups = collections.defaultdict(list)
    for p in s["split"]:
        for doc in re.split(r"(?m)^---\s*$", open(f"{repo}/{p}").read()):
            m = re.search(r"(?m)^metadata:\n(?:  .*\n)*?  name: (\S+)", doc)
            if m:
                groups[m[1]].append(doc.strip("\n"))
    for name, docs in groups.items():
        open(f"{out}/{name}.yaml", "w").write("\n---\n".join(docs) + "\n")
    return out


def snapshots(s, repo, paths, end):
    jobs, seen = [], set()
    for i in range(SNAPSHOTS):
        when = end - i * STEP
        sha = git(repo, "rev-list", "-1", f"--before={when.isoformat()}", s["commit"])
        if not sha or not git(repo, "ls-tree", "-d", sha, s["path"]):
            break
        tree = f"{WORK}/history/{s['name']}/{i:02d}"
        if not os.path.isdir(tree):
            git(repo, "worktree", "add", "-q", "--no-checkout", "--detach", tree, sha)
            git(tree, "sparse-checkout", "set", "--no-cone", *paths)
            git(tree, "checkout", "-q")
        jobs.append(job(s, f"{s['name']}@{i:02d}", f"{tree}/{s['path']}", when))
    return jobs


def train_ticket_edges(repo):
    """Calls name their target as a string literal, so edges can be read off the source."""
    edges = collections.defaultdict(set)
    files = glob.glob(f"{repo}/ts-*/src/main/**/*.java", recursive=True)
    files += glob.glob(f"{repo}/ts-*/*.py") + glob.glob(f"{repo}/ts-*/nginx.conf")
    for f in files:
        src = os.path.relpath(f, repo).split("/")[0]
        text = re.sub(r"/\*.*?\*/", "", open(f, errors="ignore").read(), flags=re.S)
        text = re.sub(r"(?m)(?<!:)//.*$", "", text)
        for a, b in re.findall(r'"(?:http://)?(ts-[a-z0-9-]+)"|http://(ts-[a-z0-9-]+)', text):
            edges[src].add(a or b)
    routes = open(f"{repo}/ts-gateway-service/src/main/resources/application.yml").read()
    edges["ts-gateway-service"].update(re.findall(r"uri: lb://\$\{\w+:(ts-[a-z0-9-]+)\}", routes))
    return {k: sorted(v - {k}) for k, v in edges.items()}


with cf.ThreadPoolExecutor(len(CFG["subjects"])) as ex:
    done = list(ex.map(fetch, CFG["subjects"]))
fixture = {"name": "online-store", "path": os.path.abspath(f"{HERE}/../testdata/online-store"),
           "strategy": "dir", "cvDays": CFG["cvDays"], "now": "2026-12-01T00:00:00Z"}
json.dump([fixture] + [j for j, _ in done], open(f"{WORK}/jobs.json", "w"), indent=1)
json.dump([h for _, hs in done for h in hs], open(f"{WORK}/history.json", "w"), indent=1)
truth = {k: v["edges"] for k, v in json.load(open(f"{HERE}/ground_truth.json")).items() if k != "_comment"}
truth["train-ticket"] = train_ticket_edges(f"{WORK}/repos/train-ticket")
json.dump(truth, open(f"{WORK}/edges.json", "w"), indent=1)
print({j["name"]: len(h) for j, h in done})
