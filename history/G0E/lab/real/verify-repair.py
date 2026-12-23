"""Check the operation order and positive continuation, in addition to go test."""
from pathlib import Path
import json,sys
out=Path(sys.argv[1]) if len(sys.argv)>1 else Path(__file__).parent / "supplement"
for phase in ("original","guard"):
    data=json.loads((out/f"{phase}.json").read_text())
    log=(out/f"{phase}.log").read_text()
    middle=[] if phase=="guard" else ["notify-0"]
    trace=["enter","ok","notify-1","enter","error",*middle,"enter","ok","notify-2"]
    ids="[1 2]" if phase=="guard" else "[1 0 2]"
    if data["Trace"]!=trace or data["Data"][0]["Body"]!=ids:
        raise SystemExit(f"{phase}: unexpected trace")
    if "--- PASS: TestRecoverableWrite" not in log or f"attempts=3 stored=2 notifications={ids}" not in log:
        raise SystemExit(f"{phase}: missing continuation")
    if phase=="guard" and not all(k in log for k in ("fixture transient write","plugin message persistence failed")):
        raise SystemExit("guard: missing observed failure")
    print(f"{phase}: 3 attempts, 2 writes, notification IDs {ids}")
