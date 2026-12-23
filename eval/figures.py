#!/usr/bin/env python3
"""Draw the paper's figures. usage: figures.py WORKDIR OUTDIR"""
import json, os, sys
import matplotlib
matplotlib.use("svg")
import matplotlib.pyplot as plt

S = json.load(open(f"{sys.argv[1]}/summary.json"))
OUT = sys.argv[2]
os.makedirs(OUT, exist_ok=True)
BLUE, ORANGE, INK, MUTED, GRID = "#257de0", "#f47230", "#191919", "#666666", "#e2e2e2"
plt.rcParams.update({"font.family": "sans-serif", "font.sans-serif": ["Liberation Sans", "Arial", "DejaVu Sans"], "font.size": 8,
                     "axes.edgecolor": GRID, "axes.labelcolor": MUTED, "xtick.color": MUTED, "ytick.color": INK,
                     "text.color": INK, "svg.hashsalt": "ocm", "axes.spines.top": False, "axes.spines.right": False,
                     "axes.spines.left": False, "ytick.left": False, "xtick.bottom": False})
W = 3.45


def save(fig, name):
    fig.savefig(f"{OUT}/{name}.svg", bbox_inches="tight", pad_inches=0.03, metadata={"Date": None})


def axis(ax, names, xlabel, lo=0, hi=1):
    ax.set_yticks(range(len(names)), names)
    ax.invert_yaxis()
    ax.set_xlim(lo, hi)
    ax.set_xlabel(xlabel)
    ax.grid(axis="x", color=GRID, lw=0.6)
    ax.set_axisbelow(True)


# 1. Edge recall before and after
cur, orig = S["extraction"]["current"], S["extraction"]["original"]
names = sorted((n for n, a in cur.items() if isinstance(a, dict) and "recall" in a and n != "pooled"), key=lambda n: -cur[n]["recall"])
fig, ax = plt.subplots(figsize=(W, 2.15))
for i, n in enumerate(names):
    a, b = orig[n]["recall"], cur[n]["recall"]
    ax.plot([a, b], [i, i], color=GRID, lw=2, zorder=1)
    ax.scatter(a, i, s=52, facecolor="white", edgecolor=ORANGE, lw=1.6, zorder=2, label="original extractor" if not i else None)
    ax.scatter(b, i, s=26, color=BLUE, zorder=3, label="corrected extractor" if not i else None)
    ax.text(1.06, i, f"{cur[n]['tp']}/{cur[n]['gold']}", va="center", color=MUTED, clip_on=False)
axis(ax, names, "recall of true service-to-service edges", -0.03, 1.03)
ax.legend(loc="lower center", bbox_to_anchor=(0.45, 1.0), ncol=2, frameon=False, handletextpad=0.2, columnspacing=1.2)
save(fig, "edge-recall")

# 2. Rank agreement under random weights
r = S["robustness"]
names = sorted((n for n in r if len(r[n]["active_metrics"]) > 2), key=lambda n: -r[n]["weights_tau_median"])
fig, ax = plt.subplots(figsize=(W, 1.75))
for i, n in enumerate(names):
    lo, m = r[n]["weights_tau_p5"], r[n]["weights_tau_median"]
    ax.plot([lo, m], [i, i], color=BLUE, lw=2, solid_capstyle="round")
    ax.scatter(m, i, s=30, color=BLUE, zorder=3)
    ax.text(1.06, i, f"{r[n]['top1_kept']:.0%}", va="center", color=MUTED, clip_on=False)
ax.text(1.06, -0.95, "top-1\nkept", va="center", color=MUTED, fontsize=7, clip_on=False)
axis(ax, names, "Kendall τ with the equal-weight ranking (5th percentile to median)", -0.03, 1.03)
save(fig, "weight-sensitivity")

# 3. Association with future configuration commits
f = S["history"]["future_commits"]
names = list(f)
fig, ax = plt.subplots(figsize=(W, 1.6))
for i, n in enumerate(names):
    c = MUTED if n == "LOC" else BLUE
    ax.plot(f[n]["ci95"], [i, i], color=c, lw=2, solid_capstyle="round")
    ax.scatter(f[n]["mean_rho"], i, s=30, color=c, zorder=3)
    ax.text(0.445, i, f"{f[n]['mean_rho']:.2f}", va="center", color=MUTED, clip_on=False)
ax.axvline(0, color=MUTED, lw=0.8)
axis(ax, ["LOC (size baseline)" if n == "LOC" else n for n in names], "mean Spearman ρ with commits in the next 90 days", -0.2, 0.43)
save(fig, "future-change")
