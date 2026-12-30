"""Verify a single toolchain's predeclared overhead and natural sample budgets.

Supply a directory containing abc and consecutive panel-1 .. panel-N outputs
of sampler.py. The pilot, old records and synthetic controls are never pooled.
Set PYTHONPATH to the restored scripts directory. Save stdout outside the input.
"""
import argparse
from collections import Counter
from datetime import datetime
import json
from pathlib import Path

from sampling import check


KEYS = ("quiet/detail", "quiet/stock", "sync/detail", "sync/stock")
MAX_PANELS = 6
COUNTS = ("n", "valid", "clock", "no_frame", "owned", "tx", "rx", "calls",
          "batches_with_slow", "trials_with_slow")


def target(n, valid):
    return 5*valid >= 4*n if n else None


def validate(c):
    check(all(type(c[k]) is int and c[k] >= 0 for k in COUNTS), "invalid sample count")
    check(c["calls"] == 3*4*1408 and c["n"] <= c["calls"] and
          c["n"] == c["valid"]+c["no_frame"]+c["clock"] and
          max(c["tx"], c["rx"]) <= c["owned"] <= c["valid"] and
          c["target"] is target(c["n"], c["valid"]), "invalid sample denominator")
    check(c["trials_with_slow"] <= 3 and
          c["trials_with_slow"] <= c["batches_with_slow"] <= c["n"] and
          bool(c["trials_with_slow"]) == bool(c["n"]), "invalid slow batch count")


def assess(panels):
    check(len(panels) <= MAX_PANELS, "excess natural samples")
    groups = {key: Counter() for key in KEYS}
    done = False
    for index, panel in enumerate(panels, 1):
        check(not done and panel.keys() == set(KEYS), "unplanned panel or missing group")
        for key, row in panel.items():
            validate(row)
            groups[key].update({k: row[k] for k in COUNTS})
        # Stop on the incidence of slow calls, never on hits, misses or the
        # measured ratio. More workers from a single stall are not more trials.
        done = index == MAX_PANELS or index >= 2 and all(
            group["trials_with_slow"] >= 2 for group in groups.values())
    rows = {key: dict(g, target=target(g["n"], g["valid"])) for key, g in groups.items()}
    blocked = sorted(key for key, group in rows.items() if not group["target"])
    return dict(panels=len(panels), groups=rows, blocked=blocked,
                decision=("blocked" if blocked else "pass") if done else "continue")


def report(root):
    import sampler
    from sustained_report import APPLICATIONS

    paths = [root/"abc"]+sorted(root.glob("panel-*"))
    check(root.is_dir() and set(root.iterdir()) == set(paths) and
          all(p.is_dir() and not p.is_symlink() for p in paths), "expected abc and consecutive panels")
    runs, panels, totals, servers = {}, [], Counter(), set()
    reference = previous = None
    verdict = assess([])
    for i, path in enumerate(paths):
        stage = "panel" if i else "abc"
        check(verdict["decision"] == "continue" and path.name == (f"panel-{i}" if i else "abc"),
              "missing or unplanned panel")
        data = sampler.report(path)
        summary = path/"summary.json"
        check(data["stage"] == stage and summary.read_bytes() == sampler.encoded(data),
              "changed or wrong study")
        key = {k: data[k] for k in ("go", "hardware", "build", "sources", "shared", "cpu", "host",
                                     "base", "protocol", "period_ns")}
        check(key["cpu"] == 4 and key["build"]["app_sha256"] == APPLICATIONS[key["go"]] and
              (reference is None or key == reference), "unregistered setup or cross-panel drift")
        reference = key
        trials = [t for group in data["groups"].values() for t in group]
        start = min(datetime.fromisoformat(t["started"]) for t in trials)
        check((previous is None or previous < start) and servers.isdisjoint(data["servers"]),
              "overlap, reordering or service reuse")
        servers.update(data["servers"])
        previous = max(datetime.fromisoformat(t["finished"]) for t in trials)
        runs[path.name] = sampler.digest(summary)
        totals.update(data["total"])
        if i:
            coverage = data["coverage"]
            panels.append({m+"/"+a: c for m, arms in coverage.items() for a, c in arms.items()})
        verdict = assess(panels)
        if data["warnings"] or data.get("p99_exceeded"):
            verdict.update(decision="blocked", halted=path.name, warnings=data["warnings"],
                           p99_exceeded=data.get("p99_exceeded", []))
    return dict(**reference, **verdict, totals=dict(totals), summaries=runs, per_panel=panels)


if __name__ == "__main__":
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("directory", type=Path)
    args = p.parse_args()
    print(json.dumps(report(args.directory), sort_keys=True, indent=2, allow_nan=False))
