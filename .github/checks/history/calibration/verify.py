"""Validate M53 outcomes independently of a successful collection/archival exit."""
import argparse
import json
from pathlib import Path
import tempfile
import shutil

import m53_session as study
from m53_session import check


def reject_damage(folder):
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)/"raw"
        shutil.copytree(folder/"raw", root)
        study.report(root, True)
        for name, action in [
            ("quiet/k2/m51.json", lambda row: row.update(peer=1)),
            ("sync/k0/m51.json", lambda row: row.update(protocol="0"*64)),
            ("sync/k2/m51.json", lambda row: row["windows"][0].update(sync_count=0)),
            ("quiet/k2/detail.json", lambda row: row.update(version="v0.1.0-m51.0")),
            ("quiet/r0/run.json", lambda row: row["ledger"][-1].update(receipts=0)),
            ("quiet/r1/run.json", lambda row: row["drains"]["detail"].update(active=1)),
        ]:
            path = root/name
            raw = path.read_bytes()
            record = json.loads(raw)
            action(record)
            path.write_text(json.dumps(record))
            check(json.loads(raw) != record, "ineffective mutation "+name)
            try:
                study.report(root, True)
            except ValueError:
                continue
            else:
                raise ValueError("accepted corrupt data "+name)
            finally:
                path.write_bytes(raw)


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("folder", type=Path)
    p.add_argument("--smoke", action="store_true")
    args = p.parse_args()
    result = study.report(args.folder/"raw", args.smoke)
    saved = (args.folder/"summary.json").read_bytes()
    check(saved == (json.dumps(result, sort_keys=True, indent=2, allow_nan=False)+"\n").encode(), "summary drift")
    if args.smoke:
        check(not result["eligible"] and result["safe"] is None and result["bounded"] is None, "smoke promoted")
        check(result["calibration_total"]["http"] == 7680 and
              [result["total"][k] for k in ("http", "committed", "rejected")] == [5120, 1088, 384], "short trial totals")
        reject_damage(args.folder)
        print("M53 smoke: two cycles, replay and six counterexamples verified. No qualification.")
        return
    print("M53 calibration", result["go"], result["eligible"], result["blocked"])
    check(result["calibration_total"]["http"] == 202752 and
          result["calibration_total"]["committed"] == 50688, "incomplete calibration")
    if not result["eligible"]:
        check(result["blocked"] and not result["trials"] and result["safe"] is None, "improper M49 admission")
        print("M49 blocked. Preserved calibration only.")
        return
    print("M49 formal safety", result["safe"], "bounded", result["bounded"], "results", result["checks"])
    check(result["safe"] is True and result["bounded"] is True, "formal resource or sampling failure")
    check(len(result["trials"]) == (6 if result["checks"]["repeat_required"] else 2), "incomplete M49 pairs")


if __name__ == "__main__":
    main()
