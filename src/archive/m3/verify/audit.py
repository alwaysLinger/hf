"""Offline audit of the recorded outputs. Does not start PHP, Go or any database."""
import sys,json,pathlib
root=pathlib.Path(sys.argv[1])
def read(d,name):return json.loads((d/(name+".json")).read_text())
def eq(x,y):
 if json.dumps(x,sort_keys=True)!=json.dumps(y,sort_keys=True):raise AssertionError((x,y))
eq(read(root,"redis-pool")["passed"],8)
for d in [root/"mysql"]+([root/"tidb"] if (root/"tidb").exists() else []):
 eq(read(d,"summary"),dict(roundtrip=12,transactions=5,queries=6,cache=14,typed=6,http_pairs=10,cross_replay=2,concurrent=12,drain=True))
 for case in read(d,"roundtrip"):
  eq(case['input'],case['written']);eq(case['input'],case['read'])
 for name,case in read(d,"transactions").items():
  eq(case["php"]["trace"],case["go"]["trace"])
  for side in ("php","go"):
   row=case[side]["row"];eq(row,case[side]["peer_read"]);eq(row is None,name in ["rollback","outer_rollback"])
  eq(case["go"]["hooks"],[] if name in ["rollback","outer_rollback"] else ["outer"])
 eq(read(d,"nested-positive")["hooks"],["outer","inner"])
 for x in read(d,"query"):eq(x["go"],{k:x["php"][k] for k in x["go"]})
 eq([x["writer"] for x in read(d,"cache") if x["own"]["value"]!=x["peer"]["value"]],["php","go"])
 for x in read(d,"typed"):eq(x["own"]["value"],x["input"]);eq(x["peer"]["value"],x["input"])
 eq(read(d,"expiry")["end"]["ttl"],-2)
 for x in read(d,"http")+read(d,"cross-replay"):
  a=x["response"];s=x["observed"]
  eq([a["status"],s["outbox"],s["sent"],s["cached"]],{"committed":[201,1,1,False],"rolled_back":[409,0,0,True],"pending":[202,1,0,True],"conflict":[409,1,1,False],"replayed":[200,1,1,False]}[a["state"]])
 eq([len(read(d,k)) for k in ["roundtrip","transactions","query","cache","typed","http","cross-replay"]],[12,5,6,14,6,20,4])
 eq(read(d,"go-pool")["passed"],8);eq(read(d,"php-pool")["second"]["session"],"alice")
 eq(read(d,"ack-recovery")["processed"],1);eq(read(d,"ack-status")["sent"],1)
 eq(sorted(x["status"] for x in read(d,"concurrent")["responses"]),[200]*11+[201])
 eq(read(d,"drain")["drain"],[{"processed":1},{"processed":0}])
 eq(read(d,"server-exits"),[0,0])
 for k in ["next_commit_old","savepoint_rollback"]:
  eq(read(d,"model-php")["observations"][k]["cached"],False)
  eq(read(d,"model-go")[k]["cached"],True)
 eq([read(d,"schema-live")[k]["precision"] for k in ["m3_orders","m3_phpcopy","m3_gocopy"]],[6,0,6])
 print(d.name,"recorded assertions OK")
