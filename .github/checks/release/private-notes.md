# Hyperf Go v0.1.0-beta.1

首个 Beta 面向 Linux/amd64 单服务试用，目标工具链为 Go 1.26.12 和 1.27.0。用 hf 创建工程后，可以在同一应用里运行 HTTP 服务和命令，按需接入 MySQL、Redis 缓存与队列。

## 试用

本次预发布仅限拥有仓库读取权限的用户。请配置 Git 凭据，将 Go 的二进制安装目录加入 PATH，在空目录中执行以下命令。已有自定义 GONOPROXY 或 GONOSUMDB 规则时，请将本模块纳入私有模块范围。

~~~sh
export GOPRIVATE="${GOPRIVATE:+$GOPRIVATE,}github.com/hyperf/hyperf-go"
export GOWORK=off
go install -trimpath github.com/hyperf/hyperf-go/src/cmd/hf@v0.1.0-beta.1
hf version
hf new --require v0.1.0-beta.1 pinned example.org/pinned
hf doctor pinned
(cd pinned && GOWORK=off go test -mod=readonly ./...)
~~~

四个压缩包均来自[已验收的提交 427945e](https://github.com/hyperf/hf/commit/427945e166552b2499e9e1eb25f88aced9f6989b)，使用 Go 1.27.0 构建。使用二进制包时，核对来源、SHA256SUMS 以及压缩包内 BUILD.txt 的提交号和工具链。Linux/arm64 和 macOS 的两种架构仅经过交叉构建。

## 升级提示

保留旧 CLI 和完整应用快照。离线工程内的框架需要单独更新。在副本中重新生成装配代码，运行检查、测试和业务验收后再切换。回退应用不会撤销外部数据写入。

Go 与 PHP 输入校验存在严格类型差异。MySQL 切主需要重建读路由。Redis 消息可能重复投递，业务应持久化幂等键。预发布版本的公开接口仍可能调整。

本标签保留候选提交当时的文档，发行状态以本页为准。

[变更记录](https://github.com/hyperf/hf/blob/427945e166552b2499e9e1eb25f88aced9f6989b/CHANGELOG.md) · [安装与回退](https://github.com/hyperf/hf/blob/427945e166552b2499e9e1eb25f88aced9f6989b/docs/quick-start/install.md)
