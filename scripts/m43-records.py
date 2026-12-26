"""Check M43 review scope and references. Measurement and CI results are checked separately."""
import argparse
from pathlib import Path
import re
import runpy

ROOT = Path(__file__).resolve().parents[1]
PLAN = ROOT / "plans/m43"
PRIOR = runpy.run_path(str(ROOT / "scripts/m42-records.py"))
CANDIDATE = "2b3e2cd19e3fcaab91660e4b943ebb491d72ea48"
UPSTREAM = "111f4122bbd2551726df980a01c040e88bdb4d09"
ARCHIVE = "5843010f4ca834ec5c1199319a3a8ad068be8ae77a18d930cf4d8fa625585a33"
ENTRY = "src/fixtures/m42/entry.go.tmpl"
REFERENCES = {
    "context": ENTRY,
    "di": ENTRY,
    "http-server": "scripts/m43-run.py",
    "framework": "scripts/m43-build.sh scripts/m43-package.py plans/m43/package/",
    "database": ("src/queue/outbox/inbox.go src/fixtures/m41/measure.go.tmpl "
                 "src/fixtures/m43/probe.go.tmpl scripts/m43-report.py"),
    "cache": "scripts/m43-run.py src/cache/dial_retention_test.go",
    "redis": "src/queue/redisstream/ack_reply_test.go scripts/m43-run.py",
    "async-queue": "src/queue/partitions_test.go src/fixtures/m43/instrument.patch scripts/m43-report.py",
}
ADDITIONAL = {"queue:TestPartitionProgress", "queue:TestPartitionRelease", "cache:TestCacheRefusedDialRetention"}


def check(ok, message):
    if not ok:
        raise SystemExit("M43: " + message)


def matrix(p0, scope_only):
    old, new = (PRIOR["matrix"](n) for n in (42, 43))
    columns = ["M43 判定", "M43 复核范围", "M43 直接证据", "M43 后续动作"]
    check(len(new) == 109 and new[0] == old[0] + columns, "matrix shape")
    check(REFERENCES.keys() == PRIOR["TARGETS"].keys() and len(REFERENCES) == 8, "load selection")
    reviews, paths = [], set()
    for previous, row in zip(old[1:], new[1:]):
        name = previous[0].removeprefix("hyperf/")
        check(row[:-4] == previous and row[-4] == previous[-4], f"history, order or classification drift for {name}")
        scope, evidence, action = row[-3:]
        if name not in p0:
            check(row[-3:] == ["未作专项复核", "沿用 M42", "沿用原剩余边界"], f"unexpected scope for {name}")
            continue
        load = name in REFERENCES
        expected = REFERENCES[name] + " plans/m43/evidence/" if load else "docs/core/support.md plans/m43/support.md"
        check(evidence == expected, f"wrong evidence for {name}")
        paths.update(evidence.split())
        cases = " ".join(f"`{test}`" for test in p0[name])
        reviews.append([f"`{name}`", "长测" if load else "静态", scope, action, cases])
    if not scope_only:
        for item in paths:
            path = ROOT / item
            check(path.is_dir() if item.endswith("/") else path.is_file(), f"missing {item}")
        for go in PRIOR["VERSIONS"]:
            for name in ("latency.csv", "bursts.csv", "run.json", "summary.json", "old.json", "new.json"):
                path = PLAN / "evidence" / go / name
                check(path.is_file() and path.stat().st_size, f"missing {go}/{name}")
            for suffix in (".json", ".sha256"):
                check((PLAN / "package" / (go + suffix)).is_file(), f"missing package record for {go}")
    return reviews


def support(p0, reviews):
    text = (PLAN / "support.md").read_text()
    table = PRIOR["table"]
    check(table(text, r"\| `[a-z-]+` \| (长测|静态) \|", 5) == reviews, "check P0 rows, scope, actions and M36 cases")
    cases = {case for tests in p0.values() for case in tests}
    expected = cases | PRIOR["EXTRA"] | ADDITIONAL
    check(set(re.findall(r"`([a-z/]+:Test\w+)`", text)) == expected, "unexpected or missing test references")
    for item in ADDITIONAL:
        package, test = item.split(":")
        check(any(f"func {test}(" in f.read_text() for f in (ROOT / "src" / package).glob("*_test.go")),
              f"missing {item}")
    # Keep the reviewed inputs and both expected outcomes intact.
    diffs = table(text, r"\| \d+ \|", 5)
    previous = table((ROOT / "plans/m42/support.md").read_text(), r"\| \d+ \|", 5)
    check([r[:4] for r in diffs] == [r[:4] for r in previous], "PHP inputs or expected outcomes changed")
    check(all(s in text for s in ("/commit/" + CANDIDATE, "/actions/runs/51943122014", "../m41/api.txt",
                                  "/tree/" + UPSTREAM, ARCHIVE)), "candidate, API or PHP source drift")
    check(ARCHIVE in (ROOT / "scripts/m19-php.sh").read_text(), "PHP archive check drift")
    markers = set(re.findall(r"\[m\d+-live\]", text))
    check(markers == {f"[m{n}-live]" for n in (20, 29, 37, 38, 41, 42, 43)}, "CI selection")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--scope-only", action="store_true", help="review the matrix before archiving measurements")
    args = parser.parse_args()
    # M42 already checks the classification totals, manual order, M36 witness
    # definitions, four cancellation cases, XACK and the M41 API snapshot.
    p0 = PRIOR["review"]()
    PRIOR["support"](p0)
    support(p0, matrix(p0, args.scope_only))
    print("M43: 108 rows, 8 load targets, 7 static P0, 93 inherited, 25 offline + 6 isolated cases listed,",
          "scope only" if args.scope_only else "evidence references checked")
