# Hyperf Go G0-B 复测包

按 `report.md` 了解结论。浏览器本地打开 `view.html` 即可切换源码、改动和故障。所有表格都可以直接查看，不需运行服务。

## 复跑方式

原记录为 Linux amd64、Go 1.27.0、CGO 开启，使用 gcc、Python 3.12、GNU sha256sum 与 Bash。首次复跑需要可下载 Go 模块并有本地回环监听权限。按下列顺序在解压后的 g0b 目录运行。串行执行可减少内存占用。普通测试执行三轮，另跑一次竞态检测。GoFrame 在 127.0.0.1 随机端口初始化，测试直接分发内存请求，结束后执行 Shutdown。其他组不监听。没有连接业务数据库、队列或任何生产服务。

~~~bash
sha256sum -c MANIFEST.sha256
export GOMAXPROCS=2 GOMEMLIMIT=750MiB GOTOOLCHAIN=local
export GOFLAGS="-p=2 -buildvcs=false"
bash validate.sh
python3 drill.py
python3 cancel_probe.py
python3 sensitivity.py
python3 metrics.py
python3 build_view.py
~~~

- 完整性清单只对原始解压包验证一次。复跑会更新日志，临时目录名、时间、源路径、端口和可能受调度影响的计数会改变。工作机测试不代表其他版本表现。命令默认将覆盖本解压副本中的 raw 日志和生成的 CSV。保留一份原包作比较。
- `validate.sh` 先检查 AI 初试、补测、首稿及契约文件摘要，再检查最新生成物及幂等性、依赖、vet、三次普通测试和一次竞态测试，最后用保存的 AI 源文件回放隐藏用例。独立重跑 AI 可用 `python3 ai/run.py`。重放验证已有首稿，不会重新调用生成模型。AI 初试允许失败，逐题读 `raw/ai.json`。重试题的导入修复只在临时副本上做。
- `drill.py` 每次只修改一个隔离副本。第一次失败阶段为生成、编译、注册或行为断言。脚本的注册阶段识别依据是进程输出，原始告警见 `raw/faults/`。构建被中断时，确认源码未改变后可用 `--resume` 接续。不要并行对临时副本执行递归测试。生成组额外在保留旧产物时执行 check 和 go test。缺失绑定采用两种等价意图的删改，手写版去掉一个构造实参，生成版移除约定的 provide 标识。它们适合比较报错阶段，不适合比较错误文本或排错时间。
- `cancel_probe.py` 仅修改 httptest 的协议字段。GOMAXPROCS=1，v2，每个条件 20 次。原生代码与上下文适配在同一批验收断言下运行。没有网络断线模拟。脚本校验两种已知结果的试次数，不把原始失败次数固定为必须复现的常量。
- `sensitivity.py` 用更短的 Kratos、GoFrame 选项复测，提供可比较的精简版行数。各框架的初次环境错误、精简版本和适配取舍见 `initial/`、各组 NOTES 和原始日志。初始 Kratos 依赖文件在 initial 下，GoFrame 启动前版本为 gf.go.txt。处理仅适用于本样例。
- `metrics.py` 验证 14 份实现对应的日志，重算 `comparison.csv`、`faults.csv` 及 `ai.csv`。只计算 gofmt 规范化非空行，排除纯注释，保留 //go: 指令。diff 按行匹配，替换一行计删一增一。生成工具、公共逻辑和 CLI 骨架另列。测试、go.mod、go.sum 及第三方模块实现不进入接入代码行数。
- `cli/` 为独立补测。按其中的 NOTES 复跑官方 goctl。该命令不属于主验收，不影响行为通过率。

## 文件索引

| 目录 | 说明 |
| --- | --- |
| common | 公共服务、JSON 处理、存储与观察者接口、契约测试和内存探针 |
| std、kit | 标准库直接实现、增加 8 行普通辅助包的对照 |
| gf、kratos、zero、laravel | 使用固定框架版本及真实路由器的适配代码 |
| hyper | 试验性生成器和标签样例，可用 go generate 生成。只识别单文件约定、POST 静态路径与一个消费方法 |
| raw | 验收、竞态、负向样例、AI 测试与补测原始输出 |
| ai | 输入、固定规则、原始答案、隐藏测试、校验摘要。a 为入口，b 为重试，c 为事件。0 无约定，1 有约定，2 和 3 为追加导入路径后的两组 |
| pilot | 下一步真人配对试验卡和空记录表。没有填入虚构数据 |

本原型仅为验证样例，不用于生产。闭包、同步观察者、内存去重和测试用 HTTP 解析器没有覆盖完整框架生命周期、可靠消息、身份校验或持久化。
