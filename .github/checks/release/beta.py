"""Stage or verify a Beta candidate locally. No tags, uploads or publication."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import tarfile
import tempfile

ROOT = Path(__file__).resolve().parents[3]
VERSION = (ROOT / "VERSION").read_text().strip()
NOTES = Path(__file__).with_name("beta-notes.md")
MODULE = "github.com/hyperf/hf"
ENV = {k: v for k, v in os.environ.items() if not k.startswith(("HF_", "HYPERF_"))}
ENV.update(GOWORK="off", GOTOOLCHAIN="local")
TARGETS = {f"hf-{VERSION}-{osname}-{arch}.tar.gz": (osname, arch)
           for osname in ("linux", "darwin") for arch in ("amd64", "arm64")}


def require(condition, message):
    if not condition:
        raise SystemExit(message)


def run(*cmd, cwd=ROOT, **env):
    return subprocess.check_output(cmd, cwd=cwd, env=dict(ENV, **env), text=True).strip()


def check():
    require(re.fullmatch(r"v[0-9]+\.[0-9]+\.[0-9]+-beta\.[1-9][0-9]*", VERSION), "expected numbered Beta")
    for path in (NOTES, ROOT / "CHANGELOG.md", ROOT / "README.md"):
        require(VERSION in path.read_text(), f"version mismatch in {path.name}")
    require(f"{MODULE}/cmd/hf@{VERSION}" in NOTES.read_text(), "missing exact install command")
    print("Beta release metadata:", VERSION, flush=True)


def checksums(folder):
    return "".join(f"{hashlib.sha256((folder / name).read_bytes()).hexdigest()}  ./{name}\n"
                   for name in sorted(TARGETS))


def manifest(sha, go, sums):
    return dict(commit=sha, toolchain=go, version=VERSION, module=MODULE, prerelease=True,
                checksums={line.split()[1][2:]: line.split()[0] for line in sums.splitlines()})


def inspect(folder, sha, go, work):
    require({p.name for p in folder.iterdir()} == set(TARGETS) | {"SHA256SUMS", "RELEASE.md", "candidate.json"},
            "unexpected distribution contents")
    require(all(p.is_file() and not p.is_symlink() for p in folder.iterdir()), "expected regular files")
    require((folder / "RELEASE.md").read_bytes() == NOTES.read_bytes(), "release text mismatch")
    sums = checksums(folder)
    require((folder / "SHA256SUMS").read_text() == sums, "archive checksum mismatch")
    metadata = manifest(sha, go, sums)
    require(json.loads((folder / "candidate.json").read_text()) == metadata, "candidate metadata mismatch")
    licenses = {"licenses/LICENSE.hyperf", "licenses/x-mod-LICENSE", "licenses/x-mod-PATENTS",
                "licenses/Go-LICENSE", "licenses/Go-PATENTS"}
    for name, (system, arch) in TARGETS.items():
        binary = work / name.removesuffix(".tar.gz")
        with tarfile.open(folder / name, "r:gz") as bundle:
            members = bundle.getmembers()
            require(len(members) == len(licenses) + 3 and
                    {m.name for m in members} == licenses | {"BUILD.txt", "licenses", "hf"} and
                    all(m.isdir() if m.name == "licenses" else m.isfile() and m.size for m in members),
                    f"unexpected members in {name}")
            lines = bundle.extractfile("BUILD.txt").read().decode().splitlines()
            require(lines == [f"hf {VERSION} beta candidate", f"Go toolchain: {go}",
                              f"Source: https://{MODULE}", f"Commit: {sha}"], f"wrong provenance for {name}")
            require(bundle.getmember("hf").mode & 0o100, "missing executable mode")
            binary.write_bytes(bundle.extractfile("hf").read())
        info = run("go", "version", "-m", binary)
        require(info.splitlines()[0].endswith(go) and
                {f"GOOS={system}", f"GOARCH={arch}", "CGO_ENABLED=0"} <= set(info.split()),
                f"wrong build target for {name}")
        if (system, arch) == ("linux", "amd64"):
            binary.chmod(0o700)
            offline = dict(GOPROXY="off", GONOPROXY="none", GOMODCACHE=str(work / "empty"))
            require(run(binary, "version", cwd=work, **offline) == f"hf {VERSION} {go} linux/amd64",
                    "unexpected CLI version")
            run(binary, "new", "--preset", "minimal", "checkapp", "example.org/checkapp", cwd=work, **offline)
            app = work / "checkapp"
            run(binary, "doctor", ".", cwd=app, **offline)
            run(binary, "check", ".", cwd=app, **offline)
            run("go", "test", "-mod=readonly", "-count=1", "./...", cwd=app, **offline)
            print("Beta offline Linux/amd64 application passed")
    print("Beta CLI", json.dumps(metadata, sort_keys=True), flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=("check", "stage", "verify"))
    parser.add_argument("--out", type=Path)
    args = parser.parse_args()
    check()
    if args.mode == "check":
        return
    require(args.out, "specify --out outside the checkout")
    out = args.out.resolve()
    require(not out.is_relative_to(ROOT), "output must be outside the source tree")
    sha = run("git", "rev-parse", "HEAD")
    require(os.getenv("GITHUB_SHA", sha) == sha, "CI revision mismatch")
    require(not run("git", "status", "--porcelain"), "expected a clean checkout")
    go = run("go", "env", "GOVERSION")
    require(go in ("go1.26.12", "go1.27.0") and run("go", "env", "GOHOSTOS", "GOHOSTARCH") == "linux\namd64",
            "use a supported Go version on Linux/amd64")
    with tempfile.TemporaryDirectory() as tmp:
        if args.mode == "stage":
            require(not out.exists(), "choose a fresh output directory")
            run("go", "mod", "download")
            subprocess.run(["bash", ".github/checks/cli/cli-dist.sh", str(out), "beta"], cwd=ROOT,
                           env=dict(ENV, GITHUB_SHA=sha), check=True)
            (out / "RELEASE.md").write_bytes(NOTES.read_bytes())
            sums = (out / "SHA256SUMS").read_text()
            (out / "candidate.json").write_text(json.dumps(manifest(sha, go, sums), sort_keys=True, indent=2) + "\n")
        inspect(out, sha, go, Path(tmp))
    require(run("git", "rev-parse", "HEAD") == sha and not run("git", "status", "--porcelain"),
            "source changed while checking release")
    print("Beta PASS", args.mode, go, sha)


if __name__ == "__main__":
    main()
