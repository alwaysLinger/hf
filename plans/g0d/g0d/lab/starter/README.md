# G0-D · 能否把咨询服务单独带走

**建议作为可复制示例提供。** 原命令适合在已有的 G0-C 模块中添加应用包。直接把生成目录移入独立模块时，手写版和生成版都找不到原有的 engine、domain。导出完整手写示例可以解决路径问题，同时会带上咨询业务、MySQL 表和后台通知逻辑。

## 实测

| 操作 | 结果 |
| --- | --- |
| 原模块内运行 hgc new，再构建生成物 | 手写版 4 文件、生成版 6 文件，均构建成功 |
| 将各自生成目录单独搬到外部，执行 go mod init，再构建 | 两者都无法解析原有内部包。直接在新模块运行 hgc new 也被模块根路径检查拒绝 |
| 导出成品手写版为两个独立模块 | 两份均构建成功，模块校验和 go vet 通过。各通过 20 项行为子测试及 1 项完整动作清单测试。重复导出到原路径会拒绝，原文件摘要保持不变 |
| 在每份中增加“拒绝联系时禁止恢复” | 新增用例先按预期失败。仅在 rules.go 改一行判断后重建，各通过 22 项。没有调用生成器 |
| 将每份缩减为可编译的纯规则库 | 各保留 7 文件、0 外部模块，22 项继续通过。库保留咨询类型和规则，已无 HTTP 服务、数据库或消费者 |

两个模块名是 example.net/pricing/inquiry 和 corp.example.org/customer/contact/v2。只变化模块路径，验证了导入重写，不代表两个独立业务已经采用。导出以完成迭代后的 app/manual 为输入，包含已实现的撤回和恢复。原命令生成的是初始 CRUD 包，两种输入不能直接换算为代码节省量。

### 移入和移出需要什么

- 导出复制 13 文件，重写 go.mod 和 8 个 Go 文件的引用。引擎 717 行、领域 30 行、应用 46 行。按原版计量方式保留编译指令和括号，省略空行、普通整行注释、测试和 SQL。生成器、模板、工作区文件和 replace 均未带入。
- 四个引擎 Go 文件全部导入 domain，schema.sql 声明 hgc_leads、hgc_events、hgc_delivery 三张表。二进制链接 6 个外部模块，其中直接依赖为 MySQL 驱动和 go-redis，未开启缓存也要编译 Redis 客户端。换业务时仍须处理领域类型、HTTP 路径和持久化映射。
- 规则库从增加了一个新测试文件的 14 文件版本开始。删除整个引擎目录的 5 个文件、入口 main.go 和 go.sum，另将 5 个包声明由 main 改为 rules，并移除 go.mod 的依赖清单。省去引擎后，现有 22 项测试仍然通过，说明这些用例覆盖的是注册和业务规则。此次未重建等价的 HTTP 或存储能力，不能据此声称运行时替换只需处理这几个文件。
- 本实验未启动 MySQL 或 Redis，未复跑集成、迁移、消息投递或吞吐测试。两个模块仅供隔离实验。请求头不承担身份认证，兼容模式含故障注入，勿开放至公网。

## 复跑

使用 Go 1.27.0、Python 3.12 和已有的 Go 模块缓存。从 g0d 目录执行，按实际位置指定 G0-C 源目录。首次使用且依赖未缓存时，先在可联网环境按锁文件准备依赖。probe.py 本身关闭网络模块查询和自动工具链下载，禁用 Go 工作区及 go.mod 隐式改写。脚本在临时目录内运行，结束时清理应用副本。日志与结果只写到指定的 out 目录，建议另建目录以保留随包记录。

~~~bash
src="$(realpath ../g0c)"
# 缓存完整可跳过此行
(cd "$src" && GOWORK=off GOTOOLCHAIN=local go mod download)

out="$(mktemp -d)"
python3 -B lab/starter/probe.py "$src" --out "$out"
cat "$out/summary.json"
~~~

如需保留自己的可编译手写版，可单独运行导出脚本。输出父目录须存在，目标须尚未创建且在源树之外。固定模板使用可信的 G0-C 源码。

~~~bash
work="$(mktemp -d)"
python3 -B lab/starter/copy_app.py "$src" example.net/team/leads "$work/leads"
cd "$work/leads"
export GOWORK=off GOTOOLCHAIN=local GOPROXY=off
go build -mod=readonly -o "$work/service" ./cmd/leads
go test -count=1 ./...
~~~

summary.json 列出原文件路径和摘要、外部依赖、改动及结果。probe.log 保留每条命令、输出和退出码。拷出后找不到内部包、外部执行 hgc new 被拒和变更前新增用例失败，均须符合预期诊断才会继续。日志中的临时路径和编译标识可能随环境变化。
