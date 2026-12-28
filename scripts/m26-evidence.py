"""Verify the pinned M25 asset before any execution. Downloads require actions:read."""
import argparse
import csv
import hashlib
import json
from io import BytesIO
from pathlib import Path
import subprocess
import zipfile

ROOT = Path(__file__).resolve().parents[1]
LOCK = json.loads((ROOT / "plans/m26/candidate.json").read_text())
CANDIDATE = LOCK["candidate"]
REPO = "hyperf/hf"
# The original candidate predates the module rename. Its manifest is immutable.
CANDIDATE_MODULE = "github.com/hyperf/hyperf-go"


def require(condition, message):
    if not condition:
        raise SystemExit(message)


def matrix(stage):
    path = ROOT / f"plans/m{stage}/Hyperf_Go_M{stage}_108组件迁移进度.csv"
    with path.open(encoding="utf-8-sig", newline="") as f:
        return list(csv.reader(f))


def check():
    old, new = matrix(25), matrix(26)
    require(len(old) == len(new) == 109, "matrix size changed")
    for i, (a, b) in enumerate(zip(old, new)):
        require(b[:-2] == a, f"matrix mismatch at {i+1}")
        if i:
            require(b[-2:] == ["沿用 M25", "独立应用验收，未逐组件复测"], a[0])
    require(CANDIDATE["module"] == CANDIDATE_MODULE and CANDIDATE["prerelease"] is True and
            CANDIDATE["toolchain"] == "go1.27.0", "unexpected distribution")
    version = CANDIDATE["version"]
    script = (ROOT / "scripts/m26-consumer.sh").read_text().splitlines()
    require("repo=github.com/" + REPO in script and "module=" + CANDIDATE_MODULE in script and
            "commit=" + CANDIDATE["commit"] in script and "tag=" + version in script,
            "consumer revision mismatch")
    require(set(CANDIDATE["checksums"]) == {f"hf-{version}-{system}-{arch}.tar.gz"
            for system in ("linux", "darwin") for arch in ("amd64", "arm64")}, "expected four archives")
    print("M26 evidence: 108 inherited records, independent application and four CLI targets")


def api(path):
    return subprocess.check_output(["gh", "api", f"repos/{REPO}/actions/{path}"])


def fetch(out):
    sha = CANDIDATE["commit"]
    run = json.loads(api(f"runs/{LOCK['run']}"))
    require(run["head_sha"] == sha and run["head_branch"] == "main" and run["event"] == "push" and
            run["conclusion"] == "success" and run["head_repository"]["full_name"] == REPO,
            "expected successful candidate run on main")
    path = f"artifacts/{LOCK['artifact']}"
    artifact = json.loads(api(path))
    require(artifact["workflow_run"]["id"] == run["id"] and not artifact["expired"] and
            artifact["name"] == f"hf-beta-candidate-{sha}-go1.27.0" and
            artifact["digest"] == "sha256:" + LOCK["zip_sha256"], "candidate artifact mismatch")
    raw = api(path + "/zip")
    require(hashlib.sha256(raw).hexdigest() == LOCK["zip_sha256"], "artifact digest mismatch")
    with zipfile.ZipFile(BytesIO(raw)) as bundle:
        files = set(CANDIDATE["checksums"]) | {"RELEASE.md", "candidate.json", "SHA256SUMS"}
        require(sorted(bundle.namelist()) == sorted(files), "unexpected archive members")
        require(json.loads(bundle.read("candidate.json")) == CANDIDATE, "wrong candidate")
        for name, sha256 in CANDIDATE["checksums"].items():
            require(hashlib.sha256(bundle.read(name)).hexdigest() == sha256, f"wrong digest for {name}")
        out.mkdir(exist_ok=False)
        for name in files:
            (out / name).write_bytes(bundle.read(name))
    print("M26 original artifact and all four pinned SHA-256 values verified", sha)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--fetch", type=Path, help="download to a new directory outside the checkout")
    args = parser.parse_args()
    check()
    if args.fetch:
        require(not args.fetch.resolve().is_relative_to(ROOT), "use an external directory")
        fetch(args.fetch)
