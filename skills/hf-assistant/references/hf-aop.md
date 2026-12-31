# 编译期织入与目标审计

给指定方法加编译期审计？迁移旧的公开包装方法选 [hf-weaving](hf-weaving.md)。

Generate, explain and test HF compile-time AOP bindings and Match exclusions.

## 实施步骤

1. 确认 `go doc github.com/hyperf/hf/aop` 与构建工具匹配。先 `hf aop gen --dry-run --style struct --name Audit ./modules/catalog Reader.ReadOne`，核对写入范围后去掉 --dry-run。先用显式 `aop.Weave`，批量 `aop.Match("Reader.Read*")` 须检查误命中及 `Exclude`。泛型可选声明或精确实例，含方括号的参数用单引号包裹。
2. 用 `hf aop check --json ./modules/catalog` 核对 `compile` 中每条绑定的目标、优先级和 `required`。默认仅提示可选绑定。若项目要求逐条防止漏织入，运行 `hf aop check --strict ./modules/catalog`。业务源码中的 `aop.Require(...)` 支持一次包住多条 `aop.Weave`，未织入时在包初始化触发 panic。原生 `go build` 忽略 `.hf/aop` 下的绑定，外部 `Require` 无法拦截这种遗漏。
3. 看 `hf aop explain ./modules/catalog Reader.ReadOne` 的优先级、访问槽位与是否 `dynamic` 降档，`hf aop preview ./modules/catalog Reader.ReadOne` 的入口，`hf aop usages ./modules/catalog Audit` 的反向引用。切面统一实现 `Process(ctx, p)`，可用 `p.Proceed()` 继续或串行重试。
4. 在可回退副本试 `hf aop sync ./modules/catalog`。本地包同时有源码和外部绑定时，先用 `sync --check` 检查合并后的切面顺序，`sync` 和 `clean` 只更新本模块真实源文件中的注释。注释仅供审查，用 `hf test -race -count=1 ./...`（等价于 `hf go test -race -count=1 ./...`）和实际构建验证。

外部组件能注册入口，并不保证其内部目标可以织入。检查 `dependency_binding`，按最近的 `go.mod` 核对模块归属。需要无侵入织入第三方或外部包时，在应用根目录的 `.hf/aop/<import-path>/bind.go` 声明绑定，或让组件显式调用切面逻辑。显式运行 `hf go run -trimpath ./standalone/main.go` 时，先检查 `standalone` 是否有独立的 `go.mod`。源文件的模块归属决定是否应用包内规则，改变 `TMPDIR` 不会改变归属。保持构建标签与 `CGO_ENABLED` 一致，实际运行构建产物核对业务输出。

同一个独立组件包里，仅织入应用明确声明的外部规则。默认使用模块的 `.hf/aop`。显式设置 `GOWORK=auto` 或 `go.work` 绝对路径时，也检查工作区的绑定目录。两个不同目录都有 `bind.go` 时先消除冲突，再检查和构建。

用 `aop.SetValue(p, value)` 写首项，用 `aop.SetResult(p, index, value)` 写指定项。不要用参数、结果槽或闭包具名返回值传出 `Point`，也不要把捕获它的闭包交给无法确认同步执行的回调。

不要把 `Point` 传给已织入的同包辅助函数。`defer` 只允许可确认只读的调用，包括跨包泛型函数。沿转调链核对实际命中的泛型实例和注解监听器。只有元数据或只织入其他实例时，仍可调用只读函数。给 `(*cache.Store).Remember` 或内部 `fill` 织入切面后，加载函数不能再捕获 `Point`。先取出 `p.Meta().Method` 等普通值再传递。

函数变量或接口无法静态追踪时，由调用者保证同步执行和只读约束。`aoptest.WithArg("ctx", &arg)` 独立于 `Run` 的上下文，改写上下文后重试的行为要用 `hf test` 验证。

`aop.Weave` 是编译期标记，`aspect.Bind` 返回可立即调用的方法。`hf make aspect note` 使用 `//hyperf:weave` 生成公开方法。先按项目已有构建方式选一条路径，再验证实际调用次数。

## 核验

若 CLI 提示应用仍在使用旧版绑定，先用 `hf version` 与 `go list -f '{{.Dir}}' github.com/hyperf/hf/aop` 核对应用实际使用的版本。同步迁移旧规则、CLI 和运行时，或暂时用匹配的旧 CLI。保留一条能观察切面效果的业务断言，并分别验证首次构建和只改跨包辅助函数后的增量构建。

绑定嵌入类型提升的方法时，选择声明该方法的接收者。go-redis v9.17.3 使用 `cmdable.Get`，可用 `hf aop explain github.com/redis/go-redis/v9 cmdable.Get` 核对，注意流水线同样会命中。检查含 cgo 的本地文件要核对真实源文件的快照，并在 `-coverpkg=./...` 下确认独立模块没有误织入。

先用 `hf help aop check` 和 `hf help aop gen` 确认目标版本支持相应开关。静态检查仅覆盖当前构建条件选中的本地包与激活的 `.hf/aop` 绑定。用实际产物测试放行和拒绝路径。

## 场景一 · 审计覆盖

- 前置 业务包有 Reader.ReadOne、ReadAll 和测试计数，均为普通具体方法。
- 操作 在没有其他切面的包中为 ReadOne 生成 Audit，加入计数。用 `hf aop check --strict ./modules/catalog` 检查普通绑定，再用 `aop.Require` 包住绑定并复查。改成批量匹配时保留保护并排除 ReadAll，运行 `hf test -count=1 ./modules/catalog`。
- 预期 第一次严格检查报告 `optional_binding` 并返回非零，第二次通过。ReadOne 审计一次，ReadAll 零次，业务结果与错误不变。
- 失败与清理 核对 usages 和内部调用点，恢复测试绑定并按 [hf-testing](hf-testing.md) 复测。

## 场景二 · 快照漂移

- 前置 已有两个切面及同步快照，记录非标记区域摘要。
- 操作 改变同一方法两个切面的执行顺序，运行 `hf aop sync --check ./modules/catalog`，再同步和复查。另试对泛型函数生成切面。
- 预期 检查发现过期且不改源码，同步后通过。泛型目标模板能编译并织入，精确实例不影响其他实例。
- 失败与清理 只在本次副本用 `hf aop clean ./modules/catalog` 清理标记块，核对非标记内容后恢复。

主线手册 · [编译期 AOP 手册（`aop`）](https://github.com/hyperf/hf-docs/blob/main/core/aop.md)
