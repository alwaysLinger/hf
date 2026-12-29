"""Recompute first-release work packages from two CSVs. Python >=3.10, stdlib.
python3 estimate.py --out workpackages.csv
python3 estimate.py --matrix ../mapdata.json --out checked.csv
"""
import argparse
import csv
import json
from pathlib import Path

HERE = Path(__file__).resolve().parent
SCENARIOS = ("低", "中", "高")
DAYS_PER_MONTH = 20
REV = "111f4122bbd2551726df980a01c040e88bdb4d09"


def read_csv(name):
    with (HERE / name).open(encoding="utf-8-sig", newline="") as fp:
        return list(csv.DictReader(fp))


def require(truth, message):
    if not truth:
        raise ValueError(message)


def calculate(matrix=None):
    components = read_csv("components.csv")
    assumptions = read_csv("assumptions.csv")
    names = {c["组件"] for c in components}
    require(len(components) == len(names) == 108, "组件归属缺失或重复")
    require(sum(int(c["源文件数"]) for c in components) == 1967, "源文件数不匹配")
    require(sum(int(c["测试文件数"]) for c in components) == 456, "测试文件数不匹配")
    require(sum(int(c["切面数"]) for c in components) == 27, "切面数不匹配")
    for c in components:
        require("/blob/" + REV + "/src/" + c["组件"] + "/" in c["源码示例"], c["组件"])
    if matrix:
        original = json.loads(Path(matrix).read_text(encoding="utf-8-sig"))
        ref = {p["n"]: p for p in original}
        require(len(original) == 108 and names == ref.keys(), "第一轮组件集合不符")
        for c in components:
            p = ref[c["组件"]]
            for key, label in (("files", "源文件数"), ("tests", "测试文件数"), ("aspects", "切面数"),
                               ("source", "源码示例"), ("doc", "固定版文档"), ("strategy", "第一轮策略"),
                               ("domain", "第一轮领域"), ("title", "功能"), ("p", "第一轮顺序")):
                require(str(p[key]) == c[label], c["组件"] + " " + label)
    by_id = {g["工作包编号"]: [] for g in assumptions}
    require(len(by_id) == len(assumptions) == 19, "工作包缺失或重复")
    for c in components:
        by_id[c["工作包编号"]].append(c)
    require(len(by_id["W18"]) == 8 and not by_id["W19"], "替代包或横向重复归属")
    table = []
    for g in assumptions:
        code = g["工作包编号"]
        items = by_id[code]
        require(items or code == "W19", "组件归属为空 " + code)
        units = [u.strip() for u in g["代表单元清单"].split("｜")]
        require(all(units) and len(units) == len(set(units)), "代表单元为空或重复 " + code)
        row = {"工作包编号": code, "工作包": g["工作包"], "组件数": len(items), "单元数": len(units)}
        for key in ("固定人日", "单元人日"):
            values = [int(g[key+t]) for t in SCENARIOS]
            require(values == sorted(values) and values[0] >= 0, "人日参数异常 " + code)
            row.update({key+t: int(g[key+t]) for t in SCENARIOS})
        for t in SCENARIOS:
            days = row["固定人日"+t] + len(units)*row["单元人日"+t]
            row["总人日"+t] = days
            row["总人月"+t] = f"{days / DAYS_PER_MONTH:.2f}"
        row["归属组件"] = "、".join(c["组件"] for c in items) or "跨包，不另分配组件"
        table.append(row)
    total = {"工作包编号": "TOTAL", "工作包": "首次发布合计", "组件数": len(components),
             "单元数": sum(r["单元数"] for r in table)}
    for t in SCENARIOS:
        for key in ("固定人日", "总人日"):
            total[key+t] = sum(r[key+t] for r in table)
        total["总人月"+t] = f"{total['总人日'+t] / DAYS_PER_MONTH:.2f}"
    return table + [total]


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--matrix", type=Path, help="Optional first-round mapdata.json")
    parser.add_argument("--out", type=Path, default=HERE / "workpackages.csv")
    args = parser.parse_args()
    table = calculate(args.matrix)
    with args.out.open("w", encoding="utf-8-sig", newline="") as fp:
        writer = csv.DictWriter(fp, fieldnames=table[0].keys())
        writer.writeheader()
        writer.writerows(table)
    print(json.dumps(table[-1], ensure_ascii=False))


if __name__ == "__main__":
    main()
