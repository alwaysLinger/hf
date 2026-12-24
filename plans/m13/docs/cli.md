# 用 hf 生成 JSON-RPC 服务和客户端

适用于 M13 的 `hf` 和主模块，或用本次构建生成的离线项目。旧离线项目需要先[升级运行时](../../m7/docs/release.md)，否则本地副本可能缺少 `rpc.Register` 和 `rpc.Invoke`。在仓库根目录构建后进入独立应用。

~~~bash
export GOWORK=off
work=$(mktemp -d)
go build -o "$work/hf" ./src/cmd/hf
cd "$work"
./hf new services example.org/services
cd services
../hf make rpc billing
../hf make rpc inventory
../hf check .
go build -o shop .
./shop serve 127.0.0.1:19503
~~~

在另一个终端进入同一个 `services` 目录。客户端接收包含路径的完整地址和一段文本，成功时输出结果对象。

~~~bash
./shop rpc:billing http://127.0.0.1:19503/rpc '深圳 42'
# {"service":"billing","text":"深圳 42"}
./shop rpc:inventory http://127.0.0.1:19503/rpc 'SKU-001'
# {"service":"inventory","text":"SKU-001"}
curl -sS http://127.0.0.1:19503/rpc \
  -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":"req-1","method":"/billing/echo","params":["深圳 42"]}'
~~~

## 生成的代码

| 位置 | 用途 |
| --- | --- |
| [modules/rpc_billing/entry.go](../../../src/cmd/hf/rpc.go.tmpl) | 定义 `Request`、`Result` 和 `Method`，启动时把 `Echo` 注册到 `*rpc.Server`。应用代码可直接调用 `Call(ctx, client, input)` |
| [modules/hfrpc/entry.go](../../../src/cmd/hf/rpcserver.go.tmpl) | 提供共享的 `*rpc.Server` 并挂载 `POST /rpc`。新增服务复用同一路由 |
| `wired/` | 每次生成后更新容器装配和清单。改动指令后运行 `hf generate .` |

`hf make rpc NAME [DIR]` 沿用模块名校验。已有 `*rpc.Server` 构造器时，生成器只注册方法，由应用自行暴露服务。若生成默认服务器时已有同名目录或 `POST /rpc` 路由，或命令名冲突，生成器会报错并回退本次创建且内容未变的文件。手工注册的 RPC 方法名冲突在应用启动时检测。

## 调用约定

- 方法名为 `/NAME/echo`。请求参数可用 `{"text":"深圳"}` 或 `["深圳"]`。文本不得全为空白，最长 4,096 字节。参数名大小写错误、空值和额外字段会触发 `-32602`，未知方法返回 `-32601`。客户端命令失败时返回非零退出码。
- 默认端点只接收 `application/json`。语法错误由 Web 入口返回 HTTP 400，超出 Web 或 RPC 的请求上限时返回 413，媒体类型不匹配时返回 415。RPC 业务错误通过 HTTP 200 中的 `error` 字段返回。
- 示例客户端和服务器均设置 2 秒超时。命令行客户端只使用指定的单个节点，默认尝试一次。应用可将已配置服务发现、调用预算及重试策略的 `*rpc.Client` 传给 `Call`。模板中的回显操作标记为幂等，改为写操作前需重新确认重试语义。
- 示例供本机调用。默认 RPC 路由没有鉴权，`hf make api` 中的认证只保护对应的路由组。对外部署前应在网关或应用内加入身份校验和授权。客户端节点地址应来自可信配置。

在仓库根目录执行 `bash scripts/m13-demo.sh`，会新建应用、生成两个服务并混用 Web 与任务模块，随后在关闭模块代理、使用空模块缓存的条件下移动项目并编译。验证脚本只从部署目录启动生成的二进制，在回环地址随机端口检查实际请求、错误映射和进程关闭。
