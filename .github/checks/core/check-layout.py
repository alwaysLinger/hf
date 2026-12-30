"""Check local navigation and retired paths, with no network, Git history or sibling checkout."""
import json
import re
import subprocess
from pathlib import Path
from urllib.parse import unquote, urlsplit

root = Path(__file__).resolve().parents[3]
errors = []
for name in ("docs", "plans", "scripts", "src"):
    if (root / name).exists() or (root / name).is_symlink():
        errors.append(f"{name}/ has moved out of the framework")

manual = "https://github.com/hyperf/hf-docs/blob/main/"
for page in [root / "README.md", root / "README.zh-TW.md", root / "README.en.md",
             root / "CHANGELOG.md", root / "AGENTS.md",
             root / "scaffold/AGENTS.md.tmpl", *root.glob(".github/checks/release/*.md")]:
    if page.is_symlink() or not page.is_file():
        errors.append(f"{page.relative_to(root)}: expected a regular file")
        continue
    content = page.read_text(encoding="utf-8")
    lines = content.splitlines()
    fence = None
    for i, line in enumerate(lines, 1):
        if fence:
            if line.strip() == fence:
                # Parse examples without running commands supplied by a PR.
                source = "\n".join(lines[start:i-1]) + "\n"
                if language in {"sh", "bash"}:
                    if subprocess.run(["bash", "-n"], input=source, text=True).returncode:
                        errors.append(f"{page.name}:{start}: invalid shell example")
                elif language == "json":
                    try:
                        json.loads(source)
                    except json.JSONDecodeError as exc:
                        errors.append(f"{page.name}:{start}: {exc}")
                fence = None
            continue
        if match := re.match(r"^\s*(~{3,}|`{3,})(.*)$", line):
            fence, language = match.groups()
            language = language.strip()
            start = i
            continue
        for link in re.findall(r"\]\(([^()\s]+)\)", re.sub(r"`[^`]*`", "", line)):
            url = urlsplit(link)
            if url.scheme or url.netloc or not url.path:
                continue
            target = (page.parent / unquote(url.path)).resolve()
            if not target.is_relative_to(root) or not target.exists():
                errors.append(f"{page.relative_to(root)}:{i}: {link}")
    if fence:
        errors.append(f"{page.name}:{start}: unclosed code block")
    if page.parent == root and manual not in content:
        errors.append(f"{page.name}: missing handbook link")

for p in root.rglob("*"):
    if p.relative_to(root).parts[0] in {"archive", ".git", ".github"} or not p.is_file():
        continue
    if re.fullmatch(r"skills/hf-assistant/(SKILL|references/(?:hf|example)-[a-z-]+)\.md",
                    p.relative_to(root).as_posix()):
        continue
    if (p.suffix == ".md" and p.parent != root) or any(x in {"evidence", "evidence-go127"} for x in p.parts):
        errors.append(f"Unexpected handbook or historical material: {p.relative_to(root)}")

# Validate literal entry points, including cross-suite calls.
for path in [root / "Makefile", *root.glob(".github/workflows/*.yml"),
             *root.glob(".github/checks/*/*.*"), *root.glob("**/*_test.go")]:
    if "archive" in path.parts or path.suffix not in {".yml", ".py", ".sh", ".go", ""}:
        continue
    for i, line in enumerate(path.read_text().splitlines(), 1):
        for entry in re.findall(r"\.github/checks/[\w./-]+\.(?:py|sh|php)\b", line):
            if not (root / entry).is_file():
                errors.append(f"{path.relative_to(root)}:{i}: missing {entry}")
if errors:
    raise SystemExit("\n".join(errors))
print("Local navigation, framework layout and script paths verified")
