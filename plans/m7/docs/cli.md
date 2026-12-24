# hf · 命令行与项目生成

[阶段指南](README.md) · [脚手架模板](../../../src/templates) · [命令源码](../../../src/cmd/hf) · [运行示例](demo.md)

| 命令 | 作用 |
| --- | --- |
| `hf version` | 输出构建版本、Go 工具链和目标平台。本地普通构建为 devel，预览压缩包带 +preview，Go 安装使用模块构建信息 |
| `hf new DIR [MODULE]` | 创建可搬迁的离线项目，默认模块名 example.org/orders |
| `hf new --preset minimal`、`hf new --preset service`、`hf new --with rpc,metrics` | 后接 DIR 和可选 MODULE，[详见组件选择及依赖](../../m16/docs/README.md) |
| `hf build [DIR]` | [检查装配并生成 dist/app 和校验文件](../../m16/docs/build.md)，运行配置另行提供 |
| `hf new --require VERSION DIR [MODULE]` | 固定框架 Go 版本并下载模块，生成项目没有本地 framework 或 replace。版本应已在指定代理可用，不接受 latest 或分支名 |
| `hf make component NAME [DIR]` | [生成带配置、接口绑定、切面、命令和路由的组件](../../m15/docs/README.md) |
| `hf make service NAME [DIR]` | [生成共享服务、类型化配置以及 HTTP、RPC、命令和任务入口](../../m17/docs/README.md) |
| `hf component add IMPORT_PATH [DIR]`、`hf component remove IMPORT_PATH [DIR]`、`hf component list [DIR]` | 引入、移除或查看已声明的独立 Go 包 |
| `hf explain TARGET [DIR]` | 查询命令、路由或声明对应的构造器、生命周期与源文件。支持 `rpc /greeting/run`、`job greeting` 和 `options services.greeting` 等带引号的目标 |
| `hf make module NAME [DIR]` | 添加服务构造器、HTTP GET 与命令并重新装配。以 catalog 为例，生成 modules/catalog/entry.go，路由为 /catalog，命令为 catalog |
| `hf doctor [DIR]` | 报告框架来自源码、本地替换或哪个模块版本，预检三个运行时环境变量并执行装配检查。不启动应用或连接数据库 |
| `hf generate [DIR]`、`hf check [DIR]` | 生成或比对依赖装配、切面与清单。check 遇到过期文件返回错误 |
| `hf inspect [DIR]` | 输出 JSON 格式的依赖和构造顺序，先检查生成物是否一致 |
| `hf weave [PACKAGE]`、`hf weave-check [PACKAGE]` | 单包方法织入与检查 |
| `hf watch DIR -- COMMAND [ARG...]` | [文件监听与直接子进程重启](../../m6/docs/README.md#开发期重启) |

## 新建和扩展

1. 项目目录必须不存在，直接父目录需要可写。工具在同一父目录内创建临时工作区，完成下载、生成和编译后再将项目移入目标。模块路径采用 Go 导入路径，避免与框架及其 `src` 路径冲突。
2. `hf new` 临时关闭父级工作区，避免写入已有 `go.work`。创建后在父工作区下独立使用时设置 `GOWORK=off`，或自行把新模块加入对应工作区。脚手架不修改全局 Go 设置。
3. 模块名选择以小写英文字母开头、最多 63 个小写字母、数字或下划线的名称。排除 Go 关键字、main、testdata、internal、vendor 和 serve。已有目录会拒绝覆盖。遇到路由或命令冲突时撤回本次新建且内容未发生变化的文件。生成失败后同时检查命令提示与本地差异。
4. `hf make module` 生成的是后续可手工编辑的 Go 代码。修改 `//hyperf:route`、`//hyperf:command`、构造器或监听器后重新执行 `hf generate .`。提交源码与生成文件，在 CI 运行 `hf check .` 和 `go test ./...`。

`doctor` 检查当前工具链可见的模块、环境变量和生成文件，不执行 ConfigProvider 返回值的业务校验或真实外部依赖检查。部署前还需运行应用测试并验证健康检查。
