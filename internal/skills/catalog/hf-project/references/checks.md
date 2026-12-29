# 选择骨架并创建第一个应用的验证

在目标版本运行 `hf help new`，先看当前版本支持的骨架与可选组件。新建前若无 go.mod，就核对目标父目录和上层工作区。

## 场景一 · 带缓存的最小应用

- 前置 本机 Go 和匹配的 hf，空父目录。
- 操作 `hf new --preset minimal --with cache store example.org/store`，进入 store，先读 `AGENTS.md`，执行 `GOWORK=off hf check .` 和 `hf describe routes --method GET --json`。
- 预期 能定位缓存、ORM 入口及随附依赖，装配通过，路由表中有路径恰为 `/` 的 GET 路由。未接数据库时只记录静态结果。
- 失败与清理 按报错查模块和工具链，移除本次创建的临时副本。

## 场景二 · 禁止覆盖

- 前置 预置含自定义 `AGENTS.md` 的 store，记录该文件摘要。
- 操作 执行 `hf new --preset minimal store example.org/store`，再向另一空路径用隔离模块缓存和 `GOPROXY=off` 请求未缓存的固定版本。
- 预期 已有目录被拒绝且 `AGENTS.md` 摘要不变。记录依赖在哪一步失败，创建成功时继续 `hf check .`。
- 失败与清理 核对残留，保留原目录，仅清理本次临时路径及缓存。

## PHP 对照边界

- 部分迁移 · `hyperf/framework`
