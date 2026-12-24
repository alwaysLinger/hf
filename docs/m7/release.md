# M7-F · 发行、升级与回退演练

[安装记录 1.26.12](../../plans/m7/install-go126.txt) · [安装记录 1.27.0](../../plans/m7/install-go127.txt) · [预览构建记录](../../plans/m7/dist-linux-go126.txt) · [依赖核对](dependencies.md)

## 当前可用的安装方式

[VERSION](../../VERSION) 指定演练目标 `v0.1.0-alpha`。这轮没有创建 Git 标签或 GitHub Release。可从当前源码构建 `hf`，也可以从对应 GitHub Actions 运行下载 `hf-preview-<提交 SHA>`。预览产物保留 14 天，需具备对应 Actions 下载权限。

~~~bash
GOWORK=off go build -trimpath -o /tmp/hf ./src/cmd/hf
/tmp/hf version
/tmp/hf new /tmp/hf-orders example.org/orders
~~~

CI 提供 Linux 和 macOS 的 amd64、arm64 压缩包，同一运行中附 `SHA256SUMS`。在解压 Actions 外层 ZIP 后的目录中，Linux 可用 `sha256sum -c SHA256SUMS`，macOS 可用 `shasum -a 256 -c SHA256SUMS`。只解开目标平台的 tar.gz，核对 `BUILD.txt` 再运行 `./hf version`。符号 `darwin` 对应 macOS。当前只在 Linux amd64 启动验证，另外三种目标仅完成交叉编译和依赖核对。未做 Apple 签名、公证或二进制签名。

## 可重放的模块安装

`make release-check` 先验证离线新项目，再用 [x/mod/zip](../../src/internal/modproxy) 构造临时代理。临时目录位于仓库之外。针对本次模拟版本，仅对本仓库模块使用本地校验例外。公共依赖来自已经通过 Go 校验的模块缓存。整个过程不写 `go env -w` 或公共代理。请在干净的源码目录运行，避免将本地临时文件带入演练 ZIP。任何临时代理文件和模拟版本的 go.sum 都不应分发。正式版本必须从实际标签重新获取。

[安装脚本](../../scripts/m7-release.sh) 在隔离的模块缓存中执行 `go install`，用 `hf new --require` 固定依赖。它检查生成目录没有 `framework` 和 `replace`，执行模块创建、重复命令回滚、GraphQL 扩展测试、`go mod verify`、竞态测试和独立编译。指定真实 M6 快照路径时追加升级回退验证。

~~~bash
base=efcb55459843127e91ae14bc718197ef44e61239
snapshot=$(mktemp -d)
git archive "$base" | tar -x -C "$snapshot"
export GOWORK=off GOTOOLCHAIN=local
go mod download
go run ./src/internal/apicheck -root "$snapshot" > "$snapshot/old-api.txt"
python3 scripts/m7-records.py --check --previous-api "$snapshot/old-api.txt"
HF_M6_SOURCE="$snapshot" bash scripts/m7-release.sh
~~~

## 将已有离线项目切换到版本依赖

1. 保留可回退的源码、`go.mod`、`go.sum`、`framework/`、生成文件和数据。对比本地框架修改。若有自定义改动，先迁移或维护自己的模块。
2. 确认代理能解析目标版本且 `hf` 与该版本匹配。以下命令仅用于已可获取的版本。将 `HF_VERSION` 设置为已验证的 Go 模块版本。
3. 在独立检出中运行以下步骤，特别检查旧的 `kernel.App` 非键值字面量、重复内置注册、环境配置和启动钩子。验证通过再切换部署。
4. 回退时恢复原源码、模块文件与离线 `framework/`，用原工具重新装配，复测和核对清单。此演练只覆盖 M6 自带示例，未迁移已有业务数据库或在运行时自动回滚。

~~~bash
export GOWORK=off
module=github.com/huangdijia/hyperf-go
go mod edit -dropreplace="$module" -require="$module@${HF_VERSION:?choose a published version}"
go mod download "$module"
hf generate .
hf doctor .
go test -mod=readonly -race ./...
~~~

## 预览与正式发行的区别

- `make preview` 在 Linux 上创建 `out/hf`，默认拒绝使用已存在的目录。也可运行 `bash scripts/m7-dist.sh /新的输出路径`。暂存范围不含压缩包和二进制。预览记录只保存测试日志。
- 主线提交消息含 `[m7-preview]` 或手动触发 CI 时，额外执行 M6 升级回退、公开声明比对和四平台预览包上传。CI 只有仓库读取权限。使用者需核对整次工作流成功，再取该提交的产物。
- 正式发布前仍需确认[项目与生成模板的许可](dependencies.md)、目标平台运行验证、兼容策略、版本说明和签名安排。预览工作流不会自动打标签或覆盖已有发行版。
