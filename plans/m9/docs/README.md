# M9 · ORM 与数据库迁移

[模型和关系](orm.md) · [查询与方言](query-dialects.md) · [连接池和模型缓存](pool-cache.md) · [生成器](cli.md) · [双版本验收](../README.md)

本页描述 M9 基线。当前主线的商品迁移还有第 3 版，请先阅读 [M10 升级与缓存补偿](../../m10/docs/README.md)。

M9 继续使用主模块、`hf` 和 `shop`。已有 M8 仓储可以直接接入模型层。只需要 SQL 查询的应用仍可单独使用 `database.Repository`。

| 希望迁移的行为 | 入口 | 本阶段边界 |
| --- | --- | --- |
| M9-A 模型生命周期 | [orm.Model](../../../src/orm/model.go) | 显式映射、JSON 值转换、事件否决、软删除与恢复。写入使用事务，向外部系统发通知放在提交后 |
| M9-B 关系预加载 | [orm.Batch](../../../src/orm/relations.go) | 一对一、一对多、多对多按键批量读取。多态关系和惰性代理未覆盖 |
| M9-C 查询 | [database.Query](../../../src/database/query.go) | 内连接、左连接、IN 子查询、标量聚合、计数和偏移分页 |
| M9-D 方言 | [数据库适配](../../../src/database/dialect.go) | MySQL、PostgreSQL、SQLite、SQL Server 的查询与模型写入路径。由应用引入对应驱动，DDL 迁移器限 MySQL |
| M9-E 一致性 | [Session](../../../src/database/pool.go) · [modelcache](../../../src/modelcache/model.go) | 事务内和写后读主库。提交后清缓存，失败须补偿 |
| M9-F 生成器 | [hf](../../../src/cmd/hf/schema.go) | 共享显式列声明生成 Go 模型和 MySQL 建表迁移。暂不反查已有数据库 |

## 用同一商品走完写入、删除和恢复

以下例子只在[隔离空实例](../../m4/docs/infra/README.md)运行，使用回环 MySQL 13306 和 Redis 16379。`products-migrate` 会创建表或变更已有的商品表，服务启动不会自动执行。

~~~bash
work=$(mktemp -d)
GOWORK=off go build -o "$work/shop" ./src/cmd/shop
"$work/shop" products-migrate
"$work/shop" product-put 42 '深圳'
"$work/shop" product-delete 42
"$work/shop" product-restore 42
~~~

[商品端到端测试](../../../src/modules/products/products_test.go)还检查每个阶段的读取。`GET /products/42` 在软删除后返回 404，直接 `product-put` 会被拒绝，恢复后重新读到原标题。读写都走同一模型。会话沿用 M8 的 HTTPS Cookie。若仅使用离线模板，可从[生成模型](cli.md)开始，自行接入驱动和连接池。

## 从 M8 升级商品模块

[跨版本实测](../shop-go126.txt)中，M9 软删除后返回 404，旧版 M8 仍会返回 200。即使缓存已经隔离，负载均衡也不能再把请求转给 M8。

1. 先备份表和迁移记录，暂停商品写入，排空旧请求，停止所有 M8 商品实例及写入任务。确认没有其他绕过模型的读写路径。新旧版本的缓存和写入租约命名空间不同，不宜混跑。
2. 用新二进制执行 `products-migrate`。版本 1 的定义保持不变，版本 2 新增可空的 `deleted_at DATETIME(6)`。历史行默认可见。失败时先核对实际表结构和迁移状态，见 [MySQL 迁移恢复](../../m8/docs/database.md)。
3. 启动 M9，验证已有商品的读取，用测试 ID 检查删除、404 与恢复，再开放写入。商品数据与租约使用 `shop_products_v2`，原有会话命名空间不变。
4. 如果已经产生软删除数据，禁止直接切回忽略 `deleted_at` 的旧读路径，否则已删除商品会重新可见。版本 2 没有自动 Down。回退前停止流量，保留备份，明确每条已删除记录的处置方式，核对新旧缓存并验证旧读路径。优先修复当前版本。

[离线项目升级演练](../README.md)覆盖依赖、装配清单和应用测试。该演练没有回滚商品表，也没有验证线上无停机切换。
