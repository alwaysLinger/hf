"""Compare typed JSON, fresh localhost traces and source-level negative controls."""
import argparse
import csv
import hashlib
import json
import os
from pathlib import Path
import subprocess
import tempfile

import cases, boundaries
import httpcheck
from host import ROOT, HOME, PHP_FLAGS, AUTOLOAD

# Rebuild from an overlay, never edit the working tree. Each row is one fault.
faults={
 "config":("config/repository.go","if found {","if found && result != nil {"),
 "provider":("provider/priority.go","e.priority >= best.priority","e.priority > best.priority"),
 "contextx":("contextx/context.go","delete(s.values, key)","_ = key"),
 "event":("event/event.go","cmp.Compare(b.priority, a.priority)","cmp.Compare(a.priority, b.priority)"),
 "di":("di/container.go","v, err := f(c)","_ = f\n\tv, err := c.resolve(k)"),
 "aspect":("aspect/cmd/probe/main.go","return t.Step(ctx, c)","return t.body(ctx, c)"),
 "polymorph":("event/names.go","for _, target := range d.targets[name] {",'for _, target := range d.targets[""] {'),
 "web":("web/web.go","r.URL.EscapedPath()","r.URL.Path"),
 "lifecycle":("web/web.go","defer notify(Terminated)","notify(Terminated)"),
}
counts={"config":28,"provider":21,"di":12,"contextx":29,"event":11,"aspect":16,"polymorph":12}

def check(ok, msg):
    if not ok: raise ValueError(msg)

def run(cmd):
    return subprocess.check_output(cmd,cwd=ROOT,timeout=240,text=True)

def same(x,y):
    return json.dumps(x,sort_keys=True,allow_nan=False)==json.dumps(y,sort_keys=True,allow_nan=False)

def save(file,x):
    file.write_text(json.dumps(x,indent=2,ensure_ascii=False,allow_nan=False)+"\n")

def unpack(data,n):
    check(isinstance(data,list) and len(data)==counts[n],f"{n} invalid length")
    check(all(isinstance(r,dict) and set(r)=={"case","value"} and isinstance(r["case"],str) and r["case"] for r in data),n+" schema")
    parsed={r["case"]:r["value"] for r in data}
    check(len(parsed)==len(data),n+" duplicate case")
    return parsed

def differences(a,b):
    check(list(a)==list(b),"missing, reordered or unexpected case")
    return [k for k in a if not same(a[k],b[k])]

def overlay(temp,name):
    f,old,new=faults[name]
    src=ROOT/f
    code=src.read_text()
    check(code.count(old)==1,"mutation point: "+name)
    dst=temp/(name+".go")
    dst.write_text(code.replace(old,new))
    cfg=temp/(name+".json")
    save(cfg,{"Replace":{str(src):str(dst)}})
    return ["-overlay="+str(cfg)]

def compare(out,mutate,offline):
    out.mkdir(parents=True,exist_ok=False)
    reference=ROOT/"evidence"/"primary"/"m1"
    fingerprints={str(f.relative_to(ROOT)):hashlib.sha256(f.read_bytes()).hexdigest()
        for f in sorted(ROOT.rglob("*.php")) if "evidence" not in f.parts}
    if offline:
        check(same(fingerprints,json.loads((reference/"php-sources.json").read_text())),"PHP sources changed")
        check(same([s for s,v in cases.all_cases],json.loads((reference/"inputs.json").read_text())),"HTTP inputs changed")
    save(out/"php-sources.json",fingerprints)
    results=[]
    mutations={}
    version=run(["go","version"]).strip()
    print(version,flush=True)
    env={"go":version,"php_origin":"saved" if offline else "live",
        "go_env":json.loads(run(["go","env","-json","GOOS","GOARCH","CGO_ENABLED"]))}
    if not offline:
        env["php"]=json.loads(run(PHP_FLAGS+["-r",r'''require $argv[1]; $v=['php'=>PHP_VERSION,'swoole'=>SWOOLE_VERSION];
        foreach (['config','di','event','context','framework','http-server','http-message','dispatcher','exception-handler','server','engine'] as $n) {
        $v[$n]=Composer\InstalledVersions::getPrettyVersion('hyperf/'.$n); } echo json_encode($v);''',AUTOLOAD]))
        check(all(str(v).lstrip("v")=="3.2.9" for k,v in env["php"].items() if k not in ("php","swoole","engine")),"Hyperf mismatch")
        env["lock_sha256"]=hashlib.sha256((HOME/"root/composer.lock").read_bytes()).hexdigest()
    save(out/"environment.json",env)
    with tempfile.TemporaryDirectory() as d:
        temp=Path(d)
        for name in counts:
            filename=name+".php.json"
            raw=(reference/filename).read_text() if offline else run(PHP_FLAGS+[name+"/probe.php",AUTOLOAD])
            a=unpack(json.loads(raw),name)
            b=unpack(json.loads(run(["go","run","./"+name+"/cmd/probe"])),name)
            save(out/filename,json.loads(raw))
            save(out/(name+".go.json"),[{"case":k,"value":v} for k,v in b.items()])
            changed=differences(a,b)
            check(not changed, f"{name} differs: {changed}")
            results.extend((name,k,"pass") for k in a)
            if mutate:
                bad=unpack(json.loads(run(["go","run",*overlay(temp,name),"./"+name+"/cmd/probe"])),name)
                mutations[name]=differences(a,bad)
                save(out/(name+".negative.json"),{k:bad[k] for k in mutations[name]})
            print(name,len(a),flush=True)
        limits={}
        for name,observed in boundaries.expected.items():
            filename="boundary-"+name+".php.json"
            phprows=json.loads((reference/filename).read_text() if offline else run(PHP_FLAGS+["limits/"+name+"/probe.php",AUTOLOAD]))
            gorows=json.loads(run(["go","run","./limits/"+name+"/cmd/probe"]))
            save(out/filename,phprows)
            save(out/("boundary-"+name+".go.json"),gorows)
            for index,rows in enumerate([phprows,gorows]):
                check(same(rows,[{"case":k,"value":v[index]} for k,v in observed.items()]),"review boundary "+name)
            for a,b in zip(phprows,gorows):
                check(not same(a,b),"unexpected alignment: "+a["case"])
                limits[a["case"]]={"php":a["value"],"go":b["value"]}
        save(out/"boundaries.json",limits)
        paid=next(r for r in json.loads((out/"polymorph.go.json").read_text()) if r["case"]=="polymorph_order_paid")
        check(same(paid["value"],limits["event_order_paid_listeners"]["php"]),"mapped listeners disagree with PHP")
        expected={s[0]:v for s,v in cases.all_cases}
        save(out/"inputs.json",[s for s,v in cases.all_cases])
        save(out/"expected.json",expected)
        def host(name,command):
            wd=temp/("host-"+name)
            wd.mkdir()
            return httpcheck.run(wd,command,out/("http."+name+".json"))
        def golive(name,flags):
            exe=temp/("server-"+name)
            run(["go","build",*flags,"-o",str(exe),"./cmd/server"])
            return host(name,[str(exe)])
        if offline:
            php=json.loads((reference/"http.php.json").read_text())
            save(out/"http.php.json",php)
        else:
            php=host("php",None)
        go=golive("go",["-race"])
        for label,data in (("php",php),("go",go)):
            diff=differences(expected,data)
            check(not diff,f"{label} HTTP mismatch {diff}")
        results.extend(("http" if not k.startswith("parallel-") else "concurrent",k,"pass") for k in expected)
        print("HTTP",len(cases.singles),"parallel",len(cases.concurrent),flush=True)
        if mutate:
            for name in ["web","lifecycle"]:
                bad=golive("negative-"+name,overlay(temp,name))
                mutations[name]=differences(php,bad)
            for name,ds in mutations.items():
                print("negative",name,len(ds),flush=True)
                check(ds,"undetected fault "+name)
        save(out/"mutations.json",mutations)
        with open(out/"comparison.csv","w",newline="",encoding="utf-8-sig") as f:
            w=csv.writer(f)
            w.writerow(["suite","case","result"])
            w.writerows(results)
        save(out/"summary.json",{"suites":counts,"observations":sum(counts.values()),"http":len(cases.singles),
             "parallel":len(cases.concurrent),"workers":16,"unexpected_mismatches":0,"default_differences":len(limits),
             "mutations":{k:len(v) for k,v in mutations.items()}})
if __name__=="__main__":
    ap=argparse.ArgumentParser()
    ap.add_argument("output",type=Path)
    ap.add_argument("--mutate",action="store_true")
    ap.add_argument("--offline",action="store_true",help="Use included PHP records. Go hosts and probes still run.")
    args=ap.parse_args()
    compare(args.output.resolve(),args.mutate,args.offline)
