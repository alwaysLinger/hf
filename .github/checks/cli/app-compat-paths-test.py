"""Check both ends of a change, including moves out of the runtime."""
import os
from pathlib import Path
import subprocess
import tempfile

script = Path(__file__).resolve().with_name("app-compat-paths.sh")
# Do not inherit an index, worktree or Git hooks from the caller.
env = {k: v for k, v in os.environ.items() if not k.startswith("GIT_")}
env.update(GIT_CONFIG_GLOBAL=os.devnull, GIT_CONFIG_NOSYSTEM="1")

with tempfile.TemporaryDirectory() as tmp:
    def git(*args):
        return subprocess.check_output(["git", *args], cwd=tmp, env=env, text=True).strip()

    def expect(base, result):
        actual = subprocess.check_output(["bash", script, base], cwd=tmp, env=env, text=True).strip()
        if actual != result:
            raise SystemExit(f"expected {result}, got {actual}")

    def commit(name):
        git("add", "-A")
        git("-c", "user.name=HF", "-c", "user.email=hf@example.org", "commit", "-qm", name)
        return git("rev-parse", "HEAD")

    git("init", "-q")
    root = Path(tmp)
    (root / "README.md").write_text("guide")
    base = commit("start")
    expect("0" * 40, "true")
    expect("f" * 40, "true")
    for name in ("README.md", "labs/db/test.go", ".github/checks/history/replay-history.py"):
        path = root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text("revised guide")
    docs = commit("documentation")
    expect(base, "false")
    for name in ("archive/reference.go", "php/runtime/setup.sh", "snowflake/testdata/cases.json",
                 "cmd/hf/request.go.tmpl", "web/optional.go", "hftest/fake/publisher.go",
                 "templates/go.mod.tmpl", "scaffold/AGENTS.md.tmpl", "runtime.mod",
                 ".github/checks/cli/check-app-compat.sh", ".github/workflows/ci.yml"):
        path = root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text("input")
        added = commit("add " + name)
        expect(docs, "true")
        path.replace(root / "README.md")
        docs = commit("move " + name)
        expect(added, "true")
    expect(base, "false")
