# M4 NATS

**迁移决策**　允许丢失的在线通知和短请求可先迁 Core。需要断线补发的业务应单独定义持久消费者、确认时机和业务去重。两条路径分别验证。

| 范围 | 真实回环观测 |
| --- | --- |
| Core 双向收发与请求应答 | Hyperf `Connection` 与 `nats.go` 相互发布、订阅及应答，核对每次传输的原始字节。大整数 ID 和金额按字符串传递，保留中文、null 和空对象。订阅注册完成后才发送。 |
| JSON 形状 | `EncodedConnection` 配合 `JSONEncoder` 在 PHP 侧将嵌套空对象 `{}` 解码后再输出为 `[]`。对象模式 `json_decode($raw,false)` 能保留原形，迁移时需要固定解码策略。 |
| Core 队列组与故障 | PHP、Go 共同订阅一个组，32 个编号合计无重复无缺失，不承诺均分。离线发布后才订阅，以及 Go 收到后被 SIGKILL 再由 PHP 接管，两次均只看到新标记。 |
| JetStream 双向故障 | Go 预建文件流、独立 durable pull 消费者，单副本、显式 ACK、AckWait 1200 ms、MaxDeliver 4。分别在 PHP 和 Go 首次收到且确认前强杀，由另一端重新拉取。同一 stream seq 的交付次数从 1 到 2，待确认由 1 降为 0。 |
| 重启与去重 | PHP 发布并取得 PubAck，服务正常终止后用原目录重启，Go 可取回。Go 在 60 秒窗口内重复提交同一 Nats-Msg-Id，第二次返回 duplicate 且序号相同。 |

PHP 通过 [Hyperf v3.2.9 NATS](https://github.com/hyperf/hyperf/tree/v3.2.9/src/nats/src) 的 request/reply 显式适配 JetStream 拉取主题、特定格式的 ACK subject 和 `+ACK`。这是本实验实现的子集，不能据此认定框架自带完整 JetStream 接口。未覆盖其他 ACK subject 格式、PHP headers、集群故障、死信、事务副作用或端到端精确一次。参见[在线文档](https://hyperf.wiki/3.1/#/zh-cn/nats)。

## 复跑

在 Linux x86-64 上使用 Bash、Python 3、curl、tar、sha256sum、支持 `-race` 的 Go 与 C 编译器。`HYPERF_PHP_HOME` 指向配套环境，须含 `bin/php`、`root/vendor/autoload.php`、`hyperf/src`、`hyperf/docs`。空出回环端口 14222，指定新输出目录。

~~~bash
bash run.sh /tmp/m4-nats-recheck
~~~

脚本校验 `upstream.sha256`，首次运行需下载依赖和 nats-server 2.11.8，或设置 `M4_BROKER_BIN` 指向含匹配 SHA-256 的可执行文件目录。临时数据随脚本退出删除。`evidence/` 和 `evidence-go127/` 分别保存 Go 1.26.12、1.27.0 使用 nats.go 1.45.0 的 `cases.json` 与 `summary.json`，每轮 8 项 Core 和 4 项 JetStream。
