# 保留原方法行为的切面迁移

已有切面如何迁移又不改变调用行为？直接新增编译期绑定选 [hf-aop](hf-aop.md)。

Migrate HF weave rules or explicit aspect chains without changing dispatch.

## 实施步骤

1. 先用 `hf describe aspects` 分清 `//hyperf:weave` 生成的公开方法、`aspect.Bind` 返回的显式链和编译期 Bind。`hf make aspect note` 可生成独立示例。检查调用方走公开方法还是绕过链直接调用私有函数。
2. 规则优先级高的在外层。显式链省略 once 时可能多次委托，需多次 next 的目标不迁到单次委托模式。旧方案用 `hf weave ./modules/catalog` 更新包装及 `hf weave-check ./modules/catalog` 检查。逐个目标切换，避免同时定义两个入口。交付前按 [hf-testing](hf-testing.md) 对照迁移前后的业务结果。

## 核验

在目标版本运行 `hf help weave-check`，对照生成包范围和过期判定。

## 场景一 · 内部调用与拒绝

- 前置 测试包有 ReadThrough 调公开 ReadOne，外层审计和内层 guard。
- 操作 用正常和被拒绝的 ID 记录参数、顺序、业务调用次数、返回值与错误，改声明后 `hf generate .`，运行对应构建路径的测试。
- 预期 日志先入外层，拒绝路径也有审计，底层业务零次。迁移前后内部调用仍经过保护。
- 失败与清理 检查是否改成调用私有原体，恢复原声明并重新装配。

## 场景二 · 重复委托

- 前置 可回退副本含显式多次委托的纯读取方法。
- 操作 记录原 next 次数，给测试目标套单次限制，编译期版本用 `hf go test ./...` 比较错误与副作用。
- 预期 多次委托依赖被识别。编译期带尾 error 的 next 二次调用报 `aop.ErrNextCalled`，无尾 error 的强类型 next 可能 panic。
- 失败与清理 停止不等价迁移，恢复旧包装和测试入口，不清理其他目标。

## PHP 对照边界

- 部分迁移 · `hyperf/stdlib`

主线手册 · [面向切面编程](https://github.com/hyperf/hf-docs/blob/main/core/aop.md) · [从 weave 迁移到编译期 AOP](https://github.com/hyperf/hf-docs/blob/main/core/aop-migration.md)
