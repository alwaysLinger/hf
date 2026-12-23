# 给 AI 的最小项目说明示例

适用于本包中的示例，移入真实项目时换为该项目实际路径。此文件为补测后整理的建议，不是原三道题使用的提示。

- 先读 go.mod 与相邻文件。公共包的导入为 `core "g0b.local/common"`。类型在模块根目录。业务入口固定为 `func(context.Context, core.Input) (core.Result, error)`。
- HTTP 及消费复用同一对象的绑定方法。请求实例不得存入长生命周期服务，业务处理保留调用者的取消与超时。消息任务自行管理超时，仅传递必要的关联标识。
- 审计与变更通知在公共业务代码中。未发生变更不发 Changed。调用失败仍要审计。不在 HTTP 层重复发送。
- 手写基线参考 `std/v2/adapter.go`。选用标签时只改 `hyper/v2/adapter.go`，进入该目录执行 `go generate .`，审阅 diff，运行 `go run ../cmd/bindgen -check` 和 `go test -race .`。每次变更说明哪一条断言能防止错接。
- 不自行添加不明依赖。若构建失败，先检查本地包路径和 Go 版本。
