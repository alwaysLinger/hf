# M4-B · JetStream 与 NSQ 驱动

两个包都实现主模块的 `queue.Driver`。应用可按配置选择实现，复用同一个处理函数。M4 的 PHP 协议实验继续保留，新驱动只处理 `queue.Message` 的 JSON 编码。已有 PHP 消息应先验证字段及类型，再决定是否转换。

~~~go
import (
    "context"

    "github.com/huangdijia/hyperf-go/src/queue"
    "github.com/huangdijia/hyperf-go/src/queue/nats"
    "github.com/huangdijia/hyperf-go/src/queue/nsq"
)

func connect(useJetStream bool) (queue.Driver, error) {
    if useJetStream {
        return nats.New(nats.Config{
            URL: "nats://127.0.0.1:4222", Stream: "ORDERS",
            Subject: "orders.created", Durable: "worker",
        })
    }
    return nsq.New(nsq.Config{
        Address: "127.0.0.1:4150", Topic: "orders", Channel: "worker",
    })
}

func run(ctx context.Context, d queue.Driver, handle queue.Handler) error {
    defer d.Close()
    return d.Consume(ctx, handle)
}
~~~

## 消息确认与停机

每个实例允许一个常驻 `Consume`。业务回调在调用它的 goroutine 上串行运行。用 `Publish(ctx, msg)` 发送时，驱动先校验消息，等待代理响应。发送期间超时或断线可能留下不确定结果，重发时保留事件 ID，在业务侧持久去重。

| 动作 | JetStream | NSQ |
| --- | --- | --- |
| 准备 | 预建流和持久 pull 消费者，使用单个精确过滤主题、显式 ACK 并允许重投。构造时校验绑定，关闭时保留消费者 | 直连单台 nsqd，使用持久 topic 和 channel。建议发布前先建立 channel，已有其他订阅时新 channel 无法补收历史消息。首次发布建立生产连接 |
| 发布 | 等待指定流的 PubAck，最多 5 秒。保留业务层以同一 ID 主动重新发布的能力 | 使用异步命令并等待 nsqd 结果。首次建连和握手由客户端超时控制，无法用调用方 context 立即打断 |
| 成功 | 逐条拉取，处理函数返回 nil 后才调用 AckSync，等待上限 2 秒 | `MaxInFlight=1`，禁用自动响应。成功才调用 Finish 发送 FIN，协议不单独回执 FIN |
| 失败 | 解码或处理失败后发送 NAK 并返回错误。若 NAK 也失败，两个错误一起返回 | 解码或处理失败后发送 REQ 并返回错误。`MaxAttempts=0` 避免客户端因次数超限自动 FIN |
| 结束 | 取消上下文后结束拉取并解除本地订阅 | 停止接收，等待消费者 StopChan，释放生产连接前先等待消费循环退出 |

先取消 `Consume` 的 context，让业务回调完成，等待其返回，再调用 `Close`。重复关闭安全。回调成功后即使上下文已经取消，驱动仍尝试确认当前消息。回调返回错误时，本次循环结束，监督进程应按策略退避并重新启动消费。无效报文也会重投，需安排单独的隔离处理。业务重试上限、死信写入和业务事务由上层决定。

处理耗时应小于服务端 AckWait 或 msg-timeout。本轮没有自动续租。JetStream 若配置有限的 MaxDeliver，耗尽后将停止自动重投。NSQ 在网络中断时无法保证最后一条 FIN 或 REQ 已被代理处理。两个实现都需要处理重复投递。

## 复测

在 Linux x86-64、Go 1.26.12 或 1.27.0、可用的 C 编译器、Bash、curl、tar、sha256sum 环境下，从仓库根目录运行。

~~~bash
bash scripts/m4b-nats-nsq.sh
~~~

脚本下载并核对固定版本压缩包和二进制的 SHA-256，也可设置 `M4_BROKER_BIN` 指向已有的同版二进制目录。两个代理均使用临时数据目录和系统分配的回环端口。脚本执行 `go vet` 与 `go test -race -count=1`，结束后回收子进程和临时目录。单独运行普通 Go 单测时，缺少隔离实例的用例会跳过。

实测覆盖无效发布、处理期间未提前确认、拒绝第二个消费循环、处理失败后换实例接管、连续两条消息、空闲取消、重复关闭和关闭后拒绝发布。JetStream 额外检查服务端序号与未确认数量，NSQ 检查通道重排和在途计数。两轮固定单机配置，未演练集群切换、长任务超时、TLS 与外部授权。

[Go 1.26.12 实测](../../plans/m4-b/nats-nsq-go126.txt) · [Go 1.27.0 实测](../../plans/m4-b/nats-nsq-go127.txt)
