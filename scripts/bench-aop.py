"""Compare the two documented Reader applications with the current hf CLI."""

import argparse
import os
import re
import shutil
import subprocess
import tempfile
import time
from pathlib import Path
from statistics import median

ROOT = Path(__file__).resolve().parents[1]
BENCH = """package catalog

import (
	"log/slog"
	"testing"
)

func BenchmarkRead(b *testing.B) {
	slog.SetDefault(slog.New(slog.DiscardHandler))
	r := NewReader()
	for _, key := range []string{"42", "private"} {
		b.Run(key, func(b *testing.B) {
			ctx := b.Context()
			for b.Loop() {
				got, err := r.ReadThrough(ctx, key)
				if key == "42" && (got != "item:42" || err != nil) ||
					key == "private" && (got != "" || err == nil || err.Error() != "denied") {
					b.Fatal(got, err)
				}
			}
		})
	}
}
"""


CASES = (
    "Direct", "Before", "After", "PassContext", "AroundResult", "Point", "BeforePoint", "AfterPoint",
    "AroundBefore", "AllPoints", "MethodBefore", "MethodGroup", "Meta", "Tag", "Nested", "Imported", "Full",
)
TARGETS = (
    "Literal", "Spread", "ResliceSpread", "Replace", "Shift", "Generic", "Receiver", "MultipleResults",
    "ExactHit", "ExactMiss", "ExactLiteralHit", "ExactLiteralMiss", "RepeatPoint", "RepeatContext", "ForwardContext",
    "AroundSetContext", "BeforeSetContext",
)


def example(page, signature):
    doc = (ROOT / "docs/core" / page).read_text(encoding="utf-8")
    block, = [s for s in re.findall(r"^~~~go\n(.*?)^~~~", doc, re.S | re.M) if signature in s]
    return block


def run(cwd, *args, **env):
    p = subprocess.run(args, cwd=cwd, env={**os.environ, **env}, text=True, capture_output=True)
    if p.returncode:
        raise SystemExit(f"{args} failed in {cwd}\n{p.stdout}{p.stderr}")
    return p.stdout


def builds(app, hf):
    source = app / "modules/catalog/reader.go"
    cache = app.parent / f"cache-{app.name}"
    for phase in ("cold", "warm", "incremental"):
        if phase == "incremental":
            source.write_text(source.read_text().replace('"item:"', '"edited:"'))
        start = time.monotonic()
        run(app, hf, "build", ".", GOCACHE=str(cache))
        print(app.name, phase, f"{time.monotonic() - start:.3f}s", flush=True)
        want = "edited:42" if phase == "incremental" else "item:42"
        got = run(app, "./dist/app", "catalog", "read", "42").strip()
        if got != want:
            raise SystemExit(f"{app.name} {phase}: expected {want}, got {got!r}")
        (app / "dist").rename(app.parent / f"{app.name}-{phase}")


def check_budgets(results):
    failures = []
    for key in (*CASES, *TARGETS, "slots"):
        _, size, count = results[key]
        if size or count:
            failures.append(f"{key}: {size} B/op, {count} allocs/op (expected zero)")
    if failures:
        raise SystemExit("\n".join(failures))
    print(f"{len(CASES) + len(TARGETS) + 1} zero-allocation controls passed (Reader and ResliceLiteral reported separately)")


def main(tmp, check_allocs):
    os.environ.update(GOWORK="off", GOTOOLCHAIN="local")
    print(run(ROOT, "go", "version").strip(), flush=True)
    hf = tmp / "hf"
    run(ROOT, "go", "build", "-o", hf, "./src/cmd/hf")
    old, new = tmp / "weave", tmp / "aop"
    test = example("aop-migration.md", "func TestReadThrough(")
    apps = (new,) if check_allocs else (old, new)
    for app in apps:
        run(tmp, hf, "new", "--preset", "minimal", app.name, "example.org/reader")
        src = app / "modules/catalog"
        src.mkdir(parents=True)
        if app == old:
            reader = example("aop.md", "func (r *Reader) readThrough(")
        else:
            reader = example("aop-migration.md", "func (r *Reader) ReadThrough(")
        (src / "reader.go").write_text(reader)
        (src / "reader_test.go").write_text(test)
        (src / "bench_test.go").write_text(BENCH)
        if app == new:
            shutil.copytree(ROOT / "src/fixtures/aopbench/testdata", src, dirs_exist_ok=True)
        run(app, hf, "generate", ".")
        run(app, hf, "check", ".")
        go = ["go"] if app == old else [hf, "go"]
        run(app, *go, "test", "-c", "-o", "reader.test", "./modules/catalog")

    samples = {}
    rounds = 1 if check_allocs else 7
    for i in range(rounds):
        for app in (apps if i % 2 == 0 else reversed(apps)):
            out = run(app, "./reader.test", "-test.cpu=1", "-test.run=^TestReadThrough$",
                      "-test.bench=^Benchmark(Read|Slots|Cost|Targets|Reslice)$", "-test.benchmem", "-test.benchtime=500ms")
            cases = {"42": "BenchmarkRead/42", "private": "BenchmarkRead/private"}
            if app == new:
                cases["slots"] = "BenchmarkSlots"
                cases["ResliceLiteral"] = "BenchmarkReslice"
                cases.update({name: f"BenchmarkCost/{name}" for name in CASES})
                cases.update({name: f"BenchmarkTargets/{name}" for name in TARGETS})
            rows = {s.split()[0]: s.split() for s in out.splitlines() if s.startswith("Benchmark")}
            for key, benchmark in cases.items():
                _, _, ns, _, size, _, count, _ = rows[benchmark]
                samples.setdefault((app.name, key), []).append((float(ns), int(size), int(count)))
    if check_allocs:
        print("ns/op B/op allocs/op")
        results = {key: values[0] for (_, key), values in samples.items()}
        for key, metrics in results.items():
            print(new.name, key, *metrics, flush=True)
        check_budgets(results)
        return
    print(f"median of {rounds}: ns/op B/op allocs/op (min..max ns/op)")
    for case, values in samples.items():
        ns, size, count = zip(*values)
        print(*case, median(ns), median(size), median(count), f"({min(ns)}..{max(ns)})", flush=True)
    for app in apps:
        builds(app, hf)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check-allocs", action="store_true",
                        help="check AOP allocation budgets in one round and skip build timings")
    args = parser.parse_args()
    with tempfile.TemporaryDirectory() as directory:
        main(Path(directory), args.check_allocs)
