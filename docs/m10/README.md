# M10 · 已有数据库迁移与写后读取

[双版本验收](../../plans/m10/README.md) · [108 组件进度](../../plans/m10/Hyperf_Go_M10_108组件迁移进度.csv) · [M9 基线](../m9/README.md)

已有 Hyperf 应用常需要保留原表、原主键与历史数据。本阶段从已有表生成模型，验证不同事务修改不同列时的保存结果，再处理复制延迟和缓存失效。所有业务代码继续通过主模块、`hf` 与 `shop` 接入。

| 路径 | 入口 | 使用范围 |
| --- | --- | --- |
| M10-A 迁移 | [MigrateFor / RollbackFor](migrations.md) | PostgreSQL、SQLite 的事务迁移，MySQL 沿用迁移记录与失败保护 |
| M10-B 建模 | [hf make model --from-db](schema.md) | 从 MySQL 基表读取元数据生成 Go 源码，显式指定布尔列 |
| M10-C 写入 | [Dirty / UpdateDirty](dirty.md) | 比较原始快照，只写变化列。原有全量更新 API 保留 |
| M10-D 读写路由 | [MySQLPosition / SessionAfterMySQL](consistency.md) | 需要跨请求读到已确认提交时，在同一个 Router 上核对 GTID |
| M10-E 缓存补偿 | [Invalidations](consistency.md) | MySQL 同事务写入失效事件，提交后删除 Redis 缓存，可手动或定期补偿 |
| M10-F 应用升级 | [商品命令与 HTTP](../../src/modules/products/products.go) | 保留 M8 写入和 M9 软删除，加入版本 3 失效表与修复命令 |

## 按现有数据库选择接入方式

- 已有 MySQL 表时，先按[反查说明](schema.md)使用只读凭据生成模型。审查类型和主键，尤其注意布尔、金额、时区与软删除列。再显式注册关系、权限或事件。不要把同名建表迁移直接用于已有表。
- 新项目仍可使用 [M9 的字段声明](../m9/cli.md)创建模型和 MySQL 建表迁移。PostgreSQL 或 SQLite 项目需自行编写对应的单条 DDL，指定方言后使用自己的迁移历史表。
- 修改已读取的行时，保留未被修改的快照，用 `UpdateDirty` 避免把陈旧的其他列写回。对同一列有冲突检测要求时，仍需业务版本号或条件写入。

## 将 shop 从 M9 升级

1. 先备份商品和迁移历史，暂停商品写入，排空旧实例。来自 M8 的项目应先阅读[软删除升级顺序](../m9/README.md)。旧版 M8 仍能显示软删除记录。
2. 用当前二进制执行 `products-migrate`。版本 1 和 2 的 SQL 及摘要保持不变。版本 3 新建 `shop_product_invalidations`，保留 `shop_products.deleted_at` 和既有缓存命名空间。服务启动不自动改表。
3. 验证一个可见商品和一个软删除商品，恢复测试记录并核对标题。启用 `product-cache-repair` 的周期任务，按积压和失败率安排频率。单次最多取 100 条，不会自己驻留运行。
4. 如需降级，暂停写入，用新版本完成补偿并核查待处理表。保留第 3 版表和历史记录。旧 M9 的迁移器只认识两个版本，重新运行会判定历史漂移。不要直接回退到 M8，也不要删除迁移历史来绕开检查。迁移版本 3 没有自动 Down。

以下命令在仓库根目录执行，只适用于[隔离空实例](../m4/infra/README.md)。检查已有环境时请单独选择测试 ID。

~~~bash
work=$(mktemp -d)
GOWORK=off go build -o "$work/shop" ./src/cmd/shop
"$work/shop" products-migrate
"$work/shop" product-put 42 深圳
"$work/shop" product-put 42 高州
"$work/shop" product-delete 42
"$work/shop" product-restore 42
"$work/shop" product-cache-repair
~~~

[实测脚本](../../scripts/m9-shop-upgrade.py)顺序运行三个实际二进制检查数据库升级。离线应用的模块升级回退另见[验收记录](../../plans/m10/README.md)。这两组测试都没有执行线上无停机切流。
