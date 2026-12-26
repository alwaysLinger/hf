"""Rehearse local Linux/amd64 tarball installation. Never publish or retain executables."""
import argparse
import csv
import hashlib
import importlib.util
import io
import json
import os
from pathlib import Path
import platform
import re
import runpy
import shutil
import subprocess
import sys
import tarfile
import tempfile

ROOT = Path(__file__).resolve().parents[1]
RECORDS = ROOT / "plans/m42/package"
OLD = "24295d040ecec190323796abc43b4f1e36a3fcf1"
NEW = "df357ce818b7b8d5dd9e5b176302b0c1b2c936b8"
STABLE = ("go1.26.12", "go1.27.0")
CONFIG = {"HF_HTTP_ADDR": "127.0.0.1:0", "HF_HTTP_MAX_JSON_BYTES": "512",
          "HF_ORDER_DIR": "data", "HF_SHUTDOWN_GRACE": "5s"}
INVENTORIES = {OLD: "plans/m20/dependencies.csv", NEW: "plans/m42/dependencies.csv"}
REDIS = "github.com/redis/go-redis/v9"
VERSIONS = {OLD: "v9.17.2", NEW: "v9.17.3"}
STAGES = (("before", OLD), ("upgrade", NEW), ("rollback", OLD))


def require(ok, why):
    if not ok:
        raise ValueError(why)


def sha(data):
    return hashlib.sha256(data).hexdigest()


def encode(data):
    return (json.dumps(data, sort_keys=True, indent=2) + "\n").encode()


def run(*args, cwd=None, env=None):
    return subprocess.check_output(args, text=True, cwd=cwd, env=env).strip()


def stamp(commit):
    return "v0.1.0-beta.1+local." + commit[:12]


def metadata(commit, go):
    return (f"hf {stamp(commit)} local rehearsal\nGo toolchain: {go}\n"
            f"Source: https://github.com/hyperf/hyperf-go\nCommit: {commit}\n").encode()


def notices(source, commit):
    with (source / INVENTORIES[commit]).open() as f:
        for row in csv.DictReader(f):
            name, version, path = row["Module"], row["Version"], row["File"]
            target = "x-mod-" + path if row["HF"] == "yes" else f"modules/{name}@{version}/{path}"
            yield (name, version, row["GoSum"]), path, "licenses/" + target, row["SHA256"]


def package(work, commit, go):
    run("git", "merge-base", "--is-ancestor", commit, "HEAD", cwd=ROOT)
    source = work / commit
    source.mkdir()
    with tempfile.TemporaryFile() as f:
        subprocess.run(["git", "archive", commit], cwd=ROOT, stdout=f, check=True)
        f.seek(0)
        subprocess.run(["tar", "-xf", "-", "-C", source], stdin=f, check=True)
    require((source / "VERSION").read_text().strip() == "v0.1.0-beta.1", "source version")
    run("go", "mod", "download", cwd=source)
    run("go", "mod", "verify", cwd=source)
    binary = work / "hf"
    run("go", "build", "-mod=readonly", "-buildvcs=false", "-trimpath",
        "-ldflags=-s -w -X main.version=" + stamp(commit), "-o", binary, "./src/cmd/hf", cwd=source)
    checker = runpy.run_path(str(source / "scripts/m7-licenses.py"))
    inventory, count, files, cli = checker["inventory"]()
    checker["check_binary"](binary, cli)
    require(checker["OUTPUT"] == source / INVENTORIES[commit] and (count, files, len(cli)) == (34, 44, 1)
            and inventory == checker["OUTPUT"].read_bytes(),
            "dependency inventory drift")
    modules = checker["modules"]("./src/...")
    members = {"hf": binary.read_bytes(), "BUILD.txt": metadata(commit, go),
               "licenses/LICENSE.hyperf": (source / "LICENSE.hyperf").read_bytes(),
               "licenses/dependencies.csv": inventory}
    binary.unlink()
    for filename in ("LICENSE", "PATENTS"):
        members["licenses/Go-" + filename] = (Path(run("go", "env", "GOROOT")) / filename).read_bytes()
    for key, path, target, digest in notices(source, commit):
        data = (modules[key][0] / path).read_bytes()
        require(target not in members and sha(data) == digest, target)
        members[target] = data
    if commit == NEW:
        shutil.copyfile(source / "src/queue/example_partitions_test.go", work / "example_test.go")
    shutil.rmtree(source)
    # Same CLI and notices layout as m7-dist.sh plus the full source inventory.
    # Omit timestamps, host ownership and the gzip filename.
    payload = io.BytesIO()
    with tarfile.open(fileobj=payload, mode="w", format=tarfile.USTAR_FORMAT) as archive:
        for name, data in sorted(members.items()):
            item = tarfile.TarInfo(name)
            item.mode = 0o755 if name == "hf" else 0o644
            item.size = len(data)
            archive.addfile(item, io.BytesIO(data))
    archive = work / f"hf-{stamp(commit)}-linux-amd64.tar.gz"
    archive.write_bytes(subprocess.check_output(["gzip", "-n"], input=payload.getvalue()))
    digest = sha(archive.read_bytes())
    print(f"{go} {commit} {archive.name} sha256={digest}, 34 modules / 44 notices", flush=True)
    return archive, {"sha256": digest, "members": {n: sha(b) for n, b in members.items()}}


def install(blob, proof, dest):
    # Verify the exact byte string that will be unpacked, before creating files.
    require(sha(blob) == proof["sha256"], "archive checksum mismatch")
    files = {}
    with tarfile.open(mode="r:gz", fileobj=io.BytesIO(blob)) as archive:
        for entry in archive:
            name = entry.name
            require(entry.isfile() and not Path(name).is_absolute() and ".." not in Path(name).parts
                    and name not in files and name in proof["members"], "unexpected archive entry")
            files[name] = archive.extractfile(entry).read()
    require({name: sha(data) for name, data in files.items()} == proof["members"], "archive contents mismatch")
    dest.mkdir()
    for name, data in files.items():
        path = dest / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(data)
        path.chmod(0o755 if name == "hf" else 0o644)
    return dest / "hf"


def project(work, hf, stage, commit):
    # Only replace the bundled runtime. The consumer's own modules stay put.
    fresh, app = work / "fresh", work / "store"
    run(hf, "new", "--preset", "orders", fresh, "example.org/store")
    if stage == "before":
        fresh.rename(app)
    else:
        shutil.rmtree(app / "framework")
        (fresh / "framework").rename(app / "framework")
        shutil.rmtree(fresh)
    framework = app / "framework"
    partitions = framework / "src/queue/partitions.go"
    require(partitions.exists() == (commit == NEW), "unexpected queue runtime")
    if commit == NEW:
        # Exercise the new API from the installed archive, with no source checkout.
        example = partitions.with_name("example_test.go")
        shutil.copyfile(work / "example_test.go", example)
        require("--- PASS: ExamplePartitions_Do" in run("go", "test", "-mod=readonly", "-count=1", "-v",
                                                      "./src/queue", cwd=framework), "partition probe")
        example.unlink()
    run(hf, "generate", ".", cwd=app)
    run(hf, "check", ".", cwd=app)
    run(hf, "build", ".", cwd=app)
    run("sha256sum", "-c", "SHA256SUMS", cwd=app / "dist")
    target = work / "deploy/storefront"
    (app / "dist/app").replace(target)
    shutil.rmtree(app / "dist")
    return dict(app=sha(target.read_bytes()), project=tree(app), framework=tree(framework),
                modules=tree(app / "modules"))


def tree(folder):
    records = {str(f.relative_to(folder)): sha(f.read_bytes()) for f in sorted(folder.rglob("*")) if f.is_file()}
    return sha(encode(records))


def redis_project(work, hf, stage, commit, verified_cache):
    # Redis has third-party dependencies. Only this separate consumer can use
    # the modules preloaded and verified when building the two archives.
    env = dict(os.environ, GOMODCACHE=verified_cache)
    app = work / ("redis-" + stage)
    run(hf, "new", "--with", "redis", app, "example.org/cache", env=env)
    records = {}
    for name in ("go.mod", "framework/go.mod"):
        path = app / name
        mod = json.loads(run("go", "mod", "edit", "-json", cwd=path.parent, env=env))
        versions = [r["Version"] for r in mod["Require"] if r["Path"] == REDIS]
        selected = json.loads(run("go", "list", "-mod=readonly", "-m", "-json", REDIS, cwd=path.parent, env=env))
        require(versions == [VERSIONS[commit]] and selected["Version"] == versions[0] and "Replace" not in selected,
                f"{stage}: unexpected Redis requirement or selection in {name}")
        run("go", "mod", "verify", cwd=path.parent, env=env)
        records[name] = dict(version=versions[0], go_sum=selected["Sum"], sha256=sha(path.read_bytes()))
    print(f"M42 {stage}: Redis application and framework selected {versions[0]}", flush=True)
    return records


def exercise(work, demo, n):
    cfg = work / "deploy/settings.json"
    require(cfg.read_bytes() == encode(CONFIG), "changed runtime configuration")
    demo.ENV = json.loads(cfg.read_text())
    orders = [{"id": str(i), "amount": f"{i}.25"} for i in range(1, n + 1)]
    with demo.serve() as (_, host):
        demo.expect(demo.request(host, "GET", "/healthz", 200), "ok")
        demo.request(host, "POST", "/orders", 413, {"id": "x" * 513})
        for order in orders:
            key = order["id"]
            demo.PATH = "/orders/" + key + "/receipt"
            expected = {**order, "label": "order-cn-" + key}
            if key == str(n):
                demo.request(host, "GET", demo.PATH, 404)
                demo.expect(demo.request(host, "POST", "/orders", 201, order), expected)
            demo.expect(demo.request(host, "GET", demo.PATH, 200), expected)
            demo.expect(demo.request(host, "POST", "/orders", 200, order), expected)
            demo.request(host, "POST", "/orders", 409, dict(order, amount="1.00"))
            demo.expect(json.loads(demo.cli("receipt", key)), expected)
    data = work / "deploy/data"
    require(sorted(f.name for f in data.iterdir()) == [x["id"] + ".json" for x in orders], "ledger mismatch")
    return {f.name: sha(f.read_bytes()) for f in data.iterdir()}


def rehearse(work, go, recorded):
    packages, assets = {}, {}
    verified_cache = run("go", "env", "GOMODCACHE")
    for rev in (OLD, NEW):
        assets[rev], packages[rev] = package(work, rev, go)
    if recorded:
        for rev, package_info in packages.items():
            expected = recorded["packages"][rev]
            for name, digest in expected["members"].items():
                require(package_info["members"].get(name) == digest, f"{rev}: member drift in {name}")
            require(package_info == expected, f"{rev}: archive or member list drift")
    sums = work / "SHA256SUMS"
    sums.write_text("".join(packages[k]["sha256"] + "  " + path.name + "\n" for k, path in assets.items()))
    run("sha256sum", "-c", sums, cwd=work)
    bad = bytearray(assets[NEW].read_bytes())
    bad[len(bad) // 2] ^= 1
    try:
        install(bad, packages[NEW], work / "corrupt")
    except ValueError as e:
        require(str(e) == "archive checksum mismatch" and not (work / "corrupt").exists(), "unsafe rejection")
    else:
        raise ValueError("modified archive accepted")
    print("M42: modified package rejected before extraction", flush=True)
    sys.dont_write_bytecode = True
    spec = importlib.util.spec_from_file_location("demo", ROOT / "scripts/m7-demo.py")
    demo = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(demo)
    (work / "deploy").mkdir()
    os.chdir(work / "deploy")
    Path("settings.json").write_bytes(encode(CONFIG))
    stages = {}
    for n, (stage, rev) in enumerate(STAGES, 1):
        cache = work / ("empty-" + stage)
        cache.mkdir()
        os.environ.update(HOME=str(cache), GOPATH=str(cache / "go"),
                          GOMODCACHE=str(cache / "modules"), GOCACHE=str(cache / "build"),
                          GOPROXY="off", GONOPROXY="none", GOENV="off")
        hf = install(assets[rev].read_bytes(), packages[rev], work / stage)
        require(run(hf, "version") == f"hf {stamp(rev)} {go} linux/amd64", "CLI identity")
        info = project(work, hf, stage, rev)
        require(not any(f.is_file() for f in (cache / "modules").rglob("*")), "consumer fetched modules")
        ledger = exercise(work, demo, n)
        redis = redis_project(work, hf, stage, rev, verified_cache)
        stages[stage] = dict(info, commit=rev, config=sha(Path("settings.json").read_bytes()),
                             receipts=ledger, archive=packages[rev]["sha256"], redis=redis)
        print(f"M42 {stage}: verified original package, offline build, receipts={n}, replay=200, conflict=409, exit=0", flush=True)
    return dict(toolchain=go, platform="linux/amd64", packages=packages, stages=stages,
                rejected_modified_archive=True)


def validate(report, go):
    require(report["platform"] == "linux/amd64" and report["toolchain"] == go, "target")
    require(report["rejected_modified_archive"] is True, "tamper check")
    packages, stages = report["packages"], report["stages"]
    require(set(packages) == {OLD, NEW}, "package versions")
    require(set(stages) == {stage for stage, _ in STAGES}, "incomplete stage list")
    receipts = {}
    for n, (stage, rev) in enumerate(STAGES, 1):
        record = stages[stage]
        package = packages[rev]
        source = {target: digest for _, _, target, digest in notices(ROOT, rev)}
        require(len(source) == 44, "license file count")
        source["licenses/LICENSE.hyperf"] = sha((ROOT / "LICENSE.hyperf").read_bytes())
        source["licenses/dependencies.csv"] = sha((ROOT / INVENTORIES[rev]).read_bytes())
        redis_sums = {key[2] for key, _, _, _ in notices(ROOT, rev) if key[:2] == (REDIS, VERSIONS[rev])}
        require(len(redis_sums) == 1 and set(record["redis"]) == {"go.mod", "framework/go.mod"}, "Redis manifests")
        for item in record["redis"].values():
            require(item["version"] == VERSIONS[rev] and item["go_sum"] in redis_sums
                    and re.fullmatch("[0-9a-f]{64}", item["sha256"]), "Redis module mismatch")
        expected = dict(source, **{"BUILD.txt": sha(metadata(rev, go))})
        members = package["members"]
        require(set(members) == set(expected) | {"hf", "licenses/Go-LICENSE", "licenses/Go-PATENTS"} and
                all(members[k] == digest for k, digest in expected.items()), "member list or license digest")
        require(record["archive"] == package["sha256"] and record["commit"] == rev, stage + " provenance")
        require(record["config"] == sha(encode(CONFIG)), stage + " settings")
        ledger = record["receipts"]
        receipt = {"id": str(n), "amount": f"{n}.25", "label": f"order-cn-{n}"}
        receipts[f"{n}.json"] = sha(json.dumps(receipt, separators=(",", ":")).encode())
        require(ledger == receipts, stage + " ledger")
        for digest in [*members.values(), *ledger.values(), record["archive"], record["app"],
                       record["framework"], record["project"], record["modules"]]:
            require(re.fullmatch("[0-9a-f]{64}", digest), "invalid digest")
    require(packages[NEW]["members"]["hf"] != packages[OLD]["members"]["hf"], "unchanged CLI")
    for key in ("app", "project", "framework"):
        require(stages["upgrade"][key] != stages["before"][key], "unchanged " + key)
    require(len({s["modules"] for s in stages.values()}) == 1, "business modules changed")
    for key in ("app", "framework", "project", "archive", "redis"):
        require(stages["rollback"][key] == stages["before"][key], "rollback " + key)


def read_records():
    reports = {}
    sums = []
    for go in STABLE:
        path = RECORDS / (go + ".json")
        raw = path.read_bytes()
        sums.append(f"{sha(raw)}  {path.name}\n")
        report = json.loads(raw)
        validate(report, go)
        reports[go] = report
    require((RECORDS / "SHA256SUMS").read_bytes() == "".join(sums).encode(), "record checksum mismatch")
    for stage, _ in STAGES:
        for key in ("project", "framework", "modules", "receipts", "redis"):
            expected = reports[STABLE[0]]["stages"][stage][key]
            require(reports[STABLE[1]]["stages"][stage][key] == expected, "toolchains disagree on " + key)
    return reports


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=("live", "check"))
    parser.add_argument("--record", type=Path, help="write JSON outside the checkout for a new local observation")
    args = parser.parse_args()
    reports = read_records()
    if args.mode == "check":
        require(args.record is None, "--record only applies to live rehearsals")
        print("M42 package: 2 native toolchains, 2 revisions, 44 dependency notices, 3 stages verified")
        return
    require(platform.system() == "Linux" and platform.machine() == "x86_64", "native Linux/amd64 only")
    for key in list(os.environ):
        if key.startswith(("HF_", "HYPERF_", "M42_")):
            del os.environ[key]
    os.environ.update(GOWORK="off", GOTOOLCHAIN="local", GOFLAGS="", CGO_ENABLED="0",
                      GOOS="linux", GOARCH="amd64", GOAMD64="v1")
    go = run("go", "env", "GOVERSION")
    require(go in (*STABLE, "go1.28rc1"), "unknown Go toolchain")
    target = args.record.resolve() if args.record else None
    if target:
        require(not target.is_relative_to(ROOT) and not target.exists(), "choose a new external JSON file")
    saved = reports.get(go)
    with tempfile.TemporaryDirectory() as tmp:
        require(not Path(tmp).resolve().is_relative_to(ROOT), "choose TMPDIR outside the checkout")
        original = Path.cwd()
        try:
            report = rehearse(Path(tmp).resolve(), go, saved)
        finally:
            os.chdir(original)
    validate(report, go)
    if saved:
        require(report == saved, "installation differs from recorded rehearsal")
    if target:
        with target.open("xb") as f:
            f.write(encode(report))
    print(f"M42 package: {go} Linux/amd64 installation, upgrade and rollback passed")


if __name__ == "__main__":
    main()
