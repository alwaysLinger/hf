"""Run the generated entry points, first bundled and then from an exact file proxy."""
import json
import os
from pathlib import Path
import select
import shutil
import subprocess
import sys
import tempfile

root = Path(__file__).resolve().parents[3]
fixtures = Path(__file__).with_name("testdata") / "starter"
module = "github.com/hyperf/hf"
version = (root / "VERSION").read_text().strip()
live = sys.argv[1:] == ["live"]
if not __debug__ or sys.argv[1:] not in ([], ["live"]):
    raise SystemExit("usage: python3 starter-options.py [live]")
env = {k: v for k, v in os.environ.items() if not k.startswith("HF_")}
env.update(GOWORK="off", GOTOOLCHAIN="local", GOFLAGS="", GONOPROXY="none", GOVCS="*:off",
           GORACE="atexit_sleep_ms=0")


def run(path, *args, **overrides):
    try:
        return subprocess.check_output(args, cwd=path, env=dict(env, **overrides), text=True).strip()
    except subprocess.CalledProcessError as exc:
        print(exc.output, file=sys.stderr)
        raise


def check_local(path):
    assert run(path, "./probe", "schedule", "--once") == "tick"
    with subprocess.Popen(["./probe", "schedule"], cwd=path, stdout=subprocess.PIPE,
                          env=dict(env, HF_CFG__SCHEDULE__RULE="* * * * * *")) as job:
        try:
            assert select.select([job.stdout], [], [], 8)[0], "no local trigger"
            assert job.stdout.readline().strip() == b"tick"
            job.terminate()
            assert job.wait(8) == 0, "unclean scheduler exit"
        finally:
            if job.poll() is None:
                job.kill()


def check_project(options, pinned):
    path = work / (("module-" if pinned else "bundle-") + options)
    flags = ["--require", version] if pinned else []
    run(work, hf, "new", *flags, "--with", options, path, "example.org/probe")
    if pinned:
        assert not (path / "framework").exists()
        assert run(path, "go", "list", "-mod=readonly", "-m", "-f",
                   "{{if not .Replace}}{{.Version}}{{end}}", module) == version
    deps = set(run(path, "go", "list", "-mod=readonly", "-deps", ".").splitlines())
    assert not deps.intersection({module + "/" + pkg for pkg in (
        "orm", "starter/catalog", "starter/tasks", "components/database", "queue/redisjob")})
    assert "github.com/go-sql-driver/mysql" not in deps
    streams = "queue-redis" in options
    redis = streams or "cache-store" in options
    assert ("github.com/redis/go-redis/v9" in deps) == (redis or "schedule-local" in options)
    assert (module + "/queue/redisstream" in deps) == streams
    assert (module + "/queue/rabbit" in deps) == (options == "rabbit")
    plan = json.loads((path / "wired/manifest.json").read_text())["construction"]
    assert plan.count(module + "/components/redis.OpenClient") == int(redis), plan
    assert plan.count(module + "/components/queue.Registry") == int(streams), plan
    assert plan.count("example.org/probe/modules/app.Registry") == int(options == "queue-core"), plan
    assert plan.count(module + "/components/sentry.Open") == int("sentry" in options), plan
    if live:
        probes = (["cache"] if "cache-store" in options else []) + (["streams"] if streams else [])
        for name in probes:
            shutil.copy(fixtures / (name + "_test.go"), path)
        log = run(path, "go", "test", "-race", "-mod=readonly", "-count=1", "-timeout=30s", "-v", ".")
        print(log)
        assert "--- SKIP:" not in log
        assert ("--- PASS: TestCacheStore " in log) == ("cache" in probes)
        assert ("--- PASS: TestStreamCommands " in log) == streams
    else:
        if options == "queue-core":
            for kind in ("job", "consumer"):
                run(path, hf, "make", kind, "label")
            assert not (path / "modules/hfjobs").exists()
        run(path, hf, "check", ".")
        run(path, "go", "build", "-mod=readonly", "-o", "probe", ".")
        info = run(path, "./probe", "app", "info")
        if options == "queue-core":
            msg = run(path, "./probe", "job", "label", "sku-7", "tea")
            assert run(path, "./probe", "consume", "label", msg) == "handled"
            assert (path / "var/jobs/results/label/job-sku-7.txt").read_text() == "TEA"
        if options == "schedule-local":
            check_local(path)
        if "sentry" in options:
            assert run(path, "./probe", "app", "info", HF_CFG__SENTRY__ENABLED="true",
                       HF_CFG__SENTRY__DSN="http://probe@127.0.0.1:1/42") == info
    print("PASS", path.name, flush=True)


with tempfile.TemporaryDirectory() as directory:
    work = Path(directory)
    hf = work / "hf"
    run(root, "go", "build", "-mod=readonly", "-o", hf, "./cmd/hf")
    run(root, "go", "run", "-mod=readonly", "./internal/modproxy", root, work / "proxy", version)
    downloads = Path(run(root, "go", "env", "GOMODCACHE")) / "cache/download"
    env.update(GOPROXY="off")
    joint = "redis,cache-store,queue-core,queue-redis,schedule-local,sentry"
    cases = ["cache-store", "queue-redis", joint]
    if not live:
        cases += ["queue-core", "schedule-local", "rabbit"]
    for pinned in (False, True):
        if pinned:
            env.update(GOPROXY=f"file://{work}/proxy,file://{downloads}",
                       GOMODCACHE=str(work / "modules"), GONOSUMDB=module)
        for options in cases:
            check_project(options, pinned)
