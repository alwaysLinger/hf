# M4 进程与共享内存

**迁移边界**　如果计数、表和锁必须对多个进程同时可见，直接换成 Go 进程内变量会改变行为。可把同一状态的读写集中到单个服务，或为跨进程读写引入共享存储与原子更新。仅需要单进程并发时，`atomic.Int64` 加受互斥锁保护的表在本例给出相同总数。

| 验证项 | 观察 |
| --- | --- |
| 注册时机 | Hyperf `ProcessManager` 重复注册同一实例得到两项，运行后注册抛异常。`clear()` 清空列表且运行标志仍为真，显式复位后可重新注册。Go 监督者按同样顺序串行注册，拒绝以布尔值表示。 |
| 真实 fork | 父进程先创建 Atomic、Table、Mutex。4 个 Swoole 子进程分别调用已注册任务的 `handle()` 500 次循环，分别更新 Atomic 和加锁的 Table。4 个退出码均为零，父进程读到 2000 / 2000。各子进程清空进程注册表后，父进程仍有 1 项。 |
| Go 的两个部署方式 | 4 个 goroutine 共享对象得到 2000 / 2000。启动 4 个独立可执行进程，各自得到 500 / 500，父进程自己的对象保持 0 / 0。通过标准输出显式传回并求和为 2000 / 2000。该方案只能在任务完成后聚合。 |
| 清理 | Hyperf 三个 Manager 清除名字后再取均抛异常，保留的对象仍可读写或加锁。Go 删除组合对象映射后也保留外部引用。测试在子进程回收后显式销毁 Swoole Table。 |

测试覆盖实际 [ProcessManager](https://github.com/hyperf/hyperf/blob/v3.2.9/src/process/src/ProcessManager.php) 和 [Memory](https://github.com/hyperf/hyperf/tree/v3.2.9/src/memory/src) 源码。参看[进程文档](https://hyperf.wiki/3.1/#/zh-cn/process)与[共享内存文档](https://hyperf.wiki/3.1/#/zh-cn/memory)。使用最小 ProcessInterface 实现，直接创建 Swoole 子进程。没有启动 Server、测试注解扫描、进程自动拉起、锁持有者崩溃、跨机器协调、整数溢出或共享内存占用。

## 复跑

在 Linux x86-64 上使用 Bash、Python 3、GNU coreutils、支持 `-race` 的 Go 与 C 编译器。`HYPERF_PHP_HOME` 指向配套环境，须含 `bin/php`、`root/vendor/autoload.php`、`hyperf/src`、`hyperf/docs`。脚本校验 `upstream.sha256`，输出目录须为新路径。

~~~bash
bash run.sh /tmp/m4-process-recheck
~~~

`evidence/` 对应 Go 1.26.12，`evidence-go127/` 对应 1.27.0。查看 `php.json` 与 `go.json` 的原始结果，`summary.json` 汇总 7 组断言。两轮 PHP 8.4.27、Swoole 6.3.2。
