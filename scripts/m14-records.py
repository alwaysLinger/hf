"""Check the M14 evidence and rebuild only this stage's 108-component table."""
import argparse
import csv
import io
from pathlib import Path

root = Path(__file__).resolve().parents[1]
out = root / "plans/m14"
previous = root / "plans/m13"
versions = {"126": "1.26.12", "127": "1.27.0"}

# package, entry point, evidence, verified scope, remaining boundaries
updates = """config|configcenter/file.go|demo|生成项目搬迁后热改读写策略，回滚并恢复，非法配置保留上一版|只更新显式注册的应用配置，不会自动重建容器
config-center|configcenter/center.go|core|有界历史、版本冲突、过期目标、固定、重新校验和恢复，并发恢复只提交一次|进程内存记录，重启不保留，版本比较不防止 ABA
config-etcd|configcenter/etcd.go|centers|真实 etcd 3.5.21 键值 A 和 B 切换，固定 A，拒绝非法恢复后接受 C|本机单节点 HTTP 网关，未测集群分区
config-nacos|configcenter/sources.go|centers|真实 Nacos 1.4.7 发布、固定、失败恢复和重新跟随，重复读取不再应用|单实例 HTTP v1 轮询，未覆盖鉴权续期
config-apollo|configcenter/sources.go|centers|真实 Apollo 2.4.0 读取两个命名空间，固定后恢复并处理 304|H2 预置版本，不含同命名空间经 Portal 发布
context|telemetry/measure.go|live|HTTP 上游父 ID 经 RPC 与队列传递，请求截止后消费仍关联原链|复用追踪标识，异步任务采用自己的执行预算
logger|telemetry/signals.go|live|三个进程的八条操作日志逐条匹配追踪，未采样日志仍保留|仅覆盖框架操作字段，业务日志由调用方管理
metric|telemetry/signals.go|core|固定十个角色和九十条 Prometheus 时间序列，验证桶边界及并发抓取|进程级计数，未接长驻 Prometheus 集群
tracer|telemetry/otlp/exporter.go|live|Go SDK 经 OTLP HTTP JSON 发往真实 Collector，校验八个父子节点、错误与采样|仅导出白名单追踪字段，批队列不落盘
http-server|modules/checkout/observe.go|live|订单网关按单次策略快照处理 202、403、404、409 和 503，管理请求需令牌|只监听回环，业务入口需另外配置访问控制
rpc-client|modules/checkout/services.go|live|订单查询拆分逻辑调用与单次尝试并保留父子关系|本次使用静态节点，重试和治理沿用 M13
rpc-server|modules/checkout/services.go|live|服务端从调用尝试恢复上下文，未找到订单返回业务错误|仅此强类型 JSON-RPC 方法接入示例
db|modules/checkout/services.go|live|真实 MySQL 摘要查询保留大整数和金额，空结果与操作错误分开记录|在仓储调用处显式计时，无全局 SQL 拦截
async-queue|modules/checkout/observe.go|live|Redis Streams 延迟启动消费，核对任务完成状态与待确认数，未命中订单不发布|沿用 M12 租约，客户端重发请求会创建新任务
redis|modules/checkout/observe.go|live|以任务 ID 写入带过期时间的回执，按异步链路统计写入耗时|只覆盖单实例和选定 SETNX 操作，不跟踪所有 Redis 命令"""

checks = {
    "core": ["TestSignalsCorrelation", "TestSignalsPrometheus", "TestSignalsConcurrent", "TestSignalsRecorder",
             "TestBridge", "TestBridgeNative", "TestBridgeMixedParents", "TestOTLPSDK", "TestOTLPValidation",
             "TestOTLPResponses", "TestOTLPConcurrentShutdown", "TestCenter", "TestLoop", "TestHistory",
             "TestHistoryLimits", "TestHistoryConcurrent", "TestFilePolling", "TestFileAtomic", "TestM14PolicySchema",
             "TestM14PolicySources", "TestM14PolicyControl", "10 roles, 90 series, 5 cumulative buckets",
             "16 concurrent resumes, one commit", "Apollo HTTP fixture:", "missing/invalid source and recovery verified"],
    "centers": ["TestLiveEtcd", "TestLiveNacos", "TestLiveApollo", "TestLiveHistory", "etcd: A -> B -> pinned A -> C",
                "Nacos: A -> B -> pinned A -> C", "Apollo: two namespaces, local pin and resume verified; 304 unchanged",
                "M14 config centers passed"],
    "live": ["TestOTLPCollector", "otelcol version 0.143.0", "Collector acknowledged hf.http and hf.sql",
             "stale operator rejected, pinned rollback", "Redis: both jobs done, no pending deliveries",
             "two exact receipts", "all 9 active roles", "8 linked spans across 3 processes, 8 matching logs",
             "0 unsampled exports", "last 404 before SIGTERM: 5 linked spans", "delayed job retained its trace after HTTP deadline"],
    "demo": ["TestM14Offline", "config reload, rollback, resume", "no module proxy or OpenTelemetry SDK required"],
    "upgrade": ["module zip passed x/mod validation", "M13 offline -> current module -> M13 offline: original manifest and tests restored"],
}

def verify():
    for suite, required in checks.items():
        for tag, version in versions.items():
            path = out / f"{suite}-go{tag}.txt"
            text = path.read_text()
            if [x for x in text.splitlines() if x.startswith("go version ")] != [f"go version go{version} linux/amd64"] or any(
                    x in text for x in ("--- SKIP", "FAIL", "WARNING: DATA RACE")):
                raise SystemExit(f"Review {path.name}")
            for check in required:
                expected = f"--- PASS: {check} " if check.startswith("Test") else check
                if expected not in text:
                    raise SystemExit(f"{path.name}: missing {expected}")
    old = set((previous / "api.txt").read_text().splitlines())
    new = (out / "api.txt").read_text().splitlines()
    if old - set(new) or len(new) != len(set(new)):
        raise SystemExit("Removed or duplicate public API entry. Review required.")
    return "".join("+" + line + "\n" for line in new if line not in old)

def matrix():
    source = previous / "Hyperf_Go_M13_108组件迁移进度.csv"
    header, *rows = csv.reader(io.StringIO(source.read_text(encoding="utf-8-sig")))
    overlay = {name: data for name, *data in (line.split("|") for line in updates.splitlines())}
    if len(rows) != 108 or len({row[1] for row in rows}) != 108 or len(overlay) != 15:
        raise SystemExit("Check component inventory")
    buf = io.StringIO()
    writer = csv.writer(buf, lineterminator="\n")
    writer.writerow(header)
    for row in rows:
        name = row[1].removeprefix("hyperf/")
        if name in overlay:
            entry, suite, result, limit = overlay.pop(name)
            refs = "plans/m14"
            row[4:11] = ["M14 专项验证", "src/" + entry, result, limit, refs,
                         *[f"plans/m14/{suite}-go{tag}.txt" for tag in versions]]
        if row[4] == "待专项验证":
            raise SystemExit(f"Missing M14 case for {name}")
        for item in [row[5], *row[9:11]]:
            if item and not (root / item).exists():
                raise SystemExit("Missing " + item)
        writer.writerow(row)
    if overlay:
        raise SystemExit("Unmatched components: " + str(overlay))
    return buf.getvalue()

if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--check", action="store_true")
    args = parser.parse_args()
    for name, text, encoding in (("api-additions.txt", verify(), "utf-8"),
                                 ("Hyperf_Go_M14_108组件迁移进度.csv", matrix(), "utf-8-sig")):
        path = out / name
        if args.check:
            if path.read_text(encoding=encoding) != text:
                raise SystemExit("Review stale M14 record: " + name)
        else:
            path.write_text(text, encoding=encoding)
    print("M14: 108 components, 15 targeted rows, 10 logs and API delta verified")
