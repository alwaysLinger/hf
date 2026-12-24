"""Check the M20 runtime group without upgrading the other 104 rows by inference."""
import argparse
import csv
import io
import re
from pathlib import Path

root = Path(__file__).resolve().parents[1]
previous = root / "plans/m19"
out = root / "plans/m20"
parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("--check", action="store_true")
check = parser.parse_args().check

# The direct evidence is grouped by the four P0 components selected in M19.
cases = {
    "hyperf/config": (
        "按路径注册，优先级合并，失败隐藏值，取消时中止装配",
        "Go 数据树与声明注册，混合整数与文本索引、运行期执行 PHP 配置不在范围",
        ["ComponentMerge", "ComponentAbort"]),
    "hyperf/context": (
        "白名单浅复制，惰性取值，子任务并发上限、取消和作用域回收",
        "显式传递 context，引用值仍可共享，任务须响应取消",
        ["Fork", "ConcurrentPublish", "Parallel", "ParallelAbort", "ParallelPreflight"]),
    "hyperf/di": (
        "生成字段注入，独立缓存键，构造图诊断，接收者方法匹配与内部调用",
        "显式导出字段和参与织入的方法，不支持整包运行时扫描和任意私有字段写入",
        ["Injection", "InjectionDiagnostics", "CleanupCause", "RuleCalls", "RuleValidation"]),
    "hyperf/framework": (
        "启动中止，反向回滚，冻结入口，在途 HTTP 和命令结束后单次释放",
        "应用自建的 goroutine、监听器和多进程生命周期由调用者协调",
        ["StartupAbort", "StopDuringStartup", "HTTPShutdown", "CommandShutdown", "StartupContextLifetime"]),
}


def require(ok, detail):
    if not ok:
        raise SystemExit(detail)


def emit(name, data):
    target = out / name
    if check:
        require(target.read_bytes() == data, f"stale {name}")
    else:
        target.write_bytes(data)


def report(suite, markers):
    text = (out / f"{suite}-go{tag}.txt").read_text()
    require(f"go version go{version} linux/amd64" in text, f"{suite} toolchain")
    require(not re.search(r"--- (SKIP|FAIL):|^FAIL\b|^WARNING: DATA RACE", text, re.M), f"{suite} skipped or failed")
    for marker in markers:
        require(marker in text, f"{suite} missing {marker}")
    return text


expected = {"TestM20" + t for _, _, tests in cases.values() for t in tests}
for tag, version in [(126, "1.26.12"), (127, "1.27.0")]:
    demo = ["M20 generated startup: pre-cancel, provider cancel, config failure, rollback and restart passed",
            "M20 generated app: config and start failures exited before LISTEN",
            "17 HTTP 200, SIGTERM drained, 51 sessions closed, 68 advice calls, 1 stop and release"]
    report("demo", demo)
    for suite in ("core", "php"):
        extra = [] if suite == "core" else demo + [
            "M20 AOP PHP parity: 7 calls matched",
            "M20 PHP parity: merged config, 4 DI identities, 2 children and parent matched",
            "M20 PHP differential checks passed"]
        raw = report(suite, ["M20 DI: 2 binding modes", "M20 AOP: 7 generated calls matched",
                             "M20 HTTP: wait timeout, inflight 200, late 503, 32 closes",
                             "M20 parallel: 8 tasks, limit 2", *extra])
        passed = re.findall(r"^--- PASS: (TestM20\w+) ", raw, re.M)
        require(set(passed) == expected and len(passed) == len(expected), f"{suite} test set changed")
    report("api", ["public API matches api.txt (1248 declarations and fields)",
                   "1248 previous entries, 11 additions, 249 baseline contracts checked"])
    report("upgrade", ["M19 offline -> current module -> M19 offline: original manifest and tests restored",
                       "installed from local proxy; version pin, optional GraphQL and clean consumer passed"])

old = set((previous / "api.txt").read_text().splitlines())
api = (out / "api.txt").read_text().splitlines()
require(len(old) == 1248 and old <= set(api) and len(set(api)) == len(api) == 1259, "unexpected API changes")
emit("api-additions.txt", "".join(line + "\n" for line in api if line not in old).encode())
with next(previous.glob("*108*.csv")).open(encoding="utf-8-sig") as source:
    header, *rows = csv.reader(source)
require(len(rows) == len({r[0] for r in rows}) == 108 and
        {r[0] for r in rows if r[4] == "P0"} >= cases.keys(), "unexpected package list")
data = io.StringIO()
writer = csv.writer(data, lineterminator="\n")
writer.writerow(header + ["M20 直接验证", "M20 边界", "M20 代表测试", "M20 双版本记录"])
for row in rows:
    if row[0] in cases:
        outcome, limit, tests = cases[row[0]]
        writer.writerow(row + [outcome, limit, " ".join("TestM20" + t for t in tests),
                               "通过，见 core、demo、php 双版本记录"])
    else:
        writer.writerow(row + ["沿用 M19", "", "", "未作专项复核"])
emit("Hyperf_Go_M20_108组件迁移进度.csv", data.getvalue().encode("utf-8-sig"))
print(f"M20: {len(expected)} focused tests, {len(cases)} P0 packages, 108 rows, PHP and Go 1.26/1.27 evidence verified")
