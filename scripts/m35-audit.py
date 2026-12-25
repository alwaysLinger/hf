"""Validate the independent M35 review against the pinned inventory and Go witnesses."""
import argparse
import csv
import json
import re
from collections import Counter
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
PLANS = ROOT / "plans"
PHP = "https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/"
FIELDS = ("Composer 包,领域,主要职责,M35 判定,优先级,已覆盖范围或判定依据,剩余边界与下一项验收,"
          "PHP 入口声明,PHP 源码,主线实现或原生方式,测试文件,代表测试,补充验证环境,专项依据,M19 判定")
DECISIONS = {"完整迁移": 0, "部分迁移": 94, "Go 原生替代": 10, "无需迁移": 2, "尚未实现": 2}
CHANGES = {"task": "部分迁移", "stdlib": "部分迁移", "ide-helper": "无需迁移", "polyfill-coroutine": "无需迁移"}


def require(condition, message):
    if not condition:
        raise SystemExit(f"M35: {message}")


def matrix(n):
    csv_path = PLANS / f"m{n}/Hyperf_Go_M{n}_108组件迁移进度.csv"
    with csv_path.open(encoding="utf-8-sig", newline="") as f:
        reader = csv.DictReader(f)
        if n == 35:
            require(reader.fieldnames == FIELDS.split(","), "review columns changed")
        return list(reader)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--upstream", type=Path, help="Hyperf source already verified by m19-records.py")
    args = parser.parse_args()
    upstream = json.loads((PLANS / "m19/upstream.json").read_text())
    old, rows = matrix(34), matrix(35)
    require(len(rows) == len(old) == len(upstream) == 108, "expected 108 packages")
    require(sum(x["php"] for x in upstream.values()) == 2011, "PHP inventory drift")
    seen, offline, conditional = set(), set(), set()
    for base, row in zip(old, rows):
        name = base["Composer 包"].removeprefix("hyperf/")
        require(name in upstream and name not in seen, name)
        seen.add(name)
        require(None not in row and all(v and v.strip() for v in row.values()), f"{name}: empty field")
        for field in ("Composer 包", "领域", "主要职责", "M19 判定", "PHP 源码", "主线实现或原生方式", "测试文件", "代表测试"):
            require(row[field] == base[field], f"{name}: drift in {field}")
        entry = upstream[name]["entry"]
        require(row["PHP 源码"] == PHP + entry, f"{name}: upstream entry")
        if args.upstream:
            source = (args.upstream / entry).read_text()
            symbol = re.escape(row["PHP 入口声明"])
            require(re.search(rf"\b(?:trait|interface|class|enum|function)\s+&?{symbol}\b", source),
                    f"{name}: missing PHP declaration")
        expected = CHANGES.get(name, base["M19 判定"])
        require(row["M35 判定"] == expected, f"{name}: review classification")
        priority = {"stdlib": "P2", "task": "P1"}.get(name, base["缺口优先级"])
        require(row["优先级"] == priority, f"{name}: review priority")
        stages = ["M19"]
        for n in (*range(20, 24), *range(27, 35)):
            field = f"M{n} " + ("代表测试" if n < 24 else "专项测试")
            if base[field].startswith("Test"):
                stages.append(f"M{n}")
        require(row["专项依据"] == " ".join(stages), f"{name}: targeted history")
        path, test, impl = row["测试文件"], row["代表测试"], row["主线实现或原生方式"]
        lane = row["补充验证环境"]
        if name in ("reactive-x", "config-aliyun-acm"):
            require((lane, impl, test) == ("无", "-", "-"), f"{name}: unsupported claim")
            continue
        if impl.startswith("src/"):
            require((ROOT / impl).is_file(), f"{name}: missing implementation")
        else:
            require(expected in ("Go 原生替代", "无需迁移"), f"{name}: Go source required")
        require(re.search(rf"^func {re.escape(test)}\(", (ROOT / path).read_text(), re.M),
                f"{name}: missing {test}")
        key = (Path(path).parent, test)
        if lane == "离线":
            require(base["M19 双版本代表测试"] == "离线通过", f"{name}: conditional witness")
            offline.add(key)
        else:
            require(lane in ("GTID", "PHP", "PostgreSQL", "消息代理", "配置中心", "服务发现", "数据服务"),
                    f"{name}: missing service")
            conditional.add(key)
    require(Counter(x["M35 判定"] for x in rows) == Counter(DECISIONS), "classification totals")
    require(len(offline) == 72 and len(conditional) == 27 and not offline & conditional, "witness totals")
    require(sum(r["专项依据"] != "M19" for r in rows) == 32, "targeted packages")
    print("M35: 108 rows, 106 with Go witnesses, 72 offline + 27 conditional distinct tests, 2 unimplemented")
    if args.upstream:
        print("M35: 108 pinned PHP entry declarations matched")


if __name__ == "__main__":
    main()
