# HF v0.1.0-beta.1 本地打包演练

首个 Beta 面向 Linux/amd64 单服务试用，目标工具链为 Go 1.26.12 和 1.27.0。用 hf 创建工程后，可以在同一应用里运行 HTTP 服务和命令，按需接入 MySQL、Redis 缓存与队列。

## 试用

以下命令仅适用于提供当前源码演练版本的本地模块代理。原始候选 [427945e](https://github.com/hyperf/hf/commit/427945e166552b2499e9e1eb25f88aced9f6989b) 须单独验证，不能用本地演练包替代。请将 Go 的二进制安装目录加入 PATH，在空目录中运行以下命令。

~~~sh
go install -trimpath github.com/hyperf/hf/cmd/hf@v0.1.0-beta.1
hf version
hf new --require v0.1.0-beta.1 pinned example.org/pinned
hf doctor pinned
(cd pinned && GOWORK=off go test -mod=readonly ./...)
~~~

使用二进制包时，核对来源、SHA256SUMS 以及压缩包内 BUILD.txt 的提交号和工具链。Linux/arm64 和 macOS 的两种架构仅经过交叉构建。

## 升级提示

保留旧 CLI 和完整应用快照。从旧版迁移时，按[升级步骤](https://github.com/hyperf/hf-docs/blob/main/quick-start/install.md#从-src-布局迁移)更新包导入路径和离线工程内的框架。在副本中重新生成装配代码，运行检查、测试和业务验收后再切换。回退应用不会撤销外部数据写入。

Go 与 PHP 输入校验存在严格类型差异。MySQL 切主需要重建读路由。Redis 消息可能重复投递，业务应持久化幂等键。预发布版本的公开接口仍可能调整。

[变更记录](https://github.com/hyperf/hf/blob/main/CHANGELOG.md) · [安装与回退](https://github.com/hyperf/hf-docs/blob/main/quick-start/install.md)
