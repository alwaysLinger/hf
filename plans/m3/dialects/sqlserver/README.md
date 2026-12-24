# SQL Server 方言生成对照

验证限于 SQL 文本、绑定列表和标识列读取方式。没有安装或连接 SQL Server。PHP 端运行 Hyperf 3.2.9 原始 SqlServerBuilder、SqlServerGrammar 和 SqlServerProcessor，在驱动调用边界记录 SQL 并返回预置字符串 42。Go 使用独立标准库模块生成同一组受限语句，未加载数据库驱动。

Go 1.26.12 与 1.27.0 各自和 PHP 比较，以下 7 组结构化输出一致。

| 用例 | 验证内容 |
| --- | --- |
| top | 无偏移的条数限制生成 TOP 5 |
| ordered_page | 两列降序排列，再 OFFSET 10 ROWS 和 FETCH NEXT 5 ROWS ONLY。整数和小数字符串按原序绑定 |
| offset_no_order | 未提供排序时，Hyperf 自动补 order by (SELECT 0)。如需跨页顺序稳定，业务查询应显式指定含唯一键的排序 |
| quoted_identifier | 多段限定名按段加方括号，名称中的右括号转义为两个右括号。带引号的值通过参数传递 |
| bindings | IS NULL 不占绑定位置，其余值依次为整数、小数字符串和中文字符串 |
| pdo_identity | 插入后，Hyperf 处理器调用模拟的 PDO.lastInsertId，保留插入项中的 null 绑定 |
| odbc_identity | 插入后，处理器通过写连接发出 SELECT CAST(COALESCE(SCOPE_IDENTITY(), @@IDENTITY) AS int) AS insertid，记录并解析预置结果 |

Go 输出保留 Hyperf 的问号占位符便于比较。接入实际 Go 驱动前需要核对参数命名、批次作用域、触发器、标识列宽度及取回方式。模拟返回值只说明处理器分支与类型转换可复现，无法验证真实生成值、执行结果、锁、分页稳定性或事务隔离。

## 复测

在本目录执行。实时模式沿用主项目 HYPERF_PHP_HOME，直接加载本地源码树。离线模式读取 PHP 存档。两种模式都使用 Go 重新生成文本和绑定，输出目录须尚未存在。

~~~bash
bash run.sh /tmp/m3-sqlserver
bash run.sh /tmp/m3-sqlserver-recorded --offline
~~~

[evidence](../../../../plans/m3/dialects/sqlserver/evidence) 和 [evidence/go127](../../../../plans/m3/dialects/sqlserver/evidence/go127) 保存两轮原始 SQL 与参数、断言结果和竞态测试日志。upstream.sha256 对应固定 [SQL Server 源码](https://github.com/hyperf/hyperf/tree/111f4122bbd2551726df980a01c040e88bdb4d09/src/database-sqlserver/src) 及 [通用查询构造器](https://github.com/hyperf/hyperf/tree/111f4122bbd2551726df980a01c040e88bdb4d09/src/database/src/Query) 的六份源文件。
