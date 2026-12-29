# 编译期织入与目标审计

给指定方法加编译期审计？迁移旧的公开包装方法选 [hf-weaving](hf-weaving.md)。

Generate, explain and test HF compile-time AOP bindings and Match exclusions.

## 实施步骤

1. 确认 `go doc github.com/hyperf/hf/aop` 与构建工具匹配。先 `hf aop gen --dry-run --kind around --name Audit ./modules/catalog Reader.ReadOne`，核对写入范围后去掉 --dry-run。先选显式 Bind，批量 `aop.Match("Reader.Read*")` 须检查误命中及 Exclude，拒绝泛型或变参目标。
2. 看 `hf aop explain ./modules/catalog Reader.ReadOne` 的优先级与参数、`hf aop preview ./modules/catalog Reader.ReadOne` 的入口、`hf aop usages ./modules/catalog Audit` 的反向引用。每层只委托一次，`aop.Require` 在漏织入时于包初始化触发 panic，单看构建成功无法确认生效。
3. 在可回退副本试 `hf aop sync ./modules/catalog`。注释仅供审查，验证必须走 `hf go test -race -count=1 ./...` 和实际构建。

## 核验

在目标版本运行 `hf help aop gen`，确认切面种类、目标格式与预览开关。

## 场景一 · 审计覆盖

- 前置 业务包有 Reader.ReadOne、ReadAll 和测试计数，均为普通具体方法。
- 操作 按预览生成 Audit，检查显式绑定。再用匹配规则替换该绑定并排除 ReadAll，运行 `hf go test -count=1 ./modules/catalog`。
- 预期 ReadOne 审计一次，ReadAll 零次，业务结果与错误不变。覆盖清单无独立重复绑定。
- 失败与清理 核对 usages 和内部调用点，恢复测试绑定并按 [hf-testing](hf-testing.md) 复测。

## 场景二 · 快照漂移

- 前置 已有两个切面及同步快照，记录非标记区域摘要。
- 操作 改变同一方法两个切面的执行顺序，运行 `hf aop sync --check ./modules/catalog`，再同步和复查。另试对泛型函数生成切面。
- 预期 检查发现过期且不改源码，同步后通过。泛型目标明确失败。
- 失败与清理 只在本次副本用 `hf aop clean ./modules/catalog` 清理标记块，核对非标记内容后恢复。

主线手册 · [编译期 AOP 完整示例与 API 手册（`aop`）](https://github.com/hyperf/hf-docs/blob/main/core/aop-examples.md)
