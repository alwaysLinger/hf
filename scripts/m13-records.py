"""Check the M13 evidence and rebuild only this stage's 108-component table."""
import argparse
import csv
import io
from pathlib import Path

root = Path(__file__).resolve().parents[1]
out = root / "plans/m13"
previous = root / "plans/m12"
versions = {"126": "1.26.12", "127": "1.27.0"}

# package, entry point, evidence, verified scope, remaining boundaries
updates = """rpc|rpc/typed.go|core|Register 和 Invoke 校验必填字段、嵌套对象、参数顺序和结果类型|强类型契约限标量和嵌套值结构，动态结构使用原接口
rpc-client|rpc/client.go|core|错误结果清零并计入熔断，调用沿用原预算和追踪|调用者显式标记幂等性，不提供动态 PHP 代理
rpc-server|rpc/typed.go|php|接收 PHP 命名与位置参数，识别缺失、重复、大小写错误和业务异常|保留单次请求语义，未支持批处理和单向通知
json-rpc|rpc/testdata/typed.php|php|真实 Hyperf 格式化器和路径生成器双向 HTTP 互通，验证 ID、金额、追踪、错误与无效回包|PHP HTTP 端为 Swoole 夹具，未启动完整业务应用
grpc|grpc/stream.go|grpc|实际订单一元和双向流调用，取消独立流后同连接可复用|本机明文，没有断流续传与 mTLS 演练
grpc-client|grpc/stream.go|core|客户端流拦截器校验请求 ID，测试取消、错误和传输截止时间|需显式安装流拦截器，调用方负责取消或读取至 EOF
grpc-server|modules/checkout/grpc.go|interop|真实 Hyperf 客户端调用独立 shop，校验一元状态、流式顺序和退出|逐条交互，未做多机负载和生产 TLS
resource-grpc|grpc/testdata/checkout.proto|grpc|由 HTTP 写入的订单经 MySQL 查询映射为 Struct，大整数和小数保持字符串|嵌套文档使用 JSON 文本，仅覆盖当前订单映射
load-balancer|discovery/pool.go|nacos|真实双节点轮询与动态摘除，空服务列表返回 503，新节点可恢复|只验证单机双服务实例，未覆盖会话粘滞
service-governance|discovery/registration.go|discovery|同步注册，16 个并发关闭者只注销一次，保留心跳和注销错误|不同注册实例须使用不同 ID，未覆盖跨区容灾
service-governance-consul|discovery/watch.go|discovery|阻塞健康查询、快照更新和请求中途取消，本机 HTTP 协议桩|真实 Consul 与故障摘除由 Actions 独立执行
consul|discovery/watch.go|discovery|索引回退、零索引、响应错误、退避与恢复，本机 HTTP 协议桩|仅服务健康列表，未实现通用 KV Watch
service-governance-nacos|modules/checkout/services.go|nacos|真实服务注册、双实例轮询、注销、摘空和重入|Nacos HTTP v1 单节点，持续轮询
nacos|discovery/nacos.go|discovery|本机 Nacos 1.4.7 心跳、父上下文取消及下线|未测多节点与鉴权续期
retry|rpc/client.go|core|幂等请求遇 503 可重试，未声明幂等的调用和畸形响应不重试|由调用方声明读写语义
circuit-breaker|rpc/client.go|core|响应结构不匹配返回 ErrProtocol 并记入熔断器，后续调用未出网|单进程单策略，未实现分布式窗口
metric|telemetry/prometheus.go|core|Prometheus 文本导出，200 条未采样记录、50 条错误和 5 档累计桶|按进程统计操作和尝试，不代表独立 HTTP 请求数，未连接采集集群
tracer|rpc/typed_php_test.go|php|HTTP 透传请求 ID、追踪链和截止时间，验证跨语言响应|只验证现有上下文子集，未对接 OTLP
devtool|cmd/hf/project.go|demo|hf make rpc 生成多个服务和客户端，离线迁移、冲突回退和真实 HTTP 调用|旧离线项目需先升级，默认路由不含认证"""

checks = {
    "core": ["TestTypedContract", "TestTypedSchema", "TestTypedReply", "TestTypedInvoke", "TestTypedBreaker",
             "TestM13StreamControls", "TestM13StreamDrain", "TestM13ServeFailure", "TestM13Checkout",
             "TestPrometheus", "TestRPCScaffold", "TestSnapshotFailover",
             "circuit opened without retry", "200 unsampled spans, 50 errors, 5 cumulative buckets"],
    "php": ["TestHyperfTyped", "Hyperf PHP -> Go: named and positional", "Go -> Hyperf PHP: exact ID and amount"],
    "grpc": ["TestLiveCheckoutGRPC", "Find status 0/3/5, Exchange 3 ordered replies",
             "cancellation isolated, connection reused", "shared SQL repository, SIGTERM clean"],
    "interop": ["TestLiveCheckoutGRPC", "Hyperf BaseClient -> Checkout:", "1234567890123456.7890",
                "shared SQL repository, SIGTERM clean"],
    "discovery": ["TestRegistration", "TestConsulWatch", "TestConsulWatchCancel", "TestLiveNacosRegistration",
                  "16 concurrent closers withdrew once", "index rollback, zero index",
                  "HTTP fixture: initial indexed snapshot applied", "real heartbeat -> parent canceled -> withdrawn"],
    "nacos": ["TestLiveNacosRegistration", "Nacos 1.4.7 standalone", "two live providers shared calls equally",
              "membership 0/1/2/1/0/1/0; 503, 400, 404, exact ID and DECIMAL, trace and drain verified"],
    "demo": ["duplicate RPC module and command rejected", "two typed clients, two services, one POST /rpc",
             "HTTP 400/404/413/415", "existing API auth and job command retained", "RPC process: graceful stop verified"],
    "upgrade": ["module zip passed x/mod validation", "M12 offline -> current module -> M12 offline: original manifest and tests restored"],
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
    source = previous / "Hyperf_Go_M12_108组件迁移进度.csv"
    header, *rows = csv.reader(io.StringIO(source.read_text(encoding="utf-8-sig")))
    overlay = {name: data for name, *data in (line.split("|") for line in updates.splitlines())}
    if len(rows) != 108 or len({row[1] for row in rows}) != 108 or len(overlay) != 19:
        raise SystemExit("Check component inventory")
    buf = io.StringIO()
    writer = csv.writer(buf, lineterminator="\n")
    writer.writerow(header)
    for row in rows:
        name = row[1].removeprefix("hyperf/")
        if name in overlay:
            entry, suite, result, limit = overlay.pop(name)
            refs = "plans/m13" + (" + PHP 对照" if suite in {"php", "interop"} else "")
            row[4:11] = ["M13 专项验证", "src/" + entry, result, limit, refs,
                         *[f"plans/m13/{suite}-go{tag}.txt" for tag in versions]]
        if row[4] == "待专项验证":
            raise SystemExit(f"Missing M13 case for {name}")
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
                                 ("Hyperf_Go_M13_108组件迁移进度.csv", matrix(), "utf-8-sig")):
        path = out / name
        if args.check:
            if path.read_text(encoding=encoding) != text:
                raise SystemExit("Review stale M13 record: " + name)
        else:
            path.write_text(text, encoding=encoding)
    print("M13: 108 components, 19 targeted rows, 16 logs and API delta verified")
