# 安装

[开发手册](../README.md) · [创建第一个服务](overview.md)

## 环境要求

- Git 和 Go。建议使用 Go 1.26.12 或 1.27.0。主模块最低要求仍为 Go 1.26.0，完整工作区要求 Go 1.26.12。CI 另测 Go 1.28 RC1 的兼容性。下文使用 Linux 或 macOS 的命令行。
- 首次构建 `hf` 需要下载 Go 模块，或者预先准备好本地模块缓存。
- 最小应用不需要 PHP、Swoole、数据库或容器。示例请求使用支持 `--json` 的 curl，也可使用任意 HTTP 客户端。

## 从源码安装命令行工具

选择一个工作目录，在同一个终端执行以下命令。这里把 `hf` 放到当前用户的 `~/.local/bin`，应用项目与框架源码分别存放。

~~~sh
go version
git clone https://github.com/hyperf/hyperf-go.git
mkdir -p "$HOME/.local/bin"
(cd hyperf-go && GOWORK=off go build -o "$HOME/.local/bin/hf" ./src/cmd/hf)
export PATH="$HOME/.local/bin:$PATH"
hf version
~~~

普通源码构建会显示 `devel` 和当前工具链、平台。如需在新终端继续使用，可把上面的 `export PATH` 写进 shell 启动文件。运行 `command -v hf` 确认当前命令来自刚才的目录。

## 从私有仓库安装

先确认 Git 有仓库读取权限，使用已配置的凭据管理器。以下环境变量只在当前终端生效。若已有私有模块规则，请把本模块追加到原有规则。不要把令牌放进模块路径、命令行或项目文件。

~~~sh
export GOPRIVATE="${GOPRIVATE:+$GOPRIVATE,}github.com/hyperf/hyperf-go"
export GOWORK=off
git ls-remote https://github.com/hyperf/hyperf-go.git HEAD
~~~

若单独设置过 `GONOPROXY` 或 `GONOSUMDB`，请确认它们同样覆盖本模块。需要在打标签前试用特定提交时，在仓库外的空目录执行以下命令。用已核对的完整提交号替换 `REVISION` 的值。Go 会返回对应的版本，也可能是伪版本。

~~~sh
REVISION=427945e166552b2499e9e1eb25f88aced9f6989b
module=github.com/hyperf/hyperf-go
version=$(go list -m -f '{{.Version}}' "$module@$REVISION")
export GOBIN="$PWD/bin"
go install -trimpath "$module/src/cmd/hf@$version"
"$GOBIN/hf" version
"$GOBIN/hf" new --require "$version" shop example.org/shop
"$GOBIN/hf" doctor shop
(cd shop && go test -mod=readonly ./...)
~~~

检查 CLI 和框架均为上面解析出的版本。在应用目录运行 `go list -m -json github.com/hyperf/hyperf-go`，确认没有指向本地目录的 `Replace`。

## 固定模块版本

在[发行页](https://github.com/hyperf/hyperf-go/releases)核对 `v0.1.0-beta.1`。私有仓库需要先完成上面的 Git 认证与私有模块配置。标签可见后，在空目录运行以下命令。

~~~sh
export GOWORK=off
export GOBIN="$HOME/.local/bin"
go install -trimpath github.com/hyperf/hyperf-go/src/cmd/hf@v0.1.0-beta.1
"$GOBIN/hf" version
"$GOBIN/hf" new --require v0.1.0-beta.1 pinned example.org/pinned
"$GOBIN/hf" doctor pinned
(cd pinned && go test -mod=readonly ./...)
~~~

检查输出中的 CLI 版本和 `framework github.com/hyperf/hyperf-go v0.1.0-beta.1`。固定模块工程没有随附的 `framework/`，首次构建需要能下载依赖。

## 校验发行包

单服务验证环境为 Linux/amd64，Go 1.26.12 或 1.27.0。Linux/arm64、macOS/amd64 和 macOS/arm64 只有交叉构建检查。在可信的 GitHub Pre-release 中核对提交和工具链，下载四个压缩包和 `SHA256SUMS` 到独立目录。下例在包含四个压缩包和 `SHA256SUMS` 的目录中执行，使用 GNU 工具验证 Linux/amd64 包。

~~~sh
sha256sum -c SHA256SUMS
mkdir -p unpacked
tar -xzf hf-v0.1.0-beta.1-linux-amd64.tar.gz -C unpacked
cat unpacked/BUILD.txt
./unpacked/hf version
~~~

核对 `BUILD.txt` 中的提交与预期一致。校验清单能检查文件完整性，来源仍需独立确认。发行包的版本应为 `hf v0.1.0-beta.1`。文件名包含 `-preview-` 的包是单独的预览构建。私有模块需要 Git 读取权限。

## 升级和回退

升级前保存可运行的旧 CLI、应用源码、`go.mod`、`go.sum`（如有）、`framework/`（离线工程）和生成清单。在工程副本使用目标 CLI 执行 `hf generate .`、`hf check .` 和 `GOWORK=off go test -mod=readonly ./...`，再运行应用自身的验收命令。使用固定模块时，额外核对 `go list -m -json github.com/hyperf/hyperf-go` 的版本和替换路径，避免仍使用旧的本地运行时。

若应用已使用新模块路径，且目标版本已可下载，可在工程副本里从默认离线工程切换到固定模块。以下命令保留旧运行时目录供回退，解除本模块的本地替换。先检查 `go.mod`，若有按版本设置的其他替换项，先逐项核对。

~~~sh
export GOWORK=off
module=github.com/hyperf/hyperf-go
go mod edit -dropreplace="$module" -require="$module@v0.1.0-beta.1"
go mod download "$module"
go list -mod=readonly -m -json "$module"
hf generate .
hf check .
go test -mod=readonly ./...
~~~

确认 `Version` 为目标版本且没有 `Replace`。默认订单应用可额外执行 `go run -mod=readonly . notify 42`，预期得到 `handled notify:42`。

回退时还原完整应用和原 CLI，重新生成并比对 `wired/manifest.json`，再执行测试与同一条验收命令。应用回退不会撤销数据库迁移、Redis 消息或已经提交的外部操作，这些数据变更需单独安排兼容与恢复。

## 从旧模块迁移

新模块路径为 `github.com/hyperf/hyperf-go`，命令仍为 `hf`。先提交或备份现有应用，再将应用源码的 import、`go.mod` 的 require 和 replace 同步改为新路径。离线项目还要更新 `framework/go.mod` 和内置框架源码中的引用。使用新构建的 `hf` 执行 `hf generate .`、`hf check .` 和 `GOWORK=off go test ./...`。依赖远端模块的项目需选用迁移后的提交，并确保有权读取私有仓库。

## 检查环境

~~~sh
hf new --preset minimal checkapp example.org/checkapp
hf doctor checkapp
(cd checkapp && go test ./...)
~~~

出现 `assembly OK` 说明本地工具链可以读取应用、解析声明并比对生成结果。`doctor` 不会启动服务或连接数据库。业务配置是否有效，还要通过实际启动或应用测试验证。

## 常见问题

**提示目标目录已存在。** `hf new` 需要一个尚不存在的目录。先在原目录运行 `hf doctor .` 检查已有工程，或者给新应用换一个名称。

**Go 提示当前目录不属于工作区。** 在框架仓库外创建应用。若应用位于另一个已有 `go.work` 下，可以用 `GOWORK=off go test ./...` 单独测试应用模块。

**升级了 hf，应用仍找不到新的 API。** 默认应用的 `go.mod` 通过 `replace` 指向本地 `framework/`。更新命令行工具不会改动已经生成的应用。先在相邻目录用新版工具生成相同预设，核对运行时和依赖差异，更新应用的运行时后重新生成并执行测试。
