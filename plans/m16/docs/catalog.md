# M16 · 不可变产品目录

[目录实现](../../../src/starter/catalog/catalog.go) · [离线测试](../../../src/starter/catalog/catalog_test.go) · [MySQL 和 Redis 联测](../../../src/starter/catalog/live_test.go)

`catalog.New(db, store, rec)` 使用调用方管理的 MySQL 连接池、可选缓存和追踪记录器。构造时只检查映射。传入 `nil` 缓存即可直接读 MySQL。启用缓存时，传入实现 `catalog.Store` 的 `*cache.Store`，为每套数据源选择独立的 Redis 命名空间。连接的创建、关闭和超时由调用方负责。

## 通过脚手架运行

选择 `hf new --with orm demo` 创建只依赖 MySQL 的目录，或用 `--with cache` 同时启用 ORM 和 Redis。以下示例在本机运行带缓存的服务。先按[配置规则](config.md)在环境中设置 `HF_CFG__DATABASE__DSN`、`HF_CFG__REDIS__ADDR`、`HF_CFG__REDIS__PREFIX` 以及需要时的 `HF_CFG__REDIS__PASSWORD`。运行迁移的账号需要建表权限。

~~~bash
hf new --with cache demo example.org/catalog
cd demo
go run . catalog:migrate
go run . serve 127.0.0.1:19503
~~~

在另一终端创建并读取产品。

~~~bash
curl -i -H 'Content-Type: application/json' -d '{"id":"42","name":"春茶"}' http://127.0.0.1:19503/items
curl -i http://127.0.0.1:19503/items/42
~~~

[HTTP 入口](../../../src/scaffold/modules/app/orm.go.tmpl)首次创建返回 201，同值重放和成功查询返回 200，写入冲突返回 409，缺失记录返回 404，领域校验失败返回 422。示例允许公开写入，接入真实服务前需添加鉴权。

## 建表和读写

部署时显式执行一次 `Migrate(ctx)`。它执行下列 DDL，重复执行会保留已有表，既不升级也不校验旧表结构。MySQL 连接也应支持 `utf8mb4`。

~~~sql
CREATE TABLE IF NOT EXISTS hf_catalog (
    id BIGINT UNSIGNED NOT NULL PRIMARY KEY,
    name VARCHAR(128) NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4
~~~

例如，在已初始化的目录上写入和读取一个产品。`id` 的 JSON 类型是字符串，客户端无需将大整数转换成浮点数。

~~~go
func example(ctx context.Context, c *catalog.Catalog) (catalog.Item, error) {
    item := catalog.Item{ID: "9007199254740993", Name: "春茶"}
    if _, err := c.Put(ctx, item); err != nil {
        return catalog.Item{}, err
    }
    return c.Find(ctx, item.ID)
}
~~~

| 调用 | 结果 |
| --- | --- |
| `Put` 首次写入并确认提交 | `true, nil` |
| 同一 ID 和相同名称重复写入 | `false, nil` |
| 同一 ID 对应不同名称 | `false, catalog.ErrConflict`，保留原记录 |
| `Find` 查询不存在的 ID | `catalog.ErrNotFound`，不缓存空结果 |
| ID 或名称不合法 | `catalog.ErrInvalid`，在存储操作前返回 |

ID 取值为 `1` 到 `18446744073709551615`，只允许无前导零、无符号前缀的十进制表示。名称须为有效 UTF-8，包含 1 到 128 个 Unicode 码点，不能全是空白。保留大小写和首尾空白，按原字符串比较。

`Put` 通过 `data.Within` 与 `orm.Model.Create` 写入，依靠主键唯一性处理并发。仅当 MySQL 返回重复键错误 1062 且事务确认回滚时，才回查数据库并比较原值。提交结果不明时直接返回错误，不自动重放。对外响应应映射领域错误，并隐藏数据库和缓存驱动的错误文本。

## 缓存与追踪

`Put` 不写缓存。`Find` 通过 `Remember` 读取 `catalog:v1:<id>`，缓存未命中时回源查询，并将结果序列化为 JSON 保存 5 分钟。建议给 `ctx` 设置截止时间，限制等待并发回填的时间。Redis 出错、缓存内容损坏或记录 ID 不匹配时返回错误。该策略以目录不可变为前提。若在外部改写表数据或切换数据库，需清理对应缓存或更换命名空间。

追踪使用固定的 `sql/catalog.migrate`、`sql/catalog.put`、`sql/catalog.find` 和 `redis/catalog.remember`。首次读取的 SQL span 隶属缓存 span，下一次命中时只产生缓存 span。记录器不接收产品 ID、名称、缓存键和原始错误文本。缓存值本身含产品数据，应限制 Redis 访问范围。

## 复测

在仓库根目录执行。离线用例覆盖参数边界、禁用缓存、损坏的缓存内容、驱动错误与追踪字段。

~~~bash
go test -race -count=1 ./src/starter/catalog -run '^TestM16Catalog(Validation|CacheHit|SQLFailure)$'
~~~

联测仅使用本机隔离测试库 `127.0.0.1:13306/m3test` 和 Redis `127.0.0.1:16379`，沿用 [测试连接](../../../src/data/store.go)。用例重复建表，以超过有符号 64 位上限的随机 ID 并发写入八次，断言仅创建一条记录、不同值写入冲突，再检查缓存未命中、SQL 回源和后续命中的追踪关系。结束后清理本次插入的行和缓存键，保留表结构。

~~~bash
M16_CATALOG_LIVE=1 go test -race -count=1 -v ./src/starter/catalog -run '^TestM16CatalogLive$'
~~~
