# 保留原方法行为的切面迁移

已有切面如何迁移又不改变调用行为？直接新增编译期绑定选 [hf-aop](hf-aop.md)。

Migrate HF weave rules or explicit aspect chains without changing dispatch.

## 实施步骤

1. 先用 `hf aop check` 查看 `weave` 包装和 `compile` 编译期绑定。`hf describe aspects` 只列 `//hyperf:weave` 声明。手动接入 `aspect.Bind` 时要检查调用方是否使用它返回的函数。`hf make aspect note` 可生成独立示例。
2. 规则优先级高的在外层。显式链省略 once 时可能多次委托，新版编译期切面同样支持在同步循环中多次调用 `p.Proceed()`。旧方案用 `hf weave ./modules/catalog` 更新包装及 `hf weave-check ./modules/catalog` 检查。逐个目标切换，避免同时定义两个入口。交付前按 [hf-testing](hf-testing.md) 对照迁移前后的业务结果。

## 核验

用 `hf aop check --json ./modules/catalog` 确认 `weave` 下的文件状态。`missing` 或 `stale` 时核对声明再生成。出现 `orphan` 时先复核构建标签、文件头与本地修改，确认只剩旧的生成包装才将它另存到项目外。

若提示 `refusing to overwrite unrecognized file`，先核对 `zz_hyperf_weave.gen.go` 的来源和本地改动。确认只有生成代码且仍有织入目标时，把原件移到应用外备份，逐包运行 `hf weave`，比对新旧方法和切面顺序，再执行 `hf generate .` 和 `hf check .`。不要手改文件头。

## 场景一 · 内部调用与拒绝

- 前置 测试包有 ReadThrough 调公开 ReadOne，外层审计和内层 guard。
- 操作 记录正常和被拒绝调用的先后顺序、业务执行次数、结果与错误。切换最后一个目标时，旧包装留在原位运行 `hf aop check ./modules/catalog`。确认并移走旧包装，执行 `hf generate .`、`hf aop check` 和 `hf test ./modules/catalog`。
- 预期 首次检查报告 `orphan` 并保留旧文件。复查列出编译期绑定。迁移前后内部调用仍经过保护，拒绝路径有审计，底层业务零次。
- 失败与清理 检查是否改成调用私有原体，恢复原声明并重新装配。

## 场景二 · 重复委托

- 前置 可回退副本含显式多次委托的纯读取方法。
- 操作 记录原 next 次数，在编译期切面里按相同条件调用 `p.Proceed()`，编译期版本用 `hf test ./...` 比较错误与副作用。
- 预期 每次委托重新执行下游，最终业务结果、错误和调用次数都符合预期。
- 失败与清理 停止不等价迁移，恢复旧包装和测试入口，不清理其他目标。

## PHP 对照边界

- 部分迁移 · `hyperf/stdlib`

主线手册 · [切面包装与代码生成（`aspect`）](https://github.com/hyperf/hf-docs/blob/main/core/aspect.md) · [迁移指南](https://github.com/hyperf/hf-docs/blob/main/core/aop-migration.md)
