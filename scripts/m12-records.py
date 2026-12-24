"""Check the M12 evidence and rebuild only this stage's 108-component table."""
import argparse
import csv
import io
from pathlib import Path

root = Path(__file__).resolve().parents[1]
out = root / "plans/m12"
previous = root / "plans/m11"
versions = {"126": "1.26.12", "127": "1.27.0"}

# package, entry point, evidence, verified scope, remaining boundaries
updates = """async-queue|queue/reliable|live|延时、保留尝试次数、跨进程接管、失败停放、并发重放及过期凭据拒绝|Redis 保存协调状态，外部写入须由应用保证幂等，未覆盖故障切换
redis|queue/reliable/transition.lua|live|原子领取、超时回收、16 路竞争只触发 1 次、过期持有者无法覆盖新结果|单 Redis 实例，未测试 Cluster、故障切换或持久化丢失
amqp|queue/rabbit|brokers|RabbitMQ 实际消费 6 条凭据，重试、重放和旧投递，最终无就绪消息，保留无路由及未确认恢复检查|单节点，统一重试和死信依赖 Redis，非 AMQP 原生 DLX
kafka|queue/kafka|brokers|Kafka 真实消费者组提交至 6，重复与旧凭据未执行，保留失败时偏移量验证|单节点，不跨 Kafka 和 Redis 原子提交，不保证重试后原顺序
crontab|schedule/slot.go|live|16 实例排他、按 UTC 时刻去重、续租、过期与进程退出后显式补跑，PHP 18 例对照|完成标记按保留期失效，失败不自动追赶，回调需要幂等
command|modules/checkout/receipts.go|live|shop jobs 命令连接实际 HTTP 订单、MySQL、Redis Streams、两个消费者和两个调度实例|订单回执为限时投影，生产队列隔离及重放授权交给应用
devtool|cmd/hf/project.go|demo|hf make job、consumer、command，生成多个模块，同名覆盖保护与冲突回退|离线示例使用本地文件，外部网络驱动使用模块依赖
di|internal/compiler/resolve.go|core|按缺失的依赖类型生成共享任务注册表，保留已有自定义提供者，错误时回退|仅覆盖显式注入及静态装配，未复制 PHP 动态代理"""
cases = {
    "core": ["TestReliableConfig", "TestReliableAttempt", "TestSlotConfig", "TestSlotTiming", "TestSlotPublisher",
             "TestJobScaffold", "TestInvalidScaffold"],
    "php": ["TestHyperfRetry", "TestHyperfSlot", "maxAttempts=4 -> Go executions=5, retry seconds=[1 5 10 10]",
            "maxAttempts=3 -> Go executions=4, retry seconds=[10 10 10]", "agree on 18 cases"],
    "demo": ["shared registry and duplicate rollback verified", "offline binary: job, consumer and command passed",
             "dead letters: unknown=0 permanent=1 exhausted=3", "failed parking returned error"],
    "live": ["TestLiveReliableRace", "TestLiveReliableConfirmation", "TestLiveReliableOwnership",
             "TestLiveReliableFailures", "TestLiveReliableRestart", "TestLiveJobCrash",
             "TestLiveSlotCompetition", "TestLiveSlotFailure", "TestLiveSlotOwnership",
             "TestLiveSlotExpiry", "TestLiveSlotProcess",
             "peer recovered: attempts=2 effects=1 pending=0", "final attempt expired: dead=1 effects=1 pending=0",
             "16 contenders, one callback", "explicit backfill succeeded once",
             "missing SQL row parked after 3 attempts", "generation 1 completed once", "two schedulers published one slot"],
    "brokers": ["TestLiveTransport", "TestLiveMandatoryAndRecovery", "TestLiveOffsetRecovery",
                "transport=redis verified", "transport=rabbit verified", "transport=kafka verified",
                "Redis Streams entries=6 pending=0", "ready=0 consumers=0", "partition=0 committed=6"],
    "upgrade": ["module zip passed", "all modules verified", "duplicate command rolled back",
                "version pin, optional GraphQL and clean consumer passed",
                "M11 offline -> current module -> M11 offline: original manifest and tests restored"],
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
            if suite == "brokers" and (text.count("--- PASS: TestLiveTransport ") != 3 or
                                       text.count("deliveries=6 calls=[retry/0 retry/0 park/0 park/1]") != 3):
                raise SystemExit(f"{path.name}: expected all three transports")
    old = set((previous / "api.txt").read_text().splitlines())
    new = (out / "api.txt").read_text().splitlines()
    if old - set(new) or len(new) != len(set(new)):
        raise SystemExit("Removed or duplicate public API entry. Review required.")
    return "".join("+" + line + "\n" for line in new if line not in old)

def matrix():
    source = previous / "Hyperf_Go_M11_108组件迁移进度.csv"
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
            refs = "plans/m12" + (" + PHP 对照" if name in {"async-queue", "crontab"} else "")
            row[4:11] = ["M12 专项验证", "src/" + entry, result, limit, refs,
                         *[f"plans/m12/{suite}-go{tag}.txt" for tag in versions]]
        if row[4] == "待专项验证":
            raise SystemExit(f"Missing M12 case for {name}")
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
                                 ("Hyperf_Go_M12_108组件迁移进度.csv", matrix(), "utf-8-sig")):
        path = out / name
        if args.check:
            if path.read_text(encoding=encoding) != text:
                raise SystemExit("Review stale M12 record: " + name)
        else:
            path.write_text(text, encoding=encoding)
    print("M12: 108 components, 8 targeted rows, 12 logs and API delta verified")
