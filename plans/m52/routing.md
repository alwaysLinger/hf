# 技能选择抽查

[阶段说明](README.md) · [技能摘要](catalog.json) · [目录与题目](../../scripts/m52-catalog.json)

本次将文件发现、从描述选择入口、按指引完成任务分开记录。选择测试仅向独立助手提供按名称排序的 48 项名称与完整描述，以及打乱顺序的任务。没有向它提供预期答案或技能正文。过程未调用安装器内的任何模型接口，不能据此推断任一客户端在实际会话里的自动触发率。

## 单项选择

针对 HF 项目，要求每道题选一个最相关的名称，明确无关时选 none。按目录顺序依次加入每项的 zh、en、negative，再加入下表最后一组，使用 Python 的 `random.Random(52).shuffle` 重排后一次给出。比较选择和预期名称。题目使用描述中的原句，相邻反例复用另一技能的中文题目，实际包含重复题。

| 题组 | 预期 | 一次抽查符合预期 |
| --- | --- | ---: |
| 中文 | 本项名称 | 48/48 |
| 英文 | 本项名称 | 48/48 |
| 相邻任务 | exclude 标明的另一项名称 | 48/48 |
| 无关任务 | 在无 HF 的 Go 项目如何管理依赖？ · 用 PHP Hyperf 写一个纯 PHP 项目 · Write a Rust linked list · How do I enable PHP Swoole? 均应选 none | 4/4 |

## 跨技能任务

再由一个独立助手仅依据描述选择多个技能并排序。第一题选 4 项，其余各选 3 项。下表省略统一的 `hf-` 前缀，保留顺序。参考组合用来复核差异，同一要求可以有多条合理路径。

| 任务 | 预设参考 | 实际选择 |
| --- | --- | --- |
| 建一个可运行的订单服务 | project → modules → http → testing | project → modules → http → dev |
| 给写接口加审计，确认是否织入 | aop → weaving → testing | aop → modules → testing |
| 付款超时，能否直接重试 | data-recovery → database → queue-recovery | data-recovery → http-client → governance |
| 线上缓存有旧值 | cache → redis → observability | cache → redis → data-recovery |
| 消费者重复发券 | queue → queue-recovery → brokers | queue → queue-recovery → data-recovery |
| 本地可用但部署后找不到命令 | debug → cli → deployment | debug → commands → deployment |
| Redis 恢复后 p99 增大 | performance → observability → redis | performance → redis → observability |
| 从 PHP Hyperf 迁移长连接服务 | php-migration → realtime → lifecycle | php-migration → realtime → lifecycle |

首选入口 8/8 一致，整组含顺序仅 1/8 完全一致。第二步以后的选择受需求细节影响，例如付款超时可能发生在外部调用或本地提交，不能仅凭超时重试。审计任务需分清编译期切面和旧包装器，运行服务仍需单独核对测试。建议为外部副作用、生产变更、部署和数据一致性单独列出验收条件。后续应增加改写任务、带版本上下文的样本及客户端内复核。
