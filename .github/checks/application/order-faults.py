"""Verify that the generated application's order test detects each isolated regression."""
from pathlib import Path
import re
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[3]
FIXTURES = Path(__file__).resolve().parent / "testdata/durable"
HANDLER = "modules/app/orders.go"
JOURNAL = "framework/queue/outbox/outbox.go"
REPORT = "reconcile_test.go"
ORIGINALS = {
    HANDLER: FIXTURES / "orders.go",
    JOURNAL: ROOT / "queue/outbox/outbox.go",
    REPORT: FIXTURES / REPORT,
}

# Preserve the imports and variable uses in the broken implementations.
FAULTS = [
    (HANDLER, 'Where("tenant", "=", tenant)', 'Where("tenant", "!=", -tenant)', "TENANT_GUARD: HTTP 201, want 409"),
    (HANDLER, 'Where("version", "=", version)', 'Where("version", "!=", -version)', "VERSION_GUARD: HTTP 201, want 409"),
    (HANDLER, "outbox.Enqueue(ctx, tx, msg)",
     "func() error { _, _ = outbox.Enqueue, msg; return nil }()", "MISSING_OUTBOX: got 0 jobs, want 1"),
    (JOURNAL, "switch state {", 'if state == "done" { state = "pending" }\n\tswitch state {',
     "SELECT COUNT(*) FROM refund_effects WHERE job_id=? = 2, want 1"),
    (REPORT, "orm.WithCount(ctx, countSQL, model, tenant,", "orm.WithCount(ctx, countSQL, model.WithDeleted(), tenant,",
     "COUNT_MISMATCH: order 4 count 1 exists false want 0"),
]


def check_failure(marker):
    result = subprocess.run(
        ["go", "test", "-mod=readonly", "-race", "-count=1", "-timeout=90s", "-run", "^TestOrderFlow$", "-v", "."],
        stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, timeout=240)
    log = result.stdout
    failures = re.findall(r"^\s*--- FAIL: (\S+) ", log, re.M)
    invalid = re.search(r"--- SKIP:|DATA RACE|panic:|fatal error:|timed out|build failed|setup failed", log)
    if result.returncode != 1 or invalid or failures != ["TestOrderFlow"] or log.count(marker) != 1:
        print(log, end="", flush=True)
        raise SystemExit(f"expected only TestOrderFlow to detect {marker}")
    print(f"Detected order fault: {marker}", flush=True)


def main():
    shop = Path.cwd()
    if (shop.name != "offline" or shop.parent.parent != Path(tempfile.gettempdir()).resolve()
            or ROOT in shop.parents or not (shop.parent / "hf").is_file() or (shop / ".git").exists()):
        raise SystemExit("run through durable.sh in its disposable offline application")
    module = (shop / "go.mod").read_text().splitlines()
    if "module example.org/shop" not in module or "replace github.com/hyperf/hf => ./framework" not in module:
        raise SystemExit("expected the generated local application")
    for name, original, mutation, marker in FAULTS:
        path = shop / name
        source = ORIGINALS[name].read_bytes()
        if path.resolve() != path or path.stat().st_nlink != 1 or path.read_bytes() != source:
            raise SystemExit(f"expected an unmodified private copy of {name}")
        if source.count(original.encode()) != 1:
            raise SystemExit(f"review mutation for {marker}")
        try:
            path.write_bytes(source.replace(original.encode(), mutation.encode()))
            check_failure(marker)
        finally:
            path.write_bytes(source)


if __name__ == "__main__":
    main()
