"""Local integration test. Start only through run.sh."""
import hashlib, json, os, shutil, subprocess as sp, tempfile
from pathlib import Path

here=Path(__file__).resolve().parent
base=Path(os.environ["G0C_ROOT"])
def check(value,label):
    if not value:raise RuntimeError(label)
def digest(p):return hashlib.sha256(p.read_bytes()).hexdigest()
def test(home):
    def run(*args):
        return sp.check_output(args,cwd=home,text=True,timeout=150).strip()
    def sql(query):
        return run("bash",base/"lab/mysql/mysql.sh","sql","--batch","--skip-column-names","-e",query)
    def use(names):
        for name in names:
            shutil.copyfile(here/"templates"/(name+".go.txt"),home/(name+".go"))
    def build(name):
        run("go","build","-mod=readonly","-o",name,".")
        deps=run("go","list","-mod=readonly","-deps","-f","{{if .Module}}{{.Module.Path}}{{end}}",".")
        return sorted(set(deps.split())-{"example.org/stocklab"})
    def raw(binary,cmd):return json.loads(run(home/binary,cmd))
    def main_tree():
        return {p.name:digest(p) for p in home.glob("*") if p.suffix in (".go",".mod",".sum")}
    out={"go":run("go","version"),"mysql":sql("SELECT VERSION()")}
    ns=os.environ["HGC_NS"]
    check(ns.startswith("test_") and ns.replace("_","").isalnum(),"fixture namespace")
    use(["stock","native"])
    native_mod="""module example.org/stocklab

go 1.27.0

require github.com/go-sql-driver/mysql v1.10.1

require filippo.io/edwards25519 v1.2.0 // indirect
"""
    native_sum="".join(l for l in (base/"go.sum").read_text().splitlines(True) if l.startswith(("filippo.io/edwards25519 ","github.com/go-sql-driver/mysql ")))
    (home/"go.mod").write_text(native_mod)
    (home/"go.sum").write_text(native_sum)
    original=main_tree()
    out["native_modules"]=build("native")
    out["before"]=raw("native","install")
    check(out["before"]=={},"fresh ledger")
    (home/"native.go").unlink()
    use(["adapter","probe"])
    for rel in ["go.mod","go.sum","engine/http.go","engine/queue.go","engine/run.go","engine/schema.sql","engine/store.go","domain/domain.go"]:
        dst=home/"previous"/rel;dst.parent.mkdir(exist_ok=True,parents=True)
        shutil.copyfile(base/rel,dst)
        check(digest(dst)==digest(base/rel),rel)
    (home/"go.mod").write_text((base/"go.mod").read_text().replace("module example.org/hgc","module example.org/stocklab")
        +"\nrequire example.org/hgc v0.0.0\nreplace example.org/hgc => ./previous\n")
    shutil.copyfile(base/"go.sum",home/"go.sum")
    out["attached_modules"]=build("worker")
    out["adapter_nonblank_noncomment_lines"]=sum(bool(l.strip()) and not l.strip().startswith("//") for l in (home/"adapter.go").read_text().splitlines())
    out["engine_imports"]=run("go","list","-f",'{{join .Imports " "}}',"example.org/hgc/engine").split()
    for stage in ["block","reopen","recover","collision","gap"]:
        out[stage]=raw("worker",stage)
        if stage=="reopen":
            out["native_before_drain"]=raw("native","read")
            check(out["native_before_drain"]=={"A":3,"B":9},"balances")
    stalled=out["block"].copy()
    check(stalled.pop("pending_on_false_nil")==[2,2,2],"false returned while events pending")
    out["initial"]=stalled.pop("before_consumption")
    check(out["initial"]["pending"]==3 and out["initial"]["receipts"]==[],"initial state")
    check(stalled.pop("false_nil_while_pending")==3 and stalled==out["reopen"],"persisted restart")
    check(stalled["pending"]==2 and [r["attempts"] for r in stalled["queue"]]==[3,0,1],"blocked queue")
    done=out["recover"]
    check(done["pending"]==0 and [r["attempts"] for r in done["queue"]]==[4,1,1],"recovery")
    expected=[dict(sku=s,revision=r,delta=d)for s,r,d in [("B",1,9),("A",1,5),("A",2,-2)]]
    check(stalled["receipts"]==expected[:1] and done["receipts"]==expected,"receipt payload and order")
    check(done["g0d_stock_changes"]==3 and done["hgc_leads"]==done["hgc_delivery"]==0,"stock isolated")
    mix=out["collision"]
    check(mix["mysql_errno"]==1062 and mix["g0d_stock_changes"]==0 and mix["hgc_leads"]==1,"mixed business rollback")
    check([r["revision"]for r in out["gap"]["receipts"]]==[2,1],"gap")
    for name in ["adapter.go","probe.go","worker","native"]:(home/name).unlink()
    shutil.rmtree(home/"previous")
    use(["native"])
    (home/"go.mod").write_text(native_mod)
    (home/"go.sum").write_text(native_sum)
    out["restored_modules"]=build("restored")
    out["source_before"]=original
    out["source_after"]=main_tree()
    out["restored_source_identical"]=original==main_tree()
    check(out["restored_source_identical"] and out["restored_modules"]==out["native_modules"],"restore host")
    out["detached_balances"]=raw("restored","read")
    out["detached_after_write"]=raw("restored","detached-write")
    check(out["detached_balances"]=={"A":3,"B":9} and out["detached_after_write"]=={"A":5,"B":9},"native writes")
    result=sql(f"SELECT COUNT(*),SUM(done=0) FROM hgc_events WHERE ns='{ns}'")
    out["records_after_detach"],out["pending_after_detach"]=map(int,result.split())
    check(result.split()==["3","0"],"after detach")
    out["status"]="verified"
    return out
with tempfile.TemporaryDirectory(prefix="queue-") as t:
    data=test(Path(t))
(here/"summary.json").write_text(json.dumps(data,indent=2,ensure_ascii=False)+"\n")
print("Stock probe passed. Pending after stop → after recovery → after detach:",data["reopen"]["pending"],data["recover"]["pending"],data["pending_after_detach"])
