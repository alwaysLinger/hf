# AOP 可变参数、泛型与第三方包

开发起点为本地 `7357e902725c60623302f331572db853fcec63f7` 上尚未提交的 [AOP 可靠性改动](reliability.md)。保留现有 API，继续使用 Go 类型检查、编译器和现有命令。不织入标准库或 Go 工具链源码。

单个实例与多次委托的后续实现见[精确泛型绑定与重复委托](instances.md)。

## P0

- [x] 可变参数目标公开签名保留 `...T`，切面按 `[]T` 读写。覆盖 nil、非 nil 空切片、共享数组、替换、接口和方法值。Around 通过 Point 委托，业务参数按目标原签名传递。
- [x] 在隔离消费模块验证固定版本 go-redis、GORM 和 gRPC。对照普通 Go 和 hf 构建，检查结果、实际命中及错误传播，区分真实网络和进程内替身。

## P1

- [x] 为已校验的版本模块复用稳定源码副本。切面及 overlay 逐次创建，验证并发、损坏回退、同版本复用和绑定修改失效。
- [x] 泛型函数与接收者按声明织入，保留类型参数、关联约束和方法集。按实例的绑定不可静默扩大范围。
- [x] 泛型切面按目标类型参数顺序静态实例化，校验约束、输入和结果，不增加动态反射。生成、预览及实际编译保持一致。

## 本地验收

在 darwin/arm64 上分别使用 Go 1.26.2 和 1.27.0。单模块命令设置 `GOWORK=off GOTOOLCHAIN=local`。竞态检查和分配测量分开运行。

| 命令 | 两个版本各自的结果 |
| --- | --- |
| `go test -race -count=1 ./src/aop ./src/internal/aop ./src/aspect ./src/weaving` | 70 个顶层测试通过，无跳过 |
| `go test -race -count=1 ./src/internal/skills` | 通过，包含本地回环服务的在线与离线用例 |
| `bash scripts/check-aop-clients.sh` | 普通 Go 与 hf 织入各 3 项通过，均开启竞态检测，模块校验通过 |
| `python3 scripts/bench-aop.py --check-allocs` | 原 12 项含直接调用基线，新增 7 项，均为 0 B/op、0 allocs/op |

Go 1.27.0 另跑 `go test -race -count=1 -timeout=15m ./src/cmd/hf -run 'Test.*AOP'`，10 个顶层测试通过。主应用生成与检查得到 43 项声明和 10 个构造器，公开 API 快照 1500 项无变化。用 `hf new` 创建独立应用复测[泛型变参示例](../../docs/core/aop.md#可变参数与泛型)，核对 explain、preview、sync、普通 Go 和织入后的测试结果。两名独立 Go 审核者分别复审生成与类型检查、缓存与调用路径，最终均无阻塞项。以上为本地专项检查，未运行全仓 CI。

### 分配边界

[扩展基准](../../src/fixtures/aopbench/testdata/targets_test.go)单列了 `ResliceLiteral`。调用 `window(1, 2)` 时，Point 切面读出 `xs`，再以 `aop.SetArg(p, "xs", xs[1:])` 写回同一底层数组的子切片。临时数组逃逸，两个版本均为 16 B/op、1 alloc/op。两种等效操作在本例均为零分配。

- 切面仅需修改参数时，使用强类型 Before，函数为 `func shift(xs *[]int) { *xs = (*xs)[1:] }`。
- 需要 Point 时，在循环外准备切片，以 `window(buf...)` 传入并写回子切片。

[Reader 业务基准](benchmark.md)包含日志、拼接等操作。两个版本的成功与拒绝路径分别为 72 B/op 和 80 B/op，均为 5 allocs/op。以上三项独立报告，未计入 19 项零分配结果。

### 第三方包与构建复用

[测试模块](../../src/fixtures/aopclients/testdata/go.mod)独立于主模块，需要启用 cgo 和可用的 C 编译器。对照组检查没有切面调用，织入组检查调用顺序，两组都验证业务结果。服务端和数据库均在进程内运行，未连接外部服务。

| 真实依赖 | 验证范围 |
| --- | --- |
| go-redis v9.17.3 | miniredis，验证流水线、Get、MGet 和缺失键的 redis.Nil |
| GORM v1.31.1 | 内存 SQLite，验证 Exec、事务回滚、Where 和 Find |
| gRPC v1.79.3 | bufconn 健康服务，验证一元调用、响应大小限制和 Watch 流取消 |

在独立用户缓存下连续运行三次 `hf go build -x -mod=readonly`，逐次运行产物确认切面生效。按 go-redis、GORM、gRPC 的顺序，三个目标包首次各编译一次，原样重建均未重新编译，仅增加 GORM 绑定后只有 GORM 重新编译。`go mod verify` 通过。命中缓存仍需校验源码，缓存目录 `hf/aop/v1` 需手动清理，构建信息可能包含本地替换路径。

## 编译器重构复测

本次在 darwin/arm64 使用 Go 1.26.12 和 1.27.0 重新运行上面的核心竞态测试、分配基准和 `go mod tidy -diff`。两个版本各通过 72 个顶层测试，无跳过。19 项零分配用例和三项单列结果均保持原有分配数。测试期间有并行构建，未比较耗时。

- [参数初始化顺序](../../src/internal/aop/binding_regression_test.go)覆盖同一组变量中的多个提供函数。将切面形参顺序反过来，修复前得到 `acbd`，修复后得到 `abcd`。链式调用共享起始位置，排序使用各自的左括号位置。
- [签名与泛型](../../src/internal/aop/targets_test.go)覆盖切面读取和替换上下文、把 Point 当作业务参数、同一文件的多个方法共享约束导入。在新建应用中另测空白导入、点导入、无导入和别名遮蔽。
- `golang.org/x/tools/go/ast/astutil` 仅由编译器引入。Go 1.27.0 通过 `bash scripts/m7-release.sh` 的本地代理安装与独立应用检查。核对应用的 `go list -deps ./...`，没有引入 x/tools。

## 使用限制

泛型按声明织入，涵盖该声明的所有类型实参。不支持单独选择 `First[int]`。使用具名类型参数，生成代码所需名称发生遮蔽时会给出诊断。泛型切面用指令引用，变参目标在切面中使用切片或切片指针，切面本身使用固定参数签名。详见[开发手册](../../docs/core/aop.md#可变参数与泛型)。
