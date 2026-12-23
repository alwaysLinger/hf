"""Verify semantic controls and complete captures, no access to the host trees."""
import hashlib
import json
import sys
from pathlib import Path
if not __debug__:
    raise SystemExit("Run without -O")
here = Path(__file__).resolve().parent
out = Path(sys.argv[1]) if len(sys.argv) > 1 else here
assert hashlib.sha256((here/"plan.json").read_bytes()).hexdigest() == (here/"plan.sha256").read_text().split()[0]
def read(p):
    return json.loads(p.read_bytes())
def response(r):
    return json.loads(r["raw"])
def strict(x):
    return json.dumps(x, sort_keys=True)
for service, plan in read(here/"plan.json").items():
    a, b, d = (out/(service+"-"+run+".json") for run in ("a","b","drift"))
    assert a.read_bytes() == b.read_bytes(), service
    rows=read(a)
    drift=read(d)
    assert len(rows)==len(drift)==6
    assert [r["case"] for r in rows]==plan["cases"]
    assert [r["status"] for r in rows]==plan["statuses"]
    changed=[]
    for i, (r, s) in enumerate(zip(rows,drift)):
        assert r["content_type"]==("" if service=="gotify" and i>=4 else "application/json; charset=utf-8")
        assert {**r,"raw":None}=={**s,"raw":None},i
        orig, alt = response(r), response(s)
        if strict(orig)!=strict(alt):
            changed.append(r["case"])
            if service=="newapi":
                assert orig["data"][0]["items"]==["A","B"]
                orig["data"][0]["items"][1]="变更"
            else:
                assert orig["messages"][1]["title"]=="提醒"
                orig["messages"][1]["title"]="已修改"
            assert strict(orig)==strict(alt)
        else:
            assert r==s
    assert changed==plan["drift_cases"], changed
    values=list(map(response,rows))
    if service=="newapi":
        assert [r["success"] for r in values]==[True,True,False,False,True,True]
        assert [group["id"] for group in values[0]["data"]]==[1]
        assert values[1]["data"]==values[5]["data"]==[]
        assert values[2]["message"]!=values[3]["message"]
    else:
        assert [[m["id"] for m in page["messages"]] for page in values[:4]]==[[4,3],[2,1],[4],[]]
        assert values[0]["paging"]["next"]==rows[1]["path"]
        assert "next" not in values[1]["paging"]
        assert [v["errorCode"] for v in values[4:]]==[400,400]
    print(service,"6/6 repeat exact, drift only:",changed[0])
    meta=read(out/(service+"-tree.json"))
    assert meta["before"]==meta["after"] and meta["added"]==["zz_hfd_capture_test.go","zz_hfd_record_test.go"]
    for stage in ("before","after"):
        log=(out/(service+"-"+stage+".log")).read_text()
        assert "--- PASS: "+meta["expected_test"] in log and "\nPASS\n" in log
    print(service,meta["before"]["files"],"files restored and core regression passed twice")
