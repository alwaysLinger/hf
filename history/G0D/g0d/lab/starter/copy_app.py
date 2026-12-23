"""Extract the fixed G0-C manual example as a standalone Go application."""
from pathlib import Path
import argparse
import re
from typing import Dict

OLD = "example.org/hgc"
APP = ("main.go", "routes.go", "rules.go", "behavior_test.go", "surface_test.go")
ENGINE = ("http.go", "queue.go", "run.go", "store.go", "schema.sql")
FILES = {"go.mod": "go.mod", "go.sum": "go.sum", "domain/domain.go": "domain/domain.go"}
FILES.update({"engine/" + name: "engine/" + name for name in ENGINE})
FILES.update({"app/manual/" + name: "cmd/leads/" + name for name in APP})


def copy_app(source: Path, output: Path, module: str) -> Dict[str, int]:
    if (not re.fullmatch(r"[a-z0-9]+(?:[.-][a-z0-9]+)+(?:/[A-Za-z0-9][A-Za-z0-9_-]*)+", module)
            or OLD in module):
        raise ValueError("Use a new module such as example.net/team/inquiries")
    if output.resolve().is_relative_to(source.resolve()):
        raise ValueError("The target must be outside the source tree")
    rendered = {}
    edits = {}
    for src, dst in FILES.items():
        text = (source / src).read_text(encoding="utf-8")
        if dst == "go.mod":
            if not text.startswith("module " + OLD + "\n") or re.search(r"(?m)^replace\b", text):
                raise ValueError("Expected unmodified G0-C go.mod")
            new = text.replace("module " + OLD + "\n", "module " + module + "\n", 1)
        elif dst.endswith(".go"):
            new = text.replace('"' + OLD + '/', '"' + module + '/')
        else:
            new = text
        if OLD in new:
            raise ValueError("Unexpected source reference in " + src)
        if new != text:
            edits[dst] = text.count(OLD)
        rendered[dst] = new
    # Never merge with or replace an existing project.
    output.mkdir()
    for name, contents in rendered.items():
        path = output / name
        path.parent.mkdir(exist_ok=True, parents=True)
        with path.open("x", encoding="utf-8") as f:
            f.write(contents)
    return edits


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("g0c", type=Path)
    parser.add_argument("module")
    parser.add_argument("destination", type=Path)
    args = parser.parse_args()
    changed = copy_app(args.g0c, args.destination, args.module)
    print(f"Exported {len(FILES)} files. Rewrote {sum(changed.values())} references in {len(changed)} files.")
