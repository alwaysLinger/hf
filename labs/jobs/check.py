import json, os, pathlib, re, signal, subprocess, sys
out, tmp = map(pathlib.Path, sys.argv[1:])
home, lab = os.environ["HYPERF_PHP_HOME"], os.environ["JOB_LAB"]
php = home + "/bin/php"
def run(name, *args):
    proc = subprocess.Popen(args, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                            text=True, start_new_session=True)
    try:
        data = proc.communicate(timeout=10)[0]
    except subprocess.TimeoutExpired:
        os.killpg(proc.pid,signal.SIGKILL)
        proc.communicate()
        raise
    data = data.replace(home,"<runtime>").replace(os.getcwd(),"<jobs>").replace(str(tmp),"<tmp>")
    (out/(name+".log")).write_text(data+f"\nexit={proc.returncode}\n")
    if name == "failure":
        assert "deadlock!" in data and "scheduleChildren" in data and proc.returncode == 0
        return
    if name == "baseline" and "getifaddrs() failed" in data and proc.returncode != 0:
        return "getifaddrs blocked"
    if proc.returncode: raise RuntimeError(data)
    return json.loads(data)
def task(pid):
    r=run(pid,php if pid=="baseline" else lab+"/6.1.3/swoole-cli",
          "probe.php","task",str(tmp/pid))
    if isinstance(r,str): return r
    assert r["ok"][0]=="ok" and r["ok"][1]!=r["caller"] and r["next"]==["next",r["ok"][1]]
    assert r["error"]==["RuntimeException","task-fault",731]
    assert r["timeout"]=="Hyperf\\Task\\Exception\\TaskExecuteTimeoutException"
    assert not r["effect_at_timeout"] and r["effect_later"]=="committed"
    return "pass"
if not __debug__: raise RuntimeError("requires Python assertions")
baseline=task("baseline")
assert task("worker")=="pass"
d=run("dag",php,"probe.php","dag")
run("failure",php,"probe.php","fail")
g=run("go",str(tmp/"gojob"))
assert g["diamond"]==d["diamond"]==dict(A=1,B=2,C=3,D=5)
assert g["peak"]==d["peak"]==2 and d["cycle"]==[["B","A"]] and d["self"]==[]
assert g["cycle_rejected"] and g["self_rejected"]
assert g["failure"]=="dag-fault" and g["sibling_canceled"] and not g["child_started"]
assert g["late"]==["timeout",False,True] and g["cancel"]==["timeout",False,False]
assert g["ok"][0]=="ok" and g["error"][0]=="task-fault"
summary=dict(go=g["go"],baseline=baseline,worker613="pass",dag_failure="deadlock, exit 0",
             dag_self_loop="missed",observations_verified=True)
(out/"summary.json").write_text(json.dumps(summary,indent=2)+"\n")
print(summary)
