# 安装

[开发手册](../README.md) · [创建第一个服务](overview.md)

## 环境要求

- Git 和 Go。建议使用 Go 1.26.12 或 1.27.0。下文使用 Linux 或 macOS 的命令行。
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
