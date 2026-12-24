# 定时任务迁移验证

**应按任务逐一切换调度权，先停旧调度并确认遗留进程已经退出。** 在同一把 Redis 锁上，新进程的持有者令牌不能阻止旧版 Hyperf 进程恢复后直接删除键。仅等待租期结束无法排除误删或重复执行。

## 触发时间

使用 Hyperf v3.2.9 的真实 `Parser::parse`，PHP 8.4.27、Swoole 6.3.2、Carbon 3.16.1。Go 使用 robfig/cron/v3 v3.0.1，可选秒字段，对比同一真实分钟内的候选时刻。每个样本用 UTC 时间戳输入，按指定时区输出，保留偏移量、顺序和重复项。无效表达式统一记为 `null`，有效但无匹配记录为 `[]`。

Go 1.26.12 与 1.27.0 各跑一次，结果分别保存在 `evidence` 与 `evidence-go127`。每轮原生 15/18 相同，适配后 18/18。三个差异均有对应输入与输出，详见 `cases.json`、`php.json`、`go.json`。

| 样本 | 实测差异或一致性 | 迁移处理 |
| --- | --- | --- |
| `only_monthday`、`only_weekday` | 同时限制日期与星期，只命中一个条件时，Hyperf 均不触发，Go 原生两例都触发 | `Tick` 兼容模式显式要求两个字段均命中 |
| `list_reverse_duplicate` | `53,3,3` 秒列表，PHP 保留 53、03、03，Go 按 03、53 返回 | 兼容模式保留纯数字秒列表的输入顺序和重复项，迁移前排查重复配置 |
| 上海、UTC、星期、闰日 | 五字段默认第 0 秒，六字段可指定间隔。上海 09:05 在 UTC 01:05 的同一瞬间命中，按 UTC 09:05 规则不命中 | 为每条规则固定 IANA 时区 |
| 纽约夏令时 | 2026-03-08 跳时前后相邻两个分钟的 02:30 规则均无命中。11-01 回拨的两个 01:30 分别带 -04:00 和 -05:00 | 先确定业务要求执行一次还是两次。按真实时刻执行可用任务标识和 UTC 时间作为唯一键 |

适配仅针对这一组输入，约定从整分钟开始。未覆盖其他方言、混合区间与列表、补跑、调度线程延迟或完整任务进程的执行次数。真实解析器可能返回重复候选，仅凭该现象无法推断业务实际执行次数。

## 租期与失锁

本机 Redis 8.0.2，PHP 侧只用派生类暴露测试键，直接调用 Hyperf `RedisTaskMutex::create/remove/exists`。每次使用随机任务名，Go 竞争进程复用实际锁键。控制器在持锁后发 `SIGSTOP` 并确认进程暂停，首先验证竞争进程抢锁失败。等待 2.25 秒越过 2 秒租期，另一 Go 进程以 15 秒租期取得锁，核对令牌。再发 `SIGCONT`，令旧进程释放并检查新持有者。

| 先持锁者 | 恢复后操作 | 后继 Go 进程 | 记录 |
| --- | --- | --- | --- |
| Hyperf | 直接删除该键 | 原本持有的锁消失，续期和释放均失败 | lease-php.json |
| Go | 旧令牌续期与释放均被拒绝 | 令牌仍一致，续期和释放均成功 | lease-go.json |

Go 每次获取租约时使用随机令牌，Lua 在同一操作内校验令牌再延长租期或删除键。本实验只覆盖指定故障下的互斥锁交接，不涵盖 `RedisServerMutex`、自动续期可靠性、Redis 主从切换或端到端恰好一次执行。旧进程恢复后仍能尝试写业务数据，业务落库需有唯一约束，必要时由存储层拒绝已过期的执行序号。

## 复测

按总包说明准备 `HYPERF_PHP_HOME`、Linux、Go 1.26+、C 编译器、Python 3、时区数据库和仅监听 127.0.0.1:16379 的实验 Redis。切换到本目录，确保输出路径尚不存在。每轮检查上游文件摘要、执行 `go vet`、构建竞态检测版、运行比对与多进程故障验证。仅复核已有记录可单独执行最后两行。

~~~bash
bash run.sh /tmp/m4-scheduler-new
python3 audit.py evidence
python3 audit.py evidence-go127
~~~

[Hyperf 在线文档](https://hyperf.wiki/3.1/#/zh-cn/crontab) · [固定版本文档](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/docs/zh-cn/crontab.md) · [Parser](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/crontab/src/Parser.php) · [RedisTaskMutex](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/crontab/src/Mutex/RedisTaskMutex.php) · [Go cron](https://github.com/robfig/cron/tree/v3.0.1)
