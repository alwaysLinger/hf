"""Rebuild the M43 Linux/amd64 packages independently, then consume the verified bytes."""
import argparse
import importlib.util
import os
from pathlib import Path
import platform
import tempfile

ROOT = Path(__file__).resolve().parents[1]
RECORDS = ROOT / "plans/m43/package"
CANDIDATE = "2b3e2cd19e3fcaab91660e4b943ebb491d72ea48"


def rehearsal():
    # Use a private instance. Keep the previous runner's historical inputs and
    # expected versions intact when it is run on its own.
    spec = importlib.util.spec_from_file_location("rehearsal", ROOT / "scripts/m42-package.py")
    previous = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(previous)
    reference = previous.read_records()
    previous.RECORDS = RECORDS
    previous.INVENTORIES[CANDIDATE] = previous.INVENTORIES[previous.NEW]
    previous.VERSIONS[CANDIDATE] = previous.VERSIONS[previous.NEW]
    previous.NEW = CANDIDATE
    previous.STAGES = (("before", previous.OLD), ("upgrade", CANDIDATE), ("rollback", previous.OLD))
    return previous, reference


runner, history = rehearsal()
require, run = runner.require, runner.run
REVISIONS = (runner.OLD, CANDIDATE)


def sums(packages):
    return "".join(f"{packages[rev]['sha256']}  hf-{runner.stamp(rev)}-linux-amd64.tar.gz\n"
                   for rev in REVISIONS).encode()


def verify(report, go):
    runner.validate(report, go)
    packages = report["packages"]
    require(report["independent_sha256"] == {k: packages[k]["sha256"] for k in REVISIONS},
            "independent archive digest mismatch")
    if go in history:
        require(packages[runner.OLD] == history[go]["packages"][runner.OLD], "old package drift")
        # M42's final commit added measurement and review files only. The
        # candidate's stamp and archive differ, but the installed app,
        # framework, configuration and business data must be unchanged.
        for stage, previous in history[go]["stages"].items():
            expected = dict(previous)
            if stage == "upgrade":
                expected.update(commit=CANDIDATE, archive=packages[CANDIDATE]["sha256"])
            require(report["stages"][stage] == expected, "M42 installed output drift at " + stage)


def records():
    reports = runner.read_records()
    for go, report in reports.items():
        verify(report, go)
        require((RECORDS / (go + ".sha256")).read_bytes() == sums(report["packages"]),
                "external checksum list drift for " + go)
    return reports


def rebuild(tmp, go, saved):
    first, second = tmp / "producer", tmp / "verifier"
    first.mkdir()
    second.mkdir()
    # A different source root and an empty compiler cache on each side.
    # Downloaded modules are shared, but reverified in every source archive.
    os.environ["GOCACHE"] = str(first / "cache")
    packages, external = {}, {}
    for rev in REVISIONS:
        archive, proof = runner.package(first, rev, go)
        external[rev] = run("sha256sum", archive.name, cwd=first).split()[0]
        require(external[rev] == proof["sha256"], "independent digest mismatch")
        packages[rev] = proof
    if saved:
        require(packages == saved["packages"], "producer differs from pinned packages")
        run("sha256sum", "--strict", "-c", RECORDS / (go + ".sha256"), cwd=first)

    os.environ["GOCACHE"] = str(second / "cache")
    # rehearse checks every archive and member against the producer BEFORE
    # attempting any installation, including the negative tampering probe.
    report = runner.rehearse(second, go, {"packages": packages})
    for rev in REVISIONS:
        name = f"hf-{runner.stamp(rev)}-linux-amd64.tar.gz"
        run("cmp", first / name, second / name)
    if saved:
        run("sha256sum", "--strict", "-c", RECORDS / (go + ".sha256"), cwd=second)
    report["independent_sha256"] = external
    print(f"M43 {go}: two independent builds match byte for byte, checksums={external}", flush=True)
    return report


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=("check", "live"))
    parser.add_argument("--record", type=Path, help="save a fresh observation in a new directory outside the checkout")
    args = parser.parse_args()
    if args.mode == "check":
        require(args.record is None, "--record requires live")
        records()
        print("M43 package: 2 stable toolchains, 4 archive digests and 6 installation stages verified")
        return
    require(platform.system() == "Linux" and platform.machine() == "x86_64", "native Linux/amd64 only")
    for key in list(os.environ):
        if key.startswith(("HF_", "HYPERF_", "M42_", "M43_")):
            del os.environ[key]
    os.environ.update(GOWORK="off", GOTOOLCHAIN="local", GOFLAGS="", CGO_ENABLED="0",
                      GOOS="linux", GOARCH="amd64", GOAMD64="v1")
    go = run("go", "env", "GOVERSION")
    require(go in (*runner.STABLE, "go1.28rc1"), "unknown Go toolchain")
    output = args.record.resolve() if args.record else None
    if output:
        require(not output.is_relative_to(ROOT) and not output.exists(), "choose a new external directory")
    expected = None if output and not (RECORDS / "SHA256SUMS").exists() else records().get(go)
    original = Path.cwd()
    with tempfile.TemporaryDirectory() as tmp:
        require(not Path(tmp).resolve().is_relative_to(ROOT), "choose TMPDIR outside the checkout")
        try:
            report = rebuild(Path(tmp).resolve(), go, expected)
        finally:
            os.chdir(original)
    verify(report, go)
    if expected:
        require(report == expected, "consumer differs from pinned observation")
    if output:
        output.mkdir()
        (output / (go + ".json")).write_bytes(runner.encode(report))
        (output / (go + ".sha256")).write_bytes(sums(report["packages"]))
    print(f"M43 package: {go} installation, upgrade and rollback passed")


if __name__ == "__main__":
    main()
