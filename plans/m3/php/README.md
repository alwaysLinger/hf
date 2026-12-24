# M3 PHP 行为对照端

执行基线是 Hyperf v3.2.9、PHP 8.4.27、Swoole 6.3.2、phpredis 6.2.0 及 PDO MySQL。沿用 M2 锁文件及已固定摘要的 Hyperf 主仓压缩包。锁文件未启用 Redis 模块，`reference.php` 用同一份源码中的 `src/redis/src` 注册 PSR-4。测试只在专用回环库运行。

## 启动

在 M3 根目录执行。已有相同环境时，设置 `HYPERF_PHP_HOME` 指向包含 `bin/php`、`root/vendor` 及 `hyperf` 的目录即可。首次安装使用全新的绝对路径，需要联网。

~~~bash
export HYPERF_PHP_HOME=/tmp/hf-m3-runtime
bash php/setup.sh
bash php/run.sh versions <<< '{}'
~~~

运行读写和 HTTP 测试前，按根目录说明启动临时数据库和 Redis，创建 `fixtures/schema.sql` 中的表。MySQL 默认使用 `127.0.0.1:13306`，测试库名 `m3test`，本地测试账号 `m3`，默认密码 `m3test`。可通过 `M3_DB_PORT`、`M3_DB_NAME`、`M3_DB_USER`、`M3_DB_PASS` 指定。TiDB 使用 `M3_DB_PORT=14000`。Redis 连接 `127.0.0.1:16379`，DB 0，端口可通过 `M3_REDIS_PORT` 配置。

~~~bash
bash php/run.sh pool <<< '{}'
bash php/run.sh read <<< '{"id":"1"}'
bash php/run.sh query <<< '{"tenant":"orders","limit":2,"offset":0}'
bash php/run.sh cache <<< '{"op":"set","key":"m3:sample","value":{"price":"1.2500"},"ttl":15}'
bash php/run.sh serve
~~~

## 测试入口

| 命令 | 范围 |
| --- | --- |
| `write`、`read` | 使用 `OrderRow` 模型保存并重新查询。金额和 ID 在协议中为字符串，时间是带六位小数的 UTC 约定值。JSON 列显式按对象模式解码，保留空对象和空列表 |
| `query` | 租户条件绑定、总数、排序与分页、`hasMany` 预加载。输出包含模型查询生成的 SQL，以及 `QueryExecuted` 事件观测到的 SQL 和绑定值 |
| `tx` | 接收 `record`、`mode`。支持 `commit`、`rollback`、`inner_rollback`、`outer_rollback`、`after_error`。返回回读结果、归一化步骤和原生模型及数据库事件 |
| `pool` | 同一单连接池顺序服务四个独立协程。第一个写入会话变量并留下未完成事务，第二个检查自动回滚和变量残留，第三个显式清理，最后一个复核 |
| `cache` | `RedisDriver` 配置 `JsonPacker` 和空附加前缀，只接受 `m3:` 开头的键。输出命中状态、解码值、原文和秒级 TTL。命中且值为 null 与未命中分别记录 |
| `serve` | 监听 `127.0.0.1:19535`，可传位置参数替换端口。只注册 `POST /orders`，标准输出 `READY` 后接受请求，SIGTERM 关闭 |

## 实际调用与限制

- Swoole 协程 HTTP 宿主调用 Hyperf `HttpServer\Server::onRequest`、路由、核心中间件、PSR-7 请求响应、DI 及事件分发。探针手工引导必需依赖，没有加载业务应用注解和完整服务进程管理。PHP 对照端未执行 Go 的两层切面。
- `TransactionCommitted` 在内部逻辑事务结束时也可触发。`TransactionCommitted@1` 后仍可能发生 `TransactionRolledBack@0`。HTTP 只在层级归零且物理事务已提交后投递，CLI 的 `after_error` 也只在此时抛错。模型 `Created` 和 `Saved` 在事务内触发，不能据此判定持久化成功。
- HTTP 订单行和待投递记录在同一事务写入。提交后通过 `RedisDriver` 取得 Hyperf Redis 连接，直接读取 `DEL` 返回值，以区分键原本就不存在和操作失败。删除成功后更新 `sent`。有待处理记录时，重放同一请求会再次投递。重放校验包括金额、租户、时间、版本、备注、JSON 值和形状，对象键顺序不影响结果。
- 仅在本地故障测试中使用 `M3_INJECT=1 bash php/run.sh serve` 和 `X-M3-Fault`。`before` 在提交前中断，返回 409。`after` 在物理提交后、删除缓存前中断，返回 202。默认忽略故障头。
- HTTP 状态及数据库比对针对约定内的输入，未覆盖全部错误响应、超大 JSON 数值、浮点词法、任意 ORM 关联或分布式事务。PHP 探针只有一个连接，无并行投递锁和后台重试器，结果不能推导多实例的投递次数。幂等删除允许重复，不能保证只执行一次。
- Hyperf `JsonPacker` 会把空对象解码为 PHP 空数组。即便 Redis 存储原文为 `{}`，读回的 JSON 表示也可能变成 `[]`。数据库对照端使用显式对象解码，不受同一转换影响。
- 协程归还连接时自动回滚不表示会话已还原。专门探针使用 `@m3_tenant` 作为标记，只清除本次标记，不会清空库或修改其他会话。

## 可选的 JSON 形状保留策略

为 `cache` 命令显式传入布尔值 `preserve_shape=true`，`RedisDriver` 将使用随包的 `ObjectJsonPacker`。它实现 Hyperf `PackerInterface`，编码保留原有 Unicode 策略，解码通过 `json_decode($data, false, 512, JSON_THROW_ON_ERROR)` 生成对象和列表。既有 Redis JSON 数据可直接读取，不需要刷新键。数值超出 PHP 可精确表示范围时仍应使用字符串。

~~~bash
bash php/run.sh cache <<< '{"op":"set","value":{},"key":"m3:shape","ttl":20,"preserve_shape":true}'
bash php/run.sh cache <<< '{"op":"get","key":"m3:shape"}'
bash php/run.sh cache <<< '{"op":"get","key":"m3:shape","preserve_shape":true}'
~~~

同一条 `{}` 数据用默认配置读取时显示为 `[]`，启用策略后显示为 `{}`。采用此策略的应用需要能处理 `stdClass`。依赖关联数组下标访问的业务应在边界显式转换。异常 JSON 会抛出异常。该选项仅用于本包缓存命令，不会修改 Hyperf 的默认配置。

## 上游源码

- [数据库事务](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/database/src/Concerns/ManagesTransactions.php)
- [连接归还](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/db-connection/src/Connection.php)
- [缓存 RedisDriver](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/cache/src/Driver/RedisDriver.php)
- [JSON 解码](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/codec/src/Packer/JsonPacker.php)
