"""Validate the M18 observations and generate the compact performance table."""
import argparse
import csv
import io
import json
import math
from pathlib import Path
from statistics import median

root = Path(__file__).resolve().parents[1]
out = root / "plans/m18"
previous = root / "plans/m17"
versions = {"126": "1.26.12", "127": "1.27.0"}

# package, code, evidence, scope, remaining boundary
updates = """config|config/deployment.go|core|受限目录凭据、轮换、冲突及两段停机宽限预算|重新装配时读取，外部进程管理器负责硬超时
context|internal/acceptance/soak_test.go|race|四种调用复用父级上下文且互不覆盖|Job 为进程内调用
di|internal/acceptance/soak_test.go|bench|每档核对作用域收支、退出释放与依赖隔离|不统计业务自有资源
http-server|kernel/app.go|core|并发摘流后拒绝新请求，在途完成，保留明确的存活探针|绕开框架 handler 需自行接入
server|application/serve.go|core|监听关闭、升级回收异常、超时与连接回收|拒绝退出的处理器仍需外部监督
exception-handler|internal/acceptance/soak_test.go|race|每档注入 HTTP 500 和 422 并检查后续流量|只覆盖受控异常
framework|scaffold/modules/app/base.go.tmpl|deploy|production 装配与部署前预检、故障就绪恢复|示例授权策略仍由业务补足
contract|internal/apicheck/compatibility.go|api|以 M17 源码和 1184 条历史声明对照|不证明全部语义兼容
signal|kernel/deploy.go|deploy|真实 SIGTERM 后先摘流，再退出|进程取消不能保证非协作代码返回
command|scaffold/modules/app/queue.go.tmpl|queue|从标准输入投递，按代次重放、查询队列状态|命令输出隐藏任务正文，任务 ID 不应含机密
devtool|cmd/hf/project.go|deploy|doctor 识别凭据冲突，构建独立部署包|不执行自定义业务构造器
testing|internal/acceptance/soak_test.go|bench|多个并发档采样请求延迟、吞吐和回收趋势|同进程闭环，不能外推生产容量
database|scaffold/modules/app/base.go.tmpl|deploy|挂载 DSN 后部署 schema，预检和就绪探测读取 MySQL|不测试数据库故障转移
redis|queue/redisstream/redis.go|queue|专属组确认后删除凭据，所有权与多消费组保护|不提供集群高可用
async-queue|queue/reliable/queue.go|queue|真实杀进程恢复、持久重试、同 ID 冲突和并发死信重放|外部副作用仍须幂等"""

checks = {
    "core": ["TestM18MountedSecrets", "TestM18DeploymentBudget", "TestM18DrainDeadline",
             "TestM18DrainFaults", "TestM18DrainHijacked", "TestM18DrainAdmission", "TestM18DrainDynamicRoutes",
             "TestM18CanceledAdmin", "TestM18ExclusiveOptIn", "32 drain signals", "real hijacked socket retained"],
    "queue": ["TestBlockedRenewalCancelsHandler", "stalled renewal: handler canceled before socket resumed, pending=1",
              "TestLiveGenerationAndStats", "TestLiveExclusiveAck", "16 contenders, one replay winner",
              "stale ACK fenced", "same ID before/after completion: one attempt", "SIGKILL inside handler",
              "retry preserved across restart; exhausted after 3 attempts; dead=1", "generation 0 replayed once",
              "stale replay refused", "generation 1 succeeded", "unknown handler parked immediately"],
    "deploy": ["app: OK", "mounted secrets and doctor OK", "insufficient shutdown budget refused before LISTEN",
               "MySQL schema and authenticated Redis verified", "readiness 200 -> 503 -> 200",
               "liveness 200, same PID", "draining readiness 503, business 503, liveness 200, clean exit 0"],
    "api": ["public API matches api.txt (1184 declarations and fields)", "public API compatible: 1184 previous entries, 10 additions, 241 baseline contracts checked"],
    "upgrade": ["module zip passed x/mod validation", "M17 offline -> current module -> M17 offline: original manifest and tests restored"],
    "race": ["TestM18Soak", "race=1", "M18_OK waves=3"],
    "bench": ["TestM18Soak", "race=0", "M18_OK waves=9"],
    "soak": ["TestM18Soak", "race=0", "M18_OK waves=30"],
}

def performance():
    buf = io.StringIO()
    writer = csv.writer(buf, lineterminator="\n")
    writer.writerow(["go", "workers", "waves", "cycles", "seconds", "calls_per_second",
                     "http_p99_us_median", "command_p99_us_median", "rpc_p99_us_median", "job_p99_us_median"])
    for suite, seconds, rounds in (("soak", 10, 10), ("bench", 4, 3), ("race", 4, 1)):
        for tag, version in versions.items():
            if suite == "soak" and tag != "127":
                continue
            path = out / f"{suite}-go{tag}.txt"
            text = path.read_text()
            config = f"M18_CONFIG seconds={seconds} workers=[1 16 64] rounds={rounds} GOMAXPROCS=4 race={int(suite=='race')}"
            def samples(key):
                return [json.loads(line.split(key+" ", 1)[1]) for line in text.splitlines() if key+" " in line]

            rows = samples("M18_WAVE")
            if config not in text or len(rows) != rounds * 3:
                raise SystemExit(f"{path.name}: wrong load profile")
            before, = samples("M18_BEFORE")
            after, = samples("M18_AFTER")
            if any(after[key] > before[key] + cap for key, cap in [("fd", 8), ("goroutines", 8), ("heap_bytes", 32 << 20)]):
                raise SystemExit(f"{path.name}: unexpected resource delta")
            cycles = 0
            for i, row in enumerate(rows):
                cycles += row["cycles"]
                elapsed = row["seconds"]
                count = 4 * cycles + i + 5
                if (row["round"] != i // 3 + 1 or row["workers"] != (1, 16, 64)[i % 3] or
                        row["cycles"] < row["workers"] or elapsed < seconds or
                        not math.isclose(row["calls_per_second"], 4 * row["cycles"] / elapsed) or
                        count != row["scopes_opened_total"] or count != row["scopes_closed_total"]):
                    raise SystemExit(f"{path.name}: invalid wave {i+1}")
                for kind in ("http", "command", "rpc", "job"):
                    a, b, c = row["p50_p95_p99_ns"][kind]
                    if not 0 <= a <= b <= c:
                        raise SystemExit(f"{path.name}: inconsistent latency")
            summary = (f"M18_OK waves={len(rows)} cycles={cycles} measured_calls={cycles*4} rejected_422={len(rows)} "
                       f"injected_500={len(rows)} unexpected_errors=0 scopes_opened={count} scopes_closed={count} "
                       "workers_joined=1 closed_pipe_fds=2")
            if summary not in text:
                raise SystemExit(f"{path.name}: inconsistent summary")
            if suite == "bench":
                for n in (1, 16, 64):
                    group = [r for r in rows if r["workers"] == n]
                    seconds_sum = sum(r["seconds"] for r in group)
                    total = sum(r["cycles"] for r in group)
                    p99 = [median(r["p50_p95_p99_ns"][kind][2] for r in group) for kind in ("http", "command", "rpc", "job")]
                    writer.writerow([version, n, len(group), total, f"{seconds_sum:.4f}", f"{total*4/seconds_sum:.2f}",
                                     *[f"{v/1000:.3f}" for v in p99]])
    return buf.getvalue()


def verify():
    for suite, required in checks.items():
        for tag, version in versions.items():
            if suite == "soak" and tag != "127":
                continue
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
    source = previous / "Hyperf_Go_M17_108组件迁移进度.csv"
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
            refs = "plans/m18"
            row[4:11] = ["M18 专项验证", "src/" + entry, result, limit, refs,
                         *[f"plans/m18/{suite}-go{tag}.txt" for tag in versions]]
        if row[4] == "待专项验证":
            raise SystemExit(f"Missing M18 case for {name}")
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
                                 ("baseline.csv", performance(), "utf-8"),
                                 ("Hyperf_Go_M18_108组件迁移进度.csv", matrix(), "utf-8-sig")):
        path = out / name
        if args.check:
            if path.read_text(encoding=encoding) != text:
                raise SystemExit("Review stale M18 record: " + name)
        else:
            path.write_text(text, encoding=encoding)
    print("M18: 108 components, 15 targeted rows, 15 Go logs and API delta verified")
