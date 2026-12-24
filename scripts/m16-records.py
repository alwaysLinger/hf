"""Check the M16 evidence and rebuild only this stage's 108-component table."""
import argparse
import csv
import io
from pathlib import Path

root = Path(__file__).resolve().parents[1]
out = root / "plans/m16"
previous = root / "plans/m15"
versions = {"126": "1.26.12", "127": "1.27.0"}

# package, entry point, evidence, verified scope, remaining boundaries
updates = """config|config/profile.go|core|显式开启多环境文件，验证提供者顺序、类型覆盖与文件错误脱敏|仅读取可信目录的一组 JSON，环境变量只覆盖已声明的标量
framework|scaffold.go|demo|最小应用空缓存生成，完整服务固定模块安装，按需装配五组应用|附带数据库或队列时需获取 Go 驱动依赖，固定版本使用本地代理演练
devtool|cmd/hf/build.go|core|生成语法检查和构建前校验，部署文件仅程序与 SHA256SUMS|不覆盖 dist，校验值不代表发布者签名
command|scaffold/modules/app/base.go.tmpl|demo|独立二进制切换环境并打印组件，组合 API、RPC 及组件命令|命令角色由调用者分别启动
testing|scaffold_test.go|core|枚举 64 种输入进行语法和 JSON 检查，依赖版本与主模块比对|未逐一启动 64 种输入
server|kernel/app.go|live|外置生产配置，服务重启回读和三种长驻进程 SIGTERM 正常退出|本地独立进程，无生产滚动发布
http-server|scaffold/modules/app/base.go.tmpl|live|Redis 失联时存活 200 和就绪 503，HTTP 写入及错误码|示例采用公开表单，面向隔离环境
database|starter/catalog/catalog.go|live|MySQL 建表两次、并发幂等创建与同 ID 不同名称冲突|单一不可变商品模型，未覆盖任意表迁移
cache|starter/catalog/catalog.go|live|Redis 未命中读 MySQL，二次读取命中，校验缓存条目|只演示不可变对象，未实现更新失效
redis|scaffold/modules/app/redis.go.tmpl|live|单进程缓存和任务共用客户端，独立进程共享相同命名空间|隔离单机 Redis，未验证集群
async-queue|starter/tasks/tasks.go|live|商品转任务，独立消费者写入结果，重投与冲突校验|示例只接受字符串，业务副作用需另做幂等
crontab|starter/tasks/schedule.go|live|单次触发与未来 UTC 秒自动调度，共用任务处理器与去重|单一规则，按秒执行，无历史补跑
json-rpc|scaffold/modules/app/rpc.go.tmpl|live|HTTP 与 JSON-RPC 共用商品查询，空参数 ping 与商品请求通过|只测试 HTTP 上的 JSON-RPC 2.0
metric|scaffold/modules/app/metrics.go.tmpl|live|验证 HTTP 进程五类计数，任务 ID 不进入指标|不聚合多进程
tracer|telemetry/signals.go|live|验证 RPC 到缓存到 SQL 及 HTTP 到生产者到消费者的父子跨度|使用本地结构化日志，未启用远端导出"""

checks = {
    "core": ["TestM16StarterSelection", "TestM16StarterCombinations", "TestM16StarterDependencies",
             "TestM16ProfileLayers", "TestM16ProfileValidation", "TestM16ProfileEnvironment", "TestM16CompilerProfile",
             "TestM16BuildProject", "TestM16BuildDestination", "TestM16CatalogValidation", "TestM16CatalogCacheHit",
             "TestM16CatalogSQLFailure", "TestM16TasksValidation", "TestM16TasksInvalidDelivery", "TestM16TasksRulesAndCancellation",
             "64 feature selections rendered", "verified standalone app and SHA256SUMS with external config",
             "duplicate and external config profiles rejected", "invalid profile files rejected without disclosing values"],
    "demo": ["empty cache minimal, relocated binary, profile precedence, missing file and redaction passed",
             "API router, RPC registration and component co-exist with metrics",
             "features=http,orm,cache", "features=http,queue,schedule",
             "five component selections built; invalid projects leave no destination",
             "pinned service without replace, absent framework packages cannot silently upgrade"],
    "live": ["TestM16CatalogLive", "TestM16TasksLiveDelivery", "TestM16TasksLiveSchedule",
             "one create, idempotent replays and conflict", "Redis miss -> SQL -> hit", "app: OK",
             "Redis unavailable: live 200, ready 503", "HTTP 201/200/409/422/400",
             "independent worker, replay, conflict, manual and automatic UTC ticks, Prometheus roles verified",
             "trace RPC -> cache -> SQL", "trace HTTP -> producer -> consumer", "SIGTERM exit 0 for serve/worker/schedule"],
    "upgrade": ["module zip passed x/mod validation", "M15 offline -> current module -> M15 offline: original manifest and tests restored"],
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
    source = previous / "Hyperf_Go_M15_108组件迁移进度.csv"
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
            refs = "plans/m16"
            row[4:11] = ["M16 专项验证", "src/" + entry, result, limit, refs,
                         *[f"plans/m16/{suite}-go{tag}.txt" for tag in versions]]
        if row[4] == "待专项验证":
            raise SystemExit(f"Missing M16 case for {name}")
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
                                 ("Hyperf_Go_M16_108组件迁移进度.csv", matrix(), "utf-8-sig")):
        path = out / name
        if args.check:
            if path.read_text(encoding=encoding) != text:
                raise SystemExit("Review stale M16 record: " + name)
        else:
            path.write_text(text, encoding=encoding)
    print("M16: 108 components, 15 targeted rows, 8 Go logs and API delta verified")
