"""Verify the historical matrix, both raw archives, and the published M51 tables."""
import argparse
import csv
from hashlib import sha256
import io

from m51_report import ARMS, replay
from m51_study import LOADS, PLAN, STABLE, check

PRIOR = PLAN.parent/"m50/Hyperf_Go_M50_108组件迁移进度.csv"
MATRIX = PLAN/"Hyperf_Go_M51_108组件迁移进度.csv"
CASES = {
    "context": "按 ID 核对请求和任务作用域隔离",
    "di": "检查请求内实例复用、打开与关闭计数及在途归零",
    "http-server": "四类回环请求的状态、返回值、ID 和耗时",
    "framework": "固定提交安装独立应用，核对进程、退出和资源释放",
    "database": "默认池下逐笔核对收件和入账，记录连接及提交耗时",
    "cache": "逐请求核对缓存返回值，短测停机拒绝与恢复",
    "redis": "连接交接、重连、代号归属、慢完成调用的独立队列覆盖与成本",
    "async-queue": "逐 ID 核对完成、确认、消费进度与排空",
}


def matrix(create):
    check(sha256(PRIOR.read_bytes()).hexdigest() ==
          "d2e15d359cba79d033d695aeed54590d7c9257abdc3b3e351c0b982841720423", "M50 matrix")
    with PRIOR.open(encoding="utf-8-sig", newline="") as stream:
        head, *rows = csv.reader(stream)
    names = {r[0] for r in rows}
    check(len(names) == len(rows) == 108 and {"hyperf/"+k for k in CASES} <= names, "component inventory")
    out = io.StringIO()
    writer = csv.writer(out, lineterminator="\n")
    writer.writerow(head+["M51 判定", "M51 复核范围", "M51 直接证据", "M51 后续动作"])
    for row in rows:
        scope = CASES.get(row[0].removeprefix("hyperf/"))
        evidence = ([scope, "README.md、results.md、evidence/ 各版 summary.json 和 M51 专项 CI",
                     "按本期校准判据复核长测资格，保留既有组件边界"] if scope else
                    ["未作专项复核", "沿用 M50", "沿用原剩余边界"])
        writer.writerow(row+[row[-4], *evidence])
    expected = out.getvalue().encode("utf-8-sig")
    if create and not MATRIX.exists():
        with MATRIX.open("xb") as f:
            f.write(expected)
    check(MATRIX.read_bytes() == expected, "matrix or historical evidence changed")


def table(lines, columns, rows):
    lines.extend(("", "| "+" | ".join(columns)+" |", "| "+" | ".join(["---"]+["---:"]*(len(columns)-1))+" |"))
    lines.extend("| "+" | ".join(map(str, row))+" |" for row in rows)
    lines.append("")


def ms(us):
    return f"{us/1000:.3f}"


def percentiles(cost):
    return " / ".join(ms(cost["job_us"][q]) for q in ("p50", "p95", "p99"))


def tables(results):
    lines = ["# M51 · 应用级校准复算", "",
             "表中延迟均为毫秒。A 仅公共测量，B 增加应用内探针，C 再增加描述符交接、逐 ID 代号记录与独立采样。"
             "各组使用相同工具链和配置的三次原始任务耗时计算最近秩，保留全部批次。"
             "正差表示后者更慢。对照列 AB、BC、AC 依次表示 B−A、C−B、C−A。", ""]
    for result in results:
        go = result["go"]
        lines.extend([f"## {go}", "", f"[汇总与逐笔慢调用](evidence/{go}/summary.json) · "
                      f"[分卷清单](evidence/{go}/data/manifest.json)", ""])
        costs, coverage, runs, observer, writes = [], [], [], [], []
        for mode in LOADS:
            for arm in ARMS:
                tag = mode+"/"+arm
                g = result["calibration"][mode][arm]
                changes = g["changes"]
                costs.append([tag, *(ms(g["costs"][p]["job_us"]["p99"]) for p in "ABC"),
                              *(ms(changes[k]["delta"]) for k in ("AB", "BC", "AC")),
                              "、".join(k for k, v in changes.items() if v["exceeded"]) or "—"])
                c = g["coverage"]
                coverage.append([tag, *(c[k] for k in ("n", "valid", "clock", "no_frame", "owned", "tx", "rx")),
                                 "、".join(g["blocked"]) or "—"])
            for t in result["groups"][mode]:
                tag = f'{mode}/{t["name"]} {t["profile"]}'
                for arm in ARMS:
                    s = t["resources"][arm]
                    net = s["net"]
                    runs.append([tag+" "+arm, percentiles(t["cases"][arm]),
                                 f'{sum(s["ticks"].values())/result["hardware"]["clock_ticks"]:.2f}',
                                 net["rss_kib"], net["heap_bytes"], s["growth"], net["goroutines"],
                                 net["fds"], s["peak_open"], s["idle_final"], s["closed"]])
                if "observer" in t:
                    o = t["observer"]
                    observer.append([tag, *(o["connections"][a] for a in ARMS), o["peak_active"], o["n"], o["missed"],
                                     f'{100*o["cpu_ns"]/o["span_ns"]:.3f}%', f'{o["max_gap_ns"]/1e6:.3f}',
                                     f'{o["max_clock_ns"]/1e6:.3f}', t["observed"]["errors"], t["observed"]["dropped"]])
                if "sync" in t:
                    w = t["sync"]
                    writes.append([tag, w["slots"], w["lost"], f'{100*w["lost"]/w["slots"]:.3f}%',
                                   *(f'{w["latency_ns"][q]/1e6:.3f}' for q in ("p50", "p95", "p99"))])
        lines.append("### 合并任务 p99")
        table(lines, ["组", "A", "B", "C", "AB", "BC", "AC", "双阈值超线"], costs)
        lines.extend(["### C 的慢调用覆盖与停止条件", "",
                      "每行分母为超过 20 ms 的 Redis 完成调用数。有效要求同代完整帧且时钟合格。"
                      "读写内表示在该 ID 写入至读取结束的保守区间仍有完整帧。TX、RX 列只统计这些帧中出现过非零值的调用数，"
                      "两列可以重叠。无样本或缺帧时不能推断队列为空。"])
        table(lines, ["组", "分母", "有效", "时钟", "无帧", "读写内", "TX", "RX", "阻塞原因"], coverage)
        lines.extend(["### 独立观察进程", "", "CPU 以从首帧到末帧的实耗除以墙钟时间，100% 对应一个核心。"
                      "缺槽按 4 ms 网格计算。最后两列是进程内探针的错误和丢弃数。"])
        table(lines, ["组", "detail 代数", "stock 代数", "连接峰值", "帧", "缺槽", "CPU", "最大空隙",
                      "钟差范围", "错误", "丢弃"], observer)
        lines.append("### 4 KiB 同步写")
        table(lines, ["组", "计划", "缺槽", "缺槽率", "p50", "p95", "p99"], writes)
        lines.extend(["### 逐次成本与应用资源", "", "CPU 为进程采样首末差，单位为秒。RSS 单位为 KiB，堆大小单位为字节。"
                      "Δ 表示末窗末减前窗初，堆对象按前窗末至末窗末计算。连接数是 MySQL 采样峰值、末次空闲数与累计因空闲上限关闭数。"])
        table(lines, ["组", "任务 p50 / p95 / p99", "CPU", "ΔRSS", "Δ堆", "堆对象增长", "Δ协程", "ΔFD",
                      "连接峰值", "末次空闲", "空闲关闭"], runs)
    return "\n".join(lines)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--write", action="store_true", help="create missing matrix and tables")
    args = parser.parse_args()
    matrix(args.write)
    results = []
    for version in STABLE:
        result = replay(PLAN/"evidence"/version)
        check(result["go"] == version and not result["smoke"], "wrong toolchain or mode")
        results.append(result)
        print("M51", version, result["calibration_total"], result["blocked"], result["total"])
    check(results[0]["hardware"] == results[1]["hardware"], "different machines or service parameters")
    path = PLAN/"results.md"
    expected = tables(results)
    if args.write and not path.exists():
        with path.open("x") as stream:
            stream.write(expected)
    check(path.read_text() == expected, "published tables differ from evidence")


if __name__ == "__main__":
    main()
