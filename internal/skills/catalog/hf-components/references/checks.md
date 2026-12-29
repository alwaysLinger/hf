# 添加、发布和移除组件的验证

在目标版本运行 `hf help component install`，核实当前工具是否支持预览及其参数位置。

## 场景一 · 安装与退出

- 前置 独立副本，pkg 和 version 指向获准的测试组件。
- 操作 记录初始启动结果。预览通过后 `hf component install "$pkg@$version"`，检查新增导入和启动。确认无调用方后预览并 `hf component remove "$pkg"`。
- 预期 两次操作后 `hf check .` 通过。比较启动及清单变化，逐项解释剩余依赖。
- 失败与清理 保留冲突文件，按初始快照恢复模块清单和本次导入。

## 场景二 · 重复发布

- 前置 已注册带静态配置的组件且启用 profile。
- 操作 在副本执行 `hf component publish "$pkg"`，给导出的文件填合法自定义值，记录摘要后再次发布。
- 预期 已有配置被保护，摘要不变，`hf doctor .` 仍通过。
- 失败与清理 定位挂载路径和配置目录，只撤回测试值。

## PHP 对照边界

- 部分迁移 · `hyperf/support`
