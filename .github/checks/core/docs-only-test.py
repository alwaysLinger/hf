"""Check the root documentation allowlist against real push and PR diffs."""
import os
from pathlib import Path
import subprocess
import tempfile

script = Path(__file__).resolve().with_name("docs-only.py")
env = {k: v for k, v in os.environ.items() if not k.startswith("GIT_")}
env.update(GIT_CONFIG_GLOBAL=os.devnull, GIT_CONFIG_NOSYSTEM="1")

with tempfile.TemporaryDirectory() as tmp:
    root = Path(tmp)

    def git(*args):
        return subprocess.check_output(["git", *args], cwd=tmp, env=env, text=True).strip()

    def commit(name):
        git("add", "-A")
        git("commit", "-qm", name)
        return git("rev-parse", "HEAD")

    def expect(base, result):
        args = ["python3", "-B", script]
        if base is not None:
            args.append(base)
        actual = subprocess.check_output(args, cwd=tmp, env=env, text=True, stderr=subprocess.PIPE).strip()
        if actual != result:
            change = git("log", "-1", "--format=%s")
            raise SystemExit(f"{change} from {base!r} expected {result}, got {actual!r}")

    git("init", "-q", "-b", "main")
    git("config", "user.name", "HF")
    git("config", "user.email", "hf@example.org")
    code = root / "app.go"
    code.write_text("package app")
    base = commit("start")
    git("checkout", "-qb", "docs")
    readme = root / "README.md"
    readme.write_text("guide")
    commit("add guide")
    for name in ("README.zh-TW.md", "README.en.md", "AGENTS.md", "CHANGELOG.md"):
        (root / name).write_text(name)
    docs = commit("add translations and project notes")
    expect(base, "true")
    expect(docs, "false")
    for invalid in (None, "", "invalid", "0" * 40, "f" * 40):
        expect(invalid, "false")

    # The PR adds only docs, but the first parent also changed code since base.
    git("checkout", "-q", "main")
    code.write_text("package app\nconst Version = 1")
    main = commit("update app")
    git("merge", "-q", "--no-ff", "-m", "merge docs", "docs")
    expect(main, "true")
    expect(base, "false")

    merge = git("rev-parse", "HEAD")
    readme.write_text("revised guide")
    previous = commit("edit guide")
    expect(merge, "true")
    expect(base, "false")
    for name in ("skills/hf-assistant/SKILL.md", "scaffold/AGENTS.md.tmpl",
                 "docs/README.md", "README.fr.md", ".github/workflows/ci.yml"):
        path = root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text("input")
        added = commit("add " + name)
        expect(previous, "false")
        previous = added

    code.write_text("package app\nconst Version = 2")
    readme.write_text("updated guide")
    mixed = commit("edit app and guide")
    expect(previous, "false")
    code.unlink()
    removed = commit("delete app")
    expect(mixed, "false")
    moved = root / "guide.md"
    readme.rename(moved)
    renamed = commit("move out of allowlist")
    expect(removed, "false")
    moved.rename(readme)
    restored = commit("move into allowlist")
    expect(renamed, "false")
    readme.unlink()
    deleted = commit("delete guide")
    expect(restored, "true")
    expect(mixed, "false")
    readme.symlink_to("AGENTS.md")
    commit("link guide")
    expect(deleted, "false")
