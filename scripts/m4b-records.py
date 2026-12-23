"""Build or compare the M4-B overlay. The M4 baseline remains immutable."""
import argparse
import csv
import io
from pathlib import Path

root = Path(__file__).resolve().parents[1]
out = root / "plans/m4-b"
checks = {
    "runtime": ["TestConsumer", "TestRestartBudget", "TestEscalation", "TestGoexit",
                "TestLateCompletion", "TestBlockedRenewalCancelsHandler", "TestCommitDuringShutdown",
                "4 child processes x 500 increments -> 2000", "TestPanickingSink",
                "TiDB-v8.5.4", "12 relay claims -> 1 publish", "stale deliveries ignored after replay",
                "3 failed attempts -> dead (0 writes)", "replay -> done (1 write)", "SIGTERM clean"],
    "nats-nsq": ["delivered=3 ack_floor=2 pending=0", "requeues=1 in_flight=0 depth=0"],
    "brokers": ["code 312", "malformed record requeued", "committed=1", "committed=2", "malformed record retained"],
    "dag-schedule": ["TestDiamond", "TestHyperfFixtures", "18/18", "TestRedisRenewExcludeAndRelease",
                     "TestRedisStalledRenewalCancelsWork", "TestPanicAndGoexit"],
}
entries = {
    "async-queue": ("queue", "runtime", "Redis Streams 与 SQL 回执", "12 路争抢仅发 1 条，12 个处理事务只提交 1 次。支持延迟、补发、死信和分代重放", "一条记录对应一个逻辑订阅者，外部副作用须另做幂等"),
    "amqp": ("queue/rabbit", "brokers", "RabbitMQ", "无路由返回 312，失败消息重新入队，成功才确认", "未测多节点切换和镜像队列迁移"),
    "kafka": ("queue/kafka", "brokers", "Kafka", "CRC32 分区，失败时位点保留在 1，重试通过推进至 2", "未验证多成员重平衡期间的长任务"),
    "nats": ("queue/nats", "nats-nsq", "JetStream", "两条消息投递三次，最终确认到 2，待确认 0", "需已有精确过滤的持久拉取消费者"),
    "nsq": ("queue/nsq", "nats-nsq", "NSQ", "失败后重排 1 次，队列与在途消息均清空", "单 nsqd 地址，未接入发现与集群"),
    "process": ("process", "runtime", "直接子进程监督", "验证重启上限，超出退出宽限期后强制回收", "不监督孙进程，不提供跨主机接管"),
    "memory": ("memory", "runtime", "本地和 Redis 计数器", "4 个独立子进程各累加 500，合计 2000", "只覆盖原子计数，未复刻 Swoole Table"),
    "task": ("task", "runtime", "有界任务池", "超时后可再等，捕获 panic 和 Goexit，关闭后拒收", "进程内任务不具备持久性，取消依赖回调配合"),
    "crontab": ("schedule", "dag-schedule", "定时任务与 Redis 租约", "兼容模式命中 18/18 样本，续租超时取消，保留接管者的锁", "数字规则子集，同一时刻的重复执行需业务去重"),
    "dag": ("dag", "dag-schedule", "有向无环图", "提前拒绝环，任务失败取消兄弟节点并跳过后继，等待已启动节点退出", "进程内运行，不做持久化断点恢复"),
}

def build():
    for suffix, version in (("126","1.26.12"), ("127","1.27.0")):
        for group, tokens in checks.items():
            path = out / f"{group}-go{suffix}.txt"
            text = path.read_text()
            missing = [s for s in ["go version go"+version, *tokens] if s not in text]
            if group == "runtime" and text.count("--- PASS: TestOutbox ") != 2:
                missing.append("MySQL and TiDB outbox")
            if missing or "FAIL" in text or "--- SKIP" in text:
                raise SystemExit(f"{path.name}: invalid evidence {missing}")
    with next((root / "plans/m4").glob("*108*csv")).open(encoding="utf-8-sig") as f:
        rows = list(csv.DictReader(f))
    if len(rows)!=108 or len({x["Composer 包"] for x in rows})!=108:
        raise SystemExit("Expected 108 unique packages")
    if {x["Composer 包"].split("/")[-1] for x in rows if x["阶段"]=="M4"} != set(entries):
        raise SystemExit("M4 package set changed")
    buf = io.StringIO()
    w = csv.writer(buf,lineterminator="\n")
    w.writerow(["阶段","Composer 包","领域","关键能力","M4-B 验证范围","源码","验证结果","剩余边界","Go 1.26.12","Go 1.27.0","原始文档"])
    for row in rows:
        fields = [row[k] for k in ["阶段","Composer 包","领域","关键能力"]]
        update = ["沿用前轮","","","","",""]
        if row["阶段"]=="M4":
            pkg, group, scope, result, limit = entries[fields[1].split("/")[-1]]
            if not (root/"src"/pkg).is_dir():
                raise SystemExit(pkg)
            update = [scope,"src/"+pkg,result,limit,*[f"plans/m4-b/{group}-go{n}.txt" for n in (126,127)]]
        w.writerow([*fields,*update,row["固定版本文档"]])
    return buf.getvalue()

if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--check", action="store_true")
    args = parser.parse_args()
    current = build()
    target = out / "Hyperf_Go_M4-B_108组件迁移进度.csv"
    if args.check:
        if not target.is_file() or current != target.read_text(encoding="utf-8-sig"):
            raise SystemExit("Stale M4-B overlay. Run python3 scripts/m4b-records.py")
    else:
        target.write_text(current, encoding="utf-8-sig")
    print("M4-B: 108 components, 10 scopes, 8 evidence files across two Go versions")
