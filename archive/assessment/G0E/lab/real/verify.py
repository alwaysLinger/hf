"""Recheck raw traces, success/failure responses, source restoration and upstream tests."""
from pathlib import Path
import json
import sys

out = Path(sys.argv[1]) if len(sys.argv) == 2 else Path(__file__).parent / 'raw'
pins = {
 "gotify": (286, "e2314c728bdef9b17f22efc10294de4fe5f654df548933a6687ee79c7cda73e8"),
 "newapi": (2885, "3db14005f488a45ccfaccd2d3864604c5842881eeaa7eb2a31529ee6aa6f1062"),
}
def check(ok, why):
    if not ok:
        raise SystemExit(why)
def load(app, phase):
    return json.loads((out / f"{app}-{phase}.json").read_text())
for app, (files, digest) in pins.items():
    tree=load(app,"tree")
    check(tree["before"] == tree["after"] == {"files":files, "sha256":digest}, f"{app}: original tree")
    check(tree["plain"] == tree["removed"] != tree["wrapped"], f"{app}: fixture rollback")
    for phase in ("before", "after"):
        data = (out / f"{app}-{phase}.log").read_text()
        check("--- PASS: "+tree["expected_test"] in data and "FAIL" not in data, f"{app}: {phase}")
    for phase in ("plain","wrapped","removed"):
        data = (out / f"{app}-{phase}.log").read_text()
        check("--- PASS: TestCrossEntry" in data and "FAIL" not in data, f"{app}: {phase}")
        check(("stored=2" if app=="gotify" else "active=0 physical=2") in data, f"{app}: row counts")
    base, watched, restored = [load(app, phase) for phase in ("plain","wrapped","removed")]
    check(base==restored and base["Data"]==watched["Data"], f"{app}: output differs")
    rows = {item["Name"]:item for item in watched["Data"]}
    def body(key):
        return json.loads(rows[key]["Body"])
    suffix = "plugin" if app=="gotify" else "synthetic"
    trace=[]
    for name in ("http-ok", suffix+"-ok","http-invalid","http-closed",suffix+"-closed"):
        trace.append(name)
        if name!="http-invalid":
            trace += ["enter","ok" if name.endswith("-ok") else "error"]
        if app=="gotify" and name in ("http-ok","plugin-ok","plugin-closed"):
            trace.append("notify")
    check(trace==watched["Trace"], f"{app}: {watched['Trace']}")
    check([t for t in trace if t not in ("enter","ok","error")]==base["Trace"], f"{app}: plain")
    status=[r["Code"] for r in watched["Data"] if r["Code"]]
    if app=="newapi":
        check(len(rows)==5 and status==[200,200,200], "New API status")
        check([body(k)["success"] for k in ("http-ok","http-invalid","http-closed")]==[True,False,False], "New API payload")
        check(rows["synthetic-ok"]["Body"]=="ok" and "closed" in rows["synthetic-closed"]["Body"],"synthetic error")
    else:
        check(len(rows)==6 and status==[200,400,500], "Gotify status")
        check(body("http-ok")["id"]==1 and body("http-closed")["errorCode"]==500,"Gotify payload")
        check([rows[n]["Body"] for n in ("http-notify","plugin-ok-notify","plugin-closed-notify")]==
              ["1/1/hello/1","1/2/plugin/2","1/2/plugin/0"],"Gotify notifications")
    print(f"{app}: outputs unchanged, 2 successful calls, 2 errors, 1 input rejection, {files} original files restored")
