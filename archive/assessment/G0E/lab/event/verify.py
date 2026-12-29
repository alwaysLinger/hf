"""Check both raw traces using explicit expectations. No framework or network needed."""
import argparse
from hashlib import sha256
import json
from pathlib import Path

root = Path(__file__).resolve().parent
parser = argparse.ArgumentParser()
parser.add_argument("raw", type=Path, nargs="?", default=root / "raw")
args = parser.parse_args()
checked = {}
documents = {}


def check(name, actual, expected):
    if json.dumps(actual, sort_keys=True) != json.dumps(expected, sort_keys=True):
        raise SystemExit(f"{name}: observed {actual!r}, expected {expected!r}")
    if name in checked:
        raise SystemExit(f"duplicate check {name}")
    checked[name] = True


def read(name):
    data = (args.raw / (name + ".json")).read_bytes()
    documents[name] = sha256(data).hexdigest()
    return json.loads(data)


php = read("hyperf")
go = read("laravel")
check("hyperf.version", php["runtime"]["version"].lstrip("v"), "3.2.9")
check("hyperf.dispatcher", php["runtime"]["dispatcher_sha256"], "aedca0a1f768d1ff06e940664cf27b05fd6731825c02087ff6cab4542b01f24d")
check("hyperf.provider", php["runtime"]["provider_sha256"], "84faef745557ebfa5417d53b0bedada44e83c8b4c819c86e52a9f1288f78063d")
check("laravel.version", go["runtime"]["version"], "v0.5.0")
check("laravel.sum", go["runtime"]["sum"], "h1:8pAtge+R/mC6fsnNLICR2lWinGjIU8M8cO/s+qmJHE8=")
shared = {
    "empty": [],
    "equal_order": ["A", "I", "B"],
    "interface_last": ["A", "B", "I"],
    "duplicate": ["A", "A", "B"],
    "fail_fast": {"trace": ["A"], "matched": True},
    "mutation": {"trace": ["A", "changed"], "value": "changed"},
}
php_cases = {
    **shared,
    "mutation": {**shared["mutation"], "same_object": True},
    "priority": ["I", "B", "A"],
    "stop": ["A"],
    "pre_stopped": ["A"],
    "return_false": ["A", "B"],
    "registry": {"initial": ["A"], "same_class": ["A"], "new_subclass": ["A", "B"], "rebuilt": ["A", "B"]},
    "context": ["request-17", "same_coroutine"],
}
go_cases = {
    **shared,
    "stop_field": ["A", "B"],
    "pre_stopped_field": ["A", "B"],
    "value_not_pointer": [],
    "join_errors": {"trace": ["A", "B", "I"], "first": True, "second": True},
    "registry": {"input_replaced": ["A"], "input_appended": ["A"], "rebuilt": ["B", "I"]},
    "cancelled": ["request-17", "context canceled"],
    "muted": [],
}
for mode in ("commit", "rollback", "fail_now"):
    failed = mode == "fail_now"
    php_cases["tx_" + mode] = {
        "rows": int(mode == "commit"),
        "caught": failed,
        "trace": ["ordinary:tx=true:request-17", "dispatch_throw" if failed else "dispatch_return", "tx_return"],
    }

now = "now:tx=true:request-17"
ordinary = "ordinary:tx=false:request-17"
dispatch = "dispatch_return"
end = "tx_return"
failure = "probe-listener-failure"


def tx(trace, rows, error="<nil>", logged=False):
    return {
        "trace": trace, "rows": rows, "transaction_error": error, "failure_logged": logged,
        "dispatch_error": failure if error == failure else "<nil>",
    }


go_cases.update({
    "tx_commit": tx([now, dispatch, ordinary, end], 1),
    "tx_rollback": tx([now, dispatch, end], 0, "explicit-rollback"),
    "tx_fail_now": tx([now, dispatch, end], 0, failure),
    "tx_fail_deferred": tx([now, dispatch, ordinary, end], 1, logged=True),
    "tx_outer_ctx": tx([ordinary, "now:tx=false:request-17", dispatch, end], 0, "explicit-rollback"),
    "tx_pointer_mutation": tx([now, "before", dispatch, ordinary, "after", end], 1),
})
for framework, actual, cases in (("hyperf", php, php_cases), ("laravel", go, go_cases)):
    check(framework + ".case_list", sorted(actual), sorted([*cases, "runtime"]))
    for name, expected in cases.items():
        check(framework + "." + name, actual[name], expected)

print(json.dumps({
    "status": "observed_as_expected",
    "scope": "standalone dispatchers, synchronous callbacks and local SQLite, no durable delivery",
    "shared_non_transaction_cases": list(shared),
    "raw_sha256": documents,
    "cases": {"hyperf": len(php_cases), "laravel": len(go_cases)},
    "runtime": {"hyperf": php["runtime"], "laravel": go["runtime"]},
    "check_count_including_metadata_and_inventory": len(checked),
    "checks": checked,
}, ensure_ascii=False, indent=2))
