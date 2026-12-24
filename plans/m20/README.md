# M20 · 核心运行时与生成应用

2026-12-24 · [M19 固定基线](https://github.com/huangdijia/hyperf-go/commit/9626c8916585fb99463e7577362c55c725e91d16) · [108 组件矩阵](Hyperf_Go_M20_108组件迁移进度.csv) · [公开 API 增量](api-additions.txt) · [依赖清单](dependencies.csv)

## 结论

[M19 首组准入场景](../m19/docs/beta.md)的四个 P0 包已在 Go 1.26.12 和 1.27.0 通过专项验证。保持 Alpha。矩阵保留 M19 的原始判断与证据，只为 `config`、`context`、`di` 和 `framework` 增加专项结果。其余 104 包沿用前次审计，不把通用回归算作整包等价。

| 能力 | 本轮验收 | 保留的边界 |
| --- | --- | --- |
| [DI](docs/di.md) | 生成字段构造，绑定接口与实现可共用或分开缓存，依赖环、歧义和作用域泄漏在生成时失败 | 仅显式导出字段。独立绑定会执行两次构造函数 |
| [AOP](docs/aop.md) | 7 组调用比较 PHP 真实代理与 Go 包装方法的输出、错误与轨迹，覆盖内部自调用 | 规则只作用于显式参与的方法。直接调用私有实现的违规写法在生成时拒绝 |
| [ConfigProvider](../../src/provider/component.go) | 配置提供者具名挂载、优先级、递归合并、校验、失败原因与启动取消 | 仅合并数据。顶层可执行配置需改用声明，错误文本隐藏提供者返回的内容 |
| [Context](../../src/invocation/parallel.go) | 8 个任务并发上限 2，父子共释放 9 份资源。错误、panic、Goexit、清理错误和父取消后均等待已启动任务退出 | 指定键浅复制。Go 上下文的普通值仍继承，任务必须配合取消 |
| [生命周期](docs/lifecycle.md) | 启动中断逆序回滚，32 次并发关闭只执行一次停机和资源释放。调用者超时后清理继续 | 关闭等待不强杀用户代码，应用自行启动的后台任务需主动管理 |

## 真实入口与 PHP 对照

[订单服务夹具](../../src/fixtures/m20/orders.go.tmpl)由 `hf new --preset minimal` 配合空模块缓存构建。命令和 HTTP 共用同一个带字段注入、切面和调用级依赖的服务。配置错误、启动钩子失败都返回非零退出码，无监听输出。测试向回环 HTTP 发出 16 个普通请求，另留 1 个在途请求。发送 SIGTERM 并确认监听关闭后才放行最后一个请求。17 次均返回 200，父子作用域创建和释放各 51 次，切面执行 68 次，应用停止和共享资源释放各 1 次。

[上游项目](../../src/fixtures/m20/reference/probe.php)在临时目录中通过真实 ProviderConfig、生成的 Inject 代理与 Swoole 子协程产生 JSON。两端分别断言配置树、4 个对象身份关系、2 个子任务和父上下文。[切面夹具](../../src/fixtures/m20/aop/probe.php)另测直接与嵌套调用。PHP 对照限定于上述行为。信号、并发关闭和 Go 资源所有权单独测试。

| 记录 | Go 1.26.12 | Go 1.27.0 |
| --- | --- | --- |
| 17 个专项测试，启用竞态检测 | [core](core-go126.txt) | [core](core-go127.txt) |
| 生成应用、CLI、HTTP 与信号 | [demo](demo-go126.txt) | [demo](demo-go127.txt) |
| 固定 Hyperf 3.2.9，禁止跳过 | [php](php-go126.txt) | [php](php-go127.txt) |
| 1,248 项原有条目保留，新增 11 项，检查 249 项契约 | [api](api-go126.txt) | [api](api-go127.txt) |
| M19 离线应用迁入固定模块再回退，恢复原清单 | [upgrade](upgrade-go126.txt) | [upgrade](upgrade-go127.txt) |

## 复测

在仓库根目录分别使用两个目标 Go 版本运行。`HYPERF_PHP_HOME` 指向按[固定安装脚本](../../src/archive/m2/verify/php-runtime/setup.sh)准备好的隔离运行时。升级检查需要完整 Git 历史。

~~~sh
make foundation
make foundation-php
base=$(mktemp -d)
git archive 9626c8916585fb99463e7577362c55c725e91d16 | tar -x -C "$base"
bash scripts/m20-api.sh "$base"
HF_UPGRADE_FROM=M19 HF_UPGRADE_SOURCE="$base" bash scripts/m7-release.sh
python3 scripts/m20-records.py --check
bash scripts/check.sh
~~~

[CI](../../.github/workflows/ci.yml) 默认验证工作区、装配、竞态、应用、数据服务和历史记录。阶段提交的 `[m20-live]` 启用上游 PHP 与数据库专项检查，`[m20-preview]` 启用 CLI 预览和旧应用升级回退。未发行标签。

## 文档归档与后续

开发者从[开发手册](../../docs/README.md)进入。原首页过程内容见[项目演进与验证流程](../project-history.md)。历史阶段的报告与测试输入、记录按阶段保存在 `plans` 下，旧目录索引在[历史文档](../history/README.md)。运行时和可执行回放代码仍按包保存在 `src`。后续优先验证第二组 HTTP 边界，覆盖表单和 JSON 类型差异、上传中断与响应开始后的异常。

### 开发手册核验

[文档检查](../../scripts/check-guide.sh)从开发手册提取路由、测试和事件示例，在临时应用中生成、编译并验证 CLI 和 HTTP 行为。[目录检查](../../scripts/check-layout.py)要求所有开发章节可从文档首页访问。结构参考上游 [Hyperf 3.2 快速入门](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/docs/zh-cn/quick-start/overview.md)及各组件章节。

本轮另在临时应用中验证了 Web 示例、MySQL 与 Redis 的建表、回退与缓存失效、任务与调度、JSON-RPC、指标及生产模式预检。服务发现示例使用本地协议夹具，未计入真实 Consul 实测。Docker 示例按生成模板核对，镜像构建由 CI 单独运行。
