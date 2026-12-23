"""Incremental cost of an optional tool T on existing Go projects B. Python 3.10+."""
import argparse
import csv
import json
import math
from collections import defaultdict
from pathlib import Path
from statistics import mean

ROOT = Path(__file__).resolve().parent
NAMES = ("服务代号", "独立使用方代号", "组别", "同类任务", "配对编号", "月均同类次数", "兑现比例",
         "接入额外延迟月数", "B任务编号", "T任务编号", "两侧同标准通过", "确认采用", "复核人代号", "证据索引")
LABOR = ("实现分钟", "复核分钟", "返工分钟", "排错分钟", "误报分诊分钟", "其他分诊分钟")
SIDE = LABOR + ("误报数", "每次额外费用元")
COLUMNS = list(NAMES) + [side + k for side in 'BT' for k in SIDE]


def check(ok, why):
    if not ok:
        raise ValueError(why)


def effort(grade):
    with (ROOT / "assumptions.csv").open(encoding="utf-8-sig", newline="") as f:
        data = {r["代码"]: float(r[grade]) for r in csv.DictReader(f)}
    check(all(x >= 0 and math.isfinite(x) for x in data.values()), "成本参数不能为负或空")
    return sum(data["T0" + str(i)] for i in range(1, 6)), data["S07"], data["T06"], data["T07"]


def budget(n, grade="中", rate=50000, capacity=60, pilot=10, credit=10, sunk=False):
    """Keep the same calendar deadline even for a prospective continue/stop decision."""
    initial, join, maintenance, cash = effort(grade)
    check(n > 0 and rate > 0 and capacity > 0 and math.isfinite(rate + capacity), "规模、费率、月人力容量须为正")
    check(0 <= credit <= pilot <= 10 and credit <= initial, "抵扣人日须在 0 至 G0 实际人日之间，G0 上限 10 人日")
    nominal = initial + n * join + pilot - credit
    launch = math.ceil(round(nominal / capacity, 10))
    check(0 < launch < 36, "36 个月内没有完整使用月，无法给出回本阈值")
    productive = 36 - launch
    cost = (nominal - (pilot if sunk else 0)) * rate / 20
    cost += productive * (maintenance * rate / 20 + cash * 10000) / 12
    return dict(服务数=n, 档位=grade, 口径="继续决策" if sunk else "全程", G0人日=pilot, 可抵扣人日=credit,
                含试点总建设人日=nominal, 交付月=launch, 完整使用月=productive,
                增量元=cost, 每服务每使用月需兑现小时=cost * 160 / (rate * productive * n))


def write_thresholds(path, rate, capacity, pilot):
    rows = [budget(n, g, rate, capacity, pilot, credit, sunk)
            for g in ("中", "低", "高") for n in (2, 5, 10)
            for sunk in (False, True) for credit in (pilot, 0)]
    with path.open("w", encoding="utf-8-sig", newline="") as f:
        writer = csv.DictWriter(f, fieldnames=list(rows[0]))
        writer.writeheader()
        for row in rows:
            writer.writerow({k: round(v, 6) if isinstance(v, float) else v for k,v in row.items()})


def load_pairs(path):
    with path.open(encoding="utf-8-sig", newline="") as f:
        reader = csv.DictReader(f)
        check(reader.fieldnames == COLUMNS, "字段或顺序有变，请与 paired.csv 比较")
        return list(reader)


def evaluate(rows, rate=50000, capacity=60, grade="中", pilot=10, credit=10, sunk=False):
    services, classes, pairs = {}, {}, defaultdict(list)
    used_tasks, pair_ids = set(), set()
    seen = {"调参": set(), "留出": set()}
    if not rows:
        return {"可用配对": 0, "判定": "无法认定", "原因": "尚无经复核的真实人工、任务频次和采用记录"}
    for i, row in enumerate(rows, 2):
        prefix = f"第 {i} 行"
        check(None not in row and all((row.get(c) or "").strip() for c in COLUMNS), prefix + "有空值或多余列")
        r = {k: v.strip() for k, v in row.items()}
        def num(k, integer=False):
            try:
                value = float(r[k])
            except ValueError:
                raise ValueError(prefix + k + "应为数值") from None
            check(math.isfinite(value) and value >= 0 and (not integer or value.is_integer()), prefix + k + "无效")
            return int(value) if integer else value

        check(r["两侧同标准通过"] == r["确认采用"] == "是", prefix + "未通过同等验收或尚未确认采用，不能核定")
        sid, owner, arm = r["服务代号"], r["独立使用方代号"], r["组别"]
        check(arm in seen, prefix + "组别限调参或留出")
        seen[arm].add(owner)
        service = (owner, arm, num("接入额外延迟月数", True))
        check(services.setdefault(sid, service) == service, prefix + "同服务归属、组别或投用时间有冲突")
        group = (sid, r["同类任务"])
        params = (num("月均同类次数"), num("兑现比例"))
        check(params[1] <= 1 and classes.setdefault(group, params) == params, prefix + "比例超过 1 或同类任务口径冲突")
        pair = (sid, r["配对编号"])
        check(pair not in pair_ids, prefix + "重复配对")
        pair_ids.add(pair)
        times, fees, fps = [], [], []
        for side in "BT":
            task = (sid, r[side + "任务编号"])
            check(task not in used_tasks, prefix + "同一任务重复使用")
            used_tasks.add(task)
            times.append(sum(num(side + k) for k in LABOR))
            check(times[-1] > 0, prefix + "需记录真实人工分钟")
            fees.append(num(side + "每次额外费用元"))
            fps.append(num(side + "误报数", True))
            check(fps[-1] > 0 or num(side + "误报分诊分钟") == 0, prefix + "误报数与分诊分钟不一致")
        pairs[group].append((times[0]-times[1], fees[0]-fees[1], fps[0], fps[1]))

    check(all(seen.values()) and seen["调参"].isdisjoint(seen["留出"]), "需要独立的调参和留出使用方")
    summary = budget(len(services), grade, rate, capacity, pilot, credit, sunk)
    by_service = []
    for sid, (_, arm, delay) in services.items():
        months = max(0, summary["完整使用月"]-delay)
        hours = money = 0.
        fp_b = fp_t = samples = 0
        for group, values in pairs.items():
            if group[0] != sid:
                continue
            freq, realized = classes[group]
            minutes, cash, base_fp, trial_fp = zip(*values)
            delta = mean(minutes)
            # A cost increase remains a cost even if extra capacity cannot be monetized.
            hours += freq * (min(delta, 0) + realized * max(0, delta)) / 60
            money += freq * mean(cash)
            fp_b += sum(base_fp)
            fp_t += sum(trial_fp)
            samples += len(values)
        value = (hours * rate / 160 + money) * months
        by_service.append(dict(服务=sid, 组别=arm, 配对数=samples, B样本误报数=fp_b, T样本误报数=fp_t,
                               完整使用月=months, 月净兑现小时=hours, 月现金差额元=money, 累计收益元=value))
    # The reference threshold assumes simultaneous adoption, so show actual service-months separately.
    summary["同步接入每服务每使用月需兑现小时"] = summary.pop("每服务每使用月需兑现小时")
    service_months = sum(x["完整使用月"] for x in by_service)
    net = sum(x["累计收益元"] for x in by_service) - summary["增量元"]
    return dict(可用配对=len(rows), 判定="按录入参数覆盖增量" if net >= 0 else "按录入参数未覆盖增量",
                备注="仅为经济测算。独立检出、证据质量和维护承诺仍待人工复核。",
                预算=summary, 逐服务=by_service, 合计服务月=service_months, 净额元=net)


def main():
    parser = argparse.ArgumentParser(description="已有 Go 服务上 T 相对 B 的 36 个月增量")
    parser.add_argument("--pairs", type=Path, default=ROOT/"paired.csv")
    parser.add_argument("--thresholds", type=Path)
    parser.add_argument("--rate", type=float, default=50000, help="每有效人月元")
    parser.add_argument("--capacity", type=float, default=60, help="建设总人日/月")
    parser.add_argument("--grade", choices=list("低中高"), default="中")
    parser.add_argument("--pilot", type=float, default=10, help="G0 人日，默认按上限试算")
    parser.add_argument("--credit", type=float, help="可抵扣人日，默认为 G0 全部")
    parser.add_argument("--sunk", action="store_true", help="只考虑继续投入，排除已实付的 G0")
    a = parser.parse_args()
    try:
        credit = a.credit if a.credit is not None else a.pilot
        budget(2, a.grade, a.rate, a.capacity, a.pilot, credit, a.sunk)
        if a.thresholds:
            check(a.thresholds.resolve() not in {a.pairs.resolve(), (ROOT/"paired.csv").resolve(), (ROOT/"assumptions.csv").resolve()}, "输出路径与输入冲突")
            write_thresholds(a.thresholds, a.rate, a.capacity, a.pilot)
        out = evaluate(load_pairs(a.pairs), a.rate, a.capacity, a.grade, a.pilot, credit, a.sunk)
        print(json.dumps(out, ensure_ascii=False, indent=2))
    except (ValueError, OSError, KeyError) as exc:
        parser.error("无法认定，" + str(exc))


if __name__ == "__main__":
    main()
