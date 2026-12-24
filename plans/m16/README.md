# M16 · 骨架、联调与构建验收

[使用指南](../../docs/m16/README.md) · [108 组件矩阵](Hyperf_Go_M16_108组件迁移进度.csv) · [新增 API](api-additions.txt) · [当前 API](api.txt) · [依赖与许可](dependencies.csv)

在 Linux amd64 使用 Go 1.26.12 和 1.27.0 分别生成并运行项目。两个版本的完整服务均由 26 条声明和 11 个构造器装配。最终只移动二进制、校验和与独立配置目录，不依赖源码工作目录。数据来自本地隔离的 MySQL 8.4.13 和 Redis 8.0.2，未连接业务实例。

| 验收 | Go 1.26.12 | Go 1.27.0 | 核对内容 |
| --- | --- | --- | --- |
| 核心 | [原始日志](core-go126.txt) | [原始日志](core-go127.txt) | 15 个顶层专项测试，包含 64 种输入的 Go 语法与 JSON 检查、装配、配置、构建失败清理与业务校验 |
| 独立创建 | [原始日志](demo-go126.txt) | [原始日志](demo-go127.txt) | 最小项目空缓存创建和跨目录运行。5 组自选组件独立构建、启动测试。固定模块无 replace，缺少目标能力时不升级 |
| 真实服务 | [原始日志](live-go126.txt) | [原始日志](live-go127.txt) | 3 个真实服务专项测试和完整应用多进程演练，校验存活与就绪、幂等、查询、调度、指标、追踪和信号退出 |
| 兼容回退 | [原始日志](upgrade-go126.txt) | [原始日志](upgrade-go127.txt) | M15 离线应用切换到当前模块，恢复原模块与清单并复测通过 |

日志仅替换临时工作路径。108 行保留上一阶段的基线，本轮更新其中 15 行。65 个公开包共 1,163 条 API 记录，较 M15 增加 30 条，既有记录未删除。依赖清单中有 34 个外部模块，CLI 链接 1 个。API 记录包含类型、字段、方法和函数，数量不代表组件完成度。

## 关键断言

1. 同一商品并发创建只产生一次新写入。相同值重试成功，冲突返回 409。缓存未命中后读取 SQL，后续查询命中。商品 ID 用十进制字符串传递。
2. 部署的 API 与独立 worker 按任务 ID 交接结果。提交同值任务不会覆盖已写入的结果。调度命令同时覆盖立即触发和等待未来 UTC 整秒两条路径。
3. 校验 RPC、缓存、SQL 三个跨度的同一追踪 ID 和父子关系。另一路检查 HTTP、生产者、消费者跨进程关联。指标不含任务 ID，结构化日志不含测试商品名与连接信息。
4. 断开 Redis 后 `/healthz` 为 200、`/readyz` 为 503。恢复正确地址再启动后读写通过。HTTP、worker、调度进程收到 SIGTERM 后均正常退出，重启可回读商品与任务结果。

## 复测

在仓库根目录使用目标 Go 版本。`make starter-live` 只对一次性测试实例执行，会建表、写入随机 ID 和新 Redis 命名空间。按[隔离环境说明](../../docs/m4/infra/README.md)准备 MySQL 端口 13306 和 Redis 端口 16379。`make starter-image` 需要原生 Linux Docker，使用本机构建的镜像，不向镜像仓库推送。

~~~bash
make starter
make starter-live
make starter-image
python3 scripts/m16-records.py --check
bash scripts/check.sh
~~~

回退演练可用临时目录解出 [M15 提交](https://github.com/huangdijia/hyperf-go/commit/865de6c12963491ce8769936b8a9cebe0bd48031)，再运行[发布演练](../../scripts/m7-release.sh)。

~~~bash
previous=$(mktemp -d)
git archive 865de6c12963491ce8769936b8a9cebe0bd48031 | tar -x -C "$previous"
HF_UPGRADE_FROM=M15 HF_UPGRADE_SOURCE="$previous" bash scripts/m7-release.sh
~~~

[GitHub Actions](../../.github/workflows/ci.yml) 在两个 Go 版本上执行主线回归，Go 1.27 作业额外以非 root 和只读文件系统运行生成的镜像。提交消息包含 `[m16-live]` 时在 Data 作业联调真实服务，`[m16-preview]` 触发 M6 至 M15 回退和四平台 CLI 预览。手动工作流也能触发。镜像实测和预览结果以对应提交的 Actions 为准，未计入上述本地日志。

## 解释限制

- 64 种输入是 6 个开关的子集，自动补齐依赖后部分输入等价。只对表中的代表性组合执行完整编译，未启动 64 套服务。
- 复用框架已有能力，本阶段未新增 PHP 侧对照执行。历史验证来自各自阶段，矩阵不表示全部 Hyperf 功能达成语义等价。
- 未发布 Go 模块版本、容器镜像或生产服务。示例的鉴权、业务幂等、数据保留和多节点高可用策略见[运行边界](../../docs/m16/README.md)。
