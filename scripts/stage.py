"""Assemble a legacy replay directory without duplicating sources in the repository."""
import argparse

import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

root = Path(__file__).resolve().parents[1]
stages = "r1 r2 r3 g0 g0b g0c g0d g0e g0f m1 m2 m3".split()

def restore(stage, output):
    dest = output / stage
    dest.mkdir(parents=True,exist_ok=False)
    current = stage.startswith("m")
    source = root / "src/archive" / (stage if current else "assessment/" + stage.upper())
    for base in (source, root / "docs" / stage, root / "plans" / stage):
        for path in sorted(base.rglob("*")):
            if not path.is_file() or "__pycache__" in path.parts:
                continue
            relative = path.relative_to(base)
            if current and len(relative.parts) == 1 and relative.name.startswith("Hyperf_Go_"):
                relative = Path("docs") / relative
            target = dest / relative
            if target.exists():
                raise ValueError(f"ambiguous stage path: {target}")
            target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(path, target)
    for manifest in ("SHA256SUMS", "MANIFEST.sha256"):
        if (dest / manifest).is_file():
            subprocess.run(["sha256sum", "-c", "--quiet", manifest], cwd=dest, check=True)
    print(stage, "assembled", flush=True)
    return dest

def main():
    ap=argparse.ArgumentParser(description=__doc__)
    ap.add_argument('stage', choices=stages + ['verify'])
    ap.add_argument('output', nargs='?', type=Path)
    args=ap.parse_args()
    if args.stage=="verify":
        with tempfile.TemporaryDirectory() as tmp:
            for name in stages:
                d=restore(name,Path(tmp))
                if name=="m3":
                    subprocess.run([sys.executable,"verify/recorded.py"], cwd=d,check=True)
        return
    if not args.output:
        ap.error("supply the parent directory for a new replay copy")
    if args.stage=="m3":
        restore("m2", args.output)
    print(restore(args.stage, args.output))

if __name__=="__main__":
    main()
