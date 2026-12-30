"""Check a generated test application against the disposable MySQL 8.4 service."""
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[3]
FIXTURES = Path(__file__).resolve().with_suffix("")
# Change only the temporary module. The assertions and generated wiring stay fixed.
FAULTS = [
    ("TestRefund/success", "tx.AfterCommit(notify)", "if err := notify(ctx); err != nil { return err }",
     "EARLY_NOTIFICATION: attempts before commit=1"),
    ("TestRefund/success", "return jobs.Publish(ctx, msg)",
     "if err := jobs.Publish(ctx, msg); err != nil {return err}; _ = jobs.Publish(ctx, msg); return nil",
     "EXCESS_NOTIFICATION: unexpected publish after commit"),
    ("TestBatch", 'return fmt.Errorf("import orders: %w", err)',
     'if DuplicateAt(err, 3) {return nil}; return err', "SWALLOWED_BATCH: missing row-three conflict"),
    ("TestPatch", "if v, ok := input.Enabled.Get(); ok {", "if v, ok := input.Enabled.Get(); ok && v {",
     "LOST_FALSE: enabled remained true"),
]


def check(shop, hf, env):
    def run(*args, cwd=shop):
        subprocess.run(args, cwd=cwd, env=env, check=True)

    run(hf, "new", "--preset", "minimal", "--with", "database", "shop", "example.org/shop", cwd=shop.parent)
    deps = subprocess.check_output(["go", "list", "-mod=readonly", "-deps", "."], cwd=shop, env=env, text=True)
    if "github.com/hyperf/hf/hftest" in deps:
        raise SystemExit("production starter imports test helpers")
    # Install providers only after checking the unmodified application's dependencies.
    module = shop / "modules/app/refund.go"
    source = (FIXTURES / "refund.go").read_text()
    module.write_text(source)
    shutil.copyfile(FIXTURES / "refund_test.go", shop / "refund_test.go")
    run(hf, "generate", ".")
    run(hf, "check", ".")
    tests = ["go", "test", "-mod=readonly", "-race", "-count=1", "-timeout=90s", "-v"]

    def exercise(*args, failure=None, marker=None):
        result = subprocess.run([*tests, *args], cwd=shop, env=env, stdout=subprocess.PIPE,
                                stderr=subprocess.STDOUT, text=True, timeout=240)
        log = result.stdout
        print(log, end="", flush=True)
        if re.search(r"--- SKIP:|DATA RACE|panic:|fatal error:|timed out|build failed", log):
            raise SystemExit("invalid test execution")
        if failure:
            failures = re.findall(r"^\s*--- FAIL: (\S+) ", log, re.M)
            expected = list(dict.fromkeys([failure.split("/")[0], failure]))
            if result.returncode != 1 or failures != expected or log.count(marker) != 1:
                raise SystemExit(f"expected only {failure} to detect {marker}")
        else:
            result.check_returncode()
            passed = re.findall(r"^\s*--- PASS: (\S+) ", log, re.M)
            for name in ["TestApp", "TestRefund", "TestBatch", "TestPatch", "TestGuardedPatch",
                         "TestRefund/success", "TestRefund/after_write", "TestRefund/after_hook",
                         "TestRefund/denied", "TestRefund/notify_failed"]:
                if passed.count(name) != 1:
                    raise SystemExit(f"missing or repeated {name}")

    for name, original, mutation, marker in FAULTS:
        if source.count(original) != 1:
            raise SystemExit(f"review mutation for {name}")
        module.write_text(source.replace(original, mutation))
        exercise("-run", f"^{name.replace('/', '$/^')}$", ".", failure=name, marker=marker)
    module.write_text(source)
    exercise("./...")
    print("Independent application passed: four faults detected, five refund outcomes, batch, PATCH and guarded writes")


def main():
    env = {k: v for k, v in os.environ.items() if not k.startswith(("HF_", "SHOP_"))}
    env.update(GOTOOLCHAIN="local", GOWORK="off", GORACE="atexit_sleep_ms=0", GOFLAGS="",
               SHOP_TEST_DSN="m3:m3test@tcp(127.0.0.1:13306)/m3test?timeout=3s&readTimeout=5s&writeTimeout=5s")
    with tempfile.TemporaryDirectory(prefix="hf-refunds-") as tmp:
        hf = Path(tmp) / "hf"
        subprocess.run(["go", "build", "-mod=readonly", "-o", hf, "./cmd/hf"], cwd=ROOT, env=env, check=True)
        env.update(GOPROXY="off", GONOPROXY="none", GOVCS="*:off")
        check(Path(tmp) / "shop", hf, env)


if __name__ == "__main__":
    main()
