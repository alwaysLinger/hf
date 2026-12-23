# Hyperf Go G0-F｜12 个离线验收示例

解压进入目录，Linux amd64、Bash 和 Go 1.26.12 或 1.27.0 已实测。安装好工具链后不需要网络、数据库或项目源码。

~~~bash
bash demo.sh
~~~

脚本在临时目录中构建并清理二进制，逐个检查预期的通过与拒绝。出现 12 demonstrations verified 表示命令按约定判断。中间 exit 1 表示捕获了刻意保留的差异。样本来自本轮受控采集，运行示例只重新做比对，不重新调用开源服务。

| 组 | 看什么 |
| --- | --- |
| A–D | Gotify 原版和自身一致。按独立业务预期核对时发现多发通知。保护副本通过，提前通知在 present 字段暴露 |
| E–G | New API 对允许改写的文案复核放行。把错误种类搞错仍拦截 |
| H–I | 删除行数相同、最终结果相同都可能漏掉错误操作。按请求核对身份 |
| J–L | 正常重试通过。仅检查排空会漏掉回滚时已经通知的问题，加入回滚时的观测才能识别 |

## 接入已有文件

~~~bash
export GOWORK=off GOTOOLCHAIN=local GOPROXY=off GOFLAGS=-buildvcs=false
bin="$(mktemp -d)"
(cd hfdiff && go build -o "$bin/hfdiff" .)
go build -o "$bin/review" extra/review.go
bash common/check.sh "$bin/hfdiff" http gotify/expect gotify/cases/guard
bash extra/review.sh "$bin/hfdiff" "$bin/review" extra/newapi.json newapi/expect newapi/cases/wording
~~~

check.sh 同时核对 http 或 drain 与 rows。两种模式均使用 case 对齐记录。hfdiff 的输入要求和退出码见 [使用说明](hfdiff/README.md)。实际验收保留命令退出码。0 为通过，1 为差异，2 为无效输入。脚本收到工具异常退出时可能返回 3。

review.sh 是独立补充样例。它先严格检查原文件。若有差异且输入有效，它只在临时副本内处理获准字段，然后重新比对全量响应和记录。输出依次包含严格检查的两条 JSON、调整字段数量、复核的两条 JSON。请根据业务约定自行定义文案范围，不能直接忽略某个字段。不要绕过前置校验单独运行 review。对不可比文件先核查采集过程。

仅限本地试用。示例使用合成数据。命令带 --paths，输出可能含业务字段名。未提供自动脱敏、线上采集或第三方授权。
