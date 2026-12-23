# Snowflake 固定节点互操作

Go 1.26.12 和 1.27.0 分别对照 64 位 PHP 下的 Hyperf 3.2.9，8 组编码与双向解码、7 组时钟行为都一致。PHP 直接加载固定提交中的 Snowflake 源码。测试子类只提供确定的时钟、机房号和工作节点号。上游实际执行元数据生成、越界时钟检查、移位编码及解码。

## 结果与迁移约束

| 观察 | 结果 |
| --- | --- |
| 毫秒纪元 | 默认 begin_second 为 1560960000，毫秒生成器转换为 1560960000000。互读必须使用同一纪元 |
| 低 63 位 | 从高到低为时间差 41 位、机房 5 位、节点 5 位、序号 12 位。固定向量还覆盖自定义纪元和 9223372036854775807 |
| 自动序列 | 构造与首次调用在同一毫秒时从 1 开始。下一毫秒从 0 开始。Hyperf 内部对 4095 取模，4094 后进入下一毫秒的 0。手工 Meta 可编码序号 4095 |
| 时间回拨 | 回拨 2 毫秒拒绝发号，时钟前进后恢复。早于纪元的输入被拒绝 |
| JSON 传输 | Node.js 24.24.0 读取未加引号的 994482900689694757 后转成字符串得到 994482900689694700。JSON 字符串和 BigInt 保留原值。接口和事件建议传十进制字符串 |

Go 版本在同毫秒耗尽后只检查调用方给出的有限后续时钟样本。如果没有更新，返回 ErrExhausted，调用方可等待下一毫秒再请求。持续冻结时的这一行为与上游持续等待存在差别。Go 另外拒绝越界字段、超出有符号 64 位范围或非规范十进制输入。以上保护属于 Go 的主动选择。

Go 端测试还覆盖同一实例、同一时间戳下 128 个并发调用者。没有测试 Redis 的节点号分配、进程重启后的节点重用、多实例协调或跨主机全局唯一性。两个语言实例如果并行使用同一个节点号和纪元，可能生成相同 ID。

## 复测

在本目录执行。实时模式先按主项目步骤配置 HYPERF_PHP_HOME，确认其中有 hyperf 源码、bin/php 与 root/vendor/autoload.php。输出目录需尚未创建。

~~~bash
bash run.sh /tmp/m3-idcheck
bash run.sh /tmp/m3-idcheck-recorded --offline
~~~

运行流程先由 PHP 发号，Go 读取并重新生成，最后由 PHP 解码 Go 结果。离线模式使用存档 PHP 输出，仅重跑 Go。Node.js 可用时自动运行 wire.js。Go 模块只用标准库。验证依赖 Bash、Python 3、Linux timeout、sha256sum 和支持竞态检测的 Go 工具链。

[evidence](../../../plans/m3/idcheck/evidence) 与 [evidence/go127](../../../plans/m3/idcheck/evidence/go127) 分别保存两套工具链的实时结果。summary.json 为断言汇总，php.json、go.json、php-read-go.json 和 wire.json 为原始输入输出。upstream.sha256 对应 15 份组件源码及中文文档。

[固定版本源码](https://github.com/hyperf/hyperf/tree/111f4122bbd2551726df980a01c040e88bdb4d09/src/snowflake/src) · [固定版本文档](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/docs/zh-cn/snowflake.md) · [在线文档](https://hyperf.wiki/3.1/#/zh-cn/snowflake)
