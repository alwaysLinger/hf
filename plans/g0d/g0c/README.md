# Hyperf Go · G0-C 原型与复测包

先读 [结论和取舍](report.md)，或用浏览器直接打开 [实测回放](../../../plans/g0d/g0c/dashboard.html)。页面内有实测数据，可离线对照请求、迁移键、代码差异和故障。以下命令都从解压后的 g0c 目录执行。复跑会更新相应日志，建议保留一份初始副本。

## 1. 核对原始证据

~~~bash
sha256sum -c MANIFEST.sha256
python3 lab/verify.py
~~~

这一步只用 Python 标准库和本地文件。核对的是已有记录。以下各节会重新执行程序。

## 2. 运行原型

测试环境为 Linux amd64、Debian 13、Go 1.27.0、Python 3.12、Bash、curl、gcc、CGO、MySQL Community 8.4.13、Redis 7.2.7。首次准备需下载依赖。MySQL 启动器使用普通用户，固定回环端口 33417，版本、依赖、目录和清理边界见 [MySQL 说明](lab/mysql/README.md)。请只在隔离测试机使用。包内不含可执行程序、数据库文件和第三方依赖目录。

~~~bash
go mod download
go mod verify
go vet ./...
go test -count=1 ./...
bash lab/mysql/mysql.sh run bash lab/demo.sh
~~~

演示启动临时 API，创建咨询 L，通过 HTTP 撤回，再用命令恢复。依次看到 active v1、withdrawn v2、active v3。单次消费四次应为 true、true、true、false。最后逐条检查三条事件和通知记录。演示不开 Redis。单独 go test 时数据库集成用例会跳过。

### 自己改一个新项目

~~~bash
go run ./cmd/hgc new apps/demo manual
go run ./cmd/hgc new apps/generated kit
go run ./cmd/hgc check apps/generated
go test ./apps/...
~~~

新建目录必须不存在，且在当前模块内。两种新项目都已支持 CRUD。要试撤回和恢复，可直接看成品 [手写版](../../../src/archive/assessment/G0D/g0c/app/manual) 和 [生成版](../../../src/archive/assessment/G0D/g0c/app/kit)。业务逻辑在 rules.go。手写版注册到 routes.go，生成版改 routes.txt 后执行以下命令。CI 应在任何自动生成步骤之前对已提交文件执行 check。

~~~bash
go run ./cmd/hgc gen apps/generated
go run ./cmd/hgc check apps/generated
go test ./apps/generated
~~~

生成器约束见 [命令说明](scaffold/NOTES.md)。实际动作同时供 HTTP 和 apply 子命令调用。正式应用补了 surface_test.go 检查额外入口，若有意增加动作，须同时调整该项契约。初始脚手架不预设任何自定义动作。

### 手动启动和迁移

~~~bash
# 进入运行着临时数据库的子 shell
bash lab/mysql/mysql.sh run bash
# 以下均在子 shell 内执行
source lab/fixture.env
go build -o "$G0C_MYSQL_HOME/hgc-demo" ./app/kit
app="$G0C_MYSQL_HOME/hgc-demo"
"$app" migrate
"$app" import < lab/php/observed/snapshot.json
"$app" dump
for i in 1 2 3 4; do "$app" once; done
"$app" dump
"$app" serve
# Ctrl-C 停止 API，再输入 exit 关闭子 shell 和数据库
~~~

- 实验环境变量 HGC_DSN 和 HGC_NS 必填。每次 source 都会换命名空间，需共用数据的进程应继承同一环境。HGC_ADDR 默认 127.0.0.1:18080，只接受回环地址。HGC_REDIS 可选，格式为 host:port。worker 会循环轮询，once 仅尝试一次。dump 供静止时对账使用，两次查询间允许数据变化。
- v1 接口统一传 X-Tenant-B64。值为租户原始 UTF-8 字节的无填充 Base64URL。租户 a 对应 YQ。它只保证字节无损，服务没有认证授权。路径中的特殊 ID 应逐段编码。示例请求在 [lab/demo.sh](../../../src/archive/assessment/G0D/g0c/lab/demo.sh)。
- 创建 POST /v1/leads 需要 id、title。GET、PATCH、DELETE 的路径为 /v1/leads/{id}。更新传 version、title，软删除传 version。POST /v1/leads/{id}/withdraw 或 /restore 传 version、reason。命令 apply withdraw 或 apply restore 从标准输入接收 JSON，另带 tenant 和 id。
- 兼容探针只在 HGC_LEGACY=1 时启用 /submit 和 /consume，包含故障注入，仅限实验环境。导入要求停写、独立命名空间、无消费者，完成对账后再启用 worker。已消费的状态不能用旧快照覆盖。本包未实现在线回切。

## 3. 复跑集成和故障实验

~~~bash
export REDIS_BIN="$(command -v redis-server)"
"$REDIS_BIN" --version
bash lab/mysql/mysql.sh run bash lab/run.sh
python3 lab/verify.py
~~~

请先确保已安装 redis-server 或将 REDIS_BIN 设为绝对路径。实验自行在临时端口启停 Redis。若需同版，可下载 [Redis 7.2.7](https://download.redis.io/releases/redis-7.2.7.tar.gz)，本次压缩包摘要为 72c081e3b8cfae7144273d26d76736f08319000af46c01515cad5d29765cead5，解压后使用 make -j2 MALLOC=libc redis-server。主实验使用原始 PHP 观测值，另行重新采集 PHP 请求按 [PHP 说明](lab/php/README.md) 操作。

主实验还执行 fresh、迁入后读写、并发领取 100 轮、故障恢复与竞态检测。输出 G0-C OK 才算脚本成功。需独立复核历史缺陷，可在另一个解压副本执行下列命令。历史并发症状为间歇性，次数可变。

~~~bash
bash lab/mysql/mysql.sh run bash lab/replay_before.sh
bash lab/mysql/mysql.sh run bash lab/headers_before.sh
~~~

## 4. 复核开发体验

~~~bash
sha256sum -c lab/ai/freeze.sha256
go test -v -count=1 ./lab/ai/snapshots/v1/... > lab/raw/v1.log
go test -v -count=1 ./lab/ai/snapshots/v2/... > lab/raw/v2.log
go test -v -count=1 ./lab/ai/repair/fixed/... > lab/raw/repair.log
python3 lab/guard/probe.py
python3 lab/guard/after.py
python3 lab/effort.py --time
python3 lab/verify.py
python3 lab/dashboard.py
~~~

去掉 --time 可只重算代码变化，保留原计时。生成的回放位于 dashboard.html。时间、端口、主键、并发获胜者随运行变化。复跑能验证已交付代码和记录，无法重现原会话的采样过程。

- lab/ai/snapshots 为交稿快照。repair/_input 留存引入字节计数错误后的代码，Go 默认跳过以下划线开头的目录。显式运行 go test -v ./lab/ai/repair/_input/kit 可观察四项预期失败。原始日志保留当时的临时目录名。历史 GUIDE 中旧请求头约定已被当前应用的 X-Tenant-B64 取代。
- lab/guard/NOTES.md 解释首轮故障。after.py 对补充入口清单断言的当前应用复跑。lab/raw/effort.csv 中任务 1、2、3 分别为撤回、接手续写恢复、修复计数。
- [真人试用记录说明](docs/pilot.md) 与空表供后续试用。不要把本包中的演示、AI 结果或机器时长录入真人表。
