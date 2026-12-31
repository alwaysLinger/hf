"""Compare the selected package graphs of two checkouts. Warm each module first.

Run make dependencies for the policy assertions and their counterexamples.
Use --base /path/to/checkout for a delta or --json for the complete graph.
"""
import argparse
from collections import Counter
import json
import os
from pathlib import Path
import subprocess


ROOT = Path(__file__).resolve().parents[3]
HF = "github.com/hyperf/hf"
ENV = dict(os.environ, GOWORK="off", GOTOOLCHAIN="local", GOPROXY="off", GONOPROXY="none")


def packages(directory):
    fields = "ImportPath,Name,ForTest,Module,Imports,Deps,GoFiles,CgoFiles,DepOnly"
    data = subprocess.check_output([
        "go", "list", "-mod=readonly", "-deps", "-test", "-json=" + fields, "./...",
    ], cwd=directory, env=ENV, text=True)
    # go list emits a stream of JSON objects, one per build or test variant.
    decoder, index, graph = json.JSONDecoder(), 0, {}
    while index < len(data):
        item, index = decoder.raw_decode(data, index)
        graph[item["ImportPath"]] = item
        while index < len(data) and data[index].isspace():
            index += 1
    return graph


def kind(path, item):
    if (path == HF + "/internal/deptest" or "ForTest" in item or path.endswith(".test")
            or not (item.get("GoFiles") or item.get("CgoFiles"))):
        return "test"
    if item["Name"] == "main" or "/cmd/" in path:
        return "command"
    if path == HF + "/wired":
        return "generated"
    if {"modules", "example", "interop", "starter"}.intersection(path.split("/")):
        return "example"
    return "library"


def inventory(root):
    rows = {}
    for directory in [root, *sorted(p.parent for p in root.glob("labs/*/go.mod"))]:
        graph = packages(directory)
        for path, item in graph.items():
            if item.get("DepOnly"):
                continue
            deps = item.get("Deps", [])
            modules = set()
            for dep in deps:
                module = graph[dep].get("Module")
                if module and not module.get("Main") and module["Path"] != HF:
                    modules.add(module["Path"] + "@" + module["Version"])
            rows[path] = {
                "module": item["Module"]["Path"],
                "kind": kind(path, item),
                "generated": sorted(f for f in item.get("GoFiles", []) if f.endswith(".gen.go")),
                "imports": sorted(set(item.get("Imports", []))),
                "reachable": sorted(deps),
                "third_party": sorted(modules),
            }
    # Constructor edges do not necessarily appear in the package graph.
    manifest = json.loads((root / "wired/manifest.json").read_text())
    wired = {"construction": manifest["construction"],
             "inputs": {e["symbol"]: e["inputs"] for e in manifest["entries"] if e.get("inputs")}}
    return {"packages": rows, "wired": wired}


def differences(old, new):
    delta = {}
    for path in sorted(old.keys() | new.keys()):
        before, after = old.get(path, {}), new.get(path, {})
        if before == after:
            continue
        changes = {}
        for key in ("imports", "reachable", "third_party", "generated"):
            left, right = set(before.get(key, [])), set(after.get(key, []))
            if left != right:
                changes[key] = {"added": sorted(right - left), "removed": sorted(left - right)}
        for key in ("module", "kind"):
            if before.get(key) != after.get(key):
                changes[key] = {"added": [after[key]] if after else [], "removed": [before[key]] if before else []}
        delta[path] = changes
    return delta


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base", type=Path, help="read-only baseline checkout")
    parser.add_argument("--json", action="store_true", help="include all direct and reachable imports")
    args = parser.parse_args()
    report = inventory(ROOT)
    if args.base:
        old = inventory(args.base.resolve())
        report["delta"] = differences(old["packages"], report["packages"])
        report["wired_changed"] = old["wired"] != report["wired"]
        if report["wired_changed"]:
            report["previous_wired"] = old["wired"]
    if args.json:
        print(json.dumps(report, sort_keys=True))
        return
    rows = report["packages"]
    print("Main module:", dict(Counter(r["kind"] for r in rows.values() if r["module"] == HF)))
    print("Standalone labs:", dict(Counter(r["module"] for r in rows.values() if r["module"] != HF)))
    if args.base:
        for path, changes in report["delta"].items():
            summary = [f"{key} +{len(v['added'])}/-{len(v['removed'])}" for key, v in changes.items()]
            print(path, *summary)
        print("Wired changed:", report["wired_changed"])
    print("Construction:", *report["wired"]["construction"], sep="\n  ")
    for symbol, inputs in report["wired"]["inputs"].items():
        print(symbol, *inputs, sep="\n  ")


if __name__ == "__main__":
    main()
