"""Check the M10 evidence and rebuild only this stage's 108-component table."""
import argparse
import csv
import io
from pathlib import Path

root = Path(__file__).resolve().parents[1]
out = root / "plans/m10"
previous = root / "plans/m9"
versions = {"126": "1.26.12", "127": "1.27.0"}

# package, entry point, evidence, verified scope, remaining boundaries
updates = """database|database|live|快照差异、部分列绑定、交错事务保留另一列，联查与关系范围见 M9|同列并发以最后写入为准，原快照需独立保留
database-pgsql|database/transactional.go|dialects|PostgreSQL 事务迁移与单步撤销、锁竞争、漂移、部分列更新及软删除保护|仅限可信表与索引 DDL，不支持跨库事务
database-sqlite|database/transactional.go|dialects|SQLite 临时文件库、双连接竞争、事务迁移与撤销、部分列更新|无行级 FOR UPDATE，不保证高并发写入吞吐
db-connection|database/position.go|replica|真实主从暂停应用，普通读观察旧值，写后和 GTID 会话走主库，追平后恢复读从库|进程内同一 Router、固定无过滤拓扑，未测故障切换
model-listener|orm/dirty.go|live|Hyperf 与 Go 的无变化和脏更新 6 个事件，回调使用合并后的持久化行|显式监听，无注解或隐式观察者注册
devtool|cmd/hf/introspect.go|live|已安装 hf 根据 MySQL 基表元数据生成独立模型，拒绝复合键与覆盖文件|单表单主键，布尔语义显式指定，不推导迁移
model-cache|modelcache/invalidations.go|live|主库事务记录失效，提交后退出可恢复，同键多次写入按事件确认|仅 MySQL 持久化，依赖定期执行补偿，存在短暂旧值
cache|modules/products|live|商品缓存接入持久失效与重放，关闭客户端和双消费者竞争|单 Redis 实例，删除允许重复，不提供跨系统原子提交"""
probe = ["bootstrap and suffix failures rolled back DDL and history",
         "writer contention, cancellation, version drift, checksum drift and dirty history blocked",
         "failed down retained history", "zero persisted, peer team_id=84 retained in row and after-commit",
         "dirty write rejected forged deletion and stale tombstone edit; migration down passed"]
cases = {
    "core": ["TestUpdateColumns", "TestUpdateColumns/sqlserver", "TestTransactionalPlan", "TestPositionScope",
             "TestPoolRouting", "TestDirty", "TestInvalidationBounds", "TestIntrospectMapping", "TestIntrospectInput"],
    "live": ["TestLiveDirty", "TestLiveInvalidations", "TestLiveProducts", "TestIntrospectedModel", "TestHyperfDirty",
             "M8 v1: inserted Unicode title", "M9 v2: preserved title", "M10 v3: preserved tombstone",
             "overlapping MySQL transactions preserved both changes", "writer exited after COMMIT: SQL=new Redis=old",
             "callback panic isolated, retained event retried before later arrivals",
             "closed Redis client retained two same-key events", "two racing workers, one acknowledgement",
             "shop repair acknowledged one pending event", "hf installed from module archive; DSN absent in Go build and check children",
             "exact uint64/int64, Unicode, bool, numeric tinyint=2", "unique-only index, decimal and missing table",
             "dirty title only, 6 clean and changed save events, untouched parent=20"],
    "dialects": ["TestMigrationSQLite", "TestMigrationPostgreSQL", "TestPartialSQLite", "TestPartialPostgreSQL", *probe],
    "replica": ["TestLiveReplica", "source=101 replica=102",
                "positioned model loader verified source fallback and replica recovery with Redis closed",
                "SQL thread stopped: replica=old, sticky=new, positioned=new via source",
                "SQL thread resumed: positioned=new via replica, shared cache bypassed"],
    "upgrade": ["module zip passed", "all modules verified", "duplicate command rolled back",
                "version pin, optional GraphQL and clean consumer passed",
                "M9 offline -> current module -> M9 offline: original manifest and tests restored"],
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
            if suite == "dialects" and any(text.count(x) != 2 for x in probe):
                raise SystemExit(f"{path.name}: expected both engines to complete the same probe")
    old = set((previous / "api.txt").read_text().splitlines())
    new = (out / "api.txt").read_text().splitlines()
    if old - set(new) or len(new) != len(set(new)):
        raise SystemExit("Removed or duplicate public API entry. Review required.")
    return "".join("+" + line + "\n" for line in new if line not in old)

def matrix():
    source = previous / "Hyperf_Go_M9_108组件迁移进度.csv"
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
            refs = "plans/m10" + (" + PHP 对照" if name == "model-listener" else "")
            row[4:11] = ["M10 专项验证", "src/" + entry, result, limit, refs,
                         *[f"plans/m10/{suite}-go{tag}.txt" for tag in versions]]
        if row[4] == "待专项验证":
            raise SystemExit(f"Missing M10 case for {name}")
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
                                 ("Hyperf_Go_M10_108组件迁移进度.csv", matrix(), "utf-8-sig")):
        path = out / name
        if args.check:
            if path.read_text(encoding=encoding) != text:
                raise SystemExit("Review stale M10 record: " + name)
        else:
            path.write_text(text, encoding=encoding)
    print("M10: 108 components, 8 targeted rows, 10 logs and API delta verified")
