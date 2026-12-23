"""Build drain inputs from recorded SQL event and receipt row sets, with one tenant."""
from collections import Counter
from pathlib import Path
import json

here=Path(__file__).resolve().parent
data=json.loads((here/'summary.json').read_text())
def key(record):return record["sku"],record["revision"]
for phase,stage in [("in","initial"),("stuck","reopen"),("ok","recover")]:
    sample=data[stage]
    keys=[key(r) for r in sample["queue"]]
    counts=Counter(key(r) for r in sample["receipts"])
    if len(keys)!=len(set(keys)) or set(counts)-set(keys):
        raise RuntimeError("ambiguous key or orphan receipt")
    result=[]
    for event in sample["queue"]:
        record=dict(sku=event['sku'],revision=str(event['revision']),done=event['done'])
        if phase!="in":
            record.update(attempts=event["attempts"],receipts=counts[key(event)])
        result.append(record)
    if not result or (phase=="in" and (counts or any(r["done"] for r in result))):
        raise RuntimeError("bad initial queue")
    (here/("stock-"+phase+".json")).write_text(json.dumps(result,indent=2)+"\n")
