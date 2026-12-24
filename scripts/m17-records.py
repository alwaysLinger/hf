"""Check the M17 evidence and rebuild only this stage's 108-component table."""
import argparse
import csv
import io
from pathlib import Path

root = Path(__file__).resolve().parents[1]
out = root / "plans/m17"
previous = root / "plans/m16"
versions = {"126": "1.26.12", "127": "1.27.0"}

# package, entry point, evidence, verified scope, remaining boundaries
updates = """config|config/options.go|core|严格解码带标签的结构体和时长，校验错误保留分类且不打印输入|仅处理明确声明的标量和嵌套结构体
context|invocation/invocation.go|core|四种入口及嵌套调用独立保存 contextx 和作用域，保留父级取消、追踪和期限|跨进程仍需显式封装元数据
di|di/resource.go|core|统一资源构造和逆序释放，部分失败和瞬时构造错误可识别|仅托管显式提供释放函数的构造器
http-server|web/web.go|demo|HTTP 绑定服务，与其他三个入口同用 Processor，非法输入返回 422|示例是开放表单，部署前须补鉴权
server|kernel/app.go|live|从独立目录启动同一个二进制，服务与两类消费者收到 SIGTERM 后正常退出|进程托管仍由部署系统负责
framework|internal/compiler/render.go|demo|独立服务包启用、同名接口隔离，卸载后其他组件与共享传输继续运行|需显式声明外部依赖和提供传输
contract|internal/apicheck/compatibility.go|api|核对 M16 所有公开记录及包名、方法集、字段顺序与可比性|仅静态规则和选定平台，不推断业务语义完全兼容
code-parser|internal/compiler/entrypoint.go|core|识别 options、rpc、job 声明，签名、路径或同名入口冲突时保持旧装配|动态注册冲突仍由运行时拒绝
command|cmd/hf/service.go.tmpl|demo|同一调用链支持服务命令、消息编码与消费，校验哨兵和取消信号|命令编排由应用决定
devtool|cmd/hf/project.go|core|创建服务自动补齐共享注册，在第二个模块冲突时回退并保留用户文件|同时修改同一工程需由调用方串行化
testing|fixtures/m17/entries_test.go.tmpl|demo|32 组并发输入各经 4 个入口，核对处理结果和错误映射|应用级并发测试，非吞吐或容量基准
database|starter/catalog/catalog.go|live|资源构造接入应用后迁移、写入和读取 MySQL 商品|复用 M16 的不可变模型
redis|scaffold/modules/app/queue.go.tmpl|live|模拟消费者丢失确认，真实 Redis Streams 自动接管后待确认记录从 1 降为 0|通过 XCLAIM 设置测试空闲时长，未等待完整租约
async-queue|queue/worker.go|live|生成 Job 可由独立进程消费，重投得到相同内容，未知任务保留待确认|至少一次交付，重试上限按单次投递计算
json-rpc|rpc/server.go|demo|声明式 RPC 注入共享实现与独立调用对象，参数错误映射为 -32602|注册时仍校验 JSON 合约，仅覆盖 JSON-RPC"""

checks = {
    "core": ["TestM17OptionsDecode", "TestM17OptionsTypes", "TestM17OptionsSchema", "TestM17OptionsValidation",
             "TestM17Resource", "TestM17InvocationLifetime", "TestM17InvocationBoundaries",
             "TestM17InvocationRPCFailure", "TestM17InvocationJobCleanup", "TestM17InvocationReliable",
             "TestM17APICompatibility","TestM17ServiceRollback",
             "32 independent invocations", "HTTP -> command -> RPC -> two job attempts",
             "resource rollback, joined errors and transient cleanup verified",
             "9 breaking changes rejected", "occupied hfjobs preserved", "invalid signatures and options path rejected"],
    "demo": ["TestM17FourEntries", "TestM17InvalidSettings", "32 concurrent inputs x 4 entry points",
             "invalid input mapped to HTTP 422, RPC -32602", "app: OK",
             "deployed consumer handled generated message", "external service removed; other service and shared transports retained"],
    "live": ["assembly OK (39 declarations, 16 constructors)", "app: OK",
             "command, HTTP and RPC use verified config", "MySQL create and cached read passed",
             "Redis Streams: XAUTOCLAIM", "XPENDING 1 -> 0 after ACK", "duplicate delivery projected the same bytes",
             "unknown job left pending; errors redacted; SIGTERM exit 0 for serve, jobs:work and worker"],
    "api": ["public API matches api.txt (1163 declarations and fields)",
            "public API compatible: 1163 previous entries, 21 additions, 237 baseline contracts checked"],
    "upgrade": ["module zip passed x/mod validation", "M16 offline -> current module -> M16 offline: original manifest and tests restored"],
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
    source = previous / "Hyperf_Go_M16_108组件迁移进度.csv"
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
            refs = "plans/m17"
            row[4:11] = ["M17 专项验证", "src/" + entry, result, limit, refs,
                         *[f"plans/m17/{suite}-go{tag}.txt" for tag in versions]]
        if row[4] == "待专项验证":
            raise SystemExit(f"Missing M17 case for {name}")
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
                                 ("Hyperf_Go_M17_108组件迁移进度.csv", matrix(), "utf-8-sig")):
        path = out / name
        if args.check:
            if path.read_text(encoding=encoding) != text:
                raise SystemExit("Review stale M17 record: " + name)
        else:
            path.write_text(text, encoding=encoding)
    print("M17: 108 components, 15 targeted rows, 10 Go logs and API delta verified")
