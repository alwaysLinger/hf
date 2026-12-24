# M15 · 组件扩展与依赖注入验收

[接入指南](../../docs/m15/README.md) · [108 组件矩阵](Hyperf_Go_M15_108组件迁移进度.csv) · [PHP 差异](../../docs/m15/parity.md) · [复核脚本](../../scripts/m15-records.py)

基线为 M14 提交 [f1d0f5f](https://github.com/huangdijia/hyperf-go/commit/f1d0f5fbf5b24dba384830034a8b27143df9b1b8)。Linux amd64 上运行两版 Go 的四组测试，另有一份独立 PHP 对照。矩阵更新 12 行，另外 96 行沿用前次结论。每行记录已验证的使用场景和限制，不能按组件行数推算兼容率。

| 验收项 | Go 1.26.12 | Go 1.27.0 | 本次结果 |
| --- | --- | --- | --- |
| 容器、内核、切面和生成器 | [竞态记录](core-go126.txt) | [竞态记录](core-go127.txt) | 13 个顶层测试，覆盖并发作用域、依赖环、清理、切面和装配错误 |
| 搬迁与组件安装 | [离线应用](demo-go126.txt) | [离线应用](demo-go127.txt) | 独立模块注册成功。32 次命令和 32 次 HTTP 并发调用均返回预期值，冲突回退，卸载后旧命令仍可用 |
| 真实订单 | [订单记录](shop-go126.txt) | [订单记录](shop-go127.txt) | 12 笔并发写入、12 次重放、一次冲突和一次校验短路。数据库、发件箱和缓存分别断言 |
| M14 升级回退 | [升级记录](upgrade-go126.txt) | [升级记录](upgrade-go127.txt) | 通过本地代理安装、升级 M14 离线应用、恢复原清单并重新执行旧测试 |

[PHP 原始记录](php.txt) 来自 Hyperf 3.2.9、PHP 8.4.27 和 Swoole 6.3.2。使用两个合成组件和临时 Composer 工程，实际运行配置发现、容器、协程上下文和切面代理。PHP 按接口和具体类型分别缓存。Go 显式接口绑定复用具体实例。PHP 样例中同优先级的后一个定义胜出，Go 对同优先级隐式候选报歧义。这两处差异需要在迁移时检查。

## 验收条件

- 64 个并发读取者在同一作用域只创建一个对象。自引用和跨协程依赖环都返回错误。清理按逆序执行，作用域关闭后不能再解析实例。
- 接收者方法、字段和包函数可以混合拦截。同优先级保留声明顺序。启用 `once` 后，32 个并发委派只有一个执行方法体，其余 31 个被拒绝。原有 `aspect.Bind` 保留原委派语义。
- 脚手架生成本地组件后，将它迁出应用目录，作为独立 Go 模块通过 `replace` 挂载。关闭代理并使用空模块缓存。显式绑定胜过优先级 999 的候选。陈旧的外部包装会阻止检查，宿主不修改第三方文件。卸载时若仍有依赖，会恢复原登记和装配。
- [订单接口](../../src/modules/checkout/orders.go) 使用 `OrderWriter` 和独立的 `*Request`。实测 MySQL 8.4.13 和 Redis 8.0.2。每笔订单只有一条已发送的订单发件箱记录。校验失败返回 422，未进入审计和写库，原缓存保持不变。完成请求后发送 SIGTERM，进程正常退出。

## API 和范围

[公开 API](api.txt) 仍有 63 个包，声明从 1,120 条增至 1,133 条，[新增 13 条](api-additions.txt)，未删除旧声明。[依赖清单](dependencies.csv) 与 M14 一致，34 个外部模块，44 份许可或声明文件。公开快照按仓库规则排除 `modules`、`wired` 和 CLI 内部包。示例函数 `checkout.Post` 现在接收接口和请求实例，直接调用该 Go 函数的代码需调整。外部 HTTP 方法、路径和响应结构不变。

宿主只发现显式注册的包，不递归激活依赖，不提供运行中加载二进制插件。独立组件在本地使用合成版本及路径替换验证，未向远程模块代理或 Packagist 发布。本轮未创建新版本标签。

## 复测

在仓库根目录运行。PHP 运行时首次准备需要一个不存在的绝对路径。真实服务命令只在[隔离的可丢弃实例](../../docs/m4/infra/README.md)上执行，会初始化表并写入合成数据。

~~~bash
make extensions
make extensions-live
export HYPERF_PHP_HOME="$(mktemp -d)/php"
bash src/archive/m2/verify/php-runtime/setup.sh
make extensions-php
python3 scripts/m15-records.py --check
bash scripts/check.sh
~~~

要重放 M14 的升级和回退，在包含基线提交的仓库内执行以下命令。

~~~bash
(
  set -e
  old=$(mktemp -d)
  trap 'rm -rf -- "$old"' EXIT
  git archive f1d0f5fbf5b24dba384830034a8b27143df9b1b8 | tar -x -C "$old"
  HF_UPGRADE_SOURCE="$old" HF_UPGRADE_FROM=M14 bash scripts/m7-release.sh
)
~~~

[GitHub Actions](../../.github/workflows/ci.yml) 常规任务运行双版本回归、独立组件演练和证据复核。提交说明带 `[m15-live]` 时运行真实订单和 PHP 对照，带 `[m15-preview]` 时运行 M6 至 M14 升级回退并打包四种 CLI 预览。
