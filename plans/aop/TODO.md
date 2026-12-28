# HF 编译期 AOP（`src/aop`）后续演进 TODO

本文档维护编译期 AOP Core 合入主线之后的规划特性、遗留优化项与验收清单。结构体注解的完整设计规格见同目录 [ANNOTATION_SPEC.md](ANNOTATION_SPEC.md)。

---

## 新功能一 · 编译 / 执行时将组合生成的 AOP 代码以注释形式写入源文件

### 目标
让开发者在编辑器与 Code Review 中直观看到某个函数经多层切面组合、优先级排序、参数绑定后最终展开的等价 Go 代码，而不必每次手工执行 `hf aop preview`。

### 设计要点
- **触发方式（显式 opt-in，默认不改业务文件，保证 CI 与构建幂等）**：
  - 支持在命令中显式开启注释回写，例如 `hf aop sync [PACKAGE]`、`hf go build|run|test --aop-annotate` 或环境变量 `HF_AOP_ANNOTATE=1`（执行前校验工作区/权限，不破坏默认零副作用构建契约）。
  - 也可提供 `--aop-annotate-clean` 一键清理所有生成的注释块，以及 `hf check --aop-annotate-check` 校验注释快照是否过期。
- **幂等标记块格式**：
  - 在目标声明紧邻上方（或指定侧边注释块）写入可机器识别的起止标记，避免破坏已有文档注释与 `//hyperf:` 指令：
    ```go
    //hyperf:aop:generated:begin
    // Woven order: policy.Trim (20, before) -> policy.Stamp (10, point)
    // func (hf_recv *Service) Greet(hf_arg0 context.Context, hf_arg1 string) (string, error) {
    //     policy.Trim(&hf_arg1)
    //     ...
    // }
    //hyperf:aop:generated:end
    ```
- **安全与防循环**：
  - `src/internal/aop/scan.go` 与 `src/internal/compiler/scan.go` 必须完全忽略 `//hyperf:aop:generated:begin` 到 `//hyperf:aop:generated:end` 之间的所有内容，绝不将其二次解析为指令或触发“游离指令”报错。
  - 若文件内已有旧标记块，则原地替换内容；无变化时不触碰文件 mtime，避免引起文件监听器（`hf watch`）死循环或无谓重编。
  - 复用 `src/internal/aop/inspect.go` 的 `preview` 生成逻辑，保证注释展示代码与实际编译代码 100% 同源一致。

### TODO 清单
- [ ] 设计并冻结标记块格式（含多目标同文件、包级 `aop.Bind` / `Match` 命中目标时的注释落点规则）。
- [ ] 在 `src/internal/compiler/scan.go` 与 `src/internal/aop/scan.go` 跳过 `//hyperf:aop:generated:begin`..`end` 块。
- [ ] 在 `src/internal/aop` 实现幂等回写器与清理器（使用原子写回 + 字节对比避免无变更写盘）。
- [ ] 接入 `hf aop sync` / `hf aop clean` 及 `hf go` 可选开关，补齐端到端回归测试（含幂等、删除切面后清理、与 `//hyperf:` 共存、`hf watch` 不抖动）。

---

## 新功能二 · `aop.SetResult` 语义增强（`SetValue` / `SetError` 等）

### 目标
增强 `Point` 切面对目标返回值的表达力与类型清晰度，解决以下痛点：
1. 当前仅提供按序号写入业务值的 `SetResult(p, index, val)`，切面语义上不易一眼区分“写业务返回值”与“设置/改写/清除错误返回值”；
2. 对于无返回值 `Point` 切面（`func(p aop.Point)` / `func(ctx, p aop.Point)`），目前无法在切面体内部主动覆盖或清空下游返回的 `error`；
3. 当目标只有一个业务返回值（最常见场景 `(T, error)`）时，每次写 `SetResult(p, 0, val)` 略显繁琐。

### 候选 API 草案（`src/aop`）
```go
// 读取/写入第 0 个业务值（编译期要求目标恰好或至少有第 0 个业务返回值且类型为 T）
func Value[T any](p Point) (T, bool)
func SetValue[T any](p Point, value T) error

// 读取/改写/清除本次调用的 error（编译期要求目标末尾结果为 error）
func Error(p Point) error
func SetError(p Point, err error) error
func ClearError(p Point) error

// 一步短路返回（写入第 0 个业务值并清空 error，或统一设置值与错）
func Return[T any](p Point, value T, err error) error
```
*(保留现有 `Result[T](p, idx)` / `SetResult[T](p, idx, val)` 以支持多业务返回值并保持 100% 向后兼容。)*

### TODO 清单
- [ ] 敲定精炼的 API 集合（避免过度膨胀，确保与 `Result` / `SetResult` 职责正交，并核对 `plans/api.txt`）。
- [ ] 在 `src/aop/point.go` 与 `src/aop/argument.go` 增加 `err` 槽位/状态及明确优先级规则（例如切面显式 `return err` vs `SetError` / `ClearError` 的覆盖顺序，写入 `ClearError` 后仍校验业务返回值完整性避免遗漏 `ErrMissingResult`）。
- [ ] 在 `src/internal/aop/point.go` 将新访问器纳入 `pointUse` 同步性检查与编译期类型/签名校验（无 `error` 目标调用 `SetError`/`Error` 编译期直接报错；单值 `Value[T]`/`SetValue[T]` 校验结果 0 类型）。
- [ ] 补充运行时单测、编译期负例测试与端到端织入回归，更新 `plans/api.txt` 与 `docs/core/aop-examples.md`。

---

## 新功能三 · 根据现有业务代码自动生成 AOP 模板

### 目标
减少开发者手写 `Before` / `Around` / `Point` 切面函数签名、`aop.Bind` 绑定声明与配置项的样板工作，直接基于现有 Service / 方法签名或接口生成可直接编译运行的 Go 切面骨架。

### 设计要点
- **CLI 入口候选**：`hf make aop <name> [flags] [DIR]` 或 `hf aop gen [flags] <target>`
  - `--target Service.Method` / `--match "Service.Get*"`：分析目标包 AST 与 `go/types` 签名；
  - `--kind before|guard|around|point`：按目标实际参数列表与返回值自动生成精确匹配的强类型切面或 `Point` 切面（自动带出 `aop.Arg[T]`、`aop.Result[T]`、`aop.Receiver[T]` 模板代码）；
  - `--style bind|directive`：选择生成 `var _ = aop.Bind(...)` 声明或 `//hyperf:before` / `//hyperf:aspect` 注释；
  - `--with key:type,...`：可选生成 `.With` / `.WithFunc` / `aop.Lazy[T]` 选项形参与示例提供者；
  - `--dry-run`：仅输出预览，不写磁盘。
- **工程约束**：
  - 生成代码必须经过 `go/format.Source` 格式化，并通过 `hf check .` 与 `hf go test` 验证；
  - 不覆盖用户已有同名文件（除非显式 `--force`），且不干扰现有 `hf make aspect`（旧 `//hyperf:weave` 生成器）。

### TODO 清单
- [ ] 设计 CLI 子命令语法与参数（纳入 `src/cmd/hf/list.go` 统一清单）。
- [ ] 在 `src/internal/aop` 复用类型加载能力，实现基于目标函数/方法签名的骨架渲染器。
- [ ] 接入 `src/cmd/hf`，补充生成结果编译+织入+运行一体化回归测试及文档说明。

---

## 新功能四 · Go Native Annotation 结构体注解

- 详见完整规格与 5 阶段实施清单：[ANNOTATION_SPEC.md](ANNOTATION_SPEC.md)
- 核心能力：`AnnotationSpec[A]`、`aop.Annotate[A](hooks...)`、`Spec.With`/`WithFunc`/`WithMetaFunc`、`aop.Tag[A]`、`aop.Annotation[A](p)`、方法级覆盖 `Match` 默认注解、零反射编译期校验与跨包缓存戳。

---

## 既有演进与遗留优化项

### 1. P1 · 运行时性能优化（零/低分配 `Point` 路径）
- [ ] 采集当前 `src/aop` 基准基线（Direct、Before、强类型 Around、Point、参数化与 `Match`、冷热及增量构建耗时），使用 `-benchmem -count=7` 与逃逸分析定位主要分配源。
- [ ] 优化 `Point` 栈帧构造与 `Invoke*` 路径，降低堆分配次数与 `B/op`；将 `aop.Meta` 静态化为包级只读值/指针；切面未调用 `Receiver[T]` 时避免值接收者装箱。
- [ ] 验证不牺牲短路、取消、panic 传播、单次委托限制、并发隔离与编译期校验。

### 2. P3 · 批量规则排除（`aop.Match` Exclude）
- [ ] 为 `aop.Match(...)` 增加按目标名排除能力（如 `aop.Match("*Service.*").Exclude("UserService.Health")`），在展开后、签名校验与代码生成前剔除命中项。
- [ ] 校验规则：排除仅作用于所属 `Match`（不影响同一目标上的独立显式 `Bind`）；拒绝无命中的无效排除和排空整条规则的排除。
- [ ] 在 `hf aop explain` / `usages` 中体现排除信息，补齐单元测试与集成回归（含被排除方法签名不兼容场景）。

### 3. 防漏织入保护哨兵（面向强制策略如事务/鉴权）
- [ ] 设计可选的“必须织入”防漏机制（例如构建期校验标记或运行期哨兵），确保声明了关键切面的应用在被裸 `go build` / `go test` 编译时能快速暴露而非静默跳过切面。

### 4. 外部 `go.mod` 模块 `pointStamp` 缓存戳扩展
- [ ] 研究并评估通过本地 `replace` 指向外部 `go.mod` 模块并修改其导出 `Point` 切面源码时的增量缓存失效策略（目前 `pointStamp` 仅作用于当前主模块内）。

### 5. Go 1.27+ 泛型方法演进评估
- [ ] 待官方 `hyperf/hf` 最低 Go 版本矩阵（`go.mod` 与 CI）统一升级至 Go 1.27+ 后，评估将 `(Hook).With` / `WithFunc` / `WithMetaFunc` 升级为强类型泛型方法（`With[T any]` 等）并同步更新 `plans/api.txt`。
