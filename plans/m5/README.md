# M5 · 迁移验收记录

[108 组件进度](Hyperf_Go_M5_108组件迁移进度.csv) · [源码与在线文档摘要](sources.csv) · [接入指南](../../docs/m5/README.md) · [M4-B 基线](../m4-b/README.md)

M5 对 30 个组件做了分项验证。M1 至 M5 累计 84 项进入阶段评估，M6 还有 15 项，另有 9 项不单独迁移。数量只描述覆盖范围。平台依赖和生产可用性需分别验收。

| 范围 | Go 1.26.12 | Go 1.27.0 | 核心观察 |
| --- | --- | --- | --- |
| JSON-RPC、TCP、治理、观测和订单 | [记录](rpc-go126.txt) | [记录](rpc-go127.txt) | PHP → Go → PHP 同一请求 ID，3 段 Go 追踪关联，预算逐层缩短。10 次记录含 5 个预设错误，非测试失败 |
| gRPC、HTTP/2、资源映射 | [记录](grpc-go126.txt) | [记录](grpc-go127.txt) | PHP 与 Go 双向返回成功、未找到和超时，连接复用、流取消、重连通过 |
| 发现、注册与负载均衡 | [记录](discovery-go126.txt) | [记录](discovery-go127.txt) | PHP 读到 Go 在 Nacos 注册的地址和权重，摘除后空列表生效。Consul 本地使用 HTTP 协议桩 |
| 配置中心与 etcd | [记录](config-go126.txt) | [记录](config-go127.txt) | 有效 A → 非法节点保留 A → 有效 B → 合法空列表摘流。实服务覆盖 etcd、Nacos、Apollo 与 ZooKeeper |

## 迁移时需要处理的差异

| 对照 | 观察 | 建议 |
| --- | --- | --- |
| 加权轮询 | 两个独立实例取首个节点，Hyperf 得 AB，Go 得 AA。权重 3 比 1 时 8 次选择的占比相同，顺序分别为 BAAABAAA 和 AABAAABA | 验证实际负载分布，勿把调用顺序用作分片或会话定位 |
| etcd 更新 | 用真实网关更新同一个键后，固定版 PHP KV 的 modRevision 仍对应 create_revision。Go 按 mod_revision 更新 | 以网关修订值为准，变更后核对应加载的版本 |
| gRPC 帧 | 正常订单原始帧逐字节相同。声明长度错误时，固定版 PHP 解包接受，Go 单帧解码拒绝 | 先排查历史生产方的帧长，避免切换后被拒 |
| gRPC 超时 | 下游主动结束时双方为 4。HTTP/2 先重置时，PHP 夹具得到 8、HTTP 状态 -3，缺少 grpc-status | 结合传输状态和尾部字段分类。不能只凭数字 8 判定配额耗尽 |

## 证据边界

- 使用 Hyperf 3.2.9 源码、PHP 8.4.27 与 Swoole 6.3.2，组件级加载原版格式化器、传输器和 gRPC 组件。HTTP 收发、路由和容器采用最小夹具。Go 订单进程来自同一个 `shop` 二进制，使用真实本地 MySQL 与 Redis。多路复用由真实 PHP 封包器故意反序返回两条消息。
- 真实服务记录来自隔离回环实例。Nacos 1.4.7 使用 HTTP v1，Apollo 2.4.0 使用 H2 内存库，ZooKeeper 3.8.4 通过 Java CLI 注入查询，etcd 3.5.21 使用 HTTP 网关。本地 Consul 1.20.6 因网络接口枚举失败无法启动，托管 Linux 的真实结果单独看 [M5 / consul](https://github.com/huangdijia/hyperf-go/actions/workflows/ci.yml) 任务。协议桩只证明请求及错误分支。
- 本地保留测试输出摘要，排除下载和临时目录。任务跨进程传播未纳入订单的旧消息格式，消息追踪采用单独的编码、解码与跨 goroutine 测试。没有覆盖多节点切换、生产级容量和全部 PHP API。

## 复核顺序

下列命令从仓库根目录运行。先准备[全新的本机测试库](../../docs/m4/infra/README.md)。`scripts/m5-interop.sh` 使用 `make live` 建好的表和另一组固定订单号。需要 Bash、Go、C 编译器、Python、curl、unzip 及独立的 Linux x86-64 测试环境。

~~~bash
export HYPERF_PHP_HOME=/tmp/hfphp-app
bash src/php/setup.sh
bash scripts/check.sh
make live
bash scripts/m5-interop.sh
bash scripts/m5-grpc.sh
bash scripts/m5-discovery-php.sh
bash scripts/m5-discovery-consul.sh
M5_DISCOVERY_PHP="$HYPERF_PHP_HOME" bash scripts/m5-discovery-nacos.sh \
  go test -race -count=1 -v ./src/discovery ./src/configcenter -run '^TestLiveNacos$'
bash scripts/m5-config.sh --zookeeper
bash scripts/m5-config-apollo.sh
python3 scripts/m5-sources.py
python3 scripts/m5-records.py --check
~~~

Nacos、ZooKeeper 和 Apollo 需要 JDK 21。普通推送验证工作区、独立项目、竞态、生成代码、历史记录与 MySQL/Redis 订单流程。提交说明含 `[m5-live]` 时，增加原版 PHP 互通和四组真实服务测试。手动触发 CI 会同时复测 M4-B 的消息代理。

固定仓库版本为 [111f412](https://github.com/hyperf/hyperf/tree/111f4122bbd2551726df980a01c040e88bdb4d09)，[在线文档](https://hyperf.wiki/3.1/#/zh-cn/microservice) 使用 3.1 路径。采集时 30 个组件共 452 个 PHP 源文件，16 篇去重文档逐字节一致。源码摘要按组件对排序后的相对路径和文件 SHA-256 逐行拼接再做 SHA-256。`m5-sources.py` 会联网重验，`m5-records.py --check` 只比较归档和矩阵，不访问外部服务。
