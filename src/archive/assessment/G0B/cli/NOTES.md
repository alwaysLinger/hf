# go-zero 官方 CLI 增量生成实验

本实验单列生成行为，不计入 G0-B 等价实现。骨架覆盖两个 HTTP 路由，但未接入业务服务、消费入口或错误映射。未测运行时功能，不能用生成行数推算节省的工时。

## 结果

手写 .api 从 13 行增至 15 行。生成的 .go 从 7 个文件 111 行增至 9 个文件 162 行。其中 Retry handler 新增 24 行，Retry logic 新增 22 行，路由表新增 5 行，均无删除。手改的 SubmitLogic 完整保留。v1、原样 v2 和手改版 v2 各重复一次，项目文件内容均未改变。这个结果只覆盖新增路由，未测试改名或删除接口。

## 复跑

在本目录执行 `python3 check.py > /tmp/goctl-check.json`。需要 Python 3.9+、Go 1.25+ 及首次下载 Go 模块的网络环境。默认用 `go install github.com/zeromicro/go-zero/tools/goctl@v1.11.0` 安装到临时目录。可指定 `GOCTL` 为已安装的绝对路径，脚本会核对模块版本。与本次 `result.json` 比较时，工具链版本可能不同。

本次本地编译在 ddl-parser 依赖处被系统终止，实际使用 [官方 Linux amd64 发行包](https://github.com/zeromicro/go-zero/releases/download/tools/goctl/v1.11.0/goctl-v1.11.0-linux-amd64.tar.gz)。下载后已与 [GitHub 发布记录](https://github.com/zeromicro/go-zero/releases/tag/tools/goctl/v1.11.0) 的 SHA-256 核对，归档摘要为 `0f0ae444c64278b72d22604c0b7a14ecf73ef95c923a20f7641b789814eb6ace`。如要复现该路径，解压后运行 `GOCTL=/绝对路径/goctl python3 check.py`。发行包标记为 1.11.0，构建元数据里的伪版本与该标签均指向提交 `3628771af631`。

脚本以独立 HOME、临时目录和预置 go.mod 运行 `goctl api go --api leads.api --dir . --style gozero`。v1 生成后复制出两份。第一份直接增量生成 v2，用于计算行数。第二份先将 SubmitLogic 方法内的裸 return 替换为 `return &types.Result{ID: req.ID}, nil`，再增量生成 v2。核对改动文件的全部字节，并要求其余文件与第一份一致。每个阶段在同一目录重跑并核对全部项目文件路径和内容，忽略时间戳。路由校验读取生成的注册表。

按文件统计非空、非纯注释物理行，含独立括号。手写部分仅统计生成前的 .api，生成部分仅统计原样 .go，均排除空白和纯 // 注释，遇到块注释则中止。增删按相对路径逐文件用 Python difflib 匹配过滤后的行。工具自动格式化的 .api 副本、YAML 及 go.mod 只参与文件校验。

[官方生成器源码](https://github.com/zeromicro/go-zero/blob/tools/goctl/v1.11.0/tools/goctl/api/gogen/gen.go)
