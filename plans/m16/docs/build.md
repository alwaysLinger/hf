# M16 · 构建与部署

[构建命令](../../../src/cmd/hf/build.go) · [专项测试](../../../src/cmd/hf/build_test.go) · [多环境配置](config.md)

`hf build [DIR]` 面向含 `main` 包的应用根目录。省略 `DIR` 时使用当前目录。构建成功后，应用的 `dist/` 仅包含可执行文件 `app` 和校验文件 `SHA256SUMS`。命令不会启动应用或连接数据库。

## 从空目录验证

以下示例使用已安装的 `hf` 和 Go 工具链。先生成最小应用，再使用同一个可执行文件读取外置的生产配置。

~~~bash
hf new --preset minimal demo example.org/demo
hf build demo
cd demo/dist
sha256sum -c SHA256SUMS
HF_CONFIG_DIR=../config HF_ENV=prod HF_CFG__APP__NAME=demo-deploy ./app app:info
~~~

预期校验输出 `app: OK`，应用输出 `name=demo-deploy env=prod features=http`。部署时将 `app` 和校验文件一起交付，在目标主机另行提供可信的配置目录，包含 `app.json` 和对应环境文件。通过 `HF_CONFIG_DIR` 指定其绝对路径。注入运行时密钥请参考[多环境配置](config.md)。

## 构建失败时

- 装配检查与 `hf check` 共用 `compiler.Generate(root, true)`。若生成文件缺失或过期，先运行 `hf generate DIR` 并复核变更。构建命令不会重写装配文件。
- 已存在的 `dist` 会阻止构建，包括空目录、文件和符号链接。要保留旧版本，可先将它移至项目目录之外，再构建新版本。
- 项目内通过 `//go:embed` 引入根目录 `config/` 中的文件、`.env` 或 `.env.*` 时，命令会拒绝构建。其他资源、源码和编译参数中的机密仍需由项目自身审查。
- 命令在项目内创建与 `dist` 同级的临时目录，使用 `go build -mod=readonly -trimpath -buildvcs=false -o <临时目录>/app .` 编译。缺少依赖时先检查 `go.mod` 与 `go.sum`。成功写入校验值后才整体重命名为 `dist`。常规报错会清理本次临时目录。

构建目标由 Go 工具链及当前环境决定。目标机器须与编译的操作系统、架构及动态库需求相符。校验文件用于核对传输前后的一致性，部署时仍需从可信渠道获取产物。

## 复测

在框架仓库根目录运行。用例在临时工程中验证装配过期、编译失败、配置误嵌入、目标路径冲突、校验值和运行时切换配置。

~~~bash
go test -race -count=1 -v ./src/cmd/hf -run '^TestM16Build'
~~~
