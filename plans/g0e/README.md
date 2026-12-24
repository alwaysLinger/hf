# G0-E｜复测索引

[结论和决策](report.md) · [离线回放](../../plans/g0e/replay.html) · [19 组逐项记录](../../plans/g0e/graph/matrix.csv) · [独立核心原型](core/README.md)

## 快速核验

原始材料请保留一份。解压后进入 g0e。首条命令仅用 Python 3.10+ 标准库，按清单核对文件摘要和固定预期，重建回放并比较，宿主摘要在临时目录重建。核对归档不重新执行 Go 或 PHP。请勿启用 Python -O。

~~~bash
python3 verify.py
cd core
GOWORK=off GOPROXY=off GOFLAGS=-buildvcs=false go test -count=1 ./...
GOWORK=off GOPROXY=off GOFLAGS=-buildvcs=false go run ./cmd/demo
~~~

## 重跑

回到 g0e，在工作副本操作。重新采样会更新日志、时间和进程编号，归档的 MANIFEST.sha256 仅适用于原件。独立核心和下列四项无需下载第三方模块。Linux amd64，Go 1.27.0，Bash、Python 3.12、GCC 验证。先检查生成物再重新生成。

~~~bash
export GOFLAGS="-buildvcs=false -p=2" GOWORK=off GOTOOLCHAIN=local
(cd core && go run ./cmd/hfgen -check && go generate . && go vet ./... && go test -race -count=1 -v ./... > ../raw/core-race.log)
python3 ai/run.py
python3 graph/run.py
python3 lab/component/run.py
python3 lab/view.py
~~~

其他测试使用第三方依赖。首次可能需要模块代理、GitHub、PHP 依赖源及系统编译工具。包内保留源码、锁文件、测试脚本、补丁及原始记录，不含编译器、第三方大仓库、已安装的 vendor、数据库和可执行文件。

| 组 | 实跑入口及说明 |
| --- | --- |
| 五个宿主 | `bash hosts/run.sh`。详见 [host 文档](hosts/README.md)。GoFrame 会在本地启动临时端口 |
| 依赖工具 | 在两套 PATH 下分别运行 `bash lab/existing/run.sh`。[说明](lab/existing/README.md) |
| 原生事件和 AOP | 先按 [event](lab/event/README.md) 准备 PHP，再按 [aspect](lab/aspect/README.md) 使用同一份依赖。每组指定新的输出目录 |
| SQLite 持久化 | `bash lab/outbox/run.sh`。[进程退出与重试](lab/outbox/README.md) |
| 两个开源服务 | 切换到 Go 1.26.12，再按 [real](lab/real/README.md) 运行主实验和独立的 Gotify 故障实验。归档摘要见 lab/real/raw/environment.txt |
| 模块兼容 | 在 Go 1.26.12 下 `bash lab/compat.sh`，仅改临时副本模块声明。日志 raw/compat.log |

## 怎么读实验

- [装配故障](../../src/archive/assessment/G0E/graph/run.py) 每个情形使用新临时目录。手写组去除标签和生成文件，生成组去除手写入口，开始时保留旧生成文件。先编译并跑旧文件，再只读检查、生成、二次校验、编译和行为测试。生成被拒绝即停止这条新路径。旧文件行为列展示旧文件能否满足该行所用的断言。日志和补丁按编号存于 graph/raw。空补丁表示该阶段没有改动。正常题和错误题用 graph/expect.go.txt，unmarked 和三道扩展用对应的 AI 验收。扩展共用原始无指南组函数体，手写版本另加显式装配。改动按格式化后非空非普通注释行增删统计，计入声明，另算生成物。三次均从同一基线开始。
- [组件发现](../../src/archive/assessment/G0E/lab/component/run.py) 先把带标签的文件放入子包，再新增带自定义构建标签的本地桥接，再移除构建条件并注册，最后卸载。trace.json 中预设失败的命令应返回 1。
- [AI 原稿](../../src/archive/assessment/G0E/ai/answers) 由六个无历史上下文的独立会话产生，工作目录相互分开，未作系统级权限隔离。固定 starter、brief.txt 和 briefs.json。每次把对应需求写入 TASK.txt，只有 guide 组另放 GUIDE.md。外层指令只指定工作目录、首稿隔离和禁止上传、委托。冻结摘要和记录时间在 ai/freeze.sha256 与 freeze.utc。ai/run.py 重评原稿，不能复现模型随机性。生成器构建、格式化、隐藏验收和 race 由统一脚本执行。C 额外核对两个工厂接收同一个生成变量，变量核对针对这两份已交代码的具体函数名。
- [回放生成](../../src/archive/assessment/G0E/lab/view.py) 将原始数据嵌入本地 HTML。图表内容不访问远端服务。若预览器限制脚本，可下载后用浏览器打开，或直接读 report.md。
