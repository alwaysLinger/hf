# M3 补充验证　跨语言 Session

## 判断

可以迁移明确约定的少量会话字段。已有 Redis 会话不能直接交给 Go 的 JSON 解码器。复用 Redis 仍然需要约定存储格式、过期规则和并发写入策略。

本实验独立于 Go 主模块。PHP 使用 Hyperf v3.2.9 原生 `Session`、`FlashTrait`、`RedisHandler` 和 phpredis。Go 用标准库读写真实 Redis，独立实现顶层临时字段的保存和过期。PHP 与 Go 各自的原始输出包含在 `evidence/go1.26.12.json` 和 `evidence/go1.27.0.json`。

| 探针 | 双版本现场观察 | 如何复核 |
| --- | --- | --- |
| 原生格式 | 第三次请求读取的 Redis 数据为 160 字节，以 `a:` 开头。Go `json.Valid` 返回 false | `native`。字节数仅对应本组固定字段 |
| 三次请求 | 第一次含 `once` 和 `notice`。下一次只剩 `notice`。再次保存后两者均消失。普通字段始终保留 | PHP 的 `current`、`next`、`third` 与 `go_flash` 逐项比较 |
| 短期键与续期 | 1 秒键过期后 `PTTL=-2`。另一个 30 秒键读取后剩余时间减少，保存后续期 | `native.ttl_before_ms`、`native.ttl_after_ms`、`php.pttl_ms` |
| 双向 JSON | PHP 将指定字段写入独立 JSON 键，Go 验证版本和类型，去除一次性字段并递增计数，PHP 再读回 | `projection`。包含字符串形式的大整数、中文、false、0 和 null |
| 并发写覆盖 | 两个独立读者都取得初始值，再分别添加不同字段。无论哪一方后保存，前一方增加的字段都消失 | `php.overlap` 与 `go_overlap`。每侧各用两种确定的保存顺序 |

30 秒键的剩余毫秒数如下。PHP 两次运行都先保存，等待约 200 毫秒后读取，再保存。

| Go 版本 | 保存后 | 只读后 | 再次保存 |
| --- | ---: | ---: | ---: |
| 1.26.12 | 29,999 | 29,796 | 30,000 |
| 1.27.0 | 30,000 | 29,798 | 30,000 |

## 运行

在 M3 根目录按主说明启动专用回环 Redis，默认端口 16379，可通过 `M3_REDIS_PORT` 修改。已有 M3 PHP 环境可直接复用。需要 Go 1.26+、可用的竞态检测环境和 Bash。以下结果文件必须尚未存在。

~~~bash
export HYPERF_PHP_HOME=/tmp/hf-m3-runtime
bash php/setup.sh
bash sessioncheck/run.sh /tmp/hf-session-m3.json
~~~

脚本使用独立 `go.mod`，开启 `-race`，不下载 Go 依赖。启动后的测试只连接本机 Redis。每次随机生成独立键前缀。PHP 测试处理器继承原生 `RedisHandler`，仅对比本次保存的字节并拒绝读取被替换的内容。原生会话键只存合成数据。Go 检查格式，不解析 PHP 原生对象。测试结束后按键删除，未清空数据库。

## 迁移边界

- 独立 JSON 键只承担样例中的版本化投影。实际迁移时应约定字段所有权、撤销传播和有效期上限。现有 PHP 键可继续由原应用管理。
- 临时消息只验证了顶层字段上的 `now` 及 `flash`。`keep`、`reflash`、中间件、Cookie、会话轮换、登录态和多实例一致性均未在本轮验证。
- 并发场景用两条 Swoole 协程和两个 Go goroutine 分别重放。结果揭示整份会话写回会覆盖其他请求的修改。对于必须保留的并发更新，应拆成独立原子操作，或引入带版本校验的更新并复测冲突。
- Go 测试只实现回环实验所需的少量 Redis 命令。它不承担通用客户端、连接池或可上线身份验证组件的职责。

## 固定依据

[Session](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/session/src/Session.php) · [FlashTrait](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/session/src/FlashTrait.php) · [RedisHandler](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/session/src/Handler/RedisHandler.php) · [上游中文说明](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/docs/zh-cn/session.md)

两份实测结果均附 `php.source_sha256`，对应的 3 份 PHP 源码已与固定提交逐字节核对。
