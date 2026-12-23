"""Compare two saved snapshots. Exit 0 equal, 1 different, 2 invalid or incomparable."""
import argparse
from collections import namedtuple
import json
from pathlib import Path

Number = namedtuple("Number", "literal")  # Separate JSON numbers from strings and booleans.
REQUEST = ("method", "path", "body")
HTTP = {"case", *REQUEST, "status", "content_type", "raw"}


def require(ok):
    if not ok:
        raise ValueError()


def unique(pairs):
    obj = dict(pairs)
    require(len(obj) == len(pairs))
    return obj


def decode(text):
    obj = json.loads(text, object_pairs_hook=unique, parse_int=Number, parse_float=Number,
                     parse_constant=lambda _: require(False))
    json.dumps(obj, ensure_ascii=False).encode("utf-8")  # Reject unpaired Unicode surrogates.
    return obj


def integer(n):
    require(isinstance(n, Number))
    value = int(n.literal)  # Decimal points and exponents are invalid in integer fields.
    require(value >= 0)
    return value


def load(path, mode, keys, target):
    data = decode(Path(path).read_bytes().decode("utf-8"))
    require(isinstance(data, list) and (data or target))
    result = {}
    for row in data:
        require(isinstance(row, dict))
        key = tuple(row[k] for k in keys)
        require(all(isinstance(v, str) and v for v in key) and key not in result)
        if mode == "http":
            require(set(row) == HTTP and 100 <= integer(row["status"]) <= 599)
            require(all(isinstance(row[k], str) for k in HTTP - {"status"}))
            require(row["method"] and row["path"])
            media = row["content_type"].partition(";")[0].strip().lower()
            if media == "application/json" or media.endswith("+json"):
                row["raw"] = decode(row["raw"])
        elif mode == "drain":
            counts = {"attempts", "receipts"} if target else set()
            require(set(row) == set(keys) | {"done"} | counts and type(row["done"]) is bool)
            for k in counts:
                row[k] = integer(row[k])
        result[key] = row
    return result


def compare(mode, left, right):
    common = [k for k in left if k in right]
    if mode == "http":
        require(common == [k for k in right if k in left])
        require(all(left[k][f] == right[k][f] for k in common for f in REQUEST))
    changed = 0
    for k in common:
        a, b = left[k], right[k]
        if mode == "drain":
            attempts_ok = b["attempts"] == 0 if a["done"] else b["attempts"] >= 1
            changed += not (b["done"] and b["receipts"] == 1 and attempts_ok)
        else:
            changed += a != b
    missing, extra = len(left) - len(common), len(right) - len(common)
    print(f"missing={missing} extra={extra} changed={changed}")
    return int(missing + extra + changed > 0)


def main():
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument("mode", choices=("http", "rows", "drain"))
    parser.add_argument("--key")
    parser.add_argument("left")
    parser.add_argument("right")
    args = parser.parse_args()
    try:
        require((args.mode == "http") == (args.key is None))
        keys = args.key.split(",") if args.key is not None else ["case"]
        require(all(keys) and len(set(keys)) == len(keys))
        if args.mode == "drain":
            require(not set(keys) & {"done", "attempts", "receipts"})
        left = load(args.left, args.mode, keys, False)
        right = load(args.right, args.mode, keys, True)
        return compare(args.mode, left, right)
    except (ValueError, OSError, KeyError, RecursionError):
        print("invalid or incomparable input")
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
