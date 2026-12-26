"""Check M41 matrix continuity, API additions and recorded XACK fault rounds offline."""
from collections import Counter
import csv
from datetime import datetime
import json
from pathlib import Path
import re

ROOT = Path(__file__).resolve().parents[1]
PLAN = ROOT / "plans/m41"
VERSIONS = ("go1.26.12", "go1.27.0")
WITNESSES = {
    "context": "entry.go.tmpl run.json",
    "di": "entry.go.tmpl run.json",
    "http-server": "entry.go.tmpl latency.csv",
    "framework": "build.json run.json",
    "database": "measure.go.tmpl latency.csv queue/redisstream:TestM41LostXACK xack.txt",
    "cache": "entry.go.tmpl latency.csv",
    "redis": "measure.go.tmpl run.json queue/redisstream:TestM41LostXACK xack.txt",
    "async-queue": "queue:TestPartitionProgress queue:TestPartitionRelease queue/redisstream:TestM41LostXACK xack.txt summary.json",
}


def check(ok, message):
    if not ok:
        raise SystemExit("M41: " + message)


def matrix(n):
    file = ROOT / f"plans/m{n}/Hyperf_Go_M{n}_108组件迁移进度.csv"
    with file.open(encoding="utf-8-sig", newline="") as f:
        return list(csv.reader(f, strict=True))


def review():
    old, new = matrix(40), matrix(41)
    fields = ["M41 判定", "M41 复核范围", "M41 直接证据", "M41 后续动作"]
    check(len(old) == len(new) == 109 and old[0] + fields == new[0], "expected 108 reviews")
    check(Counter(r[-4] for r in new[1:]) == {"部分迁移": 94, "Go 原生替代": 10, "无需迁移": 2, "尚未实现": 2},
          "classification totals changed")
    direct = set()
    for prior, row in zip(old[1:], new[1:]):
        name = prior[0].removeprefix("hyperf/")
        check(row[:-4] == prior and row[-4] == prior[-4] and all(v.strip() for v in row[-3:]),
              f"history or review drift for {name}")
        if name not in WITNESSES:
            check(row[-3:] == ["未作专项复核", "沿用 M40", "沿用原剩余边界"], f"unexpected scope for {name}")
            continue
        check(row[-2] == WITNESSES[name], f"unexpected witnesses for {name}")
        direct.add(name)
    check(direct == set(WITNESSES), "missing component reviews")
    for item in {word for evidence in WITNESSES.values() for word in evidence.split()}:
        if ":" in item:
            package, test = item.split(":")
            check(any(f"func {test}(" in file.read_text() for file in (ROOT / "src" / package).glob("*_test.go")),
                  f"missing test {item}")
        elif item.endswith(".tmpl"):
            check((ROOT / "src/fixtures/m41" / item).is_file(), f"missing fixture {item}")
        else:
            for version in VERSIONS:
                check((PLAN / "evidence" / version / item).is_file(), f"missing {version}/{item}")


def api():
    previous = (ROOT / "plans/m39/api.txt").read_text().splitlines()
    current = (PLAN / "api.txt").read_text().splitlines()
    additions = (PLAN / "api-additions.txt").read_text().splitlines()
    check(additions == [
        "src/queue\tfunc (*Partitions).Do(ctx context.Context, key string, fn func(index int) error) error",
        "src/queue\tfunc NewPartitions(count int) (*Partitions, error)",
        "src/queue\ttype Partitions struct",
    ], "unexpected queue API changes")
    check(current == sorted(previous + additions) and len(set(current)) == 1381, "API snapshot drift")


def environment():
    # The two archives are from the same host with no concurrent load runs.
    intervals, hosts, images, sources = [], set(), set(), []
    for version in VERSIONS:
        path = PLAN / "evidence" / version
        build = json.loads((path / "build.json").read_text())
        run = json.loads((path / "run.json").read_text())
        check(build["go"] == version and run["mode"] == "full", "unexpected deployment")
        hosts.add((run["platform"], run["cpu_max"], run["gomaxprocs"]))
        sources.append(build["sources"])
        for trial in run["trials"]:
            images.add(tuple(trial["images"]))
            intervals.append(tuple(datetime.fromisoformat(trial[k]) for k in ("started", "finished")))
    intervals.sort()
    check(len(intervals) == 6 and all(a[1] <= b[0] for a, b in zip(intervals, intervals[1:])),
          "overlapping or missing full trials")
    check(hosts == {("Linux/x86_64", "400000 100000", 2)} and len(images) == 1 and sources[0] == sources[1],
          "measurement environment drift")


def xack(version, text, seen):
    # Keep each dropped reply tied to its subtest and round, including the
    # different stream lengths after replay. Missing/skipped cases never pass.
    lines = iter(text.splitlines())

    def expect(pattern):
        line = next(lines, "")
        match = re.fullmatch(pattern, line)
        check(match, f"{version}: expected {pattern}, got {line!r}")
        return match

    expect(rf"go version {re.escape(version)} linux/amd64")
    for _ in range(3):
        expect("=== RUN   TestM41LostXACK")
        for mode, retained in (("shared", 2), ("exclusive", 0)):
            expect(f"=== RUN   TestM41LostXACK/{mode}")
            match = expect(rf"    ack_reply_test\.go:\d+: {mode} XACK=1 reply dropped, "
                           rf"deliveries=2 attempts=1 writes=1 total=75 receipts=1 pending=0 "
                           rf"retained={retained} id=(invoice-[A-Z2-7]{{26}})")
            check(match[1] not in seen, f"{version}: repeated business key {match[1]}")
            seen.add(match[1])
        expect(r"--- PASS: TestM41LostXACK \(\d+\.\d+s\)")
        for mode in ("shared", "exclusive"):
            expect(rf"    --- PASS: TestM41LostXACK/{mode} \(\d+\.\d+s\)")
    expect("PASS")
    expect(r"ok\s+github\.com/hyperf/hyperf-go/src/queue/redisstream\s+\d+\.\d+s")
    expect("M41 XACK: shared and exclusive replies lost after success, 3 rounds passed")
    check(next(lines, None) is None, f"{version}: unexpected trailing XACK log")


if __name__ == "__main__":
    review()
    api()
    environment()
    ids = set()
    for version in VERSIONS:
        xack(version, (PLAN / "evidence" / version / "xack.txt").read_text(), ids)
    print("M41: 108 rows, 8 targeted, 100 inherited, 3 API additions, 12 distinct lost XACK replies")
