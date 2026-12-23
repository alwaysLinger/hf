# 用生成方法织入多个切面

[示例](../../../src/archive/m3/weaving/example/target.go) 的业务代码只需声明一次目标。调用者使用公开的 `Step`，内部的 `Outer` 也调用 `t.Step(ctx, c)`。普通构造和容器构造共用同一份 [生成源码](../../../src/archive/m3/weaving/example/zz_hyperf_weave.gen.go)。

~~~go
//hyperf:weave Step audit:10 policy:100
func (t *Target) step(_ context.Context, c *Call) (string, error) {
    c.Mark("body")
    if c.Failure != nil {
        return "", c.Failure
    }
    return "ok", nil
}
~~~

## 如何生成和检查

在本模块根目录运行。要求所选的 Go 工具链能编译目标包的所有依赖，含 `example.org/hyperf-go/aspect`。

~~~bash
go run ./cmd/hf weave ./weaving/example
go run ./cmd/hf weave-check ./weaving/example
go test -race ./weaving/...
~~~

`weave` 只更新包内的 `zz_hyperf_weave.gen.go`。同名文件缺少本生成器的首行标识、是符号链接或非常规文件时，它会拒绝写入。类型检查通过后才用同目录临时文件替换旧版本。内容一致时不重写。校验模式 `weave-check` 不修改源码，文件缺失或内容过期时返回失败。调用 Go API 时分别使用 `weaving.Generate(dir, false)` 和 `weaving.Generate(dir, true)`。

项目的 `hf generate`、`hf check` 会处理 `modules/...` 下的声明。把检查步骤放入 CI。单独的 `go build` 不会运行这项检查，包内绕过切面的代码仍可能通过 Go 编译。

## 声明和执行顺序

- 指令必须紧贴未导出的实例方法，指定一个导出名和至少一个 `切面名:整数优先级`。每个目标只接受一条指令。支持非泛型值接收者和指针接收者，签名为 `(context.Context, In) (Out, error)`。多个参数或结果可用结构体组合。
- 切面是同包顶层函数或变量，类型需能赋给 `aspect.Around[In, Out]`。该切面接收导出方法名和下一层函数。优先级从高到低进入，退出时反向展开。同优先级保持指令中的先后次序。PHP 的同优先级行为依据 `src/stdlib/src/SplPriorityQueue.php` 的入队次序，PHP 扫描顺序需另行确定。本次双端代理实测使用两个不同优先级。
- 每次调用都会执行 `aspect.Bind("Step", target.step, policy, audit)`，组合成功后才进入链。绑定错误返回输出类型的零值和绑定错误。样例的两个切面都原样传回业务错误，各自用 `defer` 清理。切面也可有意短路或改写结果。调用轨迹保存在本次的 `Call` 中，共享对象不保存请求状态。每次调用的绑定开销尚未做基准测量。
- [生成器](../../../src/archive/m3/weaving/generate.go) 用 `go list` 选择当前构建的非测试 Go 文件，再用 `go/parser` 和 `go/ast` 收集声明。[类型检查](../../../src/archive/m3/weaving/check.go) 先解析签名，又将生成方法纳入完整包检查。接收者、切面不存在，签名不合，导出名冲突、切面重复或没有目标时均失败。不同接收者可以拥有同名公开方法。
- 校验通过类型信息区分无关的同名方法。它会拒绝直接使用原方法、保存方法值、方法表达式和经嵌入提升的原方法。对于包含相同私有方法且目标可实现的接口，校验保守地拒绝通过该接口选择私有方法，不推断实际动态值。

当前边界为单个普通 Go 包，不支持 cgo 目标、泛型接收者、可变参数、PHP 运行时类替换或自动转换 panic。扫描范围不含 `_test.go`、未激活的构建标签文件和其他包。生成文件没有构建约束，带平台差异的包应分别检查各个构建配置，并让公开方法的声明在这些配置中保持一致。

## 双端验证

从模块根目录运行。PHP 需要安装 Hyperf 3.2.9 的 Composer 项目和支持 Swoole、proc_open 的 CLI。以下环境变量沿用项目的 PHP 运行目录。

~~~bash
"$HYPERF_PHP_HOME/bin/php" -d swoole.use_shortname=Off weaving/probe.php "$HYPERF_PHP_HOME/root/vendor/autoload.php"
go run ./weaving/cmd/probe
~~~

[PHP 入口](../../../src/archive/m3/weaving/probe.php) 在临时项目内启动独立进程。[worker](../../../src/archive/m3/weaving/fixture/worker.php) 在加载目标前初始化真实 Hyperf ClassLoader，检查实际代理路径、自调用、切面元数据与 `AspectManager` 缓存顺序。[Go 探针](../../../src/archive/m3/weaving/cmd/probe/main.go) 使用已生成的公开方法。两端输出有序 JSON，两个构造方式 × 四条调用路径 × 成功或抛错，共 16 项。

| 路径 | 调用方式 | 进入切面前的记录 |
| --- | --- | --- |
| direct | 直接调用公开方法 | 无 |
| self | 同一接收者的 Outer 调用 Step | outer |
| external | Go 独立包经接口调用，PHP 在另一命名空间调用 | external |
| job | CLI 中将绑定方法放入本地队列再取出执行 | job |

所有路径都不依赖 HTTP。队列只检验非 HTTP 方法值调用，不涉及持久化、重试或跨进程投递。直接调用失败时，两端都观察到下列顺序。结果为 null，异常身份为 `same_exception`，PHP 使用对象全等，Go 比较收到的 error 与传入的同一错误实例。

~~~text
policy.before:Step
audit.before:Step
body
audit.catch:abort
audit.finally
policy.catch:abort
policy.finally
~~~

[生成器测试](../../../src/archive/m3/weaving/generate_test.go) 另建临时消费模块，检查生成、过期检测、同优先级、签名错误、同名文件保护和绕过调用。[探针测试](../../../src/archive/m3/weaving/cmd/probe/main_test.go) 独立断言四条路径和共享接收者的并发调用。通过 Go overlay 将 `Outer` 的调用改为 `t.step(ctx, c)`，仅四条 `self` 结果产生差异。常规源码中的同样改动也会被 `weave-check` 拒绝。
