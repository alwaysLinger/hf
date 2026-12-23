# Hyperf Go · G0-E 最小可运行原型

这是一份本地研究用 Go 模块。使用标准库实现，不监听端口。推荐 Linux amd64 和 Go 1.27.0，竞态检测需 CGO 与 C 编译器。模块名仅用于本地实验。

~~~bash
export GOWORK=off GOPROXY=off GOTOOLCHAIN=local
export GOFLAGS=-buildvcs=false
go run ./cmd/hfgen -check
go test -count=1 ./...
go run ./cmd/demo
go vet ./...
go test -race -count=1 ./...
~~~

演示在内存里提交一条咨询，再由消费函数用同一 ID 调用。首次应看到 HTTP 200、changed 为 true 和 index、notify。第二次 Changed 为 false，仍审计但没有重复的 index、notify。最后依次关闭 store 和 journal。

## 从哪里开始

- [manual.go](../../../src/archive/assessment/G0E/core/manual.go) 显式构建依赖。[resources.go](../../../src/archive/assessment/G0E/core/resources.go) 与 [policies.go](../../../src/archive/assessment/G0E/core/policies.go) 声明组件。[zz_wire.go](../../../src/archive/assessment/G0E/core/zz_wire.go) 是 [hfgen](../../../src/archive/assessment/G0E/core/cmd/hfgen/main.go) 的普通 Go 输出。两个入口返回相同的 App 和清理函数，成功时由调用方清理。启动失败时只回收已成功构造的资源。当前手写版本假设成功的资源都有非空清理函数。
- [model.go](../../../src/archive/assessment/G0E/core/model.go) 给出业务行为和内存去重。[contract](../../../src/archive/assessment/G0E/core/contract/contract.go) 定义 19 项契约，由 [标准库测试](../../../src/archive/assessment/G0E/core/contract_std_test.go) 分别运行。listener_failure 固定复现漏通知，不能将其通过解释为已修复。
- [aspect_test.go](../../../src/archive/assessment/G0E/core/aspect_test.go) 对比内部直调、对象外围包装和显式注入。[lifetime_test.go](../../../src/archive/assessment/G0E/core/lifetime_test.go) 对比启动失败、并发关闭及绕过校验。[生成器测试](../../../src/archive/assessment/G0E/core/cmd/hfgen/main_test.go) 覆盖只读检查、重复生成、拒绝覆盖手写文件和声明错误。

## 改一处规则试试

在副本中把 Notify 的 `//hf:listener 30` 改为 `//hf:listener 5`。先运行 `go test -count=1 .`，旧文件会保留旧顺序。运行 `go run ./cmd/hfgen -check` 应失败。再运行 `go generate .` 后重测，生成版会先通知，业务断言将失败。将数字恢复为 30 并重新生成后，两种方式均通过。CI 应先只读校验生成文件，再做行为测试。开发时显式生成，不手改 zz_wire.go。

## 使用限制

固定包 core、根输入 *Env、输出 *App。只识别当前目录符合默认构建条件的文件和顶层声明。每个 provider 的类型名唯一。工厂可返回 T、(T,error) 或 (T,func(),error)。监听器与包装器各自按数字从小到大，包装器的最小值在最外层，同组不允许同号。内置集合仅有 []Listener 和 []Middleware。按语法文本匹配会误拒合法别名。未支持跨包发现、自定义构建标签、接口自动匹配或动态织入。当前服务只有内存状态、同步回调和测试用故障开关，不能承担生产消息投递。

完整资料包另含五种宿主、PHP 对照、两个外部服务、Wire/Fx、进程重启、组件拆装与 AI 首稿实验。
