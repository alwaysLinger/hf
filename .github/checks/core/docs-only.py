"""Only ordinary root documentation can skip the framework regression jobs."""
import os
import re
import subprocess
import sys


# Skills and scaffold Markdown can be part of the shipped runtime.
DOCS = {b"README.md", b"README.en.md", b"README.zh-TW.md", b"AGENTS.md", b"CHANGELOG.md"}


def docs_only(base):
    if not re.fullmatch("[0-9a-f]{40}", base) or base == "0" * 40:
        return False
    # Compare the complete push or PR merge tree. Moves must report both names.
    diff = subprocess.run(
        ["git", "diff", "--no-renames", "--ignore-submodules=none", "--name-only", "-z",
         base + "^{commit}", "HEAD", "--"],
        stdout=subprocess.PIPE,
    )
    if diff.returncode or not diff.stdout.endswith(b"\0"):
        return False
    paths = set(diff.stdout[:-1].split(b"\0"))
    return paths <= DOCS and not any(os.path.islink(p) for p in paths)


if __name__ == "__main__":
    print("true" if docs_only(sys.argv[1] if len(sys.argv) == 2 else "") else "false")
