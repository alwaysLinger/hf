# M27 · 数据库与 ORM

[上期](../m26/README.md) · [固定基线 df2ffa0](https://github.com/hyperf/hyperf-go/commit/df2ffa045b3c7cd298fb01cf10e9a75e85e9de3f) · [108 组件矩阵](Hyperf_Go_M27_108组件迁移进度.csv) · [API 快照](api.txt) · [新增声明及字段](api-additions.txt)

本轮直接核对 4 个组件，其他 104 行沿用上期。基线未改变 M23 的 API 快照。以对应提交的 [Actions](https://github.com/hyperf/hyperf-go/actions/workflows/ci.yml) 结果为准，不更新已验收的 Beta 1 包。

| 组件 | 验收场景 | 范围 |
| --- | --- | --- |
| db | 在隔离 MySQL 上断开正在写入的会话。提交返回 unknown，不重放事务、不调用提交钩子，单连接池可用新会话再次写入 | 使用已有 database/sql 恢复机制，不推断任意故障的实际提交结果 |
| paginator | SQLite、MySQL、PostgreSQL 上按主键或排序列与主键向前和向后翻页，检查同值、插入、空页和 NULL | 单表，SQL Server 只核对 SQL 生成 |
| migration-generator | 读取 MySQL 建表语句，编译独立工程中的迁移，重建后比对表定义、复合唯一索引与二级索引，忽略自增计数 | 仅支持受限的 InnoDB 建表选项 |
| model-cache | PostgreSQL 中事务回滚无记录，提交后子进程退出保留记录，删除失败增加计数，两个并发回调只确认一条 | 使用可控回调验证补偿投递，不承诺外部副作用只发生一次 |

## 复测

使用 Go 1.26.12 或 1.27.0、Python 3、C 编译器。准备好模块缓存后可执行 `make orm-check` 和 `python3 scripts/m27-records.py`。前者跑四项离线测试，后者只核对范围及快照。

联网专项使用独立的回环 MySQL 8.4 与 PostgreSQL 17，配置见[工作流](../../.github/workflows/ci.yml)的 m27-data。仅在一次性实例中设置对应的 PGPASSWORD 并执行 `make orm-live`。脚本只使用 13306 和 15432，包含终止本测试会话及删除测试表的操作。联网命令执行六项测试，包括一次 SQLite 复跑和五项 MySQL 或 PostgreSQL 测试。两组共执行十次，去重后为九项。提交标记 `[m27-live]` 启动两套工具链的专项和类型契约对比。完整回归使用 `bash scripts/check.sh`，历史兼容与 PHP 对照另见 `[m20-live]`。

## 专项实测

[0bb4df9](https://github.com/hyperf/hyperf-go/commit/0bb4df97fcd18b00059e85bb241b26e2ed757a91) 的 [Go 1.26.12](https://github.com/hyperf/hyperf-go/actions/runs/51698686882/job/159817558795) 和 [Go 1.27.0](https://github.com/hyperf/hyperf-go/actions/runs/51698686882/job/159817558738) 均通过上述九项测试，无跳过。两套工具链均核对了 1,262 项原有声明和字段、5 项增量和 250 项基线类型契约。

- 三种数据库前后翻页结果一致。中途在边界之前插入记录后，下一页仍返回 3、4，回到前一页为 1、2。
- MySQL 断连后事务回调执行一次，提交钩子执行零次。新会话写入、查询成功，在用连接数归零。反向生成的迁移保留复合唯一索引和二级索引，未带入原表的计数器。
- PostgreSQL 子进程在提交后退出，失败的重放仍保留记录。两个工作进程同时执行回调，只确认一次，待处理记录归零。
