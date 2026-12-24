# Hyperf DB 轻量客户端

本探针单独调用 Hyperf 3.2.9 的 [hyperf/db](https://github.com/hyperf/hyperf/tree/111f4122bbd2551726df980a01c040e88bdb4d09/src/db/src)。PHP 侧从固定源码树载入 DB 门面、PoolFactory、MySQLPool 与 MySQLConnection，在 Swoole 协程内通过 PDO 访问真实 MySQL 8.4.13。Go 侧通过 database/sql 和 go-sql-driver/mysql v1.9.3 运行相同场景。这里没有调用 db-connection 的模型或查询构造器。

## 观察结果

Go 1.26.12 和 1.27.0 分别运行，两端每轮 8 个输出字段一致。PHP 写入的两行由 Go 读取，Go 写入的两行由 PHP 读取，两个方向均核对了预期结果。

| 行为 | 对照结果 |
| --- | --- |
| insert_id、initial | 取得自增 ID 1，正确读出中文、单引号、SQL NULL 和精确小数 12345678901234.5600 |
| affected、inside、same_connection | 事务内更新一行，立即可读，前后 CONNECTION_ID() 相同 |
| after_rollback | 撤销修改后 note 恢复为 NULL |
| missing | Hyperf fetch 空结果返回 null。Go 显式将 sql.ErrNoRows 映射为 null |
| rows | 第二次事务提交后标签更新生效，第二行的空字符串与第一行的 NULL 可区分。Go 使用指针接收可空文本，以字符串保留 DECIMAL 精度，检查 Rows.Err、释放及在用连接数 |

两个方向均为独立进程回读已提交状态。单连接复用、故障替换、查询取消另见 [poolguard](../poolguard/README.md)。本探针未覆盖 PHP 端断线重试、事务中途断网、协程间并发隔离或跨数据库事务。

## 复测

在上层 Go 模块目录执行，先按主说明启动专用 127.0.0.1:13306 的 m3test 实例并配置 HYPERF_PHP_HOME。脚本依赖 Bash、Go 竞态检测工具链、Python 3 和主项目使用的相同 Go 依赖。输出目录需尚未存在。

~~~bash
bash lightdb/run.sh /tmp/hyperf-m3-lightdb
~~~

脚本创建两个随机命名的 m3_light_ 前缀表，正常运行后自动删除。请仅在一次性测试实例中运行。原始记录见 [evidence](../../../plans/m3/lightdb/evidence) 与 [evidence/go127](../../../plans/m3/lightdb/evidence/go127)。upstream.sha256 用于核对七份关键 PHP 源文件。
