# 编译期 AOP 待办

2026-12-29 · 本地 `feat/aop-reliability` 工作树 · 基线 `7357e902725c60623302f331572db853fcec63f7`，含尚未提交的改动。覆盖 `src/aop` 及其织入和构建工具。

**先解决漏织入。** 同一段业务代码里，切面没有执行时也可能返回合法结果。先用能区分织入与未织入的断言守住构建入口，再改绑定规则和工具体验。

“已复现”指在本地用 Go 1.27.0 和当前源码编译的 hf 实际运行过独立应用。“静态核对”指只检查过代码路径。所有复选框表示尚待完成的工作。

## P0 · 防止切面静默失效

- [ ] **1. 绑定目录是符号链接时，禁止静默跳过。**

  **已复现。** 在 `example.org/demo` 中，`local.Run(n int)` 原样返回 `n`。在 `.hf/aop/example.org/demo/local/bind.go` 用 `aop.Require(aop.Bind(Run, aop.Before(Double)))` 绑定 `Double(n *int)`，令其将入参翻倍。入口打印 `local.Run(2)`。

  | 唯一改动 | `hf check .` | `hf aop explain ./local Run` | `hf go run .` |
  | --- | --- | --- | --- |
  | `.hf/aop` 为普通目录 | 通过 | 命中 Double | 4 |
  | `.hf/aop` 改为指向同一份内容的目录链接 | 通过 | 找不到目标 | 2，退出码 0 |

  [绑定目录扫描](../../src/internal/aop/overlay.go)中 `os.Stat` 跟随链接，`filepath.WalkDir` 默认不跟随。建议明确拒绝绑定根及扫描路径中的目录链接，报出实际路径和修复方式。这样会影响使用链接共享配置的项目，迁移时可改用真实目录。

  **验收**　扩展 [TestAOPExternalBindings](../../src/cmd/hf/aop_overlay_test.go)。覆盖根链接、中间目录链接、失效链接、正常目录及按构建标签关闭的绑定。对不支持的链接，检查、查询和构建统一给出错误，不能成功运行出未织入的结果。空目录和未配置 AOP 的项目保持原行为。

- [ ] **2. 给仅依赖外部绑定的应用提供可执行的防漏检查。**

  **已复现，属于已知边界。** 沿用上例的普通目录，`go run .` 输出 2，`hf go run .` 输出 4。原生 Go 不读取隐藏目录，写在其中的 [Require](../../src/aop/bind.go) 也没有机会执行。普通源码中的 Require 只有在所属包初始化时才生效。

  **建议**　让 `hf check` 在发现外部 Require 时指出保护范围和绑定位置，给出可直接运行的业务断言示例。用同一份输入检查最终交付的二进制。暂不引入新的运行时注册表或强制用户改写业务签名。

  **验收**　独立消费项目分别用原生 Go 和 HF 构建，再执行产物。校验必须能拒绝输出 2 的原生产物，接受输出 4 的 HF 产物。主动移除绑定、关闭对应标签后，要求该切面生效的验收用例也要失败。静态清单只说明构建计划，不能单独证明产物已织入。

## P1 · 统一绑定规则，方便定位

- [ ] **3. 统一首参 Context 的名称冲突检查。**

  已复现。目标为 `Run(request context.Context, id int)` 时，注解形参 `request Audit` 被接受，`explain` 同时显示两个 `request`。换成 `id Audit` 或普通选项 `.With("request", ...)` 则被拒绝。让 [optionBindings](../../src/internal/aop/options.go) 用 [parameterIndex](../../src/internal/aop/bind.go) 核对完整参数表，保留强类型切面的上下文注入规则。验收时覆盖类型别名、`Lazy[Audit]` 和普通参数。对原本可用的同名写法，明确指出冲突位置并提示将注解形参改名为 `policy` 等未占用名称。

- [ ] **4. 明确动态注解的求值次数。**

  已复现，详见下表。为 [pointSlots](../../src/internal/aop/emit.go) 和 [Annotation](../../src/aop/annotation.go) 增加计数测试，修正[手册](../../docs/core/aop-examples.md)中“在读取时求值”的表述。

  建议普通形参和 Point 在同一层复用一个值，保留 `Lazy.Get()` 的显式按次求值。减少调用次数会影响有副作用的提供者，先确认兼容性。验收覆盖 `WithFunc`、`WithMetaFunc`、嵌套、重试与 After，避免跨层或跨次复用。

  **第 4 项的复现结果。** 使用 `WithFunc` 绑定每次返回递增整数的提供者，每个场景开始前计数归零。

  | 同一层切面的访问方式 | 提供者调用次数 | 观察结果 |
  | --- | ---: | --- |
  | 读取语句位于未执行的条件分支 | 1 | 进入切面前已求值 |
  | 调用两次 `aop.Annotation[Audit](p)` | 1 | 两次都读到 1 |
  | 同时使用 `cfg Audit` 形参和 Point 读取 | 2 | 形参为 2，Point 为 1 |

- [ ] **5. 增加 `hf aop list [--json] [PACKAGE]`。**

  已复现。当前 `hf aop list --json` 返回用法错误。复用 [inspectPlans](../../src/internal/aop/inspect.go)，按包和目标稳定排序，保留每个目标的真实执行顺序。列出目标、实例、切面、阶段、优先级、定义及绑定位置、来源和 Require 标记，区分纯 Tag 和实际切面。

  验收时对照 `explain`、`usages`，覆盖同名方法、批量排除、跨包、泛型实例和外部绑定。JSON 可直接解析，零命中返回空数组，错误走 stderr 并返回非零状态。同步 [CLI 入口](../../src/cmd/hf/aop.go)和[命令清单](../../src/cmd/hf/list.go)。

- [ ] **6. 修正泛型 CLI 的诊断与默认命名。**

  已复现。绑定 `Save[int]` 后，`explain` 对 `Save[`、`Save[nosuch.Type]`、`Save[bool]` 都报“找不到织入目标”。[查询逻辑](../../src/internal/aop/inspect.go)应在确定目标声明后区分语法错误、类型无法解析和合法但未绑定，跨包搜索时避免误报其他包的解析错误。

  [生成器](../../src/internal/aop/generate.go)依次为 `Save[int]`、`Save[string]` 生成同类切面时会撞名。验收要求第二次生成遇到冲突时给出可直接使用的 `--name` 示例，已有文件保持不变，`--dry-run` 与写入判断一致。

- [ ] **7. 让 `hf dev` 监听实际生效的绑定目录。**

  静态核对。[devInputs](../../src/cmd/hf/dev_inputs.go) 从应用根扫描，[bindingRoot](../../src/internal/aop/overlay.go) 根据 go.work 或 go.mod 选目录。先复现显式 `GOWORK` 和模块下 `src/` 应用布局，再共用根目录解析。验收覆盖创建、等长修改、删除和原子替换 `bind.go`，检查重启后的实际输出。`GOWORK=off` 时不监听父工作区，避免每轮轮询都执行 `go env`。

## P2 · 开发体验与构建成本

- [ ] **8. 改善嵌入方法的报错。**

  已复现。对 `type Policy struct{ Base }`，[方法绑定](../../src/internal/aop/method.go)接受 `aop.Use(policy)` 和 `aop.Before(policy.Base.Before)`，却拒绝 `aop.Before(policy.Before)`。先给出可用的显式路径，保留 Go 方法值的接收者捕获语义。验收覆盖值嵌入、指针嵌入和同名歧义。

- [ ] **9. 明确缓存归属和构建可复现性。**

  静态核对。此前清理的 54 GiB 属于临时 `GOCACHE`。[HF 第三方模块副本](../../src/internal/aop/modulecache.go)在用户缓存的 `hf/aop/v1`，两者分开统计。先记录副本大小、命中时的校验耗时和临时副本回退原因，再决定是否提供清理命令。验收用不同缓存根构建同一依赖，比较 `go version -m`、产物差异及实际命中。任何清理都要避开活跃构建、默认 Go 缓存和 `GOMODCACHE`。

- [ ] **10. 补齐 GoLand 和 VS Code 调试路径。**

  待验证。以同一消费项目分别跑普通启动、HF 构建后调试和单测，记录如何在业务方法和切面处命中断点，以及如何识别漏织入。只把实际验证过的配置写进[开发手册](../../docs/core/aop.md)。

- [ ] **11. 定位剩余分配，守住可读性。**

  复用[已有测量](targets.md#分配边界)。对 `ResliceLiteral` 的 16 B/op、1 alloc/op 单独做逃逸分析，对照调用方传入现成切片的路径。只有收益可重复、没有额外 API、没有牺牲重试隔离时才改生成代码。保留 Reader 业务分配的单独记录。

## 每次修改的验收

- 先补能重现问题的测试。修复后在 Go 1.26.12 和 1.27.0 下运行受影响的用例。涉及织入或运行时的修改再运行以下检查。发布前按 [CI 矩阵](../../.github/workflows/ci.yml) 另验 Go 1.28 RC1。

```sh
export GOWORK=off GOTOOLCHAIN=local
go test -race -count=1 ./src/aop ./src/internal/aop
go test -race -count=1 -run 'Test.*AOP' ./src/cmd/hf ./src/internal/compiler
python3 scripts/bench-aop.py --check-allocs
```

- [35 项固定基准](benchmark.md)继续要求 0 B/op、0 allocs/op。使用正常编译优化测分配，竞态测试单独执行。第三方织入变化再运行 [Redis、GORM、gRPC 对照](../../scripts/check-aop-clients.sh)。
- 保留三种 Point 和泛型权限约束。首参按真实名称用 `Arg`、`SetArg` 读写，`ProceedContext` 只覆盖一次。保留同步多次 `Proceed`，不恢复 `Next`、`Repeat`，不扩大到标准库或 Go 源码。
- 复杂修改交由两位独立 Go 审查者分别检查实现与回归用例。已完成的历史工作见[可靠性](reliability.md)、[第三方包与泛型](targets.md)和[精确实例与重复委托](instances.md)。
