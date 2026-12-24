"""Check the M11 evidence and rebuild only this stage's 108-component table."""
import argparse
import csv
import io
from pathlib import Path

root = Path(__file__).resolve().parents[1]
out = root / "plans/m11"
previous = root / "plans/m10"
versions = {"126": "1.26.12", "127": "1.27.0"}

# package, entry point, evidence, verified scope, remaining boundaries
updates = """http-server|web/router.go|php|命名路由、嵌套组、HEAD 回退、404 与 405，6 个请求与 Hyperf 路由结果对照|命名路由只接受完整段占位符，同方法路径相交时拒绝注册
http-message|web/upload.go|php|Hyperf 与 Go 文件存在性、字节、内容和嗅探类型，Go 额外验证限额、隔离和清理|PHP 为 CLI 上传对象，未跑 Swoole 网络解析，持久化由业务决定
dispatcher|web|core|全局、组和端点顺序，身份与权限短路，生成路由和命名路由冲突时关闭依赖|同步中间件，未实现 PHP 优先级队列与自动去重
exception-handler|web/error_headers.go|demo|真实 HTTP 验证 JSON 错误响应和 WWW-Authenticate、Allow、Retry-After|仅指定状态传播协议头，原有文本响应可继续使用
validation|web/bind.go|core|按来源绑定路径、查询、JSON 或表单，校验缺失、重复、数值溢出、授权与请求体上限|扁平结构，重复标量拒绝，嵌套 JSON 另用 BindJSON
rate-limit|web/ratelimit.go|core|复用令牌桶，验证多凭据同主体、并发扣减、容量与过期回收|只在进程内生效，不支持跨实例共享或等待队列
framework|kernel/app.go|demo|独立应用通过 DI 增加命名路由，保留原健康检查和异常链，回环请求验证全流程|每个容器一个 Router，需显式聚合模块
devtool|cmd/hf/api.go.tmpl|demo|hf make api 生成独立模块，离线编译，冲突回退和清单不变|示例使用临时身份与内存数据，不提供令牌签发和持久化"""
cases = {
    "core": [
        "TestNamedRouter", "TestNamedRouterRejections", "TestRouterProvider", "TestErrorHeaders", "TestErrorHeadersTextFallback",
        "TestBindServer", "TestBindStrictJSON", "TestBindForm", "TestBindAuthorizationAndCancellation",
        "TestBindConfiguration", "TestBindGlobalJSONLimit", "TestBindChecksUnderlyingValues",
        "TestAccessBearerAndScopes", "TestAccessPrincipalAndCancellation", "TestAccessInvalidConfiguration",
        "TestRateLimitRefillCapacityAndSharing", "TestRateLimitConcurrentAdmission",
        "TestRateLimitMissingIdentityCancellationAndConfig", "TestUploadHTTP", "TestUploadFailures",
        "TestUploadCleanup", "TestUploadCancellation", "TestUploadIsolation", "TestUploadConfiguration",
        "TestJSONExceptions", "TestGroupedRoutes", "TestParserPrecedesRouting", "TestClientDisconnect",
        "TestRecoveryAndOrderedExceptionHandlers"],
    "php": ["TestHyperfRouter", "TestHyperfBinding", "TestHyperfUpload", "GET, POST", "18 bytes"],
    "demo": ["duplicate API provider rolled back", "offline binary: default deny", "401 challenge, 403 scope",
             "400/413/415/422", "429 Retry-After", "writer quota independent", "zero temporary residue"],
    "upgrade": ["module zip passed", "all modules verified", "duplicate command rolled back",
                "version pin, optional GraphQL and clean consumer passed",
                "M10 offline -> current module -> M10 offline: original manifest and tests restored"],
}

def verify():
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
    old = set((previous / "api.txt").read_text().splitlines())
    new = (out / "api.txt").read_text().splitlines()
    if old - set(new) or len(new) != len(set(new)):
        raise SystemExit("Removed or duplicate public API entry. Review required.")
    return "".join("+" + line + "\n" for line in new if line not in old)

def matrix():
    source = previous / "Hyperf_Go_M10_108组件迁移进度.csv"
    header, *rows = csv.reader(io.StringIO(source.read_text(encoding="utf-8-sig")))
    overlay = {name: data for name, *data in (line.split("|") for line in updates.splitlines())}
    if len(rows) != 108 or len({row[1] for row in rows}) != 108 or len(overlay) != 8:
        raise SystemExit("Check component inventory")
    buf = io.StringIO()
    writer = csv.writer(buf, lineterminator="\n")
    writer.writerow(header)
    for row in rows:
        name = row[1].removeprefix("hyperf/")
        if name in overlay:
            entry, suite, result, limit = overlay.pop(name)
            refs = "plans/m11" + (" + PHP 对照" if name in {"http-server", "http-message", "validation"} else "")
            row[4:11] = ["M11 专项验证", "src/" + entry, result, limit, refs,
                         *[f"plans/m11/{suite}-go{tag}.txt" for tag in versions]]
        if row[4] == "待专项验证":
            raise SystemExit(f"Missing M11 case for {name}")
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
                                 ("Hyperf_Go_M11_108组件迁移进度.csv", matrix(), "utf-8-sig")):
        path = out / name
        if args.check:
            if path.read_text(encoding=encoding) != text:
                raise SystemExit("Review stale M11 record: " + name)
        else:
            path.write_text(text, encoding=encoding)
    print("M11: 108 components, 8 targeted rows, 8 logs and API delta verified")
