# hgc 使用说明

在 `example.org/hgc` 模块根目录执行。新建包时目标目录必须不存在，路径须位于当前模块内。示例同时创建两种包。

~~~sh
go run ./cmd/hgc new apps/manual manual
go run ./cmd/hgc new apps/kit kit
go run ./cmd/hgc gen apps/kit
go run ./cmd/hgc check apps/kit
go test ./apps/manual ./apps/kit
~~~

两种包共用入口、领域类型和运行时。手写版编辑 `routes.go`，套件版编辑 `routes.txt` 后执行 `gen`。两者都在 `rules.go` 写规则。各包的 `GUIDE.md` 提供同一归档示例，假定记录已进入 ready 状态。引擎创建记录的默认状态为 active。

套件的 `gen` 校验声明，仅在内容变化时替换 `zz_routes.go`。`check` 只读，拒绝不合法的声明或过期产物。规则函数是否存在、签名是否正确由 Go 编译器检查。生成的 `routes_test.go` 将声明和产物同时嵌入测试，在普通 `go test` 中复核，避免只改声明时沿用旧测试结果。单独执行 `go build` 或 `go run` 不会运行测试，构建前应执行 `check` 和 `go test`。

运行脚手架单测可执行 `go test ./scaffold ./cmd/hgc`，无需启动数据库。
