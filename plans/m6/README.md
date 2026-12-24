# M6 · 可选扩展验收

[108 组件进度](Hyperf_Go_M6_108组件迁移进度.csv) · [源码和在线文档摘要](sources.csv) · [接入与复测](../../docs/m6/README.md) · [发行与回退](../../docs/m6/release.md) · [M5 基准](../m5/README.md)

15 项扩展已纳入同一 Go 主模块。M1–M6 分别有 9、21、14、10、30、15 项进入分项评估，合计 99 项。M4-B 加深原有组件的验证，不重复计数。另有 9 项沿用 X 类决策，不单独重写。各项实现深度不同，数量只表示范围。完整框架的发行验收仍单独进行。

## 本轮实测

每个 Go 版本分别记录 39 个通过的测试，均启用竞态检测。跨进程与服务验证用合成数据。下表只计入四组记录中的测试，未把全仓测试或子断言重复相加。

| 组件 | 用例数 | Go 1.26.12 | Go 1.27.0 | 关键观察 |
| --- | ---: | --- | --- | --- |
| WebSocket 服务端、客户端、Socket.IO | 12 | [记录](connections-go126.txt) | [记录](connections-go127.txt) | 32 路并发写，超长分片关闭码 1009。官方 Node 客户端通过两个本地服务及 Redis 收到 ACK 和广播。PHP 使用 Hyperf 客户端与编解码器 |
| GraphQL、Swagger、Watcher 及订单联调 | 8 | [记录](portal-go126.txt) | [记录](portal-go127.txt) | 重复别名合并，非法字段与正常数据同时返回。两份 OpenAPI 通过独立校验。SIGTERM 时两类长连接收到 1001 |
| Elasticsearch、Scout、Filesystem | 8 | [记录](storage-go126.txt) | [记录](storage-go127.txt) | 单节点批量写同时出现 201 和 400。MySQL 回滚后仍可查，提交后删除生效。RustFS 预签名读回 196608 字节 |
| 日期、常量、RPN、翻译、视图和模板 | 11 | [记录](presentation-go126.txt) | [记录](presentation-go127.txt) | PHP 与 Go 逐字段核对，8 项相同，4 项差异有断言 |
| 合计 | 39 | 39 通过 | 39 通过 | 记录均无跳过 |

[订单 OpenAPI](orders.openapi.json) 和 [查询 OpenAPI](portal.openapi.json) 来自订单应用的显式契约。`TestOpenAPI` 检查生成结果，`TestLivePortal` 在真实 MySQL 和 Redis 环境中启动同一份 `shop` 二进制，写入两租户订单、检查查询隔离和字符串精度、导出收据并验证两种长连接读回同一笔订单。另用独立消费模块测试公共 API。

## 迁移结论

- 长连接验证限 Engine.IO 3 直连 WebSocket 和 JSON 事件。Redis Pub/Sub 不保存断线期间的历史消息。跨实例用同一进程内两个服务模拟独立部署，未做跨主机容量测试。
- 显式 schema 和服务契约可用于所测订单入口。GraphQLite、Swagger 注解、任意查询复杂度及完整 API 面板尚未覆盖。开发期监听只回收直接子进程。
- 真实 Elasticsearch 8.17.0、MySQL 8.4.13 和 RustFS 1.1.0 验证通过。失败注入部分使用替身。搜索重建依赖停写快照，提交后同步失败仍需持久化补偿。未验证公有云各厂商。
- PHP 日期对象别名会随加天变化，Go 原值保留。地区缺词时本例 PHP 回退到英语，Go 先尝试基础语言。单个 `[0]` 的处理不同。Go HTML 模板拦截样本中的 `legacy:` 链接。详见[逐项对照](../../docs/m6/presentation.md)。

## 证据维护

基于 [Hyperf v3.2.9](https://github.com/hyperf/hyperf/tree/111f4122bbd2551726df980a01c040e88bdb4d09) 递归核对 15 个组件的 272 份 PHP 源文件。15 篇 [3.1 在线文档](https://hyperf.wiki/3.1/) 与固定源码中对应文档的 SHA256 均一致。Carbon 使用既有路线表指定的 support 文档。源码对照范围与真实 PHP 执行范围分别列示。

`python3 scripts/m6-records.py --check` 校验 M5 清单、M6 范围、两版记录与差异断言。更新时先复测，再运行 `python3 scripts/m6-records.py`。联网复核使用 `scripts/m6-sources.py`，完整命令见[复测指南](../../docs/m6/README.md#复测)。
