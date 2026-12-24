# Hyperf → Go · M3 数据访问、事务与缓存

[评估报告](Hyperf_Go_M3框架迁移评估.md) · [交互式全景](../../plans/m3/Hyperf_Go_M3验证全景.html) · [108 组件进度](../../plans/m3/Hyperf_Go_M3_108组件迁移进度.csv)

本目录是可复测的迁移原型。主模块使用 M2 的装配器和切面生成器。`modules/checkout` 提供真实订单写入，`wired` 是生成后的装配代码。`../m2` 是独立的 M2 基线，含 PHP 安装器。示例仅使用隔离实例和合成数据。切勿连接生产库或把验证服务对外开放。

## 1. 无网络复核

从解压根目录执行，第一组只需要 Python 3.10+ 和 sha256sum。会校验归档文件和已保存的比对结果，保留已知差异。

~~~bash
sha256sum -c SHA256SUMS --quiet
python3 verify/recorded.py
~~~

以下命令额外需要 Go、C 编译器和支持竞态检测的系统。主模块的数据库和 Redis 驱动已随 `vendor` 提供。已验证 Linux amd64 下 Go 1.26.12、1.27.0。

~~~bash
export GOWORK=off GOTOOLCHAIN=local GOPROXY=off
go vet ./...
go test -race ./...
go run ./cmd/hf check .
~~~

未设置实例变量时，以上测试跳过依赖数据库的检查。改变 `modules` 后运行 `go run ./cmd/hf generate .`，再运行 `check`。创建普通项目的 `hf new` 仍以 M2 简易模板为起点。本轮数据库示例直接位于当前主模块。

## 2. 实时复测全部场景

在全新的 Bash 会话中执行。使用 Debian 13 x86-64 普通用户、Bash、Python 3.10+、curl、tar、xz、dpkg-deb、sha256sum、Go 及 C 编译器。Node.js 可复现 JavaScript 大整数精度差异。首次安装需联网下载指定版本的 PHP、Composer 依赖、数据库二进制及部分独立模块的 Go 依赖。请预留数 GiB 临时空间。端口 13306、14000、16379、15432、19535、19536 需在本地回环地址可用。

~~~bash
set -euo pipefail
root="$(mktemp -d)"
export HYPERF_PHP_HOME="$root/php"
export M3_LAB="$root/lab"
export M3_PG_HOME="$root/pg"
bash php/setup.sh
bash infra/setup.sh "$M3_LAB" --tidb
bash dialects/pgsql/setup.sh "$M3_PG_HOME"
bash verify/all.sh "$root/results"
echo "$root/results"
~~~

`verify/all.sh` 负责启动与停止实例。MySQL 和 TiDB 测试会创建固定名称的表，写入固定编号的订单，并执行从该实验表生成的 PHP 迁移的 `up` 方法。第二次运行请另建全新的 M3_LAB 和结果目录。不要复用业务表。MySQL、Redis 和 TiDB 环境详见 [infra](infra/README.md)。本包未附数据库或 PHP 可执行文件。

只需 MySQL 与 Redis 时，准备新的 `M3_LAB`，安装时去掉 `--tidb`。启动后运行 `bash run.sh "$root/results"`。需要 TiDB 时，在启动 MySQL 后执行 `bash infra/tidb-start.sh "$M3_LAB"`，并在 `run.sh` 最后加 `--tidb`。退出前执行 `bash infra/stop.sh "$M3_LAB"`。不要在已启动的实例上重复运行 `verify/all.sh`。

## 3. 手动观察一次写入

准备一套单独安装、已启动的 MySQL 和 Redis 后，从主目录执行。`bridge init` 创建三个样例表。`serve` 默认不启用人为故障，下面第一行服务命令只在本实验启用注入。

~~~bash
go run ./cmd/bridge init
M3_INJECT=1 go run ./cmd/shop serve 127.0.0.1:19536
~~~

另开终端，在相同工作目录执行。

~~~bash
payload='{"id":"9901","tenant":"demo","note":null,"amount":"12.3400","placed_at":"2026-12-24 10:00:00.123456","payload":{},"version":1}'
echo '{"op":"set","key":"m3:order:demo:9901","ttl":120,"value":"old"}' | go run ./cmd/bridge cache
curl -i -H 'Content-Type: application/json' -H 'X-M3-Fault: after' --data "$payload" http://127.0.0.1:19536/orders
echo '{"id":"9901"}' | go run ./cmd/bridge status
go run ./cmd/shop drain
curl -i -H 'Content-Type: application/json' --data "$payload" http://127.0.0.1:19536/orders
~~~

预期第一次为 202，数据库已提交且 `sent=0`。恢复命令最多处理 100 项，删除缓存并标记已处理。重放相同内容返回 200。故障注入位于数据库提交之后、执行 DEL 之前。独立的 `data/tx_test.go` 另测真实提交后由驱动包装器返回错误。两者都没有制造真实的网络故障。

## 4. 从结论找到证据

| 入口 | 内容 |
| --- | --- |
| [data](../../src/archive/m3/data/tx.go) · [checkout](../../src/archive/m3/modules/checkout/orders.go) | 保存点、提交结果、回调、幂等冲突、事件和恢复 |
| [PHP](php/README.md) · [生成清单](../../src/archive/m3/wired/manifest.json) | 两端配置、路由、构造器和事件声明 |
| [主验证脚本](../../src/archive/m3/verify/compare.py) · [状态校验](../../src/archive/m3/verify/audit.py) | HTTP 状态、原始执行轨迹、双方读数和独立预期 |
| [primary](../../plans/m3/evidence/primary) · [go127](../../plans/m3/evidence/go127) | 每个引擎的 JSON 记录与竞态检测日志。连接断开测试会在 stderr 留下预期的诊断 |
| [轻量 DB](lightdb/README.md) · [分页及模型](ormcheck/README.md) · [连接池](poolguard/README.md) | 两套数据库访问组件、分页与监听器、会话恢复 |
| [PostgreSQL](dialects/pgsql/README.md) · [SQLite](dialects/sqlite/README.md) · [SQL Server](dialects/sqlserver/README.md) | 两个真实数据库专项和一个仅语法专项 |
| [Session](sessioncheck/README.md) · [Snowflake](idcheck/README.md) | 协议兼容、临时数据、固定节点和时钟 |
| [上游校验](../../plans/m3/fixtures/sources.csv) · [M2 回归](../../plans/m3/evidence/m2-offline) | 15 份文档正文和 367 个源码文件的摘要。M2 复跑使用保存的 PHP 记录 |

根目录 `run.sh` 仅执行主链与 SQL、Redis 连接池测试。各专项有独立模块和启动说明。`verify/all.sh` 会依次调用这些脚本。`verify/recorded.py` 只校验包内存档。上游许可见 `LICENSE.hyperf`、`../m2/verify/php-runtime/LICENSE.hyperf-skeleton` 与 `vendor` 各依赖目录。
