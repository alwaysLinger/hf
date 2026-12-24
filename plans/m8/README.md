# M8 · 通用组件验收

[使用指南](../../docs/m8/README.md) · [108 组件进度](Hyperf_Go_M8_108组件迁移进度.csv) · [API 清单](api.txt) · [相对 M7 新增](api-additions.txt)

以 [M7 主线提交](https://github.com/huangdijia/hyperf-go/commit/d418e480569d86de0c3536a828dfc0ecfcec4540) 为基线。实测环境为 Linux amd64、MySQL 8.4.13、Redis 8.0.2、Hyperf v3.2.9、PHP 8.4.27 和 Swoole 6.3.2。实例仅用于合成数据。双版本均启用竞态检查，压缩包安装和构建步骤按实际命令执行。

| 范围 | Go 1.26.12 | Go 1.27.0 | 主要结果 |
| --- | --- | --- | --- |
| M8-A/B/E 单元与独立应用 | [记录](core-go126.txt) | [记录](core-go127.txt) | 13 个专项用例和 5 个脚手架测试，含错误协议、并发创建、空缓存构建、排空与重启 |
| M8-A/B 跨语言 | [记录](php-go126.txt) | [记录](php-go127.txt) | 日志实例复用、字符串、宏、JSON、校验顺序、条件投影和空集合。保留 [PHP 输出](foundation-php.json) |
| M8-C/D/E 存储与组合 | [记录](live-go126.txt) | [记录](live-go127.txt) | 真实 MySQL 和 Redis，迁移失败保护、24 个读者单次回源、旧租约拒绝、会话轮换、商品读写和 HTTPS Cookie 隔离 |
| M8-F 安装与回退 | [记录](upgrade-go126.txt) | [记录](upgrade-go127.txt) | 文件代理安装、模块扩展、M7 离线项目切到当前模块再回到原项目，清单与原测试恢复 |

## 结果解读

- M7 未有专项验证的 6 项均有实现、负例与 PHP 样例对照。PHP 的 JsonDeNormalizer 能把 `"42"` 转为 int，Validator 的 integer 可接受 `"7"`。对应 Go 解码和规则均选择严格类型，测试显式要求保留这两处差异。
- 108 项中本轮专项验证 12 项，其余 96 项保留历史定位。其中 52 项沿用此前分项结果，20 项曾被 M7 组合测试涉及，6 项局部覆盖，3 项仍依赖样例或局部实现，6 项仅有归档复测，9 项维持不单独重写的决定。分类不能折算成生产完成率。
- 公开 API 清单从 49 个包、754 条变为 58 个包、912 条，新增 158 条，原基线无删除。API 比较不检测隐式行为。本轮脚手架的订单错误响应改成 JSON，其他既有应用需显式提供异常链。外部模块清单复用 [M7 的依赖基线](../m7/dependencies.csv)，实测没有新增模块。
- MySQL 覆盖显式单表映射与版本迁移。数据关联、PHP 迁移历史转换及其他数据库方言未纳入。Redis 租约仅验证单实例，未测集群换主。会话使用独立格式。样例没有直接导入 PHP 登录态。旧消息代理和微服务中间件使用前期证据。

## 复测

仓库根目录运行 `make check` 检查整个工作区、独立模块、API、记录和安装。`make components` 聚焦 M8 通用组件及订单示例。`make live` 会初始化表并写测试数据，仅对[隔离空实例](../../docs/m4/infra/README.md)执行。下面最后一行仅运行 M8 的存储测试，需要相同实例。

~~~bash
make components
python3 scripts/m8-records.py --check
bash scripts/m8-check.sh live
~~~

PHP 使用[历史固定安装器](../../src/archive/m2/verify/php-runtime/setup.sh)及其校验文件。若已有匹配环境，直接设置 HYPERF_PHP_HOME 后执行最后一行。

~~~bash
export HYPERF_PHP_HOME="$(mktemp -d)/hyperf"
bash src/archive/m2/verify/php-runtime/setup.sh
make components-php
~~~

以下命令需要包含 M7 提交的本地历史。升级只使用临时代理和隔离的模块缓存，模拟版本的校验值不能用于正式发布。

~~~bash
export GOWORK=off GOTOOLCHAIN=local
export HF_UPGRADE_SOURCE="$(mktemp -d)" HF_UPGRADE_FROM=M7
git archive d418e480569d86de0c3536a828dfc0ecfcec4540 | tar -xf - -C "$HF_UPGRADE_SOURCE"
go mod download
go run ./src/internal/apicheck -root "$HF_UPGRADE_SOURCE" -check plans/m7/api.txt
bash scripts/m7-release.sh
~~~

常规 CI 运行双版本测试、MySQL 与 Redis 及记录复核。提交标记 `[m8-live]` 额外启动真实 PHP 对照，`[m8-preview]` 追加 M6 和 M7 升级回退及 CLI 预览构建。预览构建不创建版本标签。
