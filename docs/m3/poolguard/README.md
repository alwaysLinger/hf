# 连接复用和故障验证

这两个 Go 探针使用专用的回环地址与临时实例，分别检查 SQL 和 Redis。每个程序向标准输出写一个 JSON 对象，失败时以非零退出码结束。记录中的 same_connection 比较实际取得的 CONNECTION_ID() 或 CLIENT ID，动态编号不写入结果，便于跨次比较。

## 运行

先按交付包说明启动相应的隔离数据库，再从 Go 模块根目录执行。Redis 固定为 127.0.0.1:16379。SQL 仅接受下列两个实例、m3 账号和 m3test 库。

~~~bash
export M3_DSN='m3:m3test@tcp(127.0.0.1:13306)/m3test?parseTime=true&loc=UTC'
go run -race ./poolguard/cmd/probe > mysql-pool.json
M3_DSN='m3:m3test@tcp(127.0.0.1:14000)/m3test?parseTime=true&loc=UTC' go run -race ./poolguard/cmd/probe > tidb-pool.json
go run -race ./poolguard/cmd/redisprobe > redis-pool.json
M3_POOL_TEST_DSN="$M3_DSN" M3_REDIS_POOL_TEST=1 go test -race -count=3 ./poolguard/...
~~~

最后一条调用额外的可选实测。可切换 M3_POOL_TEST_DSN 重跑 TiDB。未设置环境变量时，go test 跳过实例测试，保留本地参数校验。不要把这些命令指向业务实例。

## SQL 探针

MySQL 8.4.13 和单机 TiDB v8.5.4 均使用 go-sql-driver/mysql v1.9.3。每个池最多一个连接，慢查询观察者和断线注入分别使用独立的池。

| 样例 | 观察及断言 |
| --- | --- |
| wait_cancel | 先持有唯一连接，直到 WaitCount 增加后才取消等待者。原持有者可以继续查询 |
| rows_early_close | 扫描一个 NULL 并提前关闭两行结果集，InUse 从 1 降至 0 |
| unguarded_control | 直接设置 @tenant 为 alice 并归还。下次借用同一物理连接仍读到 alice。此组用于确认问题可复现 |
| scoped_tenant | WithTenant 在固定连接上绑定 bob。成功后把 @tenant 置为 NULL，下一次借到同一连接读到 NULL |
| discard_on_failure | 回调返回错误、panic 或取消时均保留原失败信息，下一次得到新连接，租户值为 NULL |
| transaction_cancel | 在独立随机表 m3_pool_* 中写入一行，事务内可见。取消 BeginTx 使用的上下文后提交失败，重新查询为零行。程序负责删除本次创建的表 |
| statement_cancel | 只查询本次连接 ID 的 processlist 记录，确认 SLEEP 已执行后取消。客户端收到取消错误，下一次查询使用新连接 |
| dead_idle_tcp | 仅关闭独立探针持有的空闲客户端 TCP 套接字。之后的只读查询重新建连，累计两次拨号。标准错误内预期可见 closed network connection |

WithTenant 只管理约定的一个会话变量。回调需要关闭 Rows，不应保留句柄、执行事务控制或改变其他会话参数。清理失败意味着连接需要淘汰，业务写入可能已经发生。不要据此重放写请求。持久化访问控制仍须在库表权限和查询条件中落实。

额外集成测试覆盖 24 个并发调用者共用 2 个物理连接，以及成功回调返回前 TCP 断开导致清理失败。观察到客户端取消与连接替换，不能据此认定服务端语句立即终止，也未验证提交响应丢失时的业务幂等。

## Redis 探针

实测使用 Redis 8.0.2 单机、go-redis v9.17.2、RESP2。每个客户端池最多一个连接，关闭自动重试。所有键采用 m3:pool: 随机前缀，附 60 秒 TTL，程序结束时仅清理本次写入的键。

| 样例 | 观察及断言 |
| --- | --- |
| unguarded_control | 在 DB0 客户端借出的连接上 SELECT 1，归还后下次仍读到 DB1 的值 |
| explicit_restore | 在原连接 SELECT 0 后再归还，下一次使用同一连接读到 DB0 |
| discard_private_pool | 销毁本测试独享的单连接池，重新建池得到新的连接和 DB0 的值 |
| fixed_pools | DB0 和 DB1 分别配置独立客户端，交替读取同名键三轮都符合各自的值 |
| pipeline_runtime | SET、对字符串执行 LPUSH、SET，中间返回 WRONGTYPE，两次 SET 均生效 |
| tx_runtime | 相同三条命令放入 TxPipeline，中间命令执行时报错，两次 SET 仍生效 |
| tx_queue | 错误参数个数在进入执行阶段前被拒绝，同批次两次 SET 都没有写入 |
| watch_conflict | 另一个客户端在 WATCH 后改值，旧写入被拒绝，保留另一个客户端的值 |

推荐按逻辑库建立固定客户端池。动态切库必须保证同一连接恢复成功，示例里主动销毁的客户端仅服务于该样例，不能直接套用到共享客户端。Redis 批量操作应逐项核对命令结果，不能把批次报错视为已回滚。单机多库结果不适用于 Redis Cluster。

## 核查入口

- [Go sql.Conn.Raw](https://pkg.go.dev/database/sql#Conn.Raw) 与 [go-sql-driver/mysql 连接实现](https://github.com/go-sql-driver/mysql/blob/v1.9.3/connection.go)。
- [Redis SELECT](https://redis.io/docs/latest/commands/select/) 与 [Redis 事务文档](https://redis.io/docs/latest/develop/using-commands/transactions/)。
