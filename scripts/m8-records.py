"""Check the M8 evidence and rebuild only this stage's 108-component table."""
import argparse
import csv
import io
from pathlib import Path

root = Path(__file__).resolve().parents[1]
out = root / "plans/m8"
previous = root / "plans/m7"
versions = {"126": "1.26.12", "127": "1.27.0"}

# package, entry point, evidence, verified scope, remaining boundaries
updates = """logger|logger|core|按名称与通道共享日志，级别过滤、敏感属性和并发写|未适配 Monolog 自定义处理器，不检查自由文本
stringable|stringable|core|Unicode 码点截取、链式操作和命名转换|未覆盖字形簇、多语言复数及所有 Str 方法
macroable|macroable|core|按应用注册和替换，显式接收者、并发与缺失方法|不支持 PHP 动态方法、闭包重绑定
serializer|serializer|core|类型化单份 JSON、动态数字精度、未知字段、错误不返回部分对象|不做 PHP 弱类型转换、多格式归一化
validation|validation|core|表单授权、必填、嵌套数组、错误顺序及整数差异|未覆盖数据库规则、文件和所有 PHP 验证规则
resource|resource|core|条件字段、显式投影、空集合及分页结构|未覆盖自动关系、gRPC 及任意 PHP Resource 子类
database|database|live|MySQL 单表模型、查询、增删改查、迁移锁与失败保护|未覆盖关系加载、多方言与完整 ORM
db-connection|data/tx.go|live|显式传递事务、列表、保存点和提交后回调|无自动读写分离或跨库事务
cache|cache|live|跨客户端回源、过期、租约换任和陈旧回填阻止|单实例 Redis，未覆盖集群故障和多驱动
session|session|live|Redis 会话、轮换失效、闪存、并发快照和 Cookie|仅字符串字段，不直接复用 PHP 序列化会话
paginator|resource|core|分页元信息、边界和链接，列表稳定排序|无游标分页或查询总数推断
exception-handler|web/json.go|core|按应用选择 JSON 异常链，授权、验证、超时、panic、错误日志|同步 HTTP，无流式或 RPC 全局异常转换"""
cases = {
    "core": ["TestChannels", "TestLocalMacros", "TestTypedJSON", "TestUnicode", "TestJSONExceptions",
             "TestFormRequestAuthorization", "TestRulesAndErrorOrder", "TestInvalidSchemaAndInput",
             "TestPresenceAndJSONTypes", "TestProjectionAndConditionalFields", "TestPagination",
             "TestInvalidPageNeverProjects", "TestOrderProblems", "TestReceiptConcurrency",
             "TestOrderValidation", "TestSameAssembly", "TestNotificationWorker","TestFoundationReference",
             "offline project moved and built with empty module cache", "in-flight POST completed with 201"],
    "php": ["TestFoundationReference", "TestHyperfValidationResource", "PHP 8.4.27 / Swoole 6.3.2",
            "Quoted integer: PHP accepted, Go rejected", "PHP scalar cast accepted, typed Go JSON rejected"],
    "live": ["TestLiveMySQL", "TestNullableParameters", "TestLiveSessionLifecycle", "TestLiveCacheLeaseAndFill",
             "TestLiveProducts", "TestStoredFieldTypes", "TestBufferedCookies", "failed rollback blocked",
             "24 concurrent readers, two clients, one load", "TLS sessions 1/2/3 and 1", "legacy 404 preserved"],
    "upgrade": ["module zip passed", "all modules verified", "duplicate command rolled back",
                "version pin, optional GraphQL and clean consumer passed",
                "M7 offline -> current module -> M7 offline: original manifest and tests restored"],
}

def verify():
    php = (out / "foundation-php.json").read_text().strip()
    for suite, required in cases.items():
        for tag, version in versions.items():
            path = out / f"{suite}-go{tag}.txt"
            text = path.read_text()
            if not text.startswith("go version go" + version + " linux/amd64\n") or any(
                    x in text for x in ("--- SKIP", "FAIL", "WARNING: DATA RACE")):
                raise SystemExit(f"Review {path.name}")
            for check in required:
                expected = f"--- PASS: {check} " if check.startswith("Test") else check
                if expected not in text:
                    raise SystemExit(f"{path.name}: missing {expected}")
            if suite == "php" and php not in text:
                raise SystemExit(f"{path.name}: PHP output differs from recorded fixture")
    old = set((previous / "api.txt").read_text().splitlines())
    new = (out / "api.txt").read_text().splitlines()
    if old - set(new) or len(new) != len(set(new)):
        raise SystemExit("Removed or duplicate public API entry. Review required.")
    return "".join("+" + line + "\n" for line in new if line not in old)

def matrix():
    source = previous / "Hyperf_Go_M7_108组件迁移进度.csv"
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
            refs = "plans/m8" + (" + PHP 对照" if row[4] == "待专项验证" else "")
            row[4:11] = ["M8 专项验证", "src/" + entry, result, limit, refs,
                         *[f"plans/m8/{suite}-go{tag}.txt" for tag in versions]]
        if row[4] == "待专项验证":
            raise SystemExit(f"Missing M8 case for {name}")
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
                                 ("Hyperf_Go_M8_108组件迁移进度.csv", matrix(), "utf-8-sig")):
        path = out / name
        if args.check:
            if path.read_text(encoding=encoding) != text:
                raise SystemExit("Review stale M8 record: " + name)
        else:
            path.write_text(text, encoding=encoding)
    print("M8: 108 components, 12 targeted rows, 8 logs, PHP fixture and API delta verified")
