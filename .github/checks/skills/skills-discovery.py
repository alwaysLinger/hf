"""Optional local Codex discovery check. No model requests or existing user profile."""
import argparse
import json
import os
from pathlib import Path
import select
import shutil
import subprocess
import tempfile
import time


def query(app, env):
    args = ["codex", "app-server", "--listen", "stdio://", "-c", "analytics.enabled=false",
            "-c", "check_for_update_on_startup=false"]
    with subprocess.Popen(args, cwd=app, env=env, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                          stderr=subprocess.DEVNULL, bufsize=0) as proc:
        def request(method, params, number=None):
            body = dict(method=method, params=params)
            if number is not None:
                body["id"] = number
            proc.stdin.write(json.dumps(body).encode()+b"\n")
            if number is None:
                return
            end = time.monotonic()+20
            while select.select([proc.stdout], [], [], max(0, end-time.monotonic()))[0]:
                raw = proc.stdout.readline(4 << 20)
                if not raw:
                    break
                msg = json.loads(raw)
                if msg.get("id") == number:
                    if "error" in msg:
                        raise RuntimeError(msg["error"])
                    return msg["result"]
            raise RuntimeError("missing Codex response for "+method)

        try:
            request("initialize", {"clientInfo": {"name": "hf_skills_test", "version": "1.0.0"},
                                   "capabilities": {"experimentalApi": True}}, 1)
            request("initialized", {})
            result = request("skills/list", {"cwds": [str(app)], "forceReload": True}, 2)
            entry, = result["data"]
            if entry["errors"]:
                raise RuntimeError(entry["errors"])
            found = {}
            for item in entry["skills"]:
                name = item["name"]
                if not name.startswith("hf-") or not item.get("enabled", True):
                    continue
                if name in found:
                    raise RuntimeError("duplicate skill "+name)
                found[name] = (Path(item["path"]), item["description"])
            return found
        finally:
            proc.stdin.close()
            try:
                proc.wait(timeout=3)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("hf", type=Path)
    args = parser.parse_args()
    hf = args.hf.resolve(strict=True)
    if not shutil.which("codex"):
        parser.error("this optional check requires the Codex CLI")
    root = Path(__file__).resolve().parents[3]
    names = json.loads((root/"internal/skills/testdata/routing.json").read_text())
    catalog = root/"internal/skills/catalog"
    expected = {k: (catalog/k/"SKILL.md").read_text().splitlines()[2].removeprefix("description: ")
                for k in names}
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp).resolve()
        home, app = root/"home", root/"app"
        (home/".codex").mkdir(parents=True)
        app.mkdir()
        env = dict(PATH=os.environ["PATH"], HOME=str(home), CODEX_HOME=str(home/".codex"),
                   XDG_CACHE_HOME=str(home/".cache"), HTTP_PROXY="http://127.0.0.1:1",
                   HTTPS_PROXY="http://127.0.0.1:1", NO_PROXY="localhost,127.0.0.1")
        subprocess.run(["codex", "--version"], env=env, cwd=app, check=True)
        subprocess.run(["git", "init", "-q"], env=env, cwd=app, check=True)
        (app/"go.mod").write_text("module example.org/demo\n\nrequire github.com/hyperf/hf v1.0.0\n")
        for name, location, flags in (("project", app, []), ("user", home, ["-g"])):
            subprocess.run([hf, "skills", "install", "--offline", *flags], env=env, cwd=app, check=True)
            found = query(app, env)
            want = {k: (location/".agents/skills"/k/"SKILL.md", v) for k, v in expected.items()}
            if found != want:
                diff = [k for k in want.keys() | found.keys() if found.get(k) != want.get(k)]
                raise RuntimeError(f"{name}: wrong names, paths or descriptions: {sorted(diff)}")
            subprocess.run([hf, "skills", "uninstall", *flags], env=env, cwd=app, check=True)
            if query(app, env):
                raise RuntimeError("removed skills still discovered")
            print(name, len(found), "skills discovered by path and full description, then removed")


if __name__ == "__main__":
    main()
