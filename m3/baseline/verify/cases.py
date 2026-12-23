"""Explicit compatibility expectations for the chosen API. Disjoint from both implementations."""
import itertools

def success(key, name, *, mode="", method="GET", path=None):
    trace = ["received","outer.in","gate.in","controller","shared","fresh","check"]
    text = "Hi "+name+"/"+key+"|checked"
    if mode!="stop":
        text+="|audited"
        trace.append("audit")
    trace+=["gate.out","outer.out","handled/200/ok","terminated/200/ok"]
    return [key,method,path or "/hello/"+name,mode], dict(status=200,body="" if method=="HEAD" else text,id=key,outer="1",steps=trace)

def problem(key, method, path, mode, code, body, middle):
    state = "ok" if code==403 else "error"
    end = [f"{phase}/{code}/{state}" for phase in ("handled","terminated")]
    return [key,method,path,mode],dict(status=code, body="" if method=="HEAD" else body,
                                    id=None,outer="1" if code==403 else None,steps=["received","outer.in"]+middle+end)

singles=[
    success("ok","Go"),
    success("stop","Go",mode="stop"),
    problem("deny","GET","/hello/Go","deny",403,"forbidden",["gate.in","deny","outer.out"]),
    problem("fail","GET","/hello/Go","fail",409,"rejected",["gate.in","controller","shared","fresh","check","conflict"]),
    success("after-failure","Go"),
    success("head","Go",method="HEAD"),
    problem("miss","GET","/missing","",404,"Not Found",[]),
    problem("no-param","GET","/hello/","",404,"Not Found",[]),
    problem("slash","GET","/hello/name/","",404,"Not Found",[]),
    problem("post","POST","/hello/Go","",405,"Allow: GET",[]),
    problem("options","OPTIONS","/hello/Go","",405,"Allow: GET",[]),
    problem("deny-on-miss","GET","/unknown","deny",404,"Not Found",[]),
    problem("head-miss","HEAD","/unknown","",404,"Not Found",[]),
    success("query","Go",path="/hello/Go?name=other"),
    success("percent-utf8","%E4%BD%A0%E5%A5%BD"),
    success("percent-slash","a%2Fb"),
    success("percent-space","a%20b"),
    success("plus","a+b"),
]
# Deliberately yield after writing the context, before reading its ID.
concurrent = [success(f"parallel-{i:03}",f"user-{i:03}",mode="yield") for i in range(64)]
all_cases = singles+concurrent
