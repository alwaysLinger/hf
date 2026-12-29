#!/usr/bin/env bash
# Install one fixed CLI, then swap skill versions through an isolated Go proxy.
# Optionally pass an absolute path to a trusted CLI with the 1.0.5 or 1.1.9 catalog.
set -euo pipefail
cd -P "$(dirname "$0")/../../.."
previous=${1:-}
if (( $# > 1 )) || [[ $# == 1 && ( "$previous" != /* || ! -x "$previous" || ! -f "$previous" ) ]]; then
  echo "usage: bash .github/checks/skills/skills-lifecycle.sh [/absolute/path/to/previous-hf]" >&2
  exit 2
fi
export GOTOOLCHAIN=local GOWORK=off PYTHONDONTWRITEBYTECODE=1
unset PYTHONOPTIMIZE HF_SKILLS_INDEX HF_SKILLS_PUBLIC_KEY HF_SKILLS_TOKEN
unset HF_ENV HF_CONFIG_DIR HF_HTTP_ADDR HF_HTTP_MAX_JSON_BYTES HF_SHUTDOWN_GRACE HF_API_READER HF_API_WRITER
for name in ${!HF_CFG__@}; do unset "$name"; done
work=$(mktemp -d)
cleanup() {
  chmod -R u+w "$work"
  rm -rf -- "$work"
}
trap cleanup EXIT
v1=v0.1.0-skills.0
v2=v0.1.0-skills.1
module=github.com/hyperf/hf
topic=hf-assistant/references/hf-http.md
python3 .github/checks/skills/skills-catalog.py
cp internal/skills/testdata/manifest.json "$work/catalog.json"
go mod download
go build -o "$work/proxy-tool" ./internal/modproxy
"$work/proxy-tool" . "$work/proxy" "$v1"
proxy="$work/proxy/$module/@v"
# Simulate a second HF revision by modifying only a private copy of the skill catalog.
python3 - "$proxy/$v1.zip" "$work/next" "$work/versions" "$topic" "$module@$v1" <<'PY'
from pathlib import Path
import sys, zipfile
with zipfile.ZipFile(sys.argv[1]) as z:
    z.extractall(sys.argv[2])
root = Path(sys.argv[2]) / sys.argv[5] / "skills"
current = Path("skills/catalog.version").read_text().strip()
assert (root/"catalog.version").read_text().strip() == current
assert (root/"hf-assistant/SKILL.md").read_bytes() == Path("skills/hf-assistant/SKILL.md").read_bytes()
assert (root/sys.argv[4]).is_file()
major, minor, patch = map(int, current.split("."))
target = f"{major}.{minor}.{patch + 1}"
(root/"catalog.version").write_text(target + "\n")
Path(sys.argv[3]).write_text(f"{current}\n{target}\n")
with (root/sys.argv[4]).open("a") as f:
    f.write("\nSecond test catalog.\n")
PY
"$work/proxy-tool" "$work/next/$module@$v1" "$work/proxy" "$v2"
cp "$proxy/$v2.info" "$proxy/main.info"
export GOPROXY="file://$work/proxy,file://$(go env GOMODCACHE)/cache/download"
export GONOPROXY=none GONOSUMDB="$module" GOMODCACHE="$work/modules" GOBIN="$work/bin"
export GOCACHE="$(go env GOCACHE)"
mkdir -p "$work/home" "$GOBIN"
export HOME="$work/home" XDG_CACHE_HOME="$work/cache"
cd "$work"
go install -trimpath "$module/cmd/hf@$v1"
hf="$GOBIN/hf"
"$hf" version
sha256sum "$hf" > cli.sha256
if [[ -n $previous ]]; then sha256sum "$previous" >> cli.sha256; fi
"$hf" skills install -g --offline
"$hf" skills install --global --agent claude --offline
python3 - <<'PY'
from hashlib import sha256
import json
from pathlib import Path

manifest = json.loads(Path("catalog.json").read_text())
for adapter in (".agents", ".claude"):
    root = Path.home() / adapter / "skills"
    files = {str(p.relative_to(root)): sha256(p.read_bytes()).hexdigest() for p in root.rglob("*.md")}
    assert files == manifest["files"]
    assert [name for name in files if name.endswith("/SKILL.md")] == ["hf-assistant/SKILL.md"]
PY
snapshot() {
  # Include the offline runtime, application sources, module files and any binaries.
  find . \( -path './.agents' -o -path './.claude' \) -prune -o -type f -print0 | sort -z | xargs -0 sha256sum
}
"$hf" new --preset minimal local example.org/local
"$hf" new --require "$v1" --preset minimal pinned example.org/pinned
for app in local pinned; do
  (
    cd "$app"
    test -s AGENTS.md
    snapshot >"$work/$app.sha256"
    "$hf" skills install --agent claude
    cmp ".claude/skills/$topic" "$HOME/.claude/skills/$topic"
    "$hf" skills uninstall --agent claude
    test -e "$HOME/.claude/skills/$topic"
    "$hf" skills install --dry-run --json >"$work/preview"
    test ! -e .agents
    (cd modules && "$hf" skills install)
    "$hf" skills update --check --json >"$work/check"
    "$hf" skills update --json >"$work/update"
    python3 - "$work" "$topic" <<'PY'
from pathlib import Path
import json, sys
current, target = (Path(sys.argv[1])/"versions").read_text().splitlines()
manifest = json.loads((Path(sys.argv[1])/"catalog.json").read_text())
preview, check, update = [json.loads((Path(sys.argv[1])/name).read_text()) for name in ("preview","check","update")]
assert preview["status"] == "preview"
assert preview["changes"] == [{"path": p, "action": "add"} for p in sorted(manifest["files"])]
assert check["update_available"] and check["installed_version"] == current and check["target_version"] == target
assert update["installed_version"] == target and len(update["changes"]) == 1
assert update["changes"][0] == {"path":sys.argv[2], "action":"modify"}
PY
    grep -Fxq 'Second test catalog.' ".agents/skills/$topic"
    GOPROXY=off "$hf" skills update --rollback
    cmp ".agents/skills/$topic" "$HOME/.agents/skills/$topic"
    "$hf" skills uninstall
    test ! -e ".agents/skills/$topic"
    snapshot | cmp - "$work/$app.sha256"
    "$hf" make command ping
    "$hf" make module notes
    "$hf" check .
    "$hf" describe routes --json >"$work/routes"
    grep -q notes "$work/routes"
    "$hf" run ping hello | grep -Fx 'ping: hello'
    "$hf" build .
    # Drain all help output so an early match cannot kill the app with SIGPIPE.
    ./dist/app --help | grep -F ping >/dev/null
    test ! -e framework/internal/skills
    test ! -e framework/skills
    test ! -e dist/.agents
  )
done
if [[ -n $previous ]]; then
  "$previous" version
  for app in local pinned; do (cd "$app" && snapshot) >"$app.before"; done
  # Point main back to the real catalog, not the simulated next patch.
  cp "$proxy/$v1.info" "$proxy/main.info"
  python3 - "$previous" "$hf" "$module@$v1" <<'PY'
from hashlib import sha256
import json
from pathlib import Path
import subprocess
import sys

old, new, revision = sys.argv[1:]
current = json.loads(Path("catalog.json").read_text())
target = current["version"]
# Last multi-entry and last hf-framework catalogs, before each rename.
catalogs = {
    "1.0.5": ("927497a305f88f3bb219097d40f0650d2a6750735d23a1d849c397cd49a9150d", "hf-http"),
    "1.1.9": ("c940f0b94a4d4eb1de91341cb5e2e6da0bf7f112e6a1692e92393f002c43bf3e", "hf-framework"),
}
root = Path("local/.agents/skills")
other = Path("pinned/.agents/skills")

def run(cli, *args, app="local", conflict=None):
    proc = subprocess.run([cli, "skills", *args, "--json"], cwd=app, stdout=subprocess.PIPE,
                          stderr=subprocess.PIPE if conflict else None)
    result = json.loads(proc.stdout)
    if conflict:
        assert proc.returncode and result["status"] == "error" and result["conflicts"] == [conflict], result
        print("Expected conflict:", conflict)
    else:
        proc.check_returncode()
    return result

def verify(folder, expected):
    lock = json.loads((folder / ".hf-skills.json").read_text())
    for field in ("version", "digest", "files"):
        assert lock[field] == expected[field], field
    for path, digest in expected["files"].items():
        assert sha256((folder / path).read_bytes()).hexdigest() == digest, path

# The previous CLI only installs its own embedded Markdown. The current CLI
# must handle both an unpinned installation and an explicit version pin.
previous = run(old, "install", "--offline")["installed_version"]
digest, name = catalogs[previous]
assert run(old, "install", "--offline", "--version", previous, app="pinned")["pinned"]
legacy = json.loads((root / ".hf-skills.json").read_text())
assert legacy["digest"] == digest
verify(root, legacy)
if previous == "1.0.5":
    assert len(run(new)["skills"]) == 48 and len(legacy["files"]) == 96
else:
    assert run(new)["skills"] == [name] and len(legacy["files"]) == 54
assert run(new, "update", app="pinned")["status"] == "pinned"
verify(other, legacy)

# Both kinds of conflicts must leave a recoverable old installation.
old_file = name + "/SKILL.md"
original = (root / old_file).read_bytes()
(root / old_file).write_text("user edit")
run(new, "update", conflict=old_file)
run(new, "uninstall", conflict=old_file)
assert (root / old_file).read_text() == "user edit"
(root / old_file).write_bytes(original)
entry = root / "hf-assistant/SKILL.md"
entry.parent.mkdir()
entry.write_text("user skill")
run(new, "update", conflict="hf-assistant")
verify(root, legacy)
entry.parent.rename(root / "third-party")

check = run(new, "update", "--check")
assert check["source"] == revision and check["installed_version"] == previous
assert check["update_available"] and check["target_version"] == target
preview = run(new, "update", "--dry-run")
verify(root, legacy)
upgrade = run(new, "update")
assert preview["changes"] == upgrade["changes"]
assert len(upgrade["changes"]) == len(legacy["files"]) + len(current["files"])
assert run(new)["skills"] == ["hf-assistant"]
verify(root, current)
verify(other, legacy)
assert not any((root / name).exists() for name in legacy["files"])
assert run(new, "update")["status"] == "unchanged"
assert run(new, "update", "--rollback", "--dry-run")["target_version"] == previous
verify(root, current)
assert run(new, "update", "--rollback")["installed_version"] == previous
verify(root, legacy)
assert run(new, "update", "--offline", "--version", target, app="pinned")["pinned"]
verify(other, current)
assert run(new, "update", "--rollback", app="pinned")["pinned"]
verify(other, legacy)
for app, folder in (("local", root), ("pinned", other)):
    assert run(new, "uninstall", "--dry-run", app=app)["status"] == "preview"
    verify(folder, legacy)
    assert run(new, "uninstall", app=app)["status"] == "uninstalled"
    assert run(new, "uninstall", app=app)["status"] == "unchanged"
    assert run(new, app=app)["status"] == "not_installed"
    assert not any((folder / path).exists() for path in legacy["files"] | current["files"])
assert (root / "third-party/SKILL.md").read_text() == "user skill"
print(f"Skills {previous} -> {target} -> {previous}: offline legacy installs, current CLI migration, isolation and conflicts passed")
PY
  for app in local pinned; do (cd "$app" && snapshot) | cmp - "$app.before"; done
fi
sha256sum -c cli.sha256
"$hf" skills uninstall -g
"$hf" skills uninstall -g --agent claude
echo "Skills: fixed CLI, two catalogs, both scopes, two clients' directories, two independent applications and rollback verified"
