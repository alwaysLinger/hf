"""Offline content checks for the initial HF skill library. No installer or LLM needed."""

import csv
import json
import re
from collections import Counter
from functools import lru_cache
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
CATALOG = ROOT / "src/internal/skills/catalog"
MAP = ROOT / "scripts/m52-catalog.json"


def require(condition, reason):
    if not condition:
        raise SystemExit(f"M52 catalog: {reason}")


def read(path):
    require(path.is_file() and not path.is_symlink(), f"missing or unsafe {path.relative_to(ROOT)}")
    return path.read_text(encoding="utf-8")


def inventory(matrix):
    commands = re.findall(r'^\s*\{"([^"]+)",', read(ROOT / "src/cmd/hf/list.go"), re.M)
    # The installer and its page are additions to the original 48 commands / 35 manual topics.
    additions = {"skills", "skills install", "skills update", "skills uninstall"}
    prior = ROOT / "plans/m50/Hyperf_Go_M50_108组件迁移进度.csv"
    with prior.open(encoding="utf-8-sig", newline="") as stream:
        status = {row["Composer 包"].split("/")[1]: row["M50 判定"] for row in csv.DictReader(stream)}

    def values(key):
        return [value for item in matrix.values() for value in item[key]]

    mapped = values("commands")
    require(len(set(mapped)) == len(mapped) == 48 and set(mapped) == set(commands) - additions, "CLI coverage")
    topics = set(values("topics"))
    docs = ROOT / "docs"
    pages = {path.relative_to(docs).with_suffix("").as_posix() for path in docs.glob("*/*.md")}
    require(len(topics) == 35 and topics == pages - {"quick-start/skills"}, "manual coverage")
    for topic in topics:
        require(re.fullmatch(r"[a-z-]+/[a-z-]+", topic), topic)
        read(ROOT / f"docs/{topic}.md")
    require(Counter(values("components")) == Counter(status.keys()) and len(status) == 108,
            "component coverage")
    return status


@lru_cache(maxsize=None)
def identifiers(package):
    # Lexical cross-check only. It does not infer method sets or run any Go.
    words = set()
    for source in package.glob("*.go"):
        if not source.name.endswith("_test.go"):
            words.update(re.findall(r"\b[A-Z]\w*", read(source)))
    return words


def check(name, item, matrix, status, scenarios):
    def verify(condition, reason):
        require(condition, f"{name} {reason}")

    directory = CATALOG / name
    verify(re.fullmatch("hf-[a-z-]+", name), "name")
    verify(not directory.is_symlink() and not (directory / "references").is_symlink(), "symlink")
    guide = read(directory / "SKILL.md")
    cases = read(directory / "references/checks.md")
    match = re.fullmatch(r"---\nname: " + name + r"\ndescription: ([^\n]+)\n---\n\n# (.+)", guide, re.S)
    verify(match, "front matter")
    description, body = match.groups()
    verify(len(description) <= 1024 and not re.search(r": | #|[<>]", description), "description")
    verify(re.search("[一-龥]", item["zh"]) and re.search("[A-Za-z]+ [A-Za-z]+", item["en"]), "languages")
    for field in ("zh", "en", "exclude"):
        verify(item[field] and item[field] in description, f"missing prompt {field}")
    adjacent = re.findall(r"hf-[a-z-]+", item["exclude"])
    verify(len(adjacent) == 1 and adjacent[0] in matrix and adjacent[0] != name, "routing")
    verify(item["negative"] == matrix[adjacent[0]]["zh"] and item["negative"] not in description,
           "negative task must belong to the indicated alternative")
    verify(description.startswith("仅适用于 Go 框架 HF。"), "missing HF boundary")
    verify(re.findall(r"\]\((.*?)\)", guide + cases) == ["references/checks.md"], "references")
    verify(180 <= len(body) <= 3000, "guide length")
    for term in ("AGENTS.md", "go.mod", "hf list --json", "勿手改生成物", "授权", "秘密", "最小复现"):
        verify(term in body, f"missing safety instruction {term}")
    for line in (guide + cases).splitlines():
        verify(line.count("`") % 2 == 0 and line.rstrip() == line, "format " + line)
    for command in item["commands"]:
        verify(re.search(r"`hf " + re.escape(command) + r"(?: |`)", guide + cases), command)
    for component in item["components"]:
        verify(any(line.startswith("- " + status[component] + " · ") and f"`hyperf/{component}`" in line
                   for line in cases.splitlines()), component)
    for target in re.findall(r"go doc github.com/hyperf/hf/src/([a-zA-Z0-9/.-]+)", guide + cases):
        pkg, *names = target.split(".")
        package = ROOT / "src" / pkg
        verify(package.is_dir(), f"unknown package {pkg}")
        verify(all(part in identifiers(package) for part in names), f"missing doc target {target}")
    for code in re.findall(r"`([^`\n]+)`", guide + cases):
        for pkg, symbol in re.findall(r"\b([a-z]+)\.([A-Z]\w+)", code):
            package = ROOT / "src" / pkg
            if package.is_dir():
                verify(symbol in identifiers(package), f"missing identifier {pkg}.{symbol}")
    sections = re.split(r"^## 场景[一二] · ", cases, flags=re.M)
    verify(len(sections) == 3 and "## 场景一" in cases and "## 场景二" in cases, "two scenarios")
    for section in sections[1:]:
        fields = re.findall(r"^- (前置|操作|预期|失败与清理) (.+)$", section, re.M)
        verify([label for label, _ in fields] == ["前置", "操作", "预期", "失败与清理"], "steps")
        verify(all(len(value) >= 6 for _, value in fields), "incomplete steps")
        action = fields[1][1]
        verify("`" in action and action not in scenarios, "non-specific or repeated action")
        scenarios.add(action)


def main():
    matrix = json.loads(read(MAP))
    groups = Counter(item["group"] for item in matrix.values())
    require(len(groups) == 8 and set(groups.values()) == {6}, "expected 8 groups of 6")
    for language in ("zh", "en"):
        require(len({item[language] for item in matrix.values()}) == 48, f"duplicate {language} prompt")
    status = inventory(matrix)
    require(CATALOG.is_dir() and not CATALOG.is_symlink(), "missing src/internal/skills/catalog")
    require({d.name for d in CATALOG.iterdir() if d.is_dir()} == set(matrix), "skill directories")
    files = {path.relative_to(CATALOG).as_posix() for path in CATALOG.rglob("*") if not path.is_dir()}
    require(files == {f"{key}/{file}" for key in matrix for file in ("SKILL.md", "references/checks.md")},
            "unexpected or missing skill file")
    scenarios = set()
    for name, item in matrix.items():
        check(name, item, matrix, status, scenarios)
    print(f"M52 static coverage: {len(matrix)} skills, {len(scenarios)} scenarios, "
          f"48 commands, 35 topics, {len(status)} components. No live scenarios or model selection tested.")


if __name__ == "__main__":
    main()
