# M4 NSQ

**首先明确异常策略。** 实测 [Hyperf v3.2.9 Nsq::subscribe](https://github.com/hyperf/hyperf/blob/v3.2.9/src/nsq/src/Nsq.php#L95-L117) 回调抛错后记录异常并转入 DROP，服务端收到 FIN。若 Go 将所有异常改成重试，失败消息就可能再次执行业务。迁移前按错误类型决定重试、隔离或结束，并以事件 ID 保护有副作用的操作。

| 覆盖 | 真实 nsqd 1.3.0 的观测 |
| --- | --- |
| 双向 PHP 与 Go，共 6 项 | 两个方向分别跑正常确认、主动重排队和消费端在确认前遭 SIGKILL。主动重排队和异端接管均保留消息 ID 与原始内容，attempts 从 1 到 2。PHP 返回 REQUEUE 时依次看到 TOUCH、REQ 延迟 1 ms、再次收到后 FIN。 |
| PHP 异常和 DROP，共 2 项 | 两种路径的原消息均收到 FIN，没有 REQ。通道已清空，后续 Go 消费者读到新标记。异常路径额外断言记录日志。 |
| 另外 4 项 | 两个 channel 各收到相同 ID 的一份消息。PHP MPUB 批量两条由 Go 顺序读出。PHP DPUB 指定 450 ms，核对服务端命令和进程耗时下限 420 ms。正常终止 nsqd 并原目录重启后，PHP 收到重启前 Go 发布的消息。 |

通过 Hyperf 容器、连接池与 Swoole 运行真实 PHP 客户端。主动清理发布连接池时，日志出现 `E_INVALID cannot CLS in current state`，已收到的发布确认和后续取件均通过。上线前需单独处理连接退出。延迟观测含进程启动和调度，不能作为时间精度或延迟上界。单节点直连、预建 channel、`mem-queue-size=0`、`sync-every=1`、`msg-timeout=2s`。未验证 lookupd、节点断电、高可用、死信或业务去重。参见[在线文档](https://hyperf.wiki/3.1/#/zh-cn/nsq)。

## 复跑

在 Linux x86-64 上使用 Bash、Python 3、curl、tar、sha256sum、支持 `-race` 的 Go 与 C 编译器。`HYPERF_PHP_HOME` 指向配套环境，须含 `bin/php`、`root/vendor/autoload.php`、`hyperf/src`、`hyperf/docs`。空出回环端口 14150、14151，指定新输出目录。

~~~bash
bash run.sh /tmp/m4-nsq-recheck
~~~

脚本校验 `upstream.sha256`，首次运行需下载依赖和 nsqd，或设置 `M4_BROKER_BIN` 指向含匹配 SHA-256 的可执行文件目录。退出删除临时数据。`evidence/` 与 `evidence-go127/` 分别是 Go 1.26.12、1.27.0 使用 go-nsq 1.1.0 的 12 项观测。`cases.json` 记录消息与通道状态，`commands.json` 摘取服务端调试日志的命令，`summary.json` 汇总结果。
