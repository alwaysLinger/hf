# M10 · 数据库迁移与一致性验收

[接入和升级指南](../../docs/m10/README.md) · [108 组件矩阵](Hyperf_Go_M10_108组件迁移进度.csv) · [公开 API](api.txt) · [相对 M9 新增](api-additions.txt)

以 [M9 主线提交](https://github.com/huangdijia/hyperf-go/commit/35bbb048a2ebe6808c10764b95ea20f714e77603) 为基线。本轮更新 8 个组件的验证状态，其余行保留原阶段证据。Linux amd64、默认标签、关闭 CGO 的主模块清单覆盖 60 个包、1006 条导出声明及字段，相对 M9 增加 14 条，未移除旧条目。清单不保证所有平台、行为或 ABI 兼容。

| 用例组 | Go 1.26.12 | Go 1.27.0 | 实际覆盖 |
| --- | --- | --- | --- |
| 参数和本地行为 | [记录](core-go126.txt) | [记录](core-go127.txt) | 迁移约束、字段白名单、空变更、路由位置、补偿批量边界、CLI 类型映射 |
| 已有表、模型、缓存与商品升级 | [记录](live-go126.txt) | [记录](live-go127.txt) | MySQL 8.4.13、Redis 8.0.2、Hyperf v3.2.9，实际安装 hf，PHP 写事件、进程中断、旧商品升级 |
| 事务 DDL 与部分更新 | [记录](dialects-go126.txt) | [记录](dialects-go127.txt) | PostgreSQL 17.12 和 SQLite 3.50.4 文件库，含两连接争用、迁移失败回滚、版本漂移、撤销和并发变更 |
| 主从复制 | [记录](replica-go126.txt) | [记录](replica-go127.txt) | 两个独立 MySQL 8.4.13 进程，真实 GTID 复制，暂停和恢复从库应用线程 |
| 模块升级与回退 | [记录](upgrade-go126.txt) | [记录](upgrade-go127.txt) | 本地模块代理安装、引入可选扩展、M9 离线应用切到当前模块再回到 M9，恢复原装配清单与应用测试 |

## 关键观察

- MySQL 的两个交错事务分别更新分组和标题，最终保留两次修改。Hyperf 与 Go 对未修改保存和单列更新合计触发相同的 6 个事件。PostgreSQL 和 SQLite 实测将数量改为 0 时保留另一连接写入的分组 84。相同列并发写入仍以后写为准。
- 复制暂停时普通读读到旧值，同请求写后读和带 GTID 位置的新会话都读到新值。恢复后，带位置的请求及模型读取均转至已追平的副本。测试人为暂停真实复制，未据此估算自然延迟或故障切换可用性。
- 写进程在 COMMIT 之后、删除缓存前退出，主库已有新值而 Redis 仍是旧值。另一进程从同一张表重放成功，重复执行时没有待办。关闭客户端和注入回调 panic 分别验证失败保留及跳过异常项。双消费者竞争允许重复删除，同一记录只确认一次。
- M8 写入并预热，M9 隐藏该商品。M10 连续两次迁移仍保持隐藏，恢复后原中文标题保留。兼容检查也复现了旧 M8 仍可返回 200 的风险。`product-cache-repair` 需要运维方定期调用。应用回退演练不代表商品数据库可自动回滚。
- 从 MySQL 反查已有基表，可读写精确整数、微秒日期、空时间和显式声明的布尔字段。无法可靠映射的 DECIMAL、复合主键与只有唯一索引的表会拒绝生成。本轮没有从现有结构反向生成 DDL。
- SQL Server 本轮仅检查部分更新的 SQL 和参数。上轮服务记录见 [M9 验收](../m9/README.md)，没有在 M10 启动 SQL Server 或接受许可。

## 复查命令

仓库根目录执行。归档日志截取对应测试与版本，去除隔离服务启动和停止输出，临时工作目录替换为 `<work>`。`records` 仅读取版本库文件，不会启动数据库。

~~~bash
bash scripts/check.sh
bash scripts/m10-check.sh core
python3 scripts/m10-records.py --check
GOWORK=off go run ./src/internal/apicheck -check plans/m10/api.txt
~~~

以下命令会改动实验数据。先准备[隔离空 MySQL 和 Redis](../../docs/m4/infra/README.md)、[独立 PHP 环境](../../src/archive/m2/verify/php-runtime/setup.sh)和回环 PostgreSQL（15432、postgres 库、labadmin，按需设置 `PGPASSWORD`）。商品升级必须先于其他商品用例。完整 Git 历史用于取出旧版本。

~~~bash
work=$(mktemp -d)
mkdir "$work/m8" "$work/m9"
git archive b829938bfbd07faccff05fe7e5ca1711fc906191 | tar -x -C "$work/m8"
git archive 35bbb048a2ebe6808c10764b95ea20f714e77603 | tar -x -C "$work/m9"
HF_UPGRADE_SOURCE="$work/m8" HF_M9_SOURCE="$work/m9" python3 scripts/m9-shop-upgrade.py
bash scripts/m10-check.sh live
bash scripts/m10-check.sh php
bash scripts/m10-check.sh dialects
HF_UPGRADE_SOURCE="$work/m9" HF_UPGRADE_FROM=M9 bash scripts/m7-release.sh
~~~

[主从脚本](../../scripts/m10-replica.py)独立初始化两个临时数据目录，使用随机凭据，限制到回环端口 14306、14307。需要非 root Linux 用户和 MySQL 客户端、服务端二进制。默认目录为 `/usr`，可将 `M10_MYSQL_BASE` 指向包含 `bin/mysql`、`sbin/mysqld` 及其运行库的目录。两台实例退出后清理目录。此脚本不操作已有数据库。

~~~bash
bash scripts/m10-check.sh replica
~~~

## 参考与隔离范围

Hyperf v3.2.9 的[模型生成](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/db/gen.md)、[数据库迁移](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/db/migration.md)、[模型缓存](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/db/model-cache.md)和[属性实现](https://github.com/hyperf/hyperf/blob/v3.2.9/src/database/src/Model/Concerns/HasAttributes.php)用于核对接口语义。[PHP 对照](../../src/orm/testdata/dirty.php)只验证列差异和事件顺序。GTID 读取和失效表由 Go 侧显式实现，未声称与 PHP 的内部实现一致。
