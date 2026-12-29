---
name: hf-aop
description: 仅适用于 Go 框架 HF。给指定方法加编译期审计。Generate, explain and test HF compile-time AOP bindings and Match exclusions. 迁移旧的公开包装方法选 hf-weaving。
---

# 编译期织入与目标审计

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 确认 `go doc github.com/hyperf/hf/src/aop` 与构建工具匹配。先 `hf aop gen --dry-run --kind around --name Audit ./modules/catalog Reader.ReadOne`，核对写入范围后去掉 --dry-run。先选显式 Bind，批量 `aop.Match("Reader.Read*")` 须检查误命中及 Exclude，变参按切片绑定。泛型声明用 Match 或指令。仅切入指定类型时用 `aop.Bind(Save[User], aop.Before(fn))` 或 `aop.Bind((*Store[User]).Save, aop.Before(fn))`，按 Go 类型身份匹配。泛型切面通过 `//hyperf:before` 或 `//hyperf:aspect` 按目标类型形参顺序绑定，核对约束。
2. 看 `hf aop explain ./modules/catalog Reader.ReadOne` 的优先级与参数、`hf aop preview ./modules/catalog Reader.ReadOne` 的入口、`hf aop usages ./modules/catalog Audit` 的反向引用。`aop.Require` 在漏织入时于包初始化触发 panic，单看构建成功无法确认生效。
3. 在可回退副本试 `hf aop sync ./modules/catalog`。注释仅供审查，验证使用 `hf test -race -count=1 ./...` 和实际构建。
4. 消费项目为其他包添加绑定时，在 go.work 或当前模块根目录检查 `.hf/aop/<导入路径>/bind.go`，核对构建标签、入参、循环依赖和用例返回值。裸 Go 构建不读取这个目录，即使其中写有 Require。标准库和 Go 工具链源码不支持织入。

`aop.Before` 用 `BeforePoint` 改入参，可返回错误拒绝调用。`aop.After` 逆序执行且无返回值，用 `AfterPoint` 读取错误、修改已有业务结果。用 `Value` 或 `Result` 确认结果存在后再写回。控制下游或改写错误用 `aop.Around(fn)` 或 `//hyperf:aspect`。环绕切面统一接收 `aop.Point`，可短路，也可用 `p.Proceed()` 或 `p.ProceedContext(ctx)` 同步串行委托一次或多次。每次都会重新进入下游。仅对可安全重复的操作重试，检查取消并限制次数。

实例方法可用 `aop.Before(policy.Check)` 等显式绑定。用 `aop.Use(policy, 70)` 按约定绑定具体实例的 Before、Around、After，优先级可省略。每个方法接收 `context.Context` 和对应 Point，Before 与 Around 可返回一个 `error`，此时目标须以 `error` 结尾。包初始化时捕获接收者，检查共享实例的并发安全。

强类型 Before 和 After 的 `context.Context` 优先绑定同名业务参数，否则取目标声明的首参上下文。Point 切面继承当前层上下文，目标无首参上下文时从 `context.Background()` 开始。用 `BindWithContext` 强制校验目标首参。`Arg` 和 `SetArg` 按声明的参数名读写，包括首个 `context.Context`。首次委托前用 `SetArg` 改写默认值，用 `ProceedContext` 只覆盖本轮下游。Point 只在当前切面同步使用。委托未完成时重入返回 `aop.ErrProceedInProgress`。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。
