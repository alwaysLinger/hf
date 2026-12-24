"""Build M19's review matrix from upstream files, human scope decisions and two runs."""
import argparse
import collections
import csv
import hashlib
import io
import json
from pathlib import Path
import re
import runpy
import tarfile

ROOT = Path(__file__).resolve().parents[1]
OUT = ROOT / "plans/m19"
URL = "https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/"
ARCHIVE = "5843010f4ca834ec5c1199319a3a8ad068be8ae77a18d930cf4d8fa625585a33"
MODULE = "github.com/huangdijia/hyperf-go/"
VERSIONS = {"126": "1.26.12", "127": "1.27.0"}
REPLAY = runpy.run_path(str(ROOT / "scripts/m19-replay.py"))["cases"]
LABELS = {"P0": "部分迁移", "P1": "部分迁移", "P2": "部分迁移", "N": "Go 原生替代", "X": "尚未实现"}


def require(ok, why):
    if not ok:
        raise SystemExit(why)


def emit(filename, data, check):
    path = OUT / filename
    if check:
        require(path.is_file() and path.read_bytes() == data.encode(), f"stale M19 record: {filename}")
    else:
        path.write_bytes(data.encode())


def csv_text(rows):
    buf = io.StringIO()
    csv.writer(buf, lineterminator="\n").writerows(rows)
    return "\ufeff" + buf.getvalue()


def source_manifest(source, scope):
    # Read the pinned tar without extracting anything. Verify the files the PHP
    # process will use against that same archive, including relevant docs.
    archive = source.parent / "hyperf.tar.gz"
    require(hashlib.sha256(archive.read_bytes()).hexdigest() == ARCHIVE, "unexpected Hyperf archive")
    files = {}
    topics = {f"docs/zh-cn/{v[2]}.md" for v in scope.values()}
    with tarfile.open(archive, "r:gz") as tar:
        for info in tar:
            if not info.isfile():
                continue
            path = info.name.partition("/")[2]
            if path not in topics and not re.fullmatch(r"src/[^/]+/(composer\.json|(?:src|output)/.+\.php)", path):
                continue
            raw = tar.extractfile(info).read()
            require(raw and (source / path).read_bytes() == raw, f"upstream file mismatch: {path}")
            files[path] = hashlib.sha256(raw).hexdigest()
    manifests = {p.split("/")[1] for p in files if p.endswith("/composer.json")}
    require(manifests == set(scope), f"Composer package drift: {manifests ^ set(scope)}")
    inventory = {}
    for name, (_, symbol, topic, *_) in scope.items():
        prefix = f"src/{name}/"
        composer = prefix + "composer.json"
        require(json.loads((source / composer).read_text())["name"] == f"hyperf/{name}", composer)
        paths = sorted(p for p in files if p.startswith(prefix) and p.endswith(".php"))
        candidates = [p for p in paths if p.endswith(f"/{symbol}.php")]
        require(candidates, f"missing PHP source: {name} {symbol}")
        entry = min(candidates, key=lambda p: (p.count("/"), p))
        doc = f"docs/zh-cn/{topic}.md"
        digest = hashlib.sha256()
        for p in [composer, *paths]:
            digest.update(f"{p}\t{files[p]}\n".encode())
        inventory[name] = dict(php=len(paths), entry=entry, doc=doc, doc_sha256=files[doc],
                               source_sha256=digest.hexdigest())
    return inventory


def reports(tag):
    def read(suite, markers, allow_skip=False):
        data = (OUT / f"{suite}-go{tag}.txt").read_text()
        for m in [f"go version go{VERSIONS[tag]} linux/amd64", *markers]:
            require(m in data, f"{suite} {tag}: missing {m}")
        require("FAIL" not in data and (allow_skip or "--- SKIP:" not in data), f"{suite} {tag}: incomplete")
        return data

    core = read("core", ["TestM19SeparateBinding", "TestM19TrackingIsolation", "TestM19ConcurrentForm",
                         "TestM19AspectRules", "TestM19Collection", "TestM19ConcurrentIDs"], True)
    php = read("php", ["PHP 8.4.27 / Swoole 6.3.2 / Hyperf 3.2.9", "M19 DI parity: 10 operations matched",
                       "M19 AOP parity: 6 calls matched", "ORM PHP parity steps=16 queries=7 predicates=336",
                       "validation parity: 42 cases, 37 matched, 5 intentional differences",
                       "collection parity: 8 inputs, 40 matched projections", "snowflake parity: 8 vectors, 7 transitions",
                       "M19 PHP differential checks passed"])
    def passed(text):
        return set(re.findall(r"^--- PASS: (Test\w+) ", text, re.M))
    require(passed(core) <= passed(php) and len(passed(php)) == 18, f"incomplete parity suite {tag}")
    live = read("live", ["tracked MySQL: rollback retained edits", "10 targeted MySQL / Redis tests passed",
                         "Hyperf and Go: dirty title only"])
    replica = read("replica", ["positioned=new via source", "positioned=new via replica"])
    require(len(passed(live)) == 11 and passed(replica) == {"TestLiveReplica"}, f"live tests missing {tag}")
    read("demo", ["app: OK", "M19 offline parcel: generated command, advice, collection, node ID and validation passed"])
    read("api", ["1194 previous entries, 54 additions, 243 baseline contracts checked"])
    read("upgrade", ["module zip passed", "M18 offline -> current module -> M18 offline: original manifest and tests restored"])
    records = {}
    for line in read("audit", []).splitlines()[1:]:
        action, package, test = line.split("\t")
        key = package, test
        require(key not in records and action in ("pass", "skip"), line)
        records[key] = action
    return records, passed(live), passed(replica)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--check", action="store_true")
    parser.add_argument("--upstream", type=Path, help="extracted pinned hyperf directory next to hyperf.tar.gz")
    args = parser.parse_args()
    scope = REPLAY()
    prior = next((ROOT / "plans/m18").glob("*108*.csv"))
    with prior.open(encoding="utf-8-sig") as f:
        rows = list(csv.reader(f))[1:]
    require(len(scope) == 108 and list(scope) == [r[1].removeprefix("hyperf/") for r in rows],
            "expected the same 108 packages as M18, in order")
    if args.upstream:
        items = source_manifest(args.upstream.resolve(), scope)
        emit("upstream.json", json.dumps(items, indent=2, ensure_ascii=False) + "\n", args.check)
    else:
        items = json.loads((OUT / "upstream.json").read_text())
    require(list(items) == list(scope), "unexpected upstream package list")
    history = set((ROOT / "plans/m18/api.txt").read_text().splitlines())
    api = (OUT / "api.txt").read_text().splitlines()
    require(len(api) == len(set(api)) == 1248 and history <= set(api), "unexpected API delta")
    emit("api-additions.txt", "".join(f"{s}\n" for s in api if s not in history), args.check)
    reports_by_go = [reports(tag) for tag in VERSIONS]
    require(reports_by_go[0] == reports_by_go[1], "Go version discrepancy")
    offline, live, replica = reports_by_go[0]
    selected = set()
    counts = collections.Counter()
    totals = collections.Counter()
    result = [["Composer 包", "领域", "主要职责", "M19 判定", "缺口优先级", "验证范围或可用替代",
               "边界与下一项验收", "主线实现或原生方式", "测试文件", "代表测试", "M19 双版本代表测试",
               "PHP 源码", "上游中文资料", "历史阶段", "历史证据目录"]]
    for row in rows:
        name = row[1].removeprefix("hyperf/")
        priority, symbol, topic, entry, test, verified, gap, file = scope[name]
        item = items[name]
        require(item["entry"].startswith(f"src/{name}/") and item["entry"].endswith(f"/{symbol}.php")
                and item["doc"] == f"docs/zh-cn/{topic}.md" and item["php"] > 0, name)
        kind = LABELS[priority]
        counts[kind] += 1
        evidence = "无实现"
        if file:
            entry = entry[1:] if entry.startswith("@") else f"src/{entry}.go"
            key = MODULE + str(file.parent), test
            selected.add(key)
            require(key in offline, f"missing test {name}: {key}")
            if offline[key] == "pass":
                evidence = "离线通过"
            elif test in live or test in replica:
                evidence = "隔离实测通过"
            else:
                evidence = "条件跳过，沿用历史"
            require(priority != "P0" or "通过" in evidence, f"P0 witness skipped: {name}")
        totals[evidence] += 1
        result.append([row[1], row[2], row[3], kind, priority if priority.startswith("P") else "—",
                       verified, gap, entry, str(file or "—"), test, evidence,
                       URL + item["entry"], URL + item["doc"], row[0], row[8]])
    require(selected == set(offline), "audit log contains stale test witnesses")
    require(collections.Counter(x[0] for x in scope.values()) ==
            {"P0": 15, "P1": 47, "P2": 30, "N": 14, "X": 2}, "review M19 scope and priority totals")
    require(totals == {"离线通过": 78, "隔离实测通过": 11, "条件跳过，沿用历史": 17, "无实现": 2},
            "review M19 evidence totals")
    require(len(selected) == 99 and list(offline.values()).count("pass") == 72,
            "review unique offline test counts")
    emit("Hyperf_Go_M19_108组件迁移进度.csv", csv_text(result), args.check)
    print(f"M19 packages={len(scope)}, PHP files={sum(i['php'] for i in items.values())}, tests={len(selected)}")
    print(dict(counts), dict(totals))
    print("P0 witnesses passed on both versions. Beta scope review remains manual.")


if __name__ == "__main__":
    main()
