#!/usr/bin/env python3
"""Isolated goctl regeneration probe. Requires Python 3.9+ and Go on PATH."""
import difflib
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile

HERE = Path(__file__).resolve().parent
MODULE = "github.com/zeromicro/go-zero/tools/goctl"
VERSION = "v1.11.0"
SPEC = [(HERE / f"v{n}.api").read_bytes() for n in [1, 2]]


def check(ok, message):
    if not ok:
        raise RuntimeError(message)


def code(data):
    check(b"/*" not in data, "unexpected block comment")
    return [s for s in data.splitlines() if s.strip() and not s.lstrip().startswith(b"//")]


def delta(old, new):
    a, b = code(old), code(new)
    same = sum(k for _, _, k in difflib.SequenceMatcher(None, a, b, autojunk=False).get_matching_blocks())
    return dict(v1=len(a), v2=len(b), added=len(b)-same, deleted=len(a)-same)


def snap(folder):
    return {p.relative_to(folder).as_posix(): p.read_bytes()
            for p in sorted(folder.rglob("*")) if p.is_file()}


def sha(data):
    return hashlib.sha256(data).hexdigest()


def probe(tmp):
    binary = os.environ.get("GOCTL")
    if not binary:
        subprocess.run(["go", "install", MODULE+"@"+VERSION], check=True,
                       env=dict(os.environ, GOBIN=str(tmp/"bin")))
        binary = tmp/"bin/goctl"
    binary = Path(binary).resolve()
    info = subprocess.check_output(["go", "version", "-m", binary], text=True)
    mod = next(line.split() for line in info.splitlines() if line.startswith("\tmod\t"))
    release = "v0.0.0-20261116143846-3628771af631"
    check(mod[1] == MODULE and mod[2] in [VERSION, release], "unexpected goctl module")
    version = subprocess.check_output([binary, "--version"], text=True).strip()
    check(version.split()[2] == VERSION[1:], version)
    home = tmp/"home"
    home.mkdir()
    env = dict(os.environ, HOME=str(home), TMPDIR=str(tmp), GOWORK="")
    work = subprocess.check_output(["go", "env", "GOWORK"], cwd=tmp, env=env, text=True)
    check(not work.strip(), "choose a temporary directory outside any Go workspace")
    expected = [("/v1/leads", "SubmitHandler"), ("/v1/leads/retry", "RetryHandler")]

    def generate(folder, version):
        spec = folder/"leads.api"
        spec.write_bytes(SPEC[version-1])
        cmd = [binary, "api", "go", "--api", spec.name, "--dir", ".", "--style", "gozero"]
        for i in range(2):
            p = subprocess.run(cmd, cwd=folder, env=env, text=True, stdout=subprocess.PIPE)
            check(p.returncode == 0, p.stdout)
            state = snap(folder)
            if i == 0:
                first = state
            check(state == first, f"changed on rerun in {folder.name} v{version}")
        routes = state["internal/handler/routes.go"].decode()
        found = re.findall(r'Method:\s*http.MethodPost,\s*Path:\s*"([^"]+)",\s*Handler:\s*(\w+)\(', routes)
        check(found == expected[:version] and routes.count("Method:") == version, routes)
        return state

    clean, edited = tmp/"clean", tmp/"edited"
    clean.mkdir()
    (clean/"go.mod").write_text("module g0b.local/leads\n\ngo 1.25.0\n")
    v1 = generate(clean, 1)
    shutil.copytree(clean, edited)
    logic = "internal/logic/submitlogic.go"
    changed = v1[logic].replace(b"\treturn\n", b"\treturn &types.Result{ID: req.ID}, nil\n")
    check(changed != v1[logic], "edit did not apply")
    (edited/logic).write_bytes(changed)
    v2 = generate(clean, 2)
    preserved = generate(edited, 2)
    check(preserved == {**v2, logic: changed}, "unexpected differences after user edit")
    go = {f: delta(v1.get(f, b""), v2.get(f, b""))
          for f in sorted(set(v1) | set(v2)) if f.endswith(".go")}
    return {
        "goctl": version, "binary_sha256": sha(binary.read_bytes()),
        "module": mod[1:], "goctl_built_with": info.splitlines()[0].split()[-1],
        "go_on_path": subprocess.check_output(["go", "version"], text=True).strip(),
        "api_sha256": [sha(s) for s in SPEC],
        "api": delta(*SPEC), "generated_go": {k: sum(d[k] for d in go.values())
                                                for k in ("v1", "v2", "added", "deleted")},
        "go_files": go, "routes_checked": expected,
        "rerun_identical": ["v1", "v2", "edited_v2"],
        "edited_submitlogic_sha256": {"before_v2": sha(changed), "after_v2": sha(preserved[logic])},
        "manifest_sha256": {label: {f: sha(data) for f, data in snap.items()}
                            for label, snap in [("v1", v1), ("v2", v2)]}
    }


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="goctl-probe-") as tmpdir:
        print(json.dumps(probe(Path(tmpdir)), indent=2))
