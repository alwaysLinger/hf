# M24 · Beta 候选验收

[上期](../m23/README.md) · [固定基线 69ce35b](https://github.com/hyperf/hyperf-go/commit/69ce35bc3a96dcc13091e70d55a6eb10bc637702) · [准入条件](../m19/docs/beta.md) · [108 组件矩阵](Hyperf_Go_M24_108组件迁移进度.csv)

本阶段验证 Linux/amd64 单服务路径。保持 `v0.1.0-alpha` 和 [M23 公开 API](../m23/api.txt)，不创建标签、不发布模块。108 行保留上期记录，复测 15 个 P0 组件。每项以同一提交的实际结果为准，矩阵列出验收范围，不预填通过状态。

## 核对同一提交

提交标记 `[m24-rc] [m20-live]` 触发[工作流](../../.github/workflows/ci.yml)。查看 [Actions](https://github.com/hyperf/hyperf-go/actions) 中相同 SHA 的全部必需任务。任一失败、取消、缺少记录或专项跳过均不能作为通过证据。

| 检查 | 通过条件 |
| --- | --- |
| 两个 Go 版本 | 1.26.12 和 1.27.0 各自完成工作区、核心、适配器、应用生成与安装、竞态和生命周期检查。归档、导航及矩阵校验通过 |
| P0 | 按包路径和测试名核对 14 项 Go 测试，加上私有 MySQL 双实例的 TestLiveReplica。每个工具链 15 项均执行，拒绝跳过、遗漏和重复 |
| 应用与数据 | PHP 固定来源差分保留五项已知严格类型差异。MySQL、Redis、事务回滚、消息接管、缓存失效、服务摘流由真实服务任务验证 |
| 兼容与回退 | 针对固定基线检查公开 API 与类型契约。从离线工程切换到文件代理中的固定模块，核对版本且没有本地替换，执行 notify 42。回退后用原 CLI 再生成、运行相同命令、比对原工程和清单 |
| 五分钟压测 | 每个工具链分别以 1、16、64 个并发客户端轮转十轮，每档至少十秒。每个循环包含 HTTP、命令、进程内 RPC 和任务处理。注入的 422 和 500 各 30 次，意外错误为零。每轮作用域平衡，停止后工作协程已退出、管道已关闭，进程协程数和文件描述符数不高于初值 |
| CLI | 每个工具链各生成 Linux 和 macOS 的 amd64、arm64 预览，核对依赖与许可文件清单、提交信息和 SHA-256。在 Linux/amd64 解包后执行 version 和 doctor |

两个候选任务分别上传 `hf-candidate-<SHA>-go<版本>`，保留 14 天。检查 `result.json` 的 commit、toolchain、p0、load 和 archives，结合 `api.log`、`install.log`、`soak.log`、`p0.jsonl`、`replica.log` 与 `cli/SHA256SUMS` 复核。负载统计只计算正常调用，不将每次循环当成四个 HTTP 请求。

## 复测入口

在干净的 Linux/amd64 Git 检出中保留基线历史。使用非 root 账号，安装对应 Go、Python 3、GNU tar、MySQL 8 服务端和客户端。准备一次性回环 Redis 8（16379），留出 14306 和 14307 给临时 MySQL 双实例。完整候选脚本将输出写入仓库外的新目录。

~~~sh
make candidate-check
bash scripts/check.sh
python3 scripts/m24-candidate.py all --out "$(mktemp -d)/report"
~~~

可用 `p0`、`upgrade`、`soak`、`preview` 替换 `all` 单独排查。[候选脚本](../../scripts/m24-candidate.py)不代替工作流中的 PHP、独立服务与容器测试。

## 补充回归

首次执行时，示例命令把运行数据写入工程的 var 目录，导致回退后多出文件。演练将订单目录放到工程外，继续逐项比较整个工程。另有一次 gRPC 流在截止时间收到 Canceled。增加两条显式处理器错误映射断言，分别核对 DeadlineExceeded 和 Canceled。真实计时场景要求不提前结束、短上下文确实超时、父上下文仍有效且服务端处理器退出。每个工具链另跑十次，记录在 `stream.log`。此项不扩展 Beta 的协议支持范围。

## 支持边界

- [装配](../m20/README.md)与[HTTP](../m21/README.md)沿用显式绑定和单监听器边界。类型校验差异仍保留。未承诺完整 PHP 语义。
- [数据库](../m22/README.md)只对固定 MySQL 拓扑验证读位置。切换后重建路由，同列更新按后写覆盖。
- [缓存与队列](../m23/README.md)要求业务幂等。仅验证单 Sentinel 的已复制记录。未覆盖分区、异步复制丢失或其他消息驱动。
- 压测针对回环和进程内调用，数据库与消息系统由专项验证。其他架构只做交叉构建。文件代理演练不验证公共模块分发，不涉及生产数据回滚。发行前需另行确认版本、渠道和发布授权。
