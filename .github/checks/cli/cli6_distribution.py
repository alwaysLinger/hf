"""Rehearse HF installation without publishing or touching the installed CLI."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile
import time
import zipfile

ROOT = Path(__file__).resolve().parents[3]
MODULE = "github.com/hyperf/hf"
PACKAGE = MODULE + "/cmd/hf"
FIRST, SECOND, FAULT = ("v0.0.0-cli6." + str(i) for i in range(1, 4))


def require(ok, message):
    if not ok:
        raise ValueError(message)


def digest(file):
    return hashlib.sha256(file.read_bytes()).hexdigest()


def file_hashes(root):
    files = {}
    for path in sorted(root.rglob("*")):
        require(not path.is_symlink(), "unexpected application symlink")
        if path.is_file():
            files[path.relative_to(root).as_posix()] = digest(path)
    require(files, "empty application")
    return files


def snapshot(root):
    return hashlib.sha256(json.dumps(file_hashes(root), sort_keys=True).encode()).hexdigest()


def check_project_skills(app, skills):
    # The source CLI installs its own catalog before the binary upgrade.
    version = skills["installed_version"]
    require(skills["source"] == "bundled" and version, "missing project skills")
    entry = "hf-framework" if version.startswith("1.1.") else "hf-assistant"
    root = app / ".agents/skills"
    found = [p.parent.name for p in root.glob("*/SKILL.md") if p.is_file()]
    require(skills["skills"] == found == [entry], "unexpected project skill entry")
    return version


def check_remote(row, sha):
    require(row.get("Path") == MODULE and not row.get("Replace") and row.get("Version")
            and row.get("Origin", {}).get("Hash") == sha and row.get("Sum", "").startswith("h1:"),
            "remote module, commit or checksum mismatch")


def check_build(row, version, checksum, go, target):
    main = row.get("Main", {})
    flags = {s["Key"]: s["Value"] for s in row.get("Settings", [])}
    require(row.get("Path") == PACKAGE and row.get("GoVersion") == go
            and main.get("Path") == MODULE and not main.get("Replace")
            and main.get("Version") == version and main.get("Sum") == checksum
            and target == f"{flags.get('GOOS')}/{flags.get('GOARCH')}",
            "installed package, version, checksum, toolchain or platform mismatch")


def unpack(archive, expected, file):
    require(digest(archive) == expected, "prebuilt archive checksum mismatch")
    with tarfile.open(archive) as package:
        files = package.getmembers()
        require(len(files) == 1 and files[0].isfile() and files[0].name == "hf", "unexpected package")
        file.write_bytes(package.extractfile(files[0]).read())
    file.chmod(0o700)


def environment(source):
    # Keep host tools and network settings, not CI tokens, application secrets
    # or a caller's Git directory, index and worktree overrides.
    keep = ("HOME", "USER", "PATH", "LANG", "LC_ALL", "TMPDIR", "TMP", "TEMP", "GOROOT", "GOPATH",
            "GOMODCACHE", "GOCACHE", "GOMAXPROCS", "GOPROXY", "SSL_CERT_FILE", "SSL_CERT_DIR",
            "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy")
    env = {k: source[k] for k in keep if k in source}
    env.update(GOWORK="off", GOTOOLCHAIN="local", GOFLAGS="", GO111MODULE="on", GOENV="off",
               GIT_TERMINAL_PROMPT="0", GIT_OPTIONAL_LOCKS="0", GOPRIVATE="", GOINSECURE="",
               GOSUMDB="sum.golang.org", CGO_ENABLED="0")
    return env


class ChecksumMismatch(RuntimeError):
    pass


def check_provider_failure(name, result):
    require(result.returncode == 1 and "config/provider" in result.stderr,
            "expected missing config/provider diagnostic")
    if name == "run":
        require(not result.stdout, "unexpected application output")
        return
    try:
        row = json.loads(result.stdout)
    except ValueError:
        raise ValueError("invalid CLI diagnostic") from None
    require(name in ("check", "new") and isinstance(row, dict) and row.get("command") == name
            and row.get("ok") is False and isinstance(error := row.get("error"), dict)
            and error.get("code") == "framework_incompatible"
            and "config/provider" in str(error.get("message", "")), "incorrect framework diagnostic")


def command(env, cwd, *args, fault=False, missing_provider=False):
    # Never print child diagnostics, download JSON errors, argv or exception
    # strings. Even a timeout can contain the full command and private paths.
    tool = args[0] if args[0] in ("go", "git") else "subprocess"
    try:
        result = subprocess.run(args, cwd=cwd, env=env, capture_output=True, text=True,
                                encoding="utf-8", errors="replace", timeout=360)
    except subprocess.TimeoutExpired:
        raise RuntimeError(f"{tool} timed out") from None
    except (OSError, ValueError, subprocess.SubprocessError):
        raise RuntimeError(f"cannot run {tool}") from None
    if result.returncode and ("checksum mismatch" in result.stdout or "checksum mismatch" in result.stderr):
        raise ChecksumMismatch("Go checksum mismatch")
    if missing_provider:
        check_provider_failure(args[1], result)
    elif fault:
        require(result.returncode > 0 and "[5/5]" in result.stderr
                and "hf version self-check failed" in result.stderr, "expected post-replacement failure")
    elif result.returncode:
        raise RuntimeError(f"{tool} exited with status {result.returncode}")
    return result.stdout.strip()


def checkout(env, remote, context):
    sha = command(env, ROOT, "git", "rev-parse", "--verify", "HEAD")
    require(re.fullmatch("[0-9a-f]{40}", sha), "expected full HEAD SHA")
    if remote is not None:
        require(remote == sha, "remote must be the full HEAD SHA")
    actions = context.get("GITHUB_ACTIONS") == "true"
    if actions:
        require(context.get("GITHUB_SHA") == sha, "checkout differs from Actions revision")
    # modproxy reads the filesystem, including untracked and ignored files.
    dirty = bool(command(env, ROOT, "git", "status", "--porcelain=v1", "--untracked-files=normal",
                         "--ignored=matching"))
    if remote is not None or actions or context.get("CI", "").lower() in ("true", "1", "yes"):
        require(not dirty, "CI and remote checks require a clean checkout")
    return sha, dirty


def file_proxy(env, work):
    # Warm only the staging tools and required dependency archives. The real
    # installation starts with separate empty module and build caches.
    command(env, ROOT, "go", "list", "-mod=readonly", "-deps", "./cmd/hf")
    downloads = Path(command(env, ROOT, "go", "env", "GOMODCACHE")) / "cache/download"
    tool, proxy = work / "stage", work / "proxy"
    command(env, ROOT, "go", "build", "-mod=readonly", "-o", tool, "./internal/modproxy")
    for version in (FIRST, SECOND):
        command(env, work, tool, ROOT, proxy, version)

    # Only the third version is a fixture. It passes the staging check and
    # deliberately fails "version" once installed in bin, after both renames.
    broken = work / "fault"
    source = broken / "cmd/hf"
    source.mkdir(parents=True)
    (broken / "go.mod").write_text(f"module {MODULE}\n\ngo 1.26.0\n")
    (source / "main.go").write_text('''package main
import ("fmt"; "os"; "path/filepath"; "runtime"; "runtime/debug")

func main() {
    info, _ := debug.ReadBuildInfo()
    if filepath.Base(filepath.Dir(os.Args[0])) == "bin" {
        os.Exit(1)
    }
    fmt.Println("hf", info.Main.Version, runtime.Version(), runtime.GOOS+"/"+runtime.GOARCH)
}
''')
    command(env, work, tool, broken, proxy, FAULT)
    (proxy / MODULE / "@v/list").write_text(f"{FIRST}\n{SECOND}\n{FAULT}\n")
    return dict(GOPROXY=f"{proxy.as_uri()},{downloads.as_uri()}", GONOPROXY="none", GONOSUMDB=MODULE)


def fetch(env, work, sha):
    # A new public revision can reach GitHub before the checksum service.
    # Never fall back to a different revision or turn off verification.
    for attempt, delay in enumerate((0, 15, 30, 60, 120, 180), 1):
        time.sleep(delay)
        try:
            row = json.loads(command(env, work, "go", "mod", "download", "-json", MODULE+"@"+sha))
        except ChecksumMismatch:
            raise
        except RuntimeError:
            if attempt == 6:
                raise
            print(f"Remote download attempt {attempt} failed, retrying {sha}", file=sys.stderr)
            continue
        check_remote(row, sha)
        return row


def check_upgrade(source, target):
    require(target and all(re.fullmatch("[0-9a-f]{40}", sha) for sha in (source, target)) and source != target,
            "--upgrade-from requires a full SHA different from --remote")


def provider_moved(source, target):
    # Select the expected behavior from the checked module ZIPs, never from
    # a failed command. Same-layout upgrades must still run the original app.
    def layout(file):
        with zipfile.ZipFile(file) as archive:
            dirs = {name.rpartition("/")[0] for name in archive.namelist()
                    if name.endswith(".go") and not name.endswith("_test.go")}
        matches = [path for path in ("provider", "config/provider") if f"{MODULE}@{file.stem}/{path}" in dirs]
        require(len(matches) == 1, "missing or ambiguous provider layout")
        return matches[0]

    before, after = layout(source), layout(target)
    require(before == after or after == "config/provider", "unexpected provider layout transition")
    return before != after


def rollback(env, app, binary):
    # Keep the real tool and its backup accessible without Go, Git or network access.
    offline = dict(PATH=str(binary.parent), HOME=str(binary.parent), GOPROXY="off",
                   GOMODCACHE=str(binary.parent / "empty"))
    prefix, isolation = [], None
    if sys.platform == "linux" and (tool := shutil.which("unshare", path=env["PATH"])):
        namespace = [tool, "--user", "--map-root-user", "--net", "--"]
        if subprocess.run([*namespace, "/bin/true"], env=offline, capture_output=True).returncode == 0:
            prefix, isolation = namespace, "linux-network-namespace"
    if not prefix and sys.platform == "linux" and (trace := shutil.which("strace", path=env["PATH"])):
        # Some hosts prohibit unprivileged network namespaces.
        prefix = [trace, "-f", "-qq", "-o", os.devnull, "-e", "trace=network",
                  "-e", "inject=socket:error=ENETDOWN", "--"]
        isolation = "linux-socket-denied"
    if sys.platform == "darwin" and Path("/usr/bin/sandbox-exec").is_file():
        prefix = ["/usr/bin/sandbox-exec", "-p", "(version 1)(allow default)(deny network*)"]
        isolation = "macos-deny-network"
    require(prefix, "offline rollback requires Linux unshare or strace, or macOS sandbox-exec")
    command(offline, app, *prefix, binary, "update", "--rollback")
    return isolation


class Trial:
    def __init__(self, env, work, report):
        self.work, self.report = work, report
        self.env = dict(env, GOBIN=str(work / "bin"), GOPATH=str(work / "go"),
                        GOMODCACHE=str(work / "modules"), GOCACHE=str(work / "objects"))
        self.hf = work / "bin/hf"
        self.hf.parent.mkdir(mode=0o700)
        self.backup = work / "bin/.hf.previous"
        self.apps = work / "applications"
        self.apps.mkdir()
        self.original = None

    def run(self, *args, cwd=None, **opts):
        return command(self.env, cwd or self.work, *args, **opts)

    def archive(self, version):
        return self.work / "modules/cache/download" / MODULE / "@v" / (version + ".zip")

    def check_zip(self, version):
        file = self.archive(version)
        self.run(sys.executable, "-B", ROOT / ".github/checks/cli/check-module.py", "--zip", file)
        with zipfile.ZipFile(file) as archive:
            expanded = sum(f.file_size for f in archive.infolist())
        self.report["archives"][version] = dict(bytes=file.stat().st_size, expanded_bytes=expanded,
                                                sha256=digest(file), sum=file.with_suffix(".ziphash").read_text().strip())

    def record(self, step, start, version, *, binary=None, cross=None, **details):
        elapsed = round(1000 * (time.monotonic() - start))
        binary = binary or self.hf
        target = cross or self.report["host"]
        go = self.report["go"]
        info = json.loads(self.run("go", "version", "-m", "-json", binary))
        checksum = self.archive(version).with_suffix(".ziphash").read_text().strip()
        check_build(info, version, checksum, go, target)
        if not cross:
            require(self.run(binary, "version") == f"hf {version} {go} {target}", "hf version mismatch")
        if self.original:
            require(self.original == snapshot(self.apps), f"{step} altered an existing application")
        row = dict(step=step, elapsed_ms=elapsed, target=target, executed=not cross, version=version,
                   bytes=binary.stat().st_size, sha256=digest(binary), **details)
        self.report["checks"].append(row)
        print(f"{step} {target} {version} {elapsed}ms", file=sys.stderr)
        return row["sha256"]

    def install(self, version, **settings):
        command(dict(self.env, **settings), self.work, "go", "install", "-trimpath", PACKAGE+"@"+version)

    def project_skills(self, app, binary, *args):
        # Never inspect the developer's global installation or signed cache.
        env = dict(self.env, HOME=str(self.work))
        return json.loads(command(env, app, binary, "skills", *args, "--json"))

    def applications(self, version, *, custom=False):
        for name, flags in (("bundled", []), ("pinned", ["--require", version])):
            app = self.apps / name
            self.run(self.hf, "new", "--preset", "minimal", *flags, app, f"example.org/{name}")
            if custom:
                (app / "modules/app/owner.go").write_text('''package app

import "context"

//hyperf:command owner
func Owner(context.Context, []string) (string, error) { return "local application", nil }
''')
                self.run(self.hf, "generate", ".", cwd=app)
                skills = self.project_skills(app, self.hf, "install", "--offline")
                self.report["skills"][name] = check_project_skills(app, skills)
            self.run(self.hf, "check", ".", cwd=app)
            if name == "pinned":
                dep = json.loads(self.run("go", "list", "-mod=readonly", "-m", "-json", MODULE, cwd=app))
                require(dep["Version"] == version and not dep.get("Replace"), "wrong dependency")
            else:
                require((app / "framework/go.mod").is_file(), "missing bundled framework")
            if custom or name == "pinned":
                self.run(self.hf, "build", ".", cwd=app)
                require((app / "dist/SHA256SUMS").read_text() == digest(app / "dist/app")+"  app\n",
                        "deployment checksum mismatch")
        self.original = snapshot(self.apps)
        self.report["apps_before"] = self.original

    def exercise(self, app, binary, *, missing_provider=False):
        self.run("go", "test", "-mod=readonly", "-count=1", "./...", cwd=app)
        if missing_provider:
            self.run(binary, "check", "--json", ".", cwd=app, missing_provider=True)
            self.run(binary, "run", "owner", cwd=app, missing_provider=True)
        else:
            require(self.run(binary, "run", "owner", cwd=app) == "local application", "custom command changed")
        require(self.run(app / "dist/app", "owner", cwd=app) == "local application", "deployment changed")
        state = self.project_skills(app, binary)
        require(state["status"] == "installed" and state["scope"] == "project" and
                state["installed_version"] == self.report["skills"][app.name], "project skills changed")
        require(snapshot(self.apps) == self.original, "application changed during verification")

    def migrate_provider(self, app, binary, first, second):
        # Keep the two source projects intact for the offline CLI rollback.
        copy = shutil.copytree(app, self.work / "migrated" / app.name)
        wired = copy / "wired/zz_hyperf.gen.go"
        require(f'"{MODULE}/provider"' in wired.read_text(), "expected original assembly")
        if app.name == "bundled":
            reference = self.work / "reference"
            self.run(binary, "new", "--preset", "minimal", reference, "example.org/bundled")
            (copy / "framework").rename(self.work / "previous-framework")
            (reference / "framework").rename(copy / "framework")
        else:
            rejected = self.work / "rejected"
            self.run(binary, "new", "--json", "--preset", "minimal", "--require", first, rejected,
                     "example.org/pinned", missing_provider=True)
            require(not rejected.exists(), "failed creation left a project")
            self.run("go", "mod", "edit", "-require=" + MODULE + "@" + second, cwd=copy)
            self.run("go", "mod", "download", MODULE, cwd=copy)
        self.run(binary, "generate", ".", cwd=copy)
        self.run(binary, "check", ".", cwd=copy)
        dep = json.loads(self.run("go", "list", "-mod=readonly", "-m", "-json", MODULE, cwd=copy))
        if app.name == "bundled":
            require(Path(dep["Replace"]["Dir"]) == copy / "framework", "wrong migrated runtime")
        else:
            require(dep["Version"] == second and not dep.get("Replace")
                    and dep["Sum"] == self.report["archives"][second]["sum"], "wrong migrated dependency")
        code = wired.read_text()
        require(f'"{MODULE}/config/provider"' in code and f'"{MODULE}/provider"' not in code,
                "wrong migrated assembly")
        self.exercise(copy, binary)
        for path in ("modules", ".agents", "dist"):
            require(snapshot(copy / path) == snapshot(app / path), "migration changed application files")
        self.report.setdefault("provider_migrations", {})[app.name] = dict(
            original="framework_incompatible", migrated="owner passed", assembly_sha256=digest(wired))

    def copy_cli(self, name, source):
        binary = self.work / name / "hf"
        binary.parent.mkdir(mode=0o700)
        shutil.copyfile(source, binary)
        binary.chmod(0o700)
        return binary, binary.with_name(".hf.previous")

    def check_proxy(self, app, version):
        # Simulate stale metadata, then check live main without ever installing it.
        # Only the two exact versions verified by fetch() are used for installation.
        binary, backup = self.copy_cli("proxy-check", self.hf)
        proxy = self.work / "stale"
        path = proxy / MODULE / "@v/main.info"
        path.parent.mkdir(parents=True)
        shutil.copyfile(self.archive(version).with_suffix(".info"), path)
        env = dict(self.env, GOPROXY=proxy.as_uri(), GONOPROXY="none")
        args = (binary, "update", "--check", "--channel", "main", "--json")
        stale = json.loads(command(env, app, *args))
        direct = json.loads(command(env, app, *args, "--direct"))
        require(stale["current"] == stale["target"] == direct["current"] == version
                and not stale["update_available"] and direct["update_available"]
                and direct["target"] != version, "failed to distinguish cached and direct main")
        require(digest(binary) == digest(self.hf) and not backup.exists(), "check replaced the executable")
        self.report["proxy"] = dict(simulated_main=version, direct_main=direct["target"])

    def upgrade(self, source, target):
        start = time.monotonic()
        old, new = (fetch(self.env, self.work, sha) for sha in (source, target))
        first, second = old["Version"], new["Version"]
        # go mod download returns the path to the .info file, not the commit time.
        times = [json.loads(self.archive(v).with_suffix(".info").read_bytes())["Time"] for v in (first, second)]
        require(first != second and old["Sum"] != new["Sum"] and times[0] < times[1],
                "expected a different, newer target module")
        self.report.update(upgrade_from=source, skills={})
        for row in (old, new):
            self.check_zip(row["Version"])
            require(self.report["archives"][row["Version"]]["sum"] == row["Sum"], "download checksum mismatch")
        moved = provider_moved(self.archive(first), self.archive(second))
        self.install(first)
        original = self.record("remote-pinned", start, first)
        self.applications(first, custom=True)
        self.report["files"] = file_hashes(self.apps)
        for name in ("bundled", "pinned"):
            app = self.apps / name
            binary, backup = self.copy_cli(name, self.hf)
            self.exercise(app, binary)
            check = json.loads(self.run(binary, "update", "--check", "--json", "--version", second, cwd=app))
            require(check["current"] == first and check["target"] == second and check["update_available"]
                    and check["channel"] == "version" and check["path"] == str(binary)
                    and digest(binary) == original and not backup.exists(), "incorrect pre-upgrade check")
            start = time.monotonic()
            self.run(binary, "update", "--version", second, cwd=app)
            require(digest(backup) == original, "incorrect backup after update")
            current = self.record(name+"-upgrade", start, second, binary=binary, backup_sha256=original)
            self.exercise(app, binary, missing_provider=moved)
            if moved:
                self.migrate_provider(app, binary, first, second)

            start = time.monotonic()
            isolation = rollback(self.env, app, binary)
            require(digest(backup) == current and set(binary.parent.iterdir()) == {binary, backup},
                    "incorrect backup or leftover files after rollback")
            restored = self.record(name+"-rollback", start, first, binary=binary, backup_sha256=current,
                                   isolation=isolation)
            require(restored == original, "rollback did not restore the original bytes")
            self.exercise(app, binary)

        # Reinstallation replaces the one backup. Never do this on a test pair.
        start = time.monotonic()
        app = self.apps / "pinned"
        upgraded = self.work / "pinned/.hf.previous"
        forced, prior = self.copy_cli("force", upgraded)
        initial = forced.stat()
        self.run(forced, "update", "-f", "--version", second, cwd=app)
        require(os.path.samestat(initial, prior.stat()) and not os.path.samestat(initial, forced.stat())
                and digest(prior) == digest(upgraded),
                "short force option did not preserve the previous tool")
        self.record("force", start, second, binary=forced, backup_sha256=digest(prior))
        self.check_proxy(app, first)

    def remote(self, sha, upgrade_from=None):
        self.env.update(GONOPROXY=MODULE, GONOSUMDB="none", GOSUMDB="sum.golang.org",
                        GOPROXY="https://proxy.golang.org,direct")
        if upgrade_from:
            return self.upgrade(upgrade_from, sha)
        start = time.monotonic()
        row = fetch(self.env, self.work, sha)
        version = row["Version"]
        self.install(version)
        self.record("remote-pinned", start, version)
        self.check_zip(version)
        require(self.report["archives"][version]["sum"] == row["Sum"], "download checksum mismatch")
        self.applications(version)
        start = time.monotonic()
        row = json.loads(self.run(self.hf, "update", "--check", "--json", "--version", version,
                                  cwd=self.apps / "pinned"))
        require(row["current"] == row["target"] == version and not row["update_available"],
                "pinned update check resolved the wrong version")
        self.record("remote-check", start, version)

    def local(self):
        start = time.monotonic()
        self.install(FIRST)
        original = self.record("clean-install", start, FIRST)
        self.check_zip(FIRST)
        self.applications(FIRST)
        # go install checks deprecation metadata even for a cached pin. Remove
        # the source ZIP and all fallback proxies but keep the local @v/list.
        proxy = self.work / "proxy"
        self.env["GOPROXY"] = proxy.as_uri()
        (proxy / MODULE / "@v" / (FIRST + ".zip")).unlink()
        self.hf.unlink()
        start = time.monotonic()
        self.install(FIRST)
        require(original == self.record("cached-install", start, FIRST), "cached binary changed")

        app = self.apps / "pinned"
        initial = self.hf.stat()
        start = time.monotonic()
        self.run(self.hf, "update", "--version", FIRST, "--force", cwd=app)
        require(os.path.samestat(initial, self.backup.stat()) and not os.path.samestat(initial, self.hf.stat()),
                "force did not replace the installed tool")
        original = self.record("force", start, FIRST)

        start = time.monotonic()
        self.run(self.hf, "update", "--version", SECOND, cwd=app)
        current = self.record("pinned-update", start, SECOND)
        self.check_zip(SECOND)
        require(digest(self.backup) == original, "previous executable changed")
        pair = [f.stat() for f in (self.hf, self.backup)]
        start = time.monotonic()
        self.run(self.hf, "update", "--version", FAULT, cwd=app, fault=True)
        require(all(os.path.samestat(f.stat(), old) for f, old in zip((self.hf, self.backup), pair))
                and digest(self.hf) == current and digest(self.backup) == original, "self-check recovery failed")
        self.record("injected-self-check-recovery", start, SECOND, rejected=FAULT)

        offline = dict(self.env, PATH=str(self.hf.parent), GOPROXY="off", GOMODCACHE=str(self.work / "empty"))
        start = time.monotonic()
        command(offline, app, self.hf, "update", "--rollback")
        require(digest(self.hf) == original and digest(self.backup) == current, "offline rollback mismatch")
        require(set(self.hf.parent.iterdir()) == {self.hf, self.backup}, "leftover installer files")
        self.record("offline-rollback", start, FIRST)
        self.pack(offline)
        self.cross()

    def pack(self, offline):
        start = time.monotonic()
        archive = self.work / "hf.tar.gz"
        with tarfile.open(archive, "w:gz") as package:
            package.add(self.hf, arcname="hf")
        checksum = digest(archive)
        copy = self.work / "prebuilt/hf"
        copy.parent.mkdir()
        unpack(archive, checksum, copy)
        require(digest(copy) == digest(self.hf), "unpacked executable changed")
        command(dict(offline, PATH=str(copy.parent)), copy.parent, copy, "--help")
        self.record("local-prebuilt", start, FIRST, binary=copy,
                    package_bytes=archive.stat().st_size, package_sha256=checksum)

    def cross(self):
        target = "darwin/arm64" if self.report["host"].startswith("linux/") else "linux/amd64"
        goos, arch = target.split("/")
        start = time.monotonic()
        self.install(FIRST, CGO_ENABLED="0", GOOS=goos, GOARCH=arch, GOBIN="")
        binary = self.work / "go/bin" / f"{goos}_{arch}" / "hf"
        self.record("cross-build", start, FIRST, binary=binary, cross=target)


def summary(report):
    # Keep the checks readable via GitHub annotations if the artifact expires.
    # Only include measured counts and fixed labels, never environment values.
    steps = {r["step"]: r for r in report["checks"]}
    first = steps["remote-pinned" if report["mode"] == "github" else "clean-install"]
    if "upgrade_from" in report:
        target = steps["pinned-upgrade"]
        return (f"Two applications, {len(report['files'])} files unchanged, "
                f"{steps['pinned-rollback']['isolation']}, "
                f"original {first['sha256']}, upgraded {target['sha256']}, restored original")
    archive = report["archives"][first["version"]]
    return (f"{len(steps)} checks, install {first['elapsed_ms']} ms, hf {first['bytes']} bytes, "
            f"module ZIP {archive['bytes']} bytes, expanded {archive['expanded_bytes']} bytes, "
            "application snapshots unchanged")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--remote", metavar="SHA", help="check the public GitHub revision at HEAD")
    parser.add_argument("--upgrade-from", metavar="SHA", help="upgrade an older public commit to --remote")
    args = parser.parse_args()
    if args.upgrade_from is not None:
        check_upgrade(args.upgrade_from, args.remote)
    env = environment(os.environ)
    sha, dirty = checkout(env, args.remote, os.environ)
    remote = args.remote is not None
    host = json.loads(command(env, ROOT, "go", "env", "-json", "GOHOSTOS", "GOHOSTARCH", "GOVERSION"))
    require(host["GOHOSTOS"] in ("linux", "darwin"), "run on Linux or macOS")
    report = dict(mode="github" if remote else "file-proxy", checkout=sha, go=host["GOVERSION"],
                  source="working-tree-preview" if dirty else "github-commit" if remote else "clean-checkout",
                  host=host["GOHOSTOS"]+"/"+host["GOHOSTARCH"], archives={}, checks=[])
    with tempfile.TemporaryDirectory() as tmp:
        work = Path(tmp).resolve()
        require(not work.is_relative_to(ROOT), "TMPDIR must be outside the checkout")
        if remote:
            trial = Trial(env, work, report)
            trial.remote(sha, args.upgrade_from)
        else:
            trial = Trial(dict(env, **file_proxy(env, work)), work, report)
            trial.local()
        report["apps_after"] = snapshot(trial.apps)
        require(report["apps_before"] == report["apps_after"], "application snapshot changed")
    require(checkout(env, args.remote, os.environ) == (sha, dirty), "checkout changed during the rehearsal")
    if os.environ.get("GITHUB_ACTIONS") == "true":
        print(f"::notice title=CLI-6 {report['mode']}::{summary(report)}", file=sys.stderr)
    print(json.dumps(report, sort_keys=True, indent=2))


if __name__ == "__main__":
    try:
        main()
    except Exception as exc:
        if os.environ.get("GITHUB_ACTIONS") == "true":
            frame = exc.__traceback__
            while frame.tb_next is not None and frame.tb_next.tb_frame.f_code.co_filename == __file__:
                frame = frame.tb_next
            print(f"::error file=.github/checks/cli/cli6_distribution.py,line={frame.tb_lineno}::"
                  "Distribution rehearsal failed", file=sys.stderr)
        raise
