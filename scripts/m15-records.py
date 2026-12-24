"""Check the M15 evidence and rebuild only this stage's 108-component table."""
import argparse
import csv
import io
from pathlib import Path

root = Path(__file__).resolve().parents[1]
out = root / "plans/m15"
previous = root / "plans/m14"
versions = {"126": "1.26.12", "127": "1.27.0"}

# package, entry point, evidence, verified scope, remaining boundaries
updates = """config|provider/source.go|demo|外部包 ConfigProvider 自动发现，配置影响实例切面，移除组件后不再注册|仅扫描显式标记的直接依赖包，执行配置仍须写成声明
context|di/scope.go|core|同一作用域 64 并发读共享实例，嵌套隔离、等待取消和并发环检测通过|跨协程须传原上下文，构造器不能关闭自身作用域
di|di/bind.go|core|显式接口与实现共用实例和清理，Make 新建根、依赖共享，拒绝循环和重复绑定|PHP 接口与实现分键缓存，Go 别名共享。隐式同优先级并列报错
event|kernel/scope_test.go|core|HTTP Received、Handled、Terminated 与处理器共享请求实例，终止之后关闭|事件回调需沿用同一上下文，非请求事件不自动创建作用域
http-server|modules/checkout/orders.go|shop|真实 12 笔并发请求各自注入 Request，422 校验短路，重放不重复入库|仅限 kernel.Build 生成的 HTTP 入口，独立处理器需手动创建作用域
server|kernel/app.go|shop|并发订单、真实 MySQL 与 Redis 核对后向 shop 发 SIGTERM，进程退出码为零|完成请求后关机，未模拟负载下强杀
framework|internal/compiler/components.go|demo|独立模块启用、启动和停止钩子、依赖卸载回退、禁用后原订单命令继续工作|静态装配，组件更新需重新构建，未在远程仓库发布组件
contract|internal/compiler/resolve.go|core|检查接口实现、类型别名、作用域误用和依赖环，支持通过公开别名绑定内部接口|显式绑定限导出非空接口和非延迟的具体类型构造器
code-parser|weaving/check.go|core|生成类型化接收者切面，验证优先级、同级顺序、短路、异常传播和单次委派|只处理标注的方法，不做运行时任意方法代理
command|cmd/hf/component.go|demo|注册组件后并发调用 32 次独立命令，卸载后移除命令并保留原有入口|每次命令调用一个作用域，长期进程内的子任务需自行划分
devtool|cmd/hf/component.go.tmpl|demo|生成组件、解释依赖和生命周期，重复注册及命令冲突回退，外部包装过期时只读拒绝|组件版本由应用 go.mod 管理，工具不自动下载指定版本或编辑版本约束
testing|cmd/hf/component_test.go|core|离线编译真实项目，拒绝冲突时保留前一版装配和用户文件|复测覆盖本阶段组合，未实现 PHP 测试工具的所有替身接口"""

checks = {
    "core": ["TestM15Bind", "TestM15Scope", "TestM15ScopeCleanup", "TestM15ScopeFailure", "TestM15ScopeCycle",
             "TestM15ScopeCancellation", "TestM15ScopeHTTP", "TestM15ScopeCommand", "TestM15InvokeOnce",
             "TestM15ConcurrentNext", "TestM15ReceiverAdvice", "TestM15InvalidReceiver", "TestM15Components",
             "64 concurrent resolutions shared one instance", "32 concurrent delegates, 1 body entry, 31 rejections",
             "alias collisions, ambiguity, cycles and scoped capture rejected", "modified registration preserved",
             "binds github.com/huangdijia/hyperf-go/src/modules/checkout.OrderWriter",
             "scoped github.com/huangdijia/hyperf-go/src/modules/checkout.NewRequest"],
    "demo": ["TestM15Extension", "enabled example.org/greetings", "scoped example.org/greetings.NewInvocation",
             "stale external wrapper rejected without rewriting dependency", "colliding component rejected",
             "explicit binding beat priority 999", "32 CLI and 32 HTTP calls, 422 and stop verified",
             "disabled example.org/greetings", "required removal rolled back", "original command retained"],
    "shop": ["12 concurrent POST /orders, isolated IDs and exact step sequences", "HTTP 422 skipped audit",
             "12 HTTP 200, one HTTP 409, one sent outbox row per order", "shop: SIGTERM exit 0"],
    "upgrade": ["module zip passed x/mod validation", "M14 offline -> current module -> M14 offline: original manifest and tests restored"],
}

def verify():
    php = (out / "php.txt").read_text()
    for marker in ("Hyperf 3.2.9 / PHP 8.4.27 / Swoole 6.3.2", "providers: lock discovery, recursive merge",
                   "distinct interface and concrete keys", "AOP: policy before audit, short circuit, same exception",
                   "context: two coroutines, independent roots, shared dependency", "M15 PHP parity passed"):
        if marker not in php:
            raise SystemExit("Missing PHP comparison: " + marker)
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
    source = previous / "Hyperf_Go_M14_108组件迁移进度.csv"
    header, *rows = csv.reader(io.StringIO(source.read_text(encoding="utf-8-sig")))
    overlay = {name: data for name, *data in (line.split("|") for line in updates.splitlines())}
    if len(rows) != 108 or len({row[1] for row in rows}) != 108 or len(overlay) != 12:
        raise SystemExit("Check component inventory")
    buf = io.StringIO()
    writer = csv.writer(buf, lineterminator="\n")
    writer.writerow(header)
    for row in rows:
        name = row[1].removeprefix("hyperf/")
        if name in overlay:
            entry, suite, result, limit = overlay.pop(name)
            refs = "plans/m15" + (" + php.txt" if name in {"di", "config", "code-parser", "context"} else "")
            row[4:11] = ["M15 专项验证", "src/" + entry, result, limit, refs,
                         *[f"plans/m15/{suite}-go{tag}.txt" for tag in versions]]
        if row[4] == "待专项验证":
            raise SystemExit(f"Missing M15 case for {name}")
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
                                 ("Hyperf_Go_M15_108组件迁移进度.csv", matrix(), "utf-8-sig")):
        path = out / name
        if args.check:
            if path.read_text(encoding=encoding) != text:
                raise SystemExit("Review stale M15 record: " + name)
        else:
            path.write_text(text, encoding=encoding)
    print("M15: 108 components, 12 targeted rows, 8 Go logs, PHP comparison and API delta verified")
