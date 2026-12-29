"""Verify the frozen scenario plan, local captures and termination logs; no Go needed."""
from pathlib import Path
import sys, hashlib, json

if not __debug__:
    raise SystemExit("Run with assertions enabled")
home = Path(__file__).resolve().parent
out = Path(sys.argv[1]) if len(sys.argv)>1 else home
def files(base,manifest):
    for item in (base/manifest).read_text().splitlines():
        checksum, name = item.split("  ",1)
        assert checksum==hashlib.sha256((base/name).read_bytes()).hexdigest(), name
files(home,"preflight.sha256")
files(out,"raw/captures.sha256")
def read(path):
    return json.loads(path.read_text())
plan = read(home/"plan.json")
ids = [p["id"] for p in plan]
assert set(ids)=={f.name for f in (out/"cases").iterdir()} and len(ids)==12
for log in ("capture.log","repeat.log"):
    data=(out/"raw"/log).read_text()
    assert "FAIL" not in data
    for v in ids:
        assert "--- PASS: TestSoftCapture/"+v+" " in data, v
assert "Byte-identical repeated captures" in (out/"raw/environment.txt").read_text()
def unpack(folder):
    h=read(folder/"http.json")
    r=read(folder/"rows.json")
    assert len(h)==len(r)==5
    for item in h: item["raw"]=json.loads(item["raw"])
    return {x["case"]:x for x in h},{x["case"]:x for x in r}
h,r=unpack(home/"expect")
outputs={i:unpack(out/"cases"/i) for i in ids}
for p in plan:
    key=p["id"]
    a,b=outputs[key]
    assert a.keys()==h.keys()==b.keys()==r.keys()
    if key in ("original","reorder"): assert (a,b)==(h,r)
    if key=="wording":
        assert a["bad"]["raw"]=={"message":"分组 ID 不是整数","success":False}
        assert all(a[k]==h[k] for k in a if k!="bad") and b==r
    if key in ("false_ok","wrong_message","wrong_code","retry_reject"):
        assert a!=h and b==r
    if key in ("hard_delete","skip","wrong_target","leak","converge"):
        assert a==h and b!=r
    assert p["want"]==int((a,b)!=(h,r) and key!="wording")
s=lambda key,step:outputs[key][1][step]
assert s("hard_delete","first")["physical"]==[2,3]
assert s("skip","repeat")["visible"]==[1,2,3]
assert s("wrong_target","last")["visible"]==[2]
assert s("leak","closed")["visible"]==[1,2]
assert [k for k in r if r[k]!=s("converge",k)]==["first","repeat"]
assert s("converge","first")["visible"]==[1,3]
print("New API verified. 12 scenarios x 5 HTTP + DB snapshots, two equivalent runs.")
