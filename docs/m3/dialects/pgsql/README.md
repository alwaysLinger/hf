# PostgreSQL 专项

使用 Debian 13 amd64 普通用户。需要 PHP 运行时、PDO_PGSQL、Go 1.26+、Python 3、Bash、curl、sha256sum、dpkg-deb、libicu76、libxml2、libxslt1.1、libldap2、tzdata 和 PostgreSQL 所需的系统库。测试环境没有调用系统 PostgreSQL 服务。

先按项目根目录的 PHP 安装说明准备 HYPERF_PHP_HOME。脚本通过 Composer 自动加载器追加同一 Hyperf 固定提交的 hyperf/src/database-pgsql/src 目录，使用 PostgresConnector 和 PostgreSqlConnection。compare.py 同时核验 Hyperf Database 3.2.9 和连接器源码摘要。

## 运行

在本目录执行。安装目录和结果目录需要尚未存在。首次下载需要访问 Debian 软件仓库和 Go 模块代理，后续复测只需本地二进制及模块缓存。

~~~bash
export M3_PG_HOME=/tmp/m3-pg17
bash setup.sh "$M3_PG_HOME"
bash run.sh /tmp/m3-pgsql-results
~~~

setup.sh 按 packages.sha256 的固定 URL 下载服务端、命令行和 libpq 包，校验摘要后局部解包。run.sh 每次在新目录初始化独立测试实例，只监听 127.0.0.1:15432，使用一次性随机密码，测试完成自动停止并清除该临时实例。请为每次重跑指定新的结果目录。程序分别向 php_orders 和 go_orders 写入数据，结束时交叉读取对方的表。

## 观察结果

- PHP 8.4.27 与 Go 1.26.12 和 1.27.0 分别对照。数据库为 PostgreSQL 17.12，Go 驱动为 lib/pq 1.10.9。evidence 与 evidence-go127 各含一套 12 项双端检查和两个方向的跨读。
- 首次插入通过 Hyperf insertGetId 与 Go INSERT RETURNING 取得 1。事务中插入取得 2，回滚后表内只有 1 行，再次插入得到 3。回滚不退还已分配的 identity 序列值。
- 两个物理连接采用默认 READ COMMITTED。外层修改后，另一连接读取原始 NULL。保存点内更新并回滚，外层值仍为 outer，提交后另一连接读到 outer。
- 上海 2026-12-24 01:02:03.123456 与 UTC 2026-12-23 17:02:03.123456 指向同一时刻。数值列以十进制文本比较，时间由服务端 to_char 统一展示，JSONB 只核对嵌套空对象的类型。未比较各驱动原生时间对象、全部 JSON 编解码或查询构建器的所有语法。

该方言专项独立于订单主链，未涵盖 HTTP、缓存、连接池耗尽、并发死锁、复制或高可用。
