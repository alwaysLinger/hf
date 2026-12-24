# G0-E · 在两个现有服务中验证函数装饰器

**普通 Go 函数装饰器能复用，业务边界和失败处理仍由项目决定。** [watch.go.in](../../../../src/archive/assessment/G0E/lab/real/watch.go.in) 接收 `func(T) error`，记录进入、正常或错误，原样传回结果。两个宿主各做原样、装饰、拆除三次独立测试，每次新建 SQLite，固定输入。未改宿主的 go.mod。选用 G0-D 的同版本归档、Gin 测试模式、数据库装配与原生回归，另选可检验写库失败的路径。

| 项目 | 实际调用和合成部分 | 装饰边界 | 移除 |
| --- | --- | --- | --- |
| [New API v1.0.0-rc.53](https://github.com/QuantumNous/new-api/blob/v1.0.0-rc.53/controller/prefill_group.go#L78-L90) | 实际 Gin 删除处理器。快照中仅找到控制器调用该删除函数，第二条是测试直接调用，未假定有后台任务需求 | 在临时控制器副本替换一处 [删除调用](../../../../src/archive/assessment/G0E/lab/real/raw/newapi-controller.diff)。同一装饰函数接收 int，测试装配提供绑定 | 恢复一处调用，移除测试绑定和装饰器。核对 2,885 个原始文件 |
| [Gotify v3.2.0](https://github.com/gotify/server/blob/v3.2.0/api/message.go#L386-L410) | 实际 Gin 写消息与 [插件后台循环](https://github.com/gotify/server/blob/v3.2.0/plugin/manager.go#L64-L84)。插件输入由 [临时桥接代码](../../../../src/archive/assessment/G0E/lab/real/inject.go.in) 构造，走原 redirectToChannel、通道和 NewManager 启动的 goroutine | 在测试装配中为两个构造点共用一个 [数据库适配器](../../../../src/archive/assessment/G0E/lab/real/store.go.in)，仅重写 CreateMessage，接收 *model.Message。主实验无须修改原始源文件 | 恢复测试装配的一行，移除适配器和装饰器。清理测试与投递桥接后核对 286 个原始文件 |

两个项目各有两次成功调用、两次关库后的失败调用，以及一次在进入存储层前被拒的请求。装饰器在每个项目中都记录两次成功、两次错误。输入被拒时没有进入装饰器，说明这个位置无法观察前置校验。HTTP 逐项比较状态、Content-Type 和原始正文。直接调用比较返回错误文本，通知比较用户、应用、消息和 ID。拆除后再比对未装饰的执行轨迹和源树摘要。

- [New API 结果](../../../../plans/g0e/lab/real/raw/newapi-wrapped.json) 中，正常删除、非法 ID 和关库后删除的 HTTP 状态都为 200，必须读取 success。两次软删除后可见行 0，物理行 2。控制器调用点只在指定文件的测试构建里绑定，落地需把绑定移入真实装配。
- [Gotify 结果](../../../../plans/g0e/lab/real/raw/gotify-wrapped.json) 中，HTTP 与插件写入成功后通知的 ID 依次为 1、2。关闭临时数据库后，HTTP 返回 500，未通知。插件循环同样遇到写入错误，仍调用本地 Notify，ID 为 0。此处只观察通知接口，未连接用户、外部插件或设备。

## 独立反证实验

[局部修改](../../../../src/archive/assessment/G0E/lab/real/supplement/guard.diff) 仅用于第二对独立的 Gotify 解压副本之一。原样、装饰、拆除三组没有该修改。在后台循环检查写入错误、记录错误并跳到下一条，删除 1 行，新增 4 行。两个副本都在第二次写入前注入一次可恢复错误。

| 结果 | [未修改](../../../../src/archive/assessment/G0E/lab/real/supplement/original.json) | [加错误检查](../../../../src/archive/assessment/G0E/lab/real/supplement/guard.json) |
| --- | --- | --- |
| 尝试次数 / 实际入库 | 3 / 2 | 3 / 2 |
| 本地通知 ID 顺序 | 1 → 0 → 2 | 1 → 2 |
| 第二次失败 | 装饰器记录错误 | 装饰器记录错误，处理器另有[错误日志](../../../../plans/g0e/lab/real/supplement/guard.log) |

同一个后台循环串行处理三条输入。第 3 条的 ID=2 通知到达，结合两条实际入库记录，确认处理继续。测试超时只会失败。这个局部条件足以避免本场景的失败通知，未重试失败消息，也未把异步错误回传给插件调用方。是否允许存储失败时继续即时通知，需要维护者确认产品语义。

## 对原型迁移的约束

[本轮 core](../../../../src/archive/assessment/G0E/core/model.go) 使用 `func(context.Context, Input) (Result, error)`。两个接口都没有独立的 context 和 Result，强套此签名需要自定义适配。原型模块要求 Go 1.27.0，本组沿用 Go 1.26.12，在关闭工具链自动升级时 [go list 已拒绝加载](../../../../plans/g0e/lab/real/raw/core-check.log)。这里验证的是装饰思路，未验证原型生成器能零改动接入两个项目。

本组按指定处理器源文件运行 go test，使用合成身份、实际临时数据库和本地回调，未运行完整鉴权、动态插件加载、负载测试或真实团队试用。装饰和移除成本按代码接入点、文件和行为核对描述，无法据此推算团队工时。

## 复验

准备 Go 1.26.12、CGO、GCC、Bash、Python 3、tar、diff、sha256sum 与依赖。空缓存需要网络下载上游归档和模块。可用 S1_ARCHIVE、S2_ARCHIVE 指向本地固定归档，完整缓存可设置 GOPROXY=off。首次获取的 Gotify 插件依赖为项目锁定的 github.com/gotify/plugin-api v1.0.0。

~~~bash
python3 verify.py
python3 verify-repair.py
out="$(mktemp -d)"
bash run.sh "$out/main"
bash repair.sh "$out/supplement"
bash probe-core.sh
~~~

原生回归在挂载前、清理后各执行一次。New API 原生回归中的唯一约束冲突为预期测试行为。两份源树检查覆盖路径、文件类型、执行权限位、普通文件内容与链接目标。对照脚本每次只解压到临时目录，不改动已有检出。
