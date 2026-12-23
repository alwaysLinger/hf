# Hyperf → Go　M1 可执行迁移样例

最短入口是 [example/app.go](../../src/archive/m1/example/app.go)。PHP 对照应用在 [verify/php](../../src/archive/m1/verify/php)。Go 运行时只用标准库和本模块。`example.org/hyperf-go` 为本地示例名，未发布到 Go 模块仓库。

## 1　直接运行

在本目录使用 Go 1.26 或 1.27。Go 服务默认只监听回环地址，示例中的请求头用于选择实验分支。

~~~bash
go test ./...
go run ./cmd/server
~~~

另一个终端可运行以下命令。

~~~bash
curl -i -H 'X-Id: one' http://127.0.0.1:19502/hello/Go
curl -i -H 'X-Id: two' -H 'X-Mode: stop' http://127.0.0.1:19502/hello/Go
curl -i -H 'X-Id: three' -H 'X-Mode: fail' http://127.0.0.1:19502/hello/Go
~~~

首项正文为 `Hi Go/one|checked|audited`。第二项正文到 `checked` 截止，第三项返回 409。可用 `PORT` 覆盖端口，`TRACE_FILE` 应指向一个尚不存在的轨迹文件。

## 2　复测

需要 Bash、Python 3.10+、Go 1.26+ 和能够执行 `go test -race` 的本机 C 工具链。本包在 Linux amd64 跑过。以下命令输出目录必须为新目录。

~~~bash
bash run.sh /tmp/m1-replay --offline --mutate
~~~

离线模式重编 Go 探针与服务，校验存档的 PHP 探针文件摘要和 HTTP 输入后读取 [PHP 原始结果](../../plans/m1/evidence/primary)。它不能替代实时 PHP 执行。命令中的 `--mutate` 另外编译九个临时改动版本，不修改项目代码，若错误版本未被识别则退出失败。

完整复测需要本地 Hyperf。准备脚本使用 Linux x86-64、curl、tar、xz、sha256sum，联网下载固定的 Swoole CLI、Composer、Hyperf 和骨架源码并安装锁定依赖。为避免覆盖已有环境，安装路径必须不存在。

~~~bash
export HYPERF_PHP_HOME=/tmp/hyperf-m1-runtime
bash verify/php-runtime/setup.sh
bash run.sh /tmp/m1-live --mutate
~~~

如果按上面的依赖布局已经装好，指定 `HYPERF_PHP_HOME` 后直接运行最后一行。两端都绑定临时回环端口。脚本复制一份独立的 PHP 应用，只把本例的路由、控制器、监听器、中间件和异常配置植入临时目录。支持重跑时省略 `--mutate`。

## 3　读结果

| 路径 | 内容 |
| --- | --- |
| [evidence/primary](../../plans/m1/evidence/primary) 与 [evidence/go127](../../plans/m1/evidence/go127) | Go 1.26.12、1.27.0 各自与 PHP 实跑的结果。run.sh 新输出中的 JSON 和 CSV 位于 report 子目录 |
| [summary.json](../../plans/m1/evidence/primary/summary.json)、[comparison.csv](../../plans/m1/evidence/primary/comparison.csv) | 组件观测项和 HTTP 请求单列。并发请求是一种场景的重复检验 |
| [boundaries.json](../../plans/m1/evidence/primary/boundaries.json) | 六个预期存在的默认差异。脚本核对两侧的具体输出，行为变化会触发复审 |
| [mutations.json](../../plans/m1/evidence/primary/mutations.json) | 每个故障版本相对 PHP 产生差异的实际用例名，负例实际值另存 negative 文件 |
| [http.php.json](../../plans/m1/evidence/primary/http.php.json)、[http.go.json](../../plans/m1/evidence/primary/http.go.json) | 每个请求的状态、正文、两个指示头和调用序列。host 文件中单调时钟的区间只能在同一进程内比较 |
| [sources.csv](../../plans/m1/evidence/sources.csv) | 上游固定提交和已核对文档指纹。源码指纹代表输入一致，不代表执行覆盖 |
| [verify/cases.py](../../src/archive/m1/verify/cases.py) | 独立 HTTP 预期及请求参数。两个宿主均须满足预期，HEAD 读取原始字节 |
| [verify/compare.py](../../src/archive/m1/verify/compare.py) | 双端比较、差异清单核对、Go overlay 故障注入和验证报告 |
| [verify/php-runtime](../../src/archive/m1/verify/php-runtime) | 安装器、Composer 依赖锁和骨架许可 |

## 4　接入边界

- [provider](provider/README.md) 按显式序列合并配置。[config](config/README.md) 负责内存访问。当前示例在构造时传入一份配置。Provider 选出依赖名后仍须在 Go 中绑定对应工厂。
- [di](di/README.md) 用泛型确定服务类型，构造函数同步执行。启动时失败会逆序释放已登记资源。初始化 panic 会清理并继续抛出。运行期间的 Make 由调用方管理新资源。
- [contextx](contextx/README.md) 将可变的请求键表放在 context 内。新任务是否共享需显式指定。
- [event](event/README.md) 默认精确匹配，跨父类或接口监听请看 [polymorph](polymorph/README.md)。[aspect](aspect/README.md) 的显式方法注入独立验证，HTTP 样例没有自动 AOP。
- [web](../../src/archive/m1/web/web.go) 支持全段变量、静态段、HEAD 回落、缓冲响应和顺序中间件。中间件构造期组合，回调要能并发执行。响应结束事件表示应用已调用写出，不保证客户端已收到。回调二次异常、流式写出和完整路由语法仍需单独设计。

原始 Hyperf 代码及文档许可见 [LICENSE.hyperf](../../src/archive/m1/LICENSE.hyperf)。骨架仓库许可随安装目录提供。未随包分发 PHP、Swoole、框架 vendor 或 Go 二进制文件。
