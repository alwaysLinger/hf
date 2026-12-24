"""Inventory selected module metadata without importing code or fetching modules."""
import argparse
import csv
import hashlib
import io
import os
from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parents[1]
OUTPUT = ROOT / "plans/m17/dependencies.csv"
ENV = dict(os.environ, GOWORK="off", GOTOOLCHAIN="local", GOFLAGS="", GOPROXY="off", GONOPROXY="none",
           GOOS="linux", GOARCH="amd64", GOAMD64="v1", CGO_ENABLED="0")
TEMPLATE = ("{{if and .Module (not .Module.Main)}}{{.Module.Path}}\t{{.Module.Version}}\t"
            "{{.Module.Sum}}\t{{.Module.Dir}}\t{{.Dir}}\t{{if .Module.Replace}}replace{{end}}{{end}}")
LICENSES = ("LICENSE", "LICENCE", "COPYING", "UNLICENSE")
NAMES = LICENSES + ("PATENTS", "NOTICE", "COPYRIGHT")


def go(*args):
    result = subprocess.run(["go", *args], cwd=ROOT, env=ENV, text=True, capture_output=True)
    if result.returncode:
        raise SystemExit(f"go {args[0]} failed. Check the selected Go toolchain, "
                         "dependency cache and go.sum before retrying.")
    return result.stdout.splitlines()


def modules(target):
    groups = {}
    for line in go("list", "-deps", "-mod=readonly", "-buildvcs=false", "-f", TEMPLATE, target):
        name, version, digest, directory, package, replacement = line.split("\t")
        if replacement or not all((name, version, digest, directory, package)):
            raise SystemExit(f"{name}: expected a versioned, checksummed module without replace")
        groups.setdefault((name, version, digest), (Path(directory), set()))[1].add(Path(package))
    return groups


def files(root, packages):
    # Keep nested third-party notices only along imported package paths.
    seen = set()
    for path in packages:
        if not path.is_relative_to(root):
            raise SystemExit("Unexpected package outside its module directory")
        while path.is_relative_to(root) and path not in seen:
            seen.add(path)
            for file in path.iterdir():
                if file.name.upper().startswith(NAMES) and file.is_file() and not file.is_symlink():
                    yield file
            path = path.parent


def markers(path, data):
    # Textual markers are review aids, not a determination of applicable terms.
    if not path.name.upper().startswith(LICENSES):
        return path.stem.upper()
    labels = []
    lower = data.lower()
    for term, label in ((b"mozilla public license version 2.0", "MPL 2.0"),
                        (b"apache license", "Apache"),
                        (b"permission is hereby granted, free of charge", "MIT-style"),
                        (b"redistribution and use in source and binary forms", "BSD-style")):
        if term in lower:
            labels.append(label)
    return " + ".join(labels) or "review"


def check_binary(binary, expected):
    deps, executable = set(), ""
    for line in go("version", "-m", str(binary.resolve())):
        parts = line.split()
        if parts[:1] == ["path"] and len(parts) == 2:
            executable = parts[1]
        if parts[:1] == ["dep"]:
            deps.add(tuple(parts[1:]))
        if parts[:1] == ["=>"]:
            raise SystemExit("Unexpected dependency replacement in the hf binary")
    if executable != "github.com/huangdijia/hyperf-go/src/cmd/hf" or deps != set(expected):
        raise SystemExit("Unexpected hf binary or module build info differs from the inventory")


def inventory():
    source, cli = modules("./src/..."), modules("./src/cmd/hf")
    if not cli or not cli.keys() <= source.keys():
        raise SystemExit("Incomplete CLI or framework dependency graph")
    buf = io.StringIO()
    writer = csv.writer(buf, lineterminator="\n")
    writer.writerow(["Module", "Version", "GoSum", "Packages", "HF", "File", "SHA256", "TextMarkers"])
    count = 0
    for key, (root, packages) in sorted(source.items()):
        documents = sorted(files(root, packages))
        if not any(file.name.upper().startswith(LICENSES) for file in documents):
            raise SystemExit(f"{key[0]}: missing license file, review manually")
        for file in documents:
            raw = file.read_bytes()
            writer.writerow([*key, len(packages), "yes" if key in cli else "no",
                             file.relative_to(root).as_posix(), hashlib.sha256(raw).hexdigest(),
                             markers(file, raw)])
            count += 1
    return buf.getvalue().encode("utf-8"), len(source), count, cli


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true", help="compare without rewriting")
    parser.add_argument("--hf", type=Path, help="also inspect the build info of this hf executable")
    args = parser.parse_args()
    data, modules_count, files_count, cli = inventory()
    if args.hf:
        check_binary(args.hf, cli)
        print("hf build info matches the CLI dependency list")
    if args.check:
        if not OUTPUT.is_file() or OUTPUT.read_bytes() != data:
            raise SystemExit("Dependency inventory changed. Review modules and license files, then regenerate.")
    else:
        OUTPUT.write_bytes(data)
    print(f"Inventory: external modules={modules_count}, hf modules={len(cli)}, license and notice files={files_count}")


if __name__ == "__main__":
    main()
