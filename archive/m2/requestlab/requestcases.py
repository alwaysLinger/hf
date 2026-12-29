"""Independent inputs and expectations for the two loopback servers."""
import json

registration = {
    "static_then_parameter": [["GET", "/x/new"], ["GET", "/x/{id}"]],
    "later_static_shadowed": [["GET", "/x/{id}"], ["GET", "/x/new"]],
    "distinct_methods": [["GET", "/x/{id}"], ["POST", "/x/new"]],
    "duplicate_method_uppercase": [["get", "/x"], ["GET", "/x"]],
    "duplicate_shape": [["GET", "/{id}/x"], ["GET", "/{name}/x"]],
    "parameter_repeated": [["GET", "/{id}/{id}"]],
    "partial_overlap": [["GET", "/{id}/tail"], ["GET", "/head/{name}"]],
}
accepted = {"static_then_parameter", "distinct_methods", "partial_overlap"}
ALL = ["outer", "tenant", "version", "endpoint"]
PREFIX = "/api/v1"
USER = PREFIX + "/users/new"
cases = {}
expected = {"php": {}, "go": {}}


def add(name, path, body, *, method="GET", mode="", code=200, steps=(), layers=(),
        request="", media="", key="", has_json=False, go=None):
    if name in cases:
        raise ValueError(name)
    cases[name] = {"path": path, "method": method, "mode": mode,
                   "body": request, "media": media, "key": key}
    obs = {"status": code, "body": "" if method == "HEAD" else body,
           "layers": list(layers), "json": has_json, "steps": list(steps)}
    expected["php"][name] = obs
    expected["go"][name] = {**obs, **(go or {})}


def finish(status, outcome):
    return [f"{phase}/{status}/{outcome}" for phase in ("handled", "terminated")]


def good(name, path, body, *, chain=ALL, endpoint="show", code=200, **kw):
    after = list(reversed(chain))
    steps = ["received"] + [item+".in" for item in chain] + [endpoint]
    steps += [item+".out" for item in after] + finish(code, "ok")
    add(name, path, body, code=code, layers=after, steps=steps, **kw)


good("outside", "/outside", "/outside|-|-", chain=ALL[:1])
good("single_group", "/api/version", "/api/version|-|-", chain=ALL[:2])
good("static", USER, USER+"|-|-")
good("post_dynamic", USER, PREFIX+"/users/{id}|new|-", method="POST")
good("parameter", PREFIX+"/users/alice?id=22", PREFIX+"/users/{id}|alice|-")
good("escaped", PREFIX+"/users/a%2Fb", PREFIX+"/users/{id}|a%2Fb|-")
good("overlap_a", PREFIX+"/a/first/last", PREFIX+"/a/{id}/last|first|-")
good("overlap_b", PREFIX+"/b/first/last", PREFIX+"/b/first/{name}|-|last")
good("overlap_fallthrough", PREFIX+"/a/first/other", PREFIX+"/a/first/{name}|-|other")
good("head_route", USER, "", method="HEAD", endpoint="explicit", code=202)
good("head_fallback", PREFIX+"/users/42", "", method="HEAD")
for name, path, method, code, body in [
    ("group_miss", PREFIX+"/ghost", "GET", 404, "Not Found"),
    ("empty_segment", PREFIX+"/users/", "GET", 404, "Not Found"),
    ("trailing_slash", USER+"/", "GET", 404, "Not Found"),
    ("allow_overlap", USER, "PUT", 405, "Allow: GET, HEAD, GET, POST"),
    ("allow_dynamic", PREFIX+"/users/a", "DELETE", 405, "Allow: GET, POST"),
    ("allow_same_method", PREFIX+"/a/first/last", "OPTIONS", 405, "Allow: GET"),
]:
    add(name, path, body, method=method, code=code, steps=["received", "outer.in"] + finish(code,"error"))

# Fail separately before and after invoking next at each nesting depth.
normal = ["received"] + [x+".in" for x in ALL] + ["show"] + [x+".out" for x in reversed(ALL)]
for mode in ["received", "controller", "trap"] + [x+"."+direction for x in ALL for direction in ("in","out")]:
    point = "show" if mode in ("controller", "trap") else mode
    trace = normal[:normal.index(point)+1]
    if mode == "received":
        trace += ["fail.received"]
    status = 400 if mode == "trap" else 409
    add("fail_"+mode, USER, "" if mode == "trap" else mode, code=status, mode=mode,
        steps=trace+["trap"]+finish(status, "error"))
add("early_response", USER, "denied", mode="deny", code=403,
    layers=["outer"], steps=["received","outer.in","tenant.in","deny","outer.out"]+finish(403,"ok"))
add("fail_terminated", USER, USER+"|-|-", mode="terminated", layers=reversed(ALL),
    steps=normal+finish(200,"ok")+["fail.terminated"])
good("after_terminated", "/outside", "/outside|-|-", chain=ALL[:1])

# Each response contains [has, input, query, post]. Compare exact bodies,
# including false versus 0 and empty object versus empty list.
def encoded(values):
    return json.dumps(values, ensure_ascii=False, separators=(",", ":"))


def body(name, raw, values, *, key="v", query="", media="application/json", go=None):
    good(name, PREFIX+"/body"+query, encoded(values), method="POST", request=raw, key=key,
         endpoint="body", media=media, has_json=True,
         go={"body": encoded(go)} if go is not None else None)


missing = [False, "-", "-", "-"]
for name, raw in (("empty_body", ""), ("missing", "{}"), ("scalar_number", "42"),
                  ("scalar_false", "false"), ("scalar_null", "null"), ("raw_zero", "0")):
    body(name, raw, missing)
for name, value in [
    ("null", None), ("empty_string", ""), ("zero", 0), ("string_zero", "0"),
    ("false", False), ("empty_list", []), ("utf8", "你好"), ("integer_53bit", 9007199254740993),
]:
    body("value_"+name, encoded({"v": value}), [True, value, "-", value])
body("empty_object", '{"v":{}}', [True, [], "-", []], go=[True, {}, "-", {}])
body("duplicate_key", '{"v":2,"v":0}', [True, 0, "-", 0])
body("nested_null", '{"a":[{"b":null}]}', [True, None, "-", None], key="a.0.b")
body("nested_missing", '{"a":[{}]}', missing, key="a.0.b")
body("array_root", '[false]', [True, False, "-", False], key="0")
body("query_precedence", '{"v":"body"}', [True, "", "", "body"], query="?v=")
body("query_last", '{"v":false}', [True, "0", "0", False], query="?v=1&v=0")
body("query_only", "", [True, "a b", "a b", "-"], query="?v=a+b")
body("query_subtree", '{"a":{"v":"body"}}', [False, "-", "-", "body"], key="a.v", query="?a=q")
body("media_charset", '{"v":3}', [True, 3, "-", 3], media="Application/JSON; charset=UTF-8")
body("text_json", '{"v":1}', [True, 1, "-", 1], media="text/json")
body("unparsed", '{"v":3}', missing, media="text/plain")
body("media_missing", '{"v":3}', missing, media="")
body("suffix_json", '{"v":3}', missing, media="application/problem+json")
for name, path, raw in [
    ("invalid_json", PREFIX+"/body", "{"),
    ("trailing_json", PREFIX+"/body", '{"v":1}{}'),
    ("invalid_before_route", "/no-such-route", "{"),
]:
    add(name, path, "Invalid JSON data in request body: Syntax error", method="POST",
        code=400, request=raw, media="application/json")
good("after_parse_error", USER, USER+"|-|-")
# Swoole exits on this test. Run it in a separate process and check the fatal
# diagnostic. Go preserves the original response and remains available.
add("fail_handled", USER, "", code=500, mode="handled",
    steps=normal+["handled/200/ok", "fail.handled", "terminated/200/ok"],
    go={"status":200,"body":USER+"|-|-","layers":list(reversed(ALL))})
