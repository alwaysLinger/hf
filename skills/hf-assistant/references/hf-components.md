# 添加、发布和移除组件

给已有项目接入一个组件？只调整环境覆盖选 [hf-config](hf-config.md)。

Install an HF component and publish configuration safely.

## 实施步骤

1. 先看 `hf component list` 和 `hf component check`。随附运行时只包含选中的包。已有可导入包用 `hf component add "$pkg"`，外部包先固定模块版本并审查 `hf component install --dry-run "$pkg@$version"`。本地组件骨架用 `hf make component welcome`。
2. 注册后看 `hf inspect .`，手工接好路由或中间件。启用 profile 才按需执行 `hf component publish "$pkg"` 导出静态 JSON。`hf component remove --dry-run "$pkg"` 仅计划移除工具管理的直接引用，检查传递依赖和手写配置。预览涉及模块解析，先确认代理访问范围。

对跨模块组件运行 `hf aop check --strict`。组件可提供切面函数给本地目标使用。目标定义在依赖自身且需要增强时，先按 [hf-aop](hf-aop.md) 处理模块边界。

组件预览返回 `entry` 变化时，核对改动前后处理函数、依赖工厂、模块与实例生命周期。保持构建标签和工作区一致，再运行真实入口。

区分选项、组件和实际连接。`queue-core` 由模板提供注册表。`queue-redis` 和 `queue` 通过队列组件引入 Redis。显式加选 `redis` 或 `cache-store` 后仍应只看到一个 `components/redis.OpenClient` 构造。

## 核验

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

主线手册 · [组件开发](https://github.com/hyperf/hf-docs/blob/main/core/components.md)
