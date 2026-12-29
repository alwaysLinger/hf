"""Verify navigation, artifact paths, and the generated M4 explorer without network access."""
import csv
import json
import re
import runpy
from pathlib import Path
from urllib.parse import unquote, urlsplit

root = Path(__file__).resolve().parents[1]
errors = []
docs = root / "docs"
plans = root / "plans"
handbook = docs / "README.md"
topics = {handbook}
for page in [root/"README.md", root/"CHANGELOG.md", root/"AGENTS.md", *docs.rglob("*.md"), *plans.rglob("*.md")]:
    if page.is_relative_to(docs) and re.fullmatch(r"(?:m[0-9]+(?:-[a-z])?|r[0-9]+|g0[a-z]?|plan|history)", page.relative_to(docs).parts[0]):
        errors.append(f"Move stage material into plans: {page.relative_to(root)}")
    fenced = False
    for i, line in enumerate(page.read_text(encoding="utf-8").splitlines(),1):
        if line.lstrip().startswith(("~~~", "```")):
            fenced = not fenced
            continue
        if fenced:
            continue
        for link in re.findall(r"\]\(([^()\s]+)\)",re.sub(r"`[^`]*`","",line)):
            url = urlsplit(link)
            if url.scheme or url.netloc or not url.path:
                continue
            target = (page.parent / unquote(url.path)).resolve()
            if page == handbook and target.is_relative_to(docs):
                topics.add(target)
            if not target.is_relative_to(root) or not target.exists():
                errors.append(f"{page.relative_to(root)}:{i}: {link}")

for page in docs.rglob("*.md"):
    if page not in topics:
        errors.append(f"Add a handbook entry for {page.relative_to(root)}")

for p in (root/"src").rglob("*"):
    if "archive" in p.parts or not p.is_file():
        continue
    # These two Markdown assets per skill are installed by the CLI. The
    # catalog check verifies their exact names, contents and references.
    if re.fullmatch(r"src/internal/skills/catalog/hf-[a-z0-9-]+/(SKILL|references/checks)\.md",
                    p.relative_to(root).as_posix()):
        continue
    if p.suffix == ".md" or any(x in {"evidence", "evidence-go127"} for x in p.parts):
        errors.append(f"Move {p.relative_to(root)} into docs or plans")
for p in plans.rglob("*"):
    if p.suffix in (".go",".php",".py",".sh"):
        errors.append(f"Unexpected source file {p.relative_to(root)}")

view = runpy.run_path(str(root / "scripts/build-view.py"))
data = view["read_data"]()
payload = json.dumps(data,ensure_ascii=False,separators=(",",":"),allow_nan=False).replace("<",r"\u003c")
if view["PAGE"].replace("__M4_DATA__",payload) != view["OUTPUT"].read_text(encoding="utf-8"):
    errors.append("Stale M4 view. Run python3 scripts/build-view.py")
with view["MATRIX"].open(encoding="utf-8-sig") as f:
    rows = [row for row in csv.DictReader(f) if row["阶段"]=="M4"]
    if len(rows) != 10:
        errors.append("Expected 10 M4 components")
    for row in rows:
        p = root / row["M4 复测与证据"]
        if not p.is_file() or not p.resolve().is_relative_to(plans / "m4"):
            errors.append(str(p))
if errors:
    raise SystemExit("\n".join(errors))
print("Local documentation links, M4 evidence paths and generated view match")
