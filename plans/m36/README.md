# M36 · 单服务支持范围与 HTTP 故障边界

[阶段索引](../README.md) · [M35 复审](../m35/README.md) · [后续研发路线](../ROADMAP.md) · [支持表](../../docs/core/support.md) · [108 组件矩阵](Hyperf_Go_M36_108组件迁移进度.csv) · [沿用的 API 快照](../m34/api.txt)

## 范围与基线

从 [897cf2a9d76f3e4d0f8f28a7b4e9489aa8ea53f3](https://github.com/hyperf/hyperf-go/commit/897cf2a9d76f3e4d0f8f28a7b4e9489aa8ea53f3) 接续，[M35 验收](https://github.com/hyperf/hyperf-go/actions/runs/51747505247)已通过。上期复审基于 [M34 代码](https://github.com/hyperf/hyperf-go/commit/8de599e8a78d17d21602be8296b4a8365beb82e8)与 [e48662f 工作指引](https://github.com/hyperf/hyperf-go/commit/e48662f3c2c850293cb124a3505e33a6b5791b34)。

支持表按 M35 的 15 个 P0 逐项列出承诺、排除和异常表现。矩阵保留上期全部列和顺序，末四列是当期判定、复核范围、直接证据和后续动作。证据以 `src` 下相对目录和测试名定位。93 项只沿用历史，分类不变（完整迁移 0、部分迁移 94、Go 原生替代 10、无需迁移 2、尚未实现 2）。没有新增公开 API，仍检查 1,370 条声明及字段。

## 三组故障与对照

每次调用均分别统计处理器执行、写状态、写正文和释放。写入次数指服务端适配器调用，停机用例另外读取真实 TCP 连接。下表为两套 Go 在 Linux/amd64 的本地复测结果。故障组各跑三轮竞态，另用静态测试二进制独立跑三轮小容量文件系统。

| 用例 | 业务调用 | 状态和正文写入 | 资源与可观察结果 |
| --- | ---: | --- | --- |
| [上传写满](../../src/web/upload_disk_test.go) | 0 | 500 各一次 | 第二个文件写入报 ENOSPC，错误正文不含路径。终止前整批目录清空，作用域释放一次。同一中间件再次上传小文件调用业务一次、返回 201 |
| [短路和一次委派](../../src/web/delegation_test.go) | 0 或 1 | 403 或 201 各一次 | 终止时作用域文件仍可用，随后只关闭一次 |
| 同一中间件二次委派 | 2 | 第二次结果 200 或错误 409 各一次 | 首次成功不提前写出。只触发一次 Handled、Terminated 和资源释放。并发对照只读无体请求，等待两个调用均结束 |
| [处理器请求停机](../../src/kernel/shutdown_http_test.go) | 1 | 200 各一次 | 正常排空，客户端收到 ok。终止、请求释放、停止钩子、容器释放依次各一次 |
| 同一路径等待宽限期耗尽 | 1 | 尝试 408 各一次 | 在途请求收到取消，客户端收到 0 字节。运行入口返回超时，清理顺序及次数不变，重复关闭不再释放 |

上传离线测试通过实例私有复制函数观察描述符。先真实写入首个文件和第二个文件的前缀，再向 Linux 的 `/dev/full` 写入余下内容取得错误，其他系统使用模拟错误。另在隔离的 64 KiB tmpfs 上调用公开 `Upload`，依次提交 5 字节和 256 KiB 两个文件，实际触发写满。该路径使用原有 `io.Copy`，不注入错误，也不填满宿主磁盘。

重复委派会重新执行业务。保留现有调用语义，写操作应只委派一次，并在可能重试时使用业务幂等键。停机超时后的响应状态不能证明客户端已收到数据。两项边界均已写入开发手册。

## 复测及通过条件

在完整检出的仓库根目录，分别把 Go 1.26.12、1.27.0 放在 PATH 首位。需要 Linux/amd64、C 编译器、Python 3 和回环网络。仅小容量文件系统用例需要本地 Linux Docker，运行时禁网，自动清理临时镜像。

~~~bash
python3 scripts/m36-records.py
bash scripts/m36-http.sh core
bash scripts/m36-http.sh tmpfs
bash scripts/check.sh
~~~

[矩阵检查](../../scripts/m36-records.py)校验 108 行、15 个组件、三列支持内容和测试位置。`core` 逐包核对 25 个离线测试的通过事件，再按完整测试名核对三组故障与子用例，失败、跳过或缺失均不通过。`tmpfs` 另验三次真实写满及恢复。全仓命令包含工作区、核心、适配器、归档、独立应用和本地模块安装演练。CI 拆分执行，并保留 M19 代表测试回放。

主线提交附 `[m20-live]`。以同一 SHA 的 [CI](../../.github/workflows/ci.yml) 为准，核对双版本回归及 tmpfs 步骤、归档、数据服务、GTID 和 PHP 对照。以下六项只在各自的隔离任务统计，常规回归中的跳过不计入通过。

| 隔离任务 | 必须通过的测试 | 核对结果的依据 |
| --- | --- | --- |
| M20 固定 PHP 环境 | TestM19HyperfValidation | 42 个输入，37 个一致，5 个已知差异 |
| 数据服务 | TestM22SaveMySQL、TestLiveCacheLeaseAndFill、TestLiveExclusiveAck、TestLiveJobCrash | 部分保存及回滚、过期租约失效、旧持有者确认被拒、消费者退出后恢复或进入死信 |
| MySQL GTID | TestLiveReplica | 复制落后回主、追平后读副本、切主后旧位置被拒 |

PHP 参照为 [Hyperf 3.2.9](https://github.com/hyperf/hyperf/tree/111f4122bbd2551726df980a01c040e88bdb4d09)，归档 SHA-256 为 `5843010f4ca834ec5c1199319a3a8ad068be8ae77a18d930cf4d8fa625585a33`。[双边断言](../../src/validation/relations_test.go)保留数字字符串、数值布尔、条件字段类型、空值和空白字符串差异。迁移时显式规范化输入类型，保留缺键与空值区别。新增三组故障只验证 Go 行为，未宣称 PHP 在相同故障下行为一致。

## 遗留边界

本次不承诺多监听器原子绑定、任意下游并发安全、客户端送达或外部副作用恰好一次。数据库在途会话切换、提交结果未知及缓存多节点故障仍需独立验证。稳定候选准入和发行另行决定。
