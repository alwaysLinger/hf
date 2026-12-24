"""Check the M9 evidence and rebuild only this stage's 108-component table."""
import argparse
import csv
import io
from pathlib import Path

root = Path(__file__).resolve().parents[1]
out = root / "plans/m9"
previous = root / "plans/m8"
versions = {"126": "1.26.12", "127": "1.27.0"}

# package, entry point, evidence, verified scope, remaining boundaries
updates = """database|database|live|JOIN、IN 子查询、标量聚合和关联预加载，写入事件、JSON 与软删除|未覆盖复合主键、分组查询、多态关系和完整 Active Record
db-connection|database/pool.go|live|连接池限制、请求级读写路由、事务和写后主库、提交后回调|同实例独立池，未测复制延迟或故障切换
model-listener|orm|live|Hyperf 对照 16 个写事件、保存点否决和提交后回调|显式注册，未实现注解扫描和全部读事件
paginator|database/query.go|live|筛选后总数、稳定排序与偏移分页|未覆盖游标分页，并发写下快照由调用者控制
migration-generator|cmd/hf/schema.go|live|字段声明生成 MySQL 迁移，实测建表和撤销|不支持从现有表反推、变更差异或其他引擎 DDL
model-cache|modelcache|live|Redis 按主键回填、事务绕过、提交后失效、回滚保留|未提供跨存储原子提交、负缓存和持久补偿
database-pgsql|database/dialect.go|dialects|PostgreSQL 参数编号、CRUD、锁、联查、分页、保存点和软删除恢复|未提供 PostgreSQL 迁移器与驱动生命周期
database-sqlite|database/dialect.go|dialects|SQLite 内存库 CRUD、联查、分页、回滚、保存点和软删除恢复|不支持行级 FOR UPDATE，未验证文件锁竞争
database-sqlserver|database/dialect.go|sqlserver|SQL Server 2022 编号参数、CRUD、锁、联查、分页、保存点和软删除恢复|未提供 SQL Server 迁移器与驱动生命周期
devtool|cmd/hf/schema.go|live|hf make model 与 hf make migration 生成独立可运行项目代码|显式主键与字段，未做反向工程"""
probe = ["savepoint rollback after veto, soft delete, restore and after-commit events passed",
         "CRUD, rollback, Unicode, INNER/LEFT JOIN, IN subquery, COUNT=3 SUM=41, page IDs=2,3 passed"]
cases = {
    "core": ["TestDialectSQL", "TestDialectSQL/sqlserver", "TestInvalidDialectQuery", "TestPoolRouting",
             "TestMappingAndJSON", "TestRelations", "TestBatchWindows", "TestInvalidMapping",
             "TestSchemaWorkflow", "TestSchemaRejections"],
    "live": ["TestLiveDialectQuery", "TestLiveORM", "TestLiveModelCache", "TestLiveProducts", "TestMySQL",
             "TestGeneratedORM", "TestHyperfModel", "16 write events", "engine=mysql version=",
             "association queries: hasOne=1 hasMany=1 manyToMany=2", "after-commit error preserved committed row",
             "committed invalidation survived observer error and panic", "product-delete evicted cache",
             "generated MySQL migration up, ORM commit, exact int64 and Unicode readback, down confirmed", *probe],
    "dialects": ["TestPostgreSQL", "TestSQLite", "engine=postgres version=", "engine=sqlite version=", *probe],
    "sqlserver": ["TestSQLServer", "engine=sqlserver version=16.0.4335.5", "all modules verified", *probe],
    "shop": ["M8 v1: inserted Unicode title and warmed product cache (200)",
             "M9 v2: repeated migration preserved title, delete 404, M8 still 200, M9 still 404, restore 200"],
    "upgrade": ["module zip passed", "all modules verified", "duplicate command rolled back",
                "version pin, optional GraphQL and clean consumer passed",
                "M8 offline -> current module -> M8 offline: original manifest and tests restored"],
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
    source = previous / "Hyperf_Go_M8_108组件迁移进度.csv"
    header, *rows = csv.reader(io.StringIO(source.read_text(encoding="utf-8-sig")))
    overlay = {name: data for name, *data in (line.split("|") for line in updates.splitlines())}
    if len(rows) != 108 or len({row[1] for row in rows}) != 108 or len(overlay) != 10:
        raise SystemExit("Check component inventory")
    buf = io.StringIO()
    writer = csv.writer(buf, lineterminator="\n")
    writer.writerow(header)
    for row in rows:
        name = row[1].removeprefix("hyperf/")
        if name in overlay:
            entry, suite, result, limit = overlay.pop(name)
            refs = "plans/m9" + (" + PHP 对照" if name == "model-listener" else "")
            row[4:11] = ["M9 专项验证", "src/" + entry, result, limit, refs,
                         *[f"plans/m9/{suite}-go{tag}.txt" for tag in versions]]
        if row[4] == "待专项验证":
            raise SystemExit(f"Missing M9 case for {name}")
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
                                 ("Hyperf_Go_M9_108组件迁移进度.csv", matrix(), "utf-8-sig")):
        path = out / name
        if args.check:
            if path.read_text(encoding=encoding) != text:
                raise SystemExit("Review stale M9 record: " + name)
        else:
            path.write_text(text, encoding=encoding)
    print("M9: 108 components, 10 targeted rows, 12 logs and API delta verified")
