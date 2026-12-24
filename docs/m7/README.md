# M7 · 从框架组件到独立应用

[验收结果](../../plans/m7/README.md) · [108 组件索引](../../plans/m7/Hyperf_Go_M7_108组件迁移进度.csv) · [CLI 与安装](cli.md) · [发行演练](release.md)

这轮以开发者能从空目录生成应用、扩展业务并独立部署为验收目标。所有运行时代码仍在一个主模块，原有包和 import 路径保留，应用通过 `wired.Build()` 装配。开发工具继续使用 `hf`。`v0.1.0-alpha` 是演练目标，没有在这轮创建公共标签。

## 五分钟起步

准备 Go 1.26.12 或 Go 1.27.0，在仓库根目录执行。构建工具首次需要下载依赖，默认生成的示例本身可脱网运行。

~~~bash
work=$(mktemp -d)
GOWORK=off go build -o "$work/hf" ./src/cmd/hf
export PATH="$work:$PATH" GOWORK=off
cd "$work"
hf new storefront example.org/storefront
cd storefront
hf make module catalog
hf doctor
go test ./...
go build -o storefront .
./storefront catalog
./storefront serve 127.0.0.1:19503
~~~

在另一终端中创建一张订单并查询收据。第一次提交返回 201，相同 ID 和金额再次提交返回 200，重复 ID 搭配不同金额返回 409。

~~~bash
curl -i -X POST http://127.0.0.1:19503/orders -H 'Content-Type: application/json' \
  --data '{"id":"42","amount":"12.34"}'
curl -fsS http://127.0.0.1:19503/orders/42/receipt
curl -fsS http://127.0.0.1:19503/catalog
~~~

按 Ctrl+C 停止服务，在同一目录执行 `./storefront receipt 42`。本地文件保留已完成订单，示例只支持单写入进程。部署前请查看[订单示例](demo.md)中的数据目录、并发边界和失败条件。

## 选择接入方式

| 需求 | 接入点 | 注意事项 |
| --- | --- | --- |
| 离线启动新项目 | [hf new](cli.md) | 内嵌一套只依赖标准库的运行时子集，项目可整体移动 |
| 独立升级框架、按需添加扩展 | [固定模块版本](release.md) | 使用可解析的版本与 go.sum，去除同名本地替换。演练使用文件代理 |
| 迁移已有服务 | [配置与生命周期](runtime.md) | 将资源交给容器，启动和退出放入同一应用的 Hook，后台任务需自行响应取消 |
| 验证真实数据库、缓存及消息 | [主仓库 shop](../m6/README.md) | 使用隔离 MySQL 与 Redis，订单格式和脚手架不同 |
| 调查性能与故障 | [稳定性和基准](performance.md) | 查看受控负载下的分配、排空和失败恢复，不据此宣称生产吞吐量 |

## 包的使用边界

- `src/kernel`、`config`、`provider`、`di`、`application` 共同承担应用启动和资源所有权。`web`、`contextx`、`event`、`pipeline` 与 `aspect` 提供请求和扩展机制。组件间按能力依赖，保留 Go 包名和类型导入，避免一次导入全部后端。
- `src/cmd/hf` 为工具入口，`src/internal` 为实现细节与验收命令。`src/templates` 维护生成项目。`src/modules/checkout`、`src/cmd/shop` 和 `src/wired` 仅服务于主仓库示例。`src/archive` 与 `src/labs` 留作复测。
- [API 清单](../../plans/m7/api.txt) 对 49 个包记录 754 行导出声明与字段。Linux amd64、关闭 CGO，基于默认构建标签读取编译器导出类型。复查 M7 快照时使用 `go run ./src/internal/apicheck -check plans/m7/api.txt`。主线验证已切换到 [M8 基线](../../plans/m8/api.txt)。需要查看差异时将无 `-check` 的结果另存后比较，确认后再更新基线。
- [相对 M6 的变化](../../plans/m7/api-additions.txt) 有 18 行新增。没有删掉已记录的公开声明。清单不覆盖未导出布局、隐式提升方法、行为或 ABI。`kernel.App` 新增状态字段，外部代码请通过 `kernel.Build` 或 `wired.Build` 创建并以指针传递，避免按位置构造和复制已使用的实例。旧项目如果自行注册同名内置类型，需要去除重复注册。
- [依赖与许可文件清单](dependencies.md) 独立核对主模块与 hf 的实际依赖。现有上游许可保留。项目新增源码、生成模板的许可选择仍需维护者明确。
