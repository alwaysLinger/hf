"""Re-run the isolated G0-C starter portability tests. All projects are temporary."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
from copy_app import FILES, OLD, copy_app

HERE = Path(__file__).resolve().parent
ENV = dict(os.environ, GOPROXY="off", GOSUMDB="off", GOWORK="off", GOTOOLCHAIN="local",
           GOFLAGS="-buildvcs=false -p=2 -mod=readonly", GOMAXPROCS="2", GOENV="off")
for k in ("HGC_DSN", "HGC_NS", "HGC_ADDR", "HGC_REDIS", "HGC_INTEGRATION", "HGC_LEGACY"):
    ENV.pop(k, None)
MODULES = ["example.net/pricing/inquiry", "corp.example.org/customer/contact/v2"]


def check(ok, note):
    if not ok:
        raise RuntimeError(note)


def digest(d):
    return {str(p.relative_to(d)): hashlib.sha256(p.read_bytes()).hexdigest()
            for p in sorted(d.rglob("*")) if p.is_file()}


def count_go(p):
    lines = p.read_text().splitlines()
    return sum(1 for s in lines if s.strip() and
               (not s.strip().startswith("//") or s.strip().startswith("//go:")))


def build_g0c(source, root):
    # Do not run the original CLI in the original directory.
    old = root / "source"
    files = list(FILES) + ["cmd/hgc/main.go", "scaffold/scaffold.go", "scaffold/routes.go"]
    files += sorted(str(p.relative_to(source)) for p in (source / "scaffold/templates").glob("*") if p.is_file())
    for rel in files:
        target = old / rel
        target.parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(source / rel, target)
    return old


def experiment(source, root, log):
    def run(cwd, *argv, fail=False):
        args = [str(x) for x in argv]
        p = subprocess.run(args, cwd=cwd, env=ENV, text=True, stdout=subprocess.PIPE,
                           stderr=subprocess.STDOUT, timeout=180)
        display = f"[{cwd.name}] $ " + " ".join(args) + f"\n{p.stdout}exit={p.returncode}\n"
        log.write(display.replace(str(root), "<tmp>"))
        log.flush()
        check((p.returncode != 0) == fail, display)
        return p.stdout

    def tests(cwd, new=False):
        report = run(cwd, "go", "test", "-count=1", "-v", "./...")
        leaves = report.count("--- PASS: TestBehavior/")
        actions = report.count("--- PASS: TestBehaviorSurface ")
        changed = report.count("--- PASS: TestRefusalBlocksRestore ")
        check((leaves, actions, changed) == (20, 1, int(new)), report)
        check("--- SKIP" not in report, report)
        return leaves + actions + changed

    old = build_g0c(source, root)
    version = run(root, "go", "version").strip()
    manifest = digest(old)
    summary = {"go": version, "source": manifest, "raw": {}, "standalone": []}
    hgc = root / "hgc"
    run(old, "go", "build", "-o", hgc, "./cmd/hgc")
    for mode in ("manual", "kit"):
        run(old, hgc, "new", mode, mode)
        run(old, "go", "build", "-o", root / "from-parent", "./" + mode)
        dest = root / ("external-" + mode)
        shutil.copytree(old / mode, dest)
        n = len(digest(dest))
        run(dest, "go", "mod", "init", "example.net/external/" + mode)
        rejected = run(dest, hgc, "new", "extra", mode, fail=True)
        check("run hgc from the example.org/hgc module root" in rejected and not (dest / "extra").exists(), rejected)
        missing = run(dest, "go", "build", "-o", root / "no-parent", ".", fail=True)
        check(all(("package " + OLD + "/" + pkg) in missing for pkg in ("engine", "domain")), missing)
        summary["raw"][mode] = {"generated_files": n, "inside_build": True, "outside_new": False,
                                "outside_build": False, "missing_packages": ["engine", "domain"]}
    shutil.rmtree(old)
    hgc.unlink()
    for i, module in enumerate(MODULES):
        dest = root / ("project-" + str(i))
        edits = copy_app(source, dest, module)
        before = digest(dest)
        check(len(before) == len(FILES) and set(before) == set(FILES.values()), before)
        run(dest, "go", "mod", "verify")
        run(dest, "go", "build", "-o", root / "leads", "./cmd/leads")
        run(dest, "go", "vet", "./...")
        build_info = run(dest, "go", "version", "-m", root / "leads")
        check(OLD not in build_info and module + "/cmd/leads" in build_info, build_info)
        linked = sorted(re.findall(r"^\s+dep\s+(\S+)\s+(\S+)", build_info, re.M))
        check({"github.com/go-sql-driver/mysql", "github.com/redis/go-redis/v9"} <= {s[0] for s in linked}, linked)
        count = tests(dest)
        check(digest(dest) == before, "toolchain altered the copied module")
        try:
            copy_app(source, dest, module)
        except FileExistsError:
            pass
        else:
            raise RuntimeError("unexpected overwrite")
        check(digest(dest) == before, "overwrite changed the copied module")
        a = dest / "cmd/leads"
        engine = dest / "engine"
        evidence = {
            "module": module, "files": len(before), "reference_edits": edits,
            "engine_go_lines": sum(count_go(p) for p in engine.glob("*.go")),
            "domain_go_lines": count_go(dest / "domain/domain.go"),
            "application_go_lines": sum(count_go(p) for p in a.glob("*.go") if not p.name.endswith("_test.go")),
            "schema_tables": re.findall(r"CREATE TABLE IF NOT EXISTS (\w+)", (engine / "schema.sql").read_text()),
            "engine_imports_domain": sorted(p.name for p in engine.glob("*.go") if module + "/domain" in p.read_text()),
            "linked_modules": linked, "original_tests": count,
            "source_after_build_unchanged": True, "existing_destination_refused": True,
        }
        # A requirement added after exporting the application must first fail, then pass with a one-line edit.
        extra = a / "change_test.go"
        extra.write_text((HERE / "change.go.txt").read_text().replace("MODULE/", module + "/"))
        red = run(dest, "go", "test", "-count=1", "-run", "^TestRefusalBlocksRestore$", "./cmd/leads", fail=True)
        check("expected restore conflict, got <nil>" in red and "--- FAIL: TestRefusalBlocksRestore" in red, red)
        rules = a / "rules.go"
        was = 'reason == "永久撤回"'
        check(rules.read_text().count(was) == 1, "unexpected restore rule")
        rules.write_text(rules.read_text().replace(was, was + ' || reason == "拒绝联系"'))
        run(dest, "go", "build", "-o", root / "updated", "./cmd/leads")
        evidence["updated_tests"] = tests(dest, True)
        changed = digest(dest)
        check({k for k in changed if before.get(k) != changed[k]} == {"cmd/leads/rules.go", "cmd/leads/change_test.go"}, "scope drift")
        evidence["updated_files"] = ["cmd/leads/rules.go", "cmd/leads/change_test.go"]
        # Remove the application entry point, storage and transport. Keep exactly the rule contract.
        discarded = ["go.sum", "cmd/leads/main.go"] + sorted(str(p.relative_to(dest)) for p in engine.iterdir())
        for path in discarded:
            (dest / path).unlink()
        engine.rmdir()
        (dest / "go.mod").write_text((dest / "go.mod").read_text().split("require (", 1)[0].rstrip() + "\n")
        renamed = []
        for p in sorted(a.glob("*.go")):
            check(p.read_text().startswith("package main\n"), str(p))
            p.write_text(p.read_text().replace("package main\n", "package rules\n", 1))
            renamed.append(str(p.relative_to(dest)))
        run(dest, "go", "build", "./...")
        evidence["rules_only_tests"] = tests(dest, True)
        loaded = run(dest, "go", "list", "-m", "all").strip()
        check(loaded == module, loaded)
        evidence["exit"] = {"deleted": discarded, "package_renames": renamed, "edited_manifest": "go.mod",
                            "remaining_files": len(digest(dest)), "remaining_external_modules": 0}
        summary["standalone"].append(evidence)
    return summary


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("g0c", type=Path)
    parser.add_argument("--out", type=Path, default=HERE)
    args = parser.parse_args()
    args.out.mkdir(exist_ok=True, parents=True)
    with tempfile.TemporaryDirectory(prefix="starter-") as tmp, (args.out / "probe.log").open("w") as f:
        summary = experiment(args.g0c.resolve(), Path(tmp).resolve(), f)
    (args.out / "summary.json").write_text(json.dumps(summary, indent=2, ensure_ascii=False) + "\n")
    print("Portability checks passed for two standalone copies and two expected rejection cases.")


if __name__ == "__main__":
    main()
