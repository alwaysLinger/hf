# M28 · 服务治理

[上期](../m27/README.md) · [基线 810536b](https://github.com/hyperf/hyperf-go/commit/810536bc92b46ae92ddbe18cdb0de2783a8b1e19) · [108 组件矩阵](Hyperf_Go_M28_108组件迁移进度.csv) · [API 快照](api.txt) · [10 个新增声明](api-additions.txt) · [使用说明](../../docs/services/governance.md)

本轮在主线扩展现有包，直接检查 5 个组件，103 项沿用 M27 记录。原有本地桶、连续失败熔断、固定退避和轮询保持默认行为。无新增模块依赖。发版独立处理。

| 组件 | 可复测行为 | 范围限制 |
| --- | --- | --- |
| rate-limit | 两个应用、两个客户端同时发送 64 个请求，同一身份放行 8 次，其余 56 次收到 429。另测身份隔离、补充额度、配置冲突、关闭客户端后的 503 | 隔离 Redis 单实例，不含故障转移或跨区域一致性 |
| retry | 固定和指数退避、停止信号、溢出保护、非幂等写入与父级超时 | 调用方负责幂等声明 |
| circuit-breaker | 窗口边界、重试只计一次、旧结果隔离、单探测和恢复 | 虚拟时间，进程内状态 |
| load-balancer | 固定种子的 3 比 1 加权随机、并发探测、成员变更、两个回环 HTTP 服务的 RPC 切换与恢复 | 被动反馈，无主动探活 |
| service-governance | 部分启动回滚、心跳错误、取消、逆序撤回、重复关闭和错误合并 | 内存注册表测试，不代表真实注册中心故障演练 |

## 复测

在仓库根目录用 Go 1.26.12 和 1.27.0 分别运行。核心检查需要已下载的模块。实测仅连接本机 16379 端口的隔离 Redis 8.0，测试键自动过期。

~~~bash
make governance-check
make governance-live
bash scripts/check.sh
~~~

前两项开启竞态检测，必须分别出现 8 个和 1 个具名测试通过。CI 提交标记 `[m28-live]` 启动双版本专项任务，比较固定基线的公开类型合同与当前声明，检查格式。以对应提交的 [Actions](https://github.com/hyperf/hyperf-go/actions/workflows/ci.yml) 为准。未逐项对比 PHP 实现，未覆盖的场景不作等价声明。
