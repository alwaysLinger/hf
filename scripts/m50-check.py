"""Recompute the M50 evidence, including controls, scope and rejection cases."""
import argparse
import csv
import io
import json
from pathlib import Path
import shutil
import tempfile

from m50_study import PLAN, check, digest, replay

PRIOR = PLAN.parent/"m49/Hyperf_Go_M49_108组件迁移进度.csv"
MATRIX = PLAN/"Hyperf_Go_M50_108组件迁移进度.csv"


def matrix(create):
    check(digest(PRIOR) == "2508b26bb9d6b8e5a38cb74f9e7381c9ccd7fe7400364a6225398863a59ae381", "M49 matrix")
    with PRIOR.open(encoding="utf-8-sig", newline="") as stream:
        head, *rows = csv.reader(stream)
    check(len(rows) == 108 and len({r[0] for r in rows}) == 108, "package inventory")
    out = io.StringIO()
    writer = csv.writer(out, lineterminator="\n")
    writer.writerow(head+["M50 判定", "M50 复核范围", "M50 直接证据", "M50 后续动作"])
    for row in rows:
        if row[0] == "hyperf/redis":
            scope = ["隔离 Redis 的未读回复校准，不覆盖框架客户端", "protocol.md、results.md、evidence/summary.json",
                     "另核对多连接、重连和应用探针成本"]
        else:
            scope = ["未作专项复核", "沿用 M49", "沿用原剩余边界"]
        writer.writerow(row+[row[-4], *scope])
    expected = out.getvalue().encode("utf-8-sig")
    if create and not MATRIX.exists():
        with MATRIX.open("xb") as f:
            f.write(expected)
    check(MATRIX.read_bytes() == expected, "scope or history changed")


def tables(result):
    lines = ["# M50 · 独立采样复算", "",
             "每行合并同一存储条件和观测模式的三个独立实例。耗时单位为毫秒，CPU 为相对一个核心的占用。"
             "未启用探针或同步写时用 — 表示。完整的逐次计数、最大延迟和证据摘要见 [summary.json](evidence/summary.json)。",
             "", "## 参考连接与同步写", "",
             "| 组 | PING 完成 / 漏槽 | 往返 p50 / p95 / p99 | 计划至完成 p99 | 同步写完成 / 漏槽 | 写入及同步 p99 | 采样 CPU | 最大采样空隙 |",
             "| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |"]
    groups = result["groups"]
    for tag in sorted(groups):
        g = groups[tag]
        times = " / ".join(f"{g['ping_ns'][q]/1e6:.3f}" for q in ("p50", "p95", "p99"))
        writes = f"{g['writes']} / {g['missed_writes']}" if g["write_ns"] else "—"
        sync = f"{g['write_ns']['p99']/1e6:.3f}" if g["write_ns"] else "—"
        cpu = f"{100*g['core_fraction']:.3f}%" if "core_fraction" in g else "—"
        gap = f"{g['max_gap_ns']/1e6:.3f}" if "max_gap_ns" in g else "—"
        lines.append(f"| {tag} | {g['pings']} / {g['missed']} | {times} | {g['planned_ns']['p99']/1e6:.3f} | "
                     f"{writes} | {sync} | {cpu} | {gap} |")
    lines += ["", "## 已知回复与空窗", "",
              "分相位的计数按计划发送偏移 22、73、126、220、410 ms 排列，每个相位六次。"
              "完整帧覆盖计入端口明确但读数错误的窗口。空窗误报计入错误，缺测保持未知。",
              "", "| 组 | 保留时长 | 窗口数 | 完整帧覆盖 | 检出 7 字节 | 各相位检出 | 排空后检出 0 | 各相位检出 0 | 错误及误报 |",
              "| --- | ---: | ---: | ---: | ---: | --- | ---: | --- | ---: |"]
    for tag in sorted(result["qualified"]):
        cells = groups[tag]["cells"]
        for hold in (20, 30, 50):
            total = cells[f"{hold}/all"]
            by_phase = [cells[f"{hold}/{p}"] for p in (22, 73, 126, 220, 410)]
            hits, idle = ["、".join(str(x[k].get("hit", 0)) for x in by_phase) for k in ("unread", "idle")]
            wrong = sum(total[k].get("wrong", 0) for k in ("unread", "idle"))
            lines.append(f"| {tag} | {hold} | {total['n']} | {total['covered']} | {total['unread'].get('hit', 0)} | "
                         f"{hits} | {total['idle'].get('hit', 0)} | {idle} | {wrong} |")
    lines += ["", "## 相对无独立采样的变化", "",
              "| 组 | 往返 p99 差 | 计划至完成 p99 差 | 检出及空窗 | 两路负载节拍 | 综合判定 |",
              "| --- | ---: | ---: | --- | --- | --- |"]
    for tag in sorted(result["qualified"]):
        g = groups[tag]
        latency, planned = [g["costs"][key]["delta_ns"]/1e6 for key in ("ping_ns", "planned_ns")]
        hits = all(x["ok"] for x in g["cells"].values())
        cadence = g["cadence"] and groups[tag[:-1]+"A"]["cadence"]
        labels = ["通过" if ok else "未通过" for ok in (hits, cadence, result["qualified"][tag])]
        lines.append(f"| {tag} | {latency:+.3f} | {planned:+.3f} | "+" | ".join(labels)+" |")
    lines += ["", "综合判定仅针对本次隔离测试。仅当 C 在两种存储条件下均通过时，才考虑受控的应用级验证。"
              "不能用本表判断生产连接、Redis 故障恢复或资金入账。"]
    return "\n".join(lines)+"\n"


def negatives(raw):
    with tempfile.TemporaryDirectory() as tmp:
        folder = Path(tmp)/"raw"
        shutil.copytree(raw, folder)

        def reject(name, change):
            p = folder/name
            original = p.read_bytes()
            try:
                bad = change(original)
                check(bad != original, "ineffective mutation")
                p.write_bytes(bad)
                try:
                    replay(folder, True)
                except ValueError:
                    return
                raise AssertionError("unexpected acceptance: "+name)
            finally:
                p.write_bytes(original)

        def mutate(name, update):
            def apply(original):
                data = json.loads(original)
                update(data)
                return json.dumps(data).encode()
            reject(name+"/run.json", apply)

        mutate("run00", lambda d: d["events"][0].update(pending=0))
        mutate("run00", lambda d: d["events"][0].update(stop=d["events"][0]["start"]))
        mutate("run00", lambda d: d.update(anchor=d["anchor"]+1))
        mutate("run01", lambda d: d.update(server=json.loads((folder/"run00/run.json").read_text())["server"]))
        mutate("run01", lambda d: d["system"]["config"].update(appendfsync="no"))
        mutate("run01", lambda d: d.update(client=d["workload"]["ping_port"]))
        mutate("run01", lambda d: d.update(client=d["client"] % 65535+1))
        mutate("run02", lambda d: d.update(client=d["client"]+1))
        reject("run03/sync.csv", lambda b: b.replace(b",4096\n", b",0\n", 1))
        reject("run03/sync.csv", lambda b: b.rsplit(b"\n", 2)[0]+b"\n")
        reject("run04/observer.csv", lambda b: b+b"1,2,3\n")
        reject("run05/ping.csv", lambda b: b.replace(b",7\n", b",0\n", 1))
        reject("run05/ping.csv", lambda b: b.rsplit(b"\n", 2)[0]+b"\n")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--smoke", type=Path, help="replay a short trial and run corruption controls")
    parser.add_argument("--write", action="store_true", help="derive tables and create the M50 matrix once")
    args = parser.parse_args()
    folder = args.smoke or PLAN/"evidence"
    result = replay(folder/"raw", args.smoke is not None)
    check((folder/"summary.json").read_text() == json.dumps(result, indent=2, sort_keys=True)+"\n", "summary drift")
    if args.smoke:
        check(all(v is None for v in result["qualified"].values()), "smoke verdict")
        negatives(folder/"raw")
        print("M50 smoke: six trials, 13 negative controls, no performance verdict")
    else:
        matrix(args.write)
        expected = tables(result)
        if args.write:
            (PLAN/"results.md").write_text(expected)
        check((PLAN/"results.md").read_text() == expected, "changed results")
        print("M50: 18 trials, 540 windows and 108 scope rows verified", result["qualified"])
