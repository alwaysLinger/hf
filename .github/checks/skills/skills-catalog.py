"""Check HF skill routing, handbook topics and bundled content without a network."""

import argparse
import json
import re
from collections import Counter
from functools import lru_cache
from hashlib import sha256
from pathlib import Path

ROOT = Path(__file__).resolve().parents[3]
CATALOG = ROOT / "skills"
DATA = ROOT / "internal/skills/testdata"
NAME = "hf-assistant"
ENTRY = f"{NAME}/SKILL.md"
EXAMPLES = ("project", "http", "database", "queue", "testing")
HANDBOOK = "https://github.com/hyperf/hf-docs/blob/main/"


def require(condition, reason):
    if not condition:
        raise SystemExit(f"Skills catalog: {reason}")


def read(path):
    require(path.is_file() and not path.is_symlink(), f"missing or unsafe {path}")
    return path.read_text(encoding="utf-8")


def inventory(matrix, manual):
    commands = re.findall(r'^\s*\{"([^"]+)",', read(ROOT / "cmd/hf/list.go"), re.M)
    # Track the installer and its page separately from the commands routed to skill topics.
    additions = {"skills", "skills install", "skills update", "skills uninstall"}
    coverage = json.loads(read(DATA / "coverage.json"))
    status = coverage["components"]

    def values(key):
        return [value for item in matrix.values() for value in item[key]]

    mapped = values("commands")
    require(len(set(mapped)) == len(mapped) == 49 and
            set(mapped).isdisjoint(additions) and Counter(commands) == Counter(mapped + sorted(additions)),
            "CLI coverage")
    topics = set(values("topics"))
    require(len(topics) == 35 and sorted(topics) == coverage["topics"], "manual coverage")
    for topic in topics:
        require(re.fullmatch(r"[a-z-]+/[a-z-]+", topic), topic)
    if manual:
        pages = {p.relative_to(manual).with_suffix("").as_posix() for p in manual.glob("*/*.md")}
        diff = pages ^ (topics | {"quick-start/skills"})
        require(not diff, f"handbook topics differ: {sorted(diff)}")
        for topic in pages:
            read(manual / f"{topic}.md")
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


def reference(key):
    return CATALOG / NAME / "references" / (key + ".md")


def title(page):
    heading = read(page).split("\n", 1)[0]
    require(re.fullmatch(r"# [^\[\]#<>]+", heading), f"missing or unsafe title in {page.name}")
    return heading[2:]


def local_links(text, known, origin):
    for target in re.findall(r"\]\((.*?)\)", text):
        if not target.startswith(HANDBOOK):
            require(target in known, f"{origin}: missing or unsafe link {target}")


def render(matrix):
    template = read(DATA.parent / "SKILL.md.tmpl")
    groups = {}
    for name, item in matrix.items():
        link = f"[{name} · {title(reference(name))}](references/{name}.md)"
        groups.setdefault(item["group"], []).append(f"- {link}")
    topics = ["### " + group + "\n\n" + "\n".join(links) for group, links in groups.items()]
    examples = []
    for name in EXAMPLES:
        key = "example-" + name
        page = reference(key)
        require(re.search(r"^(?:~~~|```)(?:go|sh|bash)$", read(page), re.M), f"missing example in {key}")
        examples.append(f"- [{title(page)}](references/{key}.md)")
    for marker, blocks in (("{{topics}}", "\n\n".join(topics)), ("{{examples}}", "\n".join(examples))):
        require(template.count(marker) == 1, f"expected one {marker} marker")
        template = template.replace(marker, blocks)
    match = re.fullmatch(rf"---\nname: {NAME}\ndescription: ([^\n]+)\n---\n\n# (.+)", template, re.S)
    require(match, f"{NAME} front matter")
    description, body = match.groups()
    require(len(description) <= 1024 and not re.search(r": | #|[<>]", description), "description")
    require(all(term in description for term in ("github.com/hyperf/hf", "业务", "仅在", "PHP-only Hyperf")),
            "missing HF application scope or activation boundary")
    for term in ("AGENTS.md", "go.mod", "hf list --json", "勿手改生成物", "授权", "秘密", "最小复现"):
        require(term in body, f"missing safety instruction {term}")
    return template


def check(name, item, matrix, status, scenarios):
    def verify(condition, reason):
        require(condition, f"{name} {reason}")

    guide = read(reference(name))
    verify(re.search("[一-龥]", item["zh"]) and re.search("[A-Za-z]+ [A-Za-z]+", item["en"]), "languages")
    adjacent = re.findall(r"hf-[a-z-]+", item["exclude"])
    verify(len(adjacent) == 1 and adjacent[0] in matrix and adjacent[0] != name, "routing")
    other = adjacent[0]
    alternative = item["exclude"].replace(other, f"[{other}]({other}.md)")
    for prompt in (item["zh"], item["en"], alternative):
        verify(prompt and prompt in guide, f"missing prompt {prompt}")
    verify(item["negative"] == matrix[other]["zh"] and item["negative"] not in guide,
           "negative task must belong to the indicated alternative")
    topics = item["topics"] + (["quick-start/skills"] if name == "hf-cli" else [])
    links = [link for link in re.findall(r"\]\((.*?)\)", guide) if link.startswith(HANDBOOK)]
    verify(links == [f"{HANDBOOK}{topic}.md" for topic in topics], "handbook references")
    verify(guide.count("## 实施步骤\n") == guide.count("## 核验\n") == 1, "instructions and verification")
    for line in guide.splitlines():
        verify(line.count("`") % 2 == 0 and line.rstrip() == line, "format " + line)
    for command in item["commands"]:
        verify(re.search(r"`hf " + re.escape(command) + r"(?: |`)", guide), command)
    for component in item["components"]:
        verify(any(line.startswith("- " + status[component] + " · ") and f"`hyperf/{component}`" in line
                   for line in guide.splitlines()), component)
    for target in re.findall(r"go doc github.com/hyperf/hf/([a-zA-Z0-9/.-]+)", guide):
        pkg, *names = target.split(".")
        package = ROOT / pkg
        verify(package.is_dir(), f"unknown package {pkg}")
        verify(all(part in identifiers(package) for part in names), f"missing doc target {target}")
    for code in re.findall(r"`([^`\n]+)`", guide):
        for pkg, symbol in re.findall(r"\b([a-z]+)\.([A-Z]\w+)", code):
            package = ROOT / pkg
            if package.is_dir():
                verify(symbol in identifiers(package), f"missing identifier {pkg}.{symbol}")
    sections = re.split(r"^## 场景[一二] · ", guide, flags=re.M)
    verify(len(sections) == 3 and "## 场景一" in guide and "## 场景二" in guide, "two scenarios")
    for section in sections[1:]:
        fields = re.findall(r"^- (前置|操作|预期|失败与清理) (.+)$", section, re.M)
        verify([label for label, _ in fields] == ["前置", "操作", "预期", "失败与清理"], "steps")
        verify(all(len(value) >= 6 for _, value in fields), "incomplete steps")
        action = fields[1][1]
        verify("`" in action and action not in scenarios, "non-specific or repeated action")
        scenarios.add(action)


def manifest(paths, write, entry=None):
    version = read(CATALOG / "catalog.version").strip()
    require(re.fullmatch(r"(?:0|[1-9][0-9]*)(?:\.(?:0|[1-9][0-9]*)){2}", version), "version")
    files = {}
    for name in sorted(paths):
        content = entry.encode() if name == ENTRY and entry is not None else (CATALOG / name).read_bytes()
        files[name] = sha256(content).hexdigest()
    # Match skills.ManifestDigest, including the order of the two JSON fields.
    index = dict(version=version, files=files)
    index["digest"] = sha256(json.dumps(index, separators=(",", ":")).encode()).hexdigest()
    path = DATA / "manifest.json"
    expected = json.dumps(index, sort_keys=True, indent=2) + "\n"
    if write:
        require(not path.is_symlink(), "unsafe manifest.json")
        if path.exists() and read(path) != expected:
            previous = json.loads(read(path))
            require(tuple(map(int, version.split("."))) > tuple(map(int, previous["version"].split("."))),
                    "increase catalog.version before updating the manifest")
        if entry is not None:
            (CATALOG / ENTRY).write_text(entry, encoding="utf-8")
        path.write_text(expected, encoding="utf-8")
    if entry is not None:
        page = CATALOG / ENTRY
        require(page.is_file() and page.read_bytes() == entry.encode(),
                "generated SKILL.md differs, check sources and run --write")
    require(read(path) == expected, "manifest.json differs from bundled skills")
    print(f"Skills {version} ({len(files)} files): {index['digest']}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--manual", type=Path, help="also check a local hf-docs checkout")
    parser.add_argument("--write", action="store_true", help="regenerate the entry and manifest after a version bump")
    args = parser.parse_args()
    matrix = json.loads(read(DATA / "routing.json"))
    groups = Counter(item["group"] for item in matrix.values())
    require(len(groups) == 8 and set(groups.values()) == {6}, "expected 8 groups of 6")
    for language in ("zh", "en"):
        require(len({item[language] for item in matrix.values()}) == 48, f"duplicate {language} prompt")
    status = inventory(matrix, args.manual)
    require(CATALOG.is_dir() and not CATALOG.is_symlink(), "missing skills directory")
    require(all(re.fullmatch("hf-[a-z-]+", k) for k in matrix), "invalid topic name")
    refs = {f"{k}.md" for k in matrix} | {f"example-{k}.md" for k in EXAMPLES}
    paths = {f"{NAME}/references/{name}" for name in refs}
    actual = set()
    for path in CATALOG.rglob("*"):
        require(not path.is_symlink(), f"symlink in catalog: {path}")
        if path.is_file() and path.relative_to(CATALOG).as_posix() in {"catalog.version", "embed.go"}:
            continue
        if not path.is_dir():
            actual.add(path.relative_to(CATALOG).as_posix())
    require(actual - {ENTRY} == paths, f"unknown or missing files: {(actual - {ENTRY}) ^ paths}")
    for path in sorted(paths):
        local_links(read(CATALOG / path), refs, path)
    entry = render(matrix)
    local_links(entry, {"references/" + name for name in refs}, ENTRY)
    scenarios = set()
    for name, item in matrix.items():
        check(name, item, matrix, status, scenarios)
    manifest(paths | {ENTRY}, args.write, entry)
    command_count = sum(len(item["commands"]) for item in matrix.values())
    print(f"{NAME}: {len(entry.encode())} entry bytes, {len(matrix)} topics, "
          f"{len(scenarios)} scenarios, {len(EXAMPLES)} examples, {command_count} commands, 35 manual topics, "
          f"{len(status)} components. Static coverage only.")


if __name__ == "__main__":
    main()
