"""Read-only verification of captured schedule candidates and lease handoffs."""
import json
from pathlib import Path
import sys

if not __debug__:
    raise RuntimeError("assertions required")

root = Path(sys.argv[1])
def read(name):
    return json.loads((root / (name + ".json")).read_text())

cases = json.loads(Path(__file__).with_name("cases.json").read_text())
php, go = read("php"), read("go")
assert set(php) == {row[0] for row in cases} == set(go['native'])
assert len(php) == len(cases) == 18
assert php == go['compatible']
assert php['five_fields'] == ['2026-12-24T09:05:00+08:00']
assert php['six_fields'] == [f"2026-12-24T09:05:{s}+08:00" for s in ("00", "15", "30", "45")]
assert php['bad_rule'] is None
assert php['spring_before'] == php['spring_after'] == []
assert php['fall_early'] == ['2026-11-01T01:30:00-04:00']
assert php['fall_late'] == ['2026-11-01T01:30:00-05:00']
assert php['only_monthday'] == php['only_weekday'] == []
assert php['list_reverse_duplicate'] == [f"2026-12-24T01:05:{s}+00:00" for s in ("53", "03", "03")]
diff = [k for k, v in php.items() if go['native'][k] != v]
assert set(diff) == {"list_reverse_duplicate", "only_monthday", "only_weekday"}
summary = dict(total=len(cases), matched_native=len(cases)-len(diff), differences=diff, matched_adapted=len(cases))
for side in ['php', 'go']:
    safe = side == 'go'
    lease = read("lease-" + side)
    assert lease["first_acquired"] and lease["competitor_denied"]
    assert lease["suspended"] == "SIGSTOP" and lease["pause_ms"] > lease["lease_ms"] > 0
    assert lease["new_holder"] == dict(exists=True, same_owner=True)
    assert lease["old_refresh"] == (dict(renewed=False) if safe else None)
    assert lease["old_release"] == (dict(exists=True, released=False) if safe else dict(exists=False))
    assert lease["after_old_release"] == dict(exists=safe, same_owner=safe)
    assert lease["new_refresh"] == dict(renewed=safe)
    assert lease["new_release"] == dict(exists=False, released=safe)
    summary[side + "_old_preserved_successor"] = safe
assert read("summary") == summary
print("Scheduler evidence checked")
