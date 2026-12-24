# Gotify v3.2.0　HTTP 和插件的通知验收

**试验定义。** 同一用户有一个 HTTP 应用和一个内部应用。成功写入后才能通知本地调用方。单次写入失败应跳过该条，继续处理后续输入。两条 HTTP 错误的说明应非空，允许改写。该约定只用于此轮，未取得上游产品方确认。若产品允许推送未持久化的消息，需要重写规则并独立标注。

## 如何观测

- 用 [上游消息处理器](https://github.com/gotify/server/blob/v3.2.0/api/message.go) 注册 Gin 路由，测试内注入应用身份。固定 HTTP 成功响应的时间，处理一次成功、一次非法输入、一次可恢复的存储错误。状态、媒体类型和原始正文保存在 http.json。
- 用 [NewManager](https://github.com/gotify/server/blob/v3.2.0/plugin/manager.go#L64-L84) 启动真正的单一后台循环，借 [redirectToChannel](https://github.com/gotify/server/blob/v3.2.0/plugin/messagehandler.go) 送入 4 条输入。第二条 plugin-fail 在存储适配层返回一次错误。第四条 barrier 是真实写入并通知的普通消息。它的本地回调在记录后关闭信号通道，超时只会导致取证失败。
- 使用上游临时 SQLite 的 GetMessagesByUser(1) 按 ID 整理用户可见的记录。回调时立即通过 GetMessageByID 查询该 ID 是否存在，保存 present、收件人、应用、正文与 ID。两组观测各为 rows.json 一行，顶层顺序不限，组内有序。没有读取私有数据库或连接真实设备。
- 原样、保护、漏处理三个程序从核验摘要后的同一归档构建。original 保留原插件循环。guard 用局部错误判断和 continue 修复本实验定义的违例。skip 在保护版额外忽略恢复消息。其他变体使用保护版，扰动层见 [计划](../../../src/archive/assessment/G0F/gotify/plan.json)。插件输入为合成消息，HTTP 直接走 httptest。未加载第三方插件、未测试鉴权或外部推送。

## 证据与成本边界

| 内容 | 文件 | 用途 |
| --- | --- | --- |
| 预留规则和期望 | policy.md、plan.json、expect/、freeze.utc、freeze.sha256 | 首次采集前写定，独立列出三次 HTTP 请求、四条成功记录及回调 |
| 宿主采集适配 | capture.go.in | 导出 HTTP、存储及回调观测 |
| 场景构造 | scenario.go.in、bridge.go.in | 设置存储、身份、路由、测试消息、同步屏障与导出顺序 |
| 故障注入 | fault.go.in、patch.py | 在存储、本地通知、响应代理和临时后台源码中引入受控变化 |
| Go 对照 | baseline.go | 标准库实现，只读取给定采集目录。独立构建预期并比较，首个不符时结束 |
| 取证质量检查 | verify.py、raw/、inputs.sha256 | 比对每项变化、两轮屏障和输入摘要。不可用它代替被比较的验收程序 |

计量时每个程序都使用同一批采集文件。场景、采集和注入为共同成本，项目 Go 断言与独立期望分别计入对应方案。输入错误对照仅覆盖读取失败、基本 JSON 错误、请求不一致、重复键等几类，不提供与专用 CLI 相同的完整格式防护。

## 复测

Linux amd64，Go 1.26.12，CGO、C 编译器、Python 3、Bash、diff、tar、sha256sum，首次下载需访问 GitHub 和依赖源。大仓库归档不随包分发，允许提供 S2_ARCHIVE 指向固定 tar.gz。完整本地缓存可配 GOPROXY=off。

~~~bash
python3 verify.py
out=$(mktemp -d)
bash run.sh "$out/replay"
diff -r cases "$out/replay/cases"
go build -buildvcs=false -o "$out/check" baseline.go
"$out/check" cases/guard
"$out/check" cases/original
~~~

最后一条命令应返回 1。run.sh 在临时目录解压，按指定处理器文件编译测试程序。每项两次启动独立进程并按字节比对采集。环境和上游文件摘要见 raw/environment.txt。每次日志保留进程中的测试结果、写入尝试与屏障；程序 PASS 表示采集完整，业务是否满足约定另看对照工具退出码。
