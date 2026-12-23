# M5 配置中心与节点变更

[公共包](../../src/configcenter) · [订单接入](../../src/modules/checkout/rpc.go) · [Go 1.26.12 实测](../../plans/m5/config-go126.txt) · [Go 1.27.0 实测](../../plans/m5/config-go127.txt) · [Hyperf 3.1 在线说明](https://hyperf.wiki/3.1/#/zh-cn/config-center)

## 接入方式

一个 `Center` 管理一个配置源。`Refresh` 按顺序拉取、校验并调用应用回调。首次成功或版本改变时调用回调，回调成功后才更新 `Current`。重复版本且字节一致时跳过，同版本不同内容会返回 `ErrConflict`。版本是来源提供的不透明标识，允许回滚到历史发布。`Current` 返回独立副本，原始数据和回调中的修改不会污染已接受快照。

`Run` 立即尝试首次拉取，以后每轮结束再等待指定间隔。读取失败、回调拒绝或配置删除后，进程继续保存上次成功值。应用可通过 `onError` 决定告警或停服。`Refresh` 和轮询周期共用同一条串行更新路径。回调必须先完整检查，再一次性替换自己的状态，并遵守取消信号。回调不能递归调用同一个中心的 `Refresh` 或 `Run`。进程重启需重新加载。

~~~go
package example

import (
    "context"
    "encoding/json"
    "time"

    "github.com/huangdijia/hyperf-go/src/configcenter"
    "github.com/huangdijia/hyperf-go/src/discovery"
)

func Follow(ctx context.Context, endpoint string, pool *discovery.Pool, report func(error)) error {
    source := configcenter.Etcd{URL: endpoint, Key: "/hyperf/orders/nodes"}
    center, err := configcenter.New(source, func(_ context.Context, next configcenter.Snapshot) error {
        var nodes []discovery.Node
        if json.Unmarshal(next.Data, &nodes) != nil || nodes == nil {
            return configcenter.ErrInvalid
        }
        return pool.Replace(nodes)
    })
    if err != nil {
        return err
    }
    return center.Run(ctx, 5*time.Second, report)
}
~~~

订单应用可用 `HF_RPC_ETCD` 指向网关，键为 `/hyperf/orders/nodes`，示例值为 `[{"url":"http://127.0.0.1:19503","weight":1}]`。应用在单次请求的超时预算内刷新，失败时返回错误。调用方如果采用后台轮询，可以继续读取旧快照，但应自行控制最大可接受过期时间。显式发布 `[]` 可排空节点池。不要依靠删除键来表示排空。

## 后端和实测范围

| 组件 | 验证方式及结果 | 剩余边界 |
| --- | --- | --- |
| config-center | 24 个并发刷新请求只应用一次同版本配置，覆盖回调拒绝、恢复、回滚、取消和重复启动 | 进程内发布，无跨进程广播或掉电缓存 |
| etcd | etcd 3.5.21 单节点 v3 JSON 网关实测申请租约、附租约写入、按键读取、二进制前缀读取和撤销。撤销后范围从 2 条变为 0 条 | 未做流式续租、事务比较交换及集群故障转移 |
| config-etcd | 使用 `mod_revision`。真实数据更新到 `discovery.Pool`，非法混合版本保留原节点，合法更新切换节点，空数组排空 | 定期拉取或请求时刷新，未实现原生 Watch 流。前缀最多 1000 项，拒绝截断结果 |
| config-apollo | Apollo Config Service 2.4.0 配合 H2 内存库，读取 200，带已接受 `releaseKey` 再读 304，通知 ID 从 -1 到 1。HTTP 夹具另测 503、错误版本重试和忽略无关命名空间 | `Apollo.Wait` 每次执行一次长轮询。成功刷新后再推进游标。未验证生产 MySQL、多节点或签名鉴权 |
| config-nacos | Nacos 1.4.7 单机 HTTP v1 两次配置发布各应用一次，重复读取不触发回调 | `DataID`、`Group` 与可选 `Tenant`。按原始内容计算版本，解码交给应用。未接入 Nacos 2.x gRPC 监听 |
| config-zookeeper | ZooKeeper 3.8.4 真实单机创建、修改，借助官方 Java CLI 读取两版 `mZxid`，重复读取不触发回调 | 公共包通过 `ZooKeeper.Get` 注入会话客户端，需一次读取取得数据和标识。CLI 仅用于单行 JSON 测试。原生协议、会话重连和一次性 Watch 由应用适配 |

[固定版 Hyperf 的 KV 类](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/config-etcd/src/KV.php) 把 `modRevision` 取自 `create_revision`。[PHP 对照脚本](../../scripts/m5-config-php.php) 将真实 etcd 更新后的同一行交给该类，确认创建和修改修订号已经不同，PHP 对象仍报告创建修订号。此观察只针对该值对象。Go 直接读取 `mod_revision`，避免更新计数沿用创建版本。

HTTP 来源借用应用传入的 `http.Client`，拒绝重定向，响应体限制 4 MiB。普通请求上限 10 秒，Apollo 通知请求上限 65 秒，更短的调用方超时优先。鉴权、TLS 和连接回收由调用方配置的传输层负责。真实实验均使用本机回环地址，不涉及生产凭据。

## 复跑

在仓库根目录使用 Linux amd64、Go 1.26.12 或 1.27.0、C 编译器、Python 3.10+、Java 21、curl、tar 和 unzip。脚本按校验值下载程序，在临时目录和动态回环端口运行。ZooKeeper 使用 Kafka 3.9.1 发行包中的 jar。Apollo 使用官方 H2 建表脚本，移除与 MySQL 兼容模式内置函数重名的 `UNIX_TIMESTAMP` 别名，再写入一份合成配置。无需已有数据库。

~~~bash
GOWORK=off go test -race -count=1 ./src/configcenter
bash scripts/m5-config.sh --zookeeper
bash scripts/m5-config-apollo.sh
bash scripts/m5-discovery-nacos.sh go test -race -count=1 -v ./src/configcenter -run '^TestLiveNacos$'
~~~

若已安装[隔离 PHP 运行时](../../src/php/setup.sh)，在运行 `m5-config.sh` 前把 `HYPERF_PHP_HOME` 设为该运行时的绝对路径，以启用 PHP 对照。省略 `--zookeeper` 可只运行 etcd 和离线测试。复用安装包时可分别设置 `M5_ETCD_TGZ`、`M5_KAFKA_TGZ`、`M5_APOLLO_ZIP`、`M5_APOLLO_SQL`、`M5_NACOS_TGZ`，均需与脚本指定的校验值一致。
