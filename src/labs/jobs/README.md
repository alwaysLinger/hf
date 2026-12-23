# M4 任务与 DAG 迁移探针

两个 Go 版本均完成观测断言。**保留两项 DAG 语义差异与一项环境限制**，不据此放行整套调度器替换。原始输出在 `evidence/126` 和 `evidence/127`，运行路径已替换，日期与 PID 来自隔离环境。

| 实验 | PHP / Hyperf v3.2.9 | Go 1.26.12 和 1.27.0 | 迁移处理 |
| --- | --- | --- | --- |
| Task 成功与异常 | 独立 Swoole task worker，调用者与执行者 PID 不同。恢复 RuntimeException、消息 task-fault、错误码 731 | goroutine 成功和错误标记，未映射异常类、进程隔离或堆栈 | 明确错误类别、码、可重试性与任务注册表 |
| Task 超时 | 等待 25 ms 抛 TaskExecuteTimeoutException，文件不存在，约 150 ms 后写出 committed，下一次获得 next | 非协作任务仍写入内存标记，协作任务按 context 停止。测试等待结束以观察效果 | 将超时视为结果未知，依赖业务幂等和状态核对 |
| 菱形依赖 | A→B→D 与 A→C→D 两路汇合，B/C 实测并发峰值 2，D=5 | 同值同峰值，按拓扑层等待 | 仅验证该图，不推断调度顺序等价 |
| 预检 | 双点环检出，A→A 自环返回空数组 | 拓扑排序拒绝两者 | 进入执行器前拒绝自环，未运行有环图 |
| B 抛异常 | Swoole 输出 deadlock，栈含 scheduleChildren，退出码仍为 0，无完成结果 | 返回 dag-fault，取消并等待 C，D 未启动 | 必须检查显式完成结果，保留外部截止时间 |

调用链由最小 PSR 容器与手工事件接线驱动，使用真实 TaskExecutor、ChannelFactory、OnTaskListener、OnFinishListener 和 ExceptionNormalizer。主基线 Swoole CLI 6.3.2 的 Server 在此环境因 getifaddrs 受限退出 255，见 baseline.log。Task 的实测样本使用官方 Swoole CLI 6.1.3、PHP 8.4.14 和 Symfony Serializer 7.4.0，见 worker.log。DAG 仍用 6.3.2，失败结论仅限此夹具。Go 实验不具备通用并发上限和强制中止能力，未覆盖常驻进程、跨进程崩溃、完整 DI 或注解代理。

## 复现

在 Linux x86_64 配置 M3 的 `HYPERF_PHP_HOME` 绝对路径和 Go PATH，安装 Python 3、curl、tar、xz、C 编译器，运行 `bash run.sh /tmp/jobs-new`。输出目录须尚未存在。首次按固定哈希获取两份依赖，可预置在 `JOB_LAB` 绝对路径。每次运行包含 go vet、go build -race 和分进程检查，单个探针限制 10 秒。`go.log` 中任务数组依次为结果、截止时副作用、观察结束时副作用，成功与普通错误的后两位为占位值。

源码可复核 [TaskExecutor](https://github.com/hyperf/hyperf/blob/v3.2.9/src/task/src/TaskExecutor.php)、[ChannelFactory](https://github.com/hyperf/hyperf/blob/v3.2.9/src/task/src/ChannelFactory.php) 和 [Dag](https://github.com/hyperf/hyperf/blob/v3.2.9/src/dag/src/Dag.php)。
