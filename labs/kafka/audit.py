"""Check recorded observations offline. The broker is not contacted."""
import sys,json
from pathlib import Path
if not __debug__: raise ValueError("Enable Python assertions")
folder=Path(sys.argv[1])
read=lambda name:json.loads((folder/(name+".json")).read_text())
assert set(read("interop"))=={"php_to_go","go_to_php"}
assert any("Kafka version: 3.9.1" in line for line in read("broker"))
for k,o in read("interop").items():
 assert o["committed"]==[3,3] and len(o["sent"])==len(o["received"])==6
 for p in (0,1):
  inp=[x["body"] for x in o["sent"] if x["partition"]==p]
  out=[x["body"] for x in o["received"] if x["partition"]==p]
  assert inp==out and [m["version"] for m in out]==[1,2,3]
 assert all(r["key"]==r["body"]["order_id"] for r in o["received"])
 for row in o["received"]:
  data=row["body"]
  assert data["v"]==1 and data["order_id"]==str(9007199254740993+100*row["partition"])
  assert data["attrs"]=={} and data["note"] is None and data["amount"]=="1234567890123456.7890" and data["city"]=="深圳"
r=read("routing")
assert r["partitions"]==4 and r["aligned"]==r["total"]==24 and r["different_default"]==19
assert len({e["order_id"] for e in r["examples"]})==24
assert len(r["examples"])==24 and sum(x["php"]!=x["go_default"] for x in r["examples"])==19
assert all(x["php"]==x["go_aligned"] for x in r["examples"])
x=read("crash")
assert x["php_to_go"]["mixed_join"]["code"]==23
for direction in ("php_to_go","go_to_php"):
 c=x[direction]
 assert c["group"]["members"]==1 and c["group"]["protocol"]==("group" if direction=="php_to_go" else "range")
 assert c["after_expiry"]["members"]==0 and c["after_expiry"]["state"]=="Empty"
 assert [i["body"]["version"] for i in c["replay"]]==[2,3]
 assert c["committed_before_kill"]==c["committed_before_restart"]==1 and c["committed_after_restart"]==3
 assert c["return_code"]==-9 and c["insert_counts"]==[0,1] and c["stored_versions"]==[1,2,3]
 assert c["before"][1]["body"]==c["replay"][0]["body"]
q=read("requeue")
assert q["committed"] is None and q["committed_after"]==2
assert [r["offset"] for r in q["replay"]]==[0,1] and q["before"][0]["body"]==q["replay"][0]["body"]==q["replay"][1]["body"]
b=read("balance")
assert b["two_members"]["members"]==2 and b["after_kill"]["members"]==1 and b["committed"]==[2,2]
for field,version in [("pair",1),("last",2)]:
 assert sorted(i["partition"] for i in b[field])==[0,1]
 assert all(i["body"]["version"]==version and i["offset"]==version-1 for i in b[field])
summary=read("summary")
assert summary["ok"] and summary["kafka"]=="3.9.1"
assert summary["mixed_join_error"]==23 and summary["go_group_members"]==[1,2,1]
assert summary["mismatch_default"]==19 and summary["mismatch_adapter"]==0
print("Kafka evidence checked")
