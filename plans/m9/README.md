# M9 · ORM 与数据库验收

[接入与升级](../../docs/m9/README.md) · [108 组件进度](Hyperf_Go_M9_108组件迁移进度.csv) · [API 清单](api.txt) · [相对 M8 新增](api-additions.txt)

基线为 [M8 主线提交](https://github.com/huangdijia/hyperf-go/commit/b829938bfbd07faccff05fe7e5ca1711fc906191)。本轮更新 10 个组件的验证范围，其他行沿用历史证据。矩阵记录迁移进度，不表示所有组件都与 PHP 等价。主模块导出清单按 Linux amd64、默认标签、关闭 CGO 统计，60 个包、992 项，较 M8 增加 80 项，无删除。未据此推断 ABI 或行为完全兼容。

| 环境和范围 | Go 1.26.12 | Go 1.27.0 | 断言 |
| --- | --- | --- | --- |
| 单元与独立应用 | [记录](core-go126.txt) | [记录](core-go127.txt) | 四种方言的参数、分页和拒绝路径，类型映射、批量关系、连接路由、CLI 生成和拒绝覆盖 |
| MySQL 8.4.13、Redis、Hyperf v3.2.9 | [记录](live-go126.txt) | [记录](live-go127.txt) | 事务、模型、关联、商品 HTTP、Redis 失效、独立项目建表和撤销，对照真实 PHP 事件序列 |
| SQLite 3.50.4、PostgreSQL 17.12 | [记录](dialects-go126.txt) | [记录](dialects-go127.txt) | 与 MySQL 共用同一探针，SQLite 为内存库，PostgreSQL 使用回环服务 |
| SQL Server 2022 Developer 16.0.4335.5 | [记录](sqlserver-go126.txt) | [记录](sqlserver-go127.txt) | 同一临时实例，验证 CRUD、联查与分页、UPDLOCK、命名保存点、软删除和提交后事件 |
| M8 商品数据库升级 | [记录](shop-go126.txt) | [记录](shop-go127.txt) | 运行 M8 二进制，写入并缓存中文标题，重复执行 M9 迁移，验证软删除与恢复 |
| M8 离线应用切换 | [记录](upgrade-go126.txt) | [记录](upgrade-go127.txt) | 文件代理安装、冲突回滚、切换到当前模块后恢复原清单和测试 |

SQL Server 记录摘自 [M9 隔离任务](https://github.com/huangdijia/hyperf-go/actions/runs/51477626709/job/159082106853)，对应[实现提交](https://github.com/huangdijia/hyperf-go/commit/f6bffd364e341ef2acf685204939c4c9f0560d5c)。两个工具链依次使用同一台临时服务，以 go-mssqldb v1.9.3 连接 tempdb。日志只保留工具链、测试和模块校验输出。任务设置了退出清理，启动步骤只限本轮，归档时已从工作流移除。后续 CI 复核日志及生成 SQL，不会自动接受许可或启动 SQL Server。

## 实测发现和限制

- [跨库探针](../../src/labs/dialects/dialects_test.go)写入两个团队、五条商品，验证 Unicode、增删改查、事务回滚、内外连接、IN 子查询。筛选后总数为 3，合计为 41，跳过首行取两条得到 ID 2 和 3。写入后监听器否决使保存点回滚，外层随后可成功软删除和恢复。各引擎手工建立测试表，DDL 生成和迁移器只验证 MySQL。
- [PHP 参考程序](../../src/orm/testdata/reference.php)与 [Go 对照](../../src/orm/live_test.go)按创建、修改、软删除和恢复逐项比较 16 个写事件以及删除后的不可见、恢复后的可见状态。无注解扫描、动态属性及所有读事件的等价保证。
- 多个父对象的一对一、一对多和多对多各执行 1、1、2 条关联查询。该数字来自当前小样本，超过批量窗口时会追加查询。未将其外推为性能结论。
- [双版本商品实测](../../scripts/m9-shop-upgrade.py)发现，M9 软删除后返回 404，旧 M8 进程仍返回 200，再请求 M9 保持 404，恢复后返回 200 且原标题未变。缓存分区可以隔离旧值，无法阻止旧实例展示已删除数据。
- 同一 MySQL 上两个连接池验证连接等待、事务绕过缓存、回滚保留、提交后失效和回调异常。未测真实复制延迟。提交后错误需修复缓存，不能据此重放 SQL。软删除前请先阅读[升级边界](../../docs/m9/README.md)。
- [CLI 生成验证](../../scripts/m9-generated.sh)使用独立临时应用，执行建表、提交、精确整数与中文字段读取、撤销。生成器以字段声明为输入，不读取线上结构。离线应用回退不包含商品数据。

## 复测

从仓库根目录执行。本地记录对临时目录前缀做归一化，服务输出截取 M9 专项。静态复核不访问外部实例。

~~~bash
bash scripts/check.sh
make orm
python3 scripts/m9-records.py --check
GOWORK=off go run ./src/internal/apicheck -check plans/m9/api.txt
~~~

服务套件会写入和清理测试表，只能指向隔离实验实例。MySQL 和 Redis 使用[回环约定](../../docs/m4/infra/README.md)。PHP 对照使用[既有安装脚本](../../src/archive/m2/verify/php-runtime/setup.sh)准备的 `HYPERF_PHP_HOME`。PostgreSQL 为本机 15432 的 postgres 库，用户 labadmin，按需设置 `PGPASSWORD`。

~~~bash
bash scripts/m9-check.sh live
bash scripts/m9-check.sh php
bash scripts/m9-check.sh postgres
~~~

仅在已有许可和授权的隔离 SQL Server 测试库上，设置临时 `MSSQL_SA_PASSWORD` 后可执行 `bash scripts/m9-check.sh sqlserver`。该命令只连接 127.0.0.1:11433 的 tempdb，驱动在临时模块中加载，不启动服务、不接受许可。测试连接信任本机测试证书，不能直接用于生产。

在具有 M8 历史提交的完整仓库中复查离线应用升级与回退。最后一条命令单独验证商品数据库升级，须使用全新的本地 MySQL 和 Redis 空实例。

~~~bash
export HF_UPGRADE_SOURCE=$(mktemp -d) HF_UPGRADE_FROM=M8
git archive b829938bfbd07faccff05fe7e5ca1711fc906191 | tar -x -C "$HF_UPGRADE_SOURCE"
GOWORK=off go run ./src/internal/apicheck -root "$HF_UPGRADE_SOURCE" -check plans/m8/api.txt
bash scripts/m7-release.sh
python3 scripts/m9-shop-upgrade.py
~~~
