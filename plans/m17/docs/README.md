# M17 · 服务生成、组件接口与调用生命周期

同一个业务实现可以从 HTTP、JSON-RPC、命令和队列任务进入。`hf make service` 生成四个适配函数，共用服务接口与类型化配置。容器管理进程级资源，每个入口单独持有本次调用的依赖。

[配置与校验](options.md) · [调用与释放](lifecycle.md) · [Redis Streams](streams.md) · [API 兼容规则](compatibility.md) · [验收与原始记录](../README.md)

## 五分钟生成一个服务

在框架仓库根目录执行。这个示例不需要运行外部服务。

~~~bash
work=$(mktemp -d)
GOWORK=off go build -o "$work/hf" ./src/cmd/hf
export PATH="$work:$PATH"
cd "$work"
hf new --preset minimal demo example.org/demo
cd demo
hf make service greeting
hf make consumer inbox
hf explain 'rpc /greeting/run'
hf explain 'job greeting'
hf explain 'options services.greeting'
hf doctor .
go test -mod=readonly ./...
hf build .
export HF_CFG__SERVICES__GREETING__PREFIX=verified
./dist/app service:greeting 你好
./dist/app consume:inbox "$(./dist/app job:greeting demo-1 你好)"
cat var/jobs/results/greeting/job-demo-1.txt
./dist/app serve 127.0.0.1:19503
~~~

在另一终端调用服务。令牌和鉴权应由应用补充，示例仅监听回环地址。

~~~bash
curl -fsS --json '{"text":"你好"}' http://127.0.0.1:19503/services/greeting
curl -fsS --json '{"jsonrpc":"2.0","method":"/greeting/run","params":{"text":"你好"},"id":"r1"}' http://127.0.0.1:19503/rpc
~~~

| 入口 | 读取结果 | 空白文本的处理 |
| --- | --- | --- |
| `service:greeting` | 标准输出 `command:verified:你好` | 返回 `ErrInvalid`，命令退出码非零 |
| `POST /services/greeting` | `value` 为 `http:verified:你好` | HTTP 422 |
| `POST /rpc` 的 `/greeting/run` | `result.value` 为 `rpc:verified:你好` | JSON-RPC -32602 |
| `job:greeting` 编码后交给消费者 | 结果文件为 `job:verified:你好` | 处理器返回带 `queue.ErrPermanent` 的错误，由消费策略决定后续处理 |

这里保留了入口名来展示上下文隔离。实际项目可直接替换 [Service.Execute](../../../src/cmd/hf/service.go.tmpl) 的内容。默认示例把文本写入本地文件，仅适用于演示。不要在命令行消息中放机密。

## 编写组件时的约定

| 需求 | 推荐接口 | 行为 |
| --- | --- | --- |
| 声明默认值 | `func ConfigProvider() map[string]any` | 使用组件独有的命名空间。项目启用 profile 后才会读取文件与环境覆盖 |
| 注入配置 | `//hyperf:options services.greeting` 标注在导出结构体上 | 自动提供 `*Options`，验证配置后才构造依赖它的服务 |
| 创建共享实例 | `NewX(...deps) *X` 或 `(*X, error)` | 约定名自动发现，也可用 `//hyperf:provide` |
| 管理资源 | `(*X, func() error, error)` | 新运行时生成 `di.ProvideResource`，启动失败与正常退出均按获取的逆序释放 |
| 让接口指向实现 | `//hyperf:bind Processor` | 服务和接口共享一个实例，生成时验证实现与歧义 |
| 保存本次调用的数据 | `//hyperf:provide scoped`，首参 `context.Context` | 四种入口均可直接请求该具体类型，禁止启动阶段捕获短生命周期实例 |
| 区分错误 | 组件哨兵、`errors.Is`、`errors.As` | 保留内部分类，入口将业务错误转换为协议错误。配置诊断只含声明路径和固定原因 |

手写装配也可以调用 [config.Decode](../../../src/config/options.go)、[di.ProvideResource](../../../src/di/resource.go) 和 [invocation.Run](../../../src/invocation/invocation.go)。原有构造器和注册 API 仍可用。资源构造器在失败时也应返回已取得资源的释放函数。容器不接管返回前已经泄漏的资源。通过 `di.Make` 新建带释放函数的对象时，工厂会立即释放该对象并返回 `di.ErrResourceScope`。

### RPC 和 Job 声明

~~~go
//hyperf:rpc /greeting/run
func RPC(ctx context.Context, in Input, p Processor, call *Call) (Output, error) {
    return p.Execute(ctx, call, in)
}

//hyperf:job greeting
func Job(ctx context.Context, id string, in Input, p Processor, call *Call) error {
    _, err := p.Execute(ctx, call, in)
    return err
}
~~~

这是签名示意。输入与 RPC 输出使用导出的具名结构体。RPC 字段需要显式 JSON 名称并符合现有类型约束。生成器检查参数顺序、依赖、静态重名和可见性，服务启动注册时再校验 JSON 合约和手写注册冲突。`hf check` 和 `hf doctor` 不执行用户的配置提供者、`Validate` 或启动钩子。发布前应在目标环境运行启动测试。

### 共享传输和外部包

- `hf make service` 优先使用应用提供的 `*rpc.Server` 和 `*queue.Registry`。缺少时分别创建 `modules/hfrpc` 和 `modules/hfjobs`。默认 RPC 服务带有 `POST /rpc`，对外部署前应核对路由暴露范围。若第二个目录已被占用，命令撤销本次新增文件并保留用户内容。
- 独立组件保留 `ConfigProvider` 和导出声明。先在应用中选好依赖版本并提供传输，再用 `hf component add IMPORT_PATH` 启用。`hf component remove` 只删除 CLI 管理的注册文件，保留依赖版本、共享传输和其他组件。完整演练见[独立应用测试](../../../scripts/m17-demo.sh)。
- 用 `hf new --with queue` 或 `hf new --preset service` 可让生成的任务通过 `jobs:publish` 和 `jobs:work` 接入 Redis Streams。`worker` 继续处理 M16 字符串任务，两个进程消费不同的流。未配置死信存储时，未知任务会保留在待确认列表，恢复步骤见[任务指南](streams.md)。

## 升级与边界

旧离线应用可以继续使用原有 `framework/` 与生成结果。新声明需要包含 M17 能力的运行时，单独替换 CLI 不会自动修改旧运行时。升级框架后重新运行 `hf generate .`，检查变更，再运行测试。现有项目需要从模板迁入新的 Redis 命令，或自行连接 `queue.Worker`。已有显式注册和新声明不应为同一处理器注册两次。

本轮以 M16 静态 API 和真实旧应用为兼容基线。迁移沿用 [Hyperf 文档](https://hyperf.wiki/3.1/)、[ConfigProvider](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/component-guide/configprovider.md)、[依赖注入](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/di.md) 与[生命周期](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/lifecycle.md)中的职责划分。Go 实现采用显式上下文和编译前装配，不执行 PHP 注解、配置脚本或自动全包扫描。
