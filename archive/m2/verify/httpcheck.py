import concurrent.futures, json, time
from host import PHP_FLAGS, fetch, prepare_php, server
import cases

def run(temp, cmd, out):
    wd=prepare_php(temp/"php") if cmd is None else temp
    trace=temp/"trace"
    log=temp/"host.log"
    result={}
    def collect(pair):
        spec,_=pair
        return spec[0],fetch(port,spec)
    with server(cmd or PHP_FLAGS+["bin/hyperf.php","start"], wd,trace,log) as port:
        result.update(map(collect,cases.singles))
        with concurrent.futures.ThreadPoolExecutor(max_workers=16) as pool:
            result.update(pool.map(collect,cases.concurrent))
        for _ in range(100):
            if trace.exists() and trace.read_bytes().count(b"\n")>=len(cases.all_cases):break
            time.sleep(.02)
    if b"DATA RACE" in log.read_bytes() or b"WARNING: ThreadSanitizer" in log.read_bytes():
        raise RuntimeError(log.read_text()[-3000:])
    raw=trace.read_text().splitlines()
    intervals={}
    for line in raw:
        row=json.loads(line)
        key=row["id"]
        if key not in result or "steps" in result[key]:raise ValueError("unexpected or duplicate trace "+key)
        if key.startswith("parallel-"):
            a,b=row["begin"],row["end"]
            if not 0<a<b:raise RuntimeError("invalid yield times")
            intervals[key]=[a,b]
        result[key]["steps"]=row["steps"]
    if len(raw)!=len(cases.all_cases):raise ValueError(f"got {len(raw)} traces")
    points=[(t,delta) for a,b in intervals.values() for t,delta in ((a,1),(b,-1))]
    depth=peak=0
    for _,delta in sorted(points):
        depth+=delta
        peak=max(peak,depth)
    if peak<2 or len(intervals)!=len(cases.concurrent):raise RuntimeError("no evidence of overlap")
    out.with_suffix(".host.json").write_text(json.dumps({"exit":int(trace.with_suffix(".exit").read_text()),
        "peak_overlapping_intervals":peak,"monotonic_ns":intervals},indent=2,sort_keys=True)+"\n")
    out.write_text(json.dumps(result,indent=2,ensure_ascii=False)+"\n")
    return result
