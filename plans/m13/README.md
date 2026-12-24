# M13 · 微服务调用与治理验收

[开发文档](../../docs/m13/README.md) · [108 组件矩阵](Hyperf_Go_M13_108组件迁移进度.csv) · [API 快照](api.txt) · [新增项](api-additions.txt) · [M12 基线](https://github.com/huangdijia/hyperf-go/commit/452909c389a7df1fc736acc74aea83cc9fc00e08)

M13 在 M5 的 RPC、注册中心和观测包上增加强类型调用及进程生命周期管理。沿用单一主模块、`hf` 和 `shop`，未增加模块依赖。61 个受检包的公开声明与字段由 1,080 项增至 1,092 项，新增 12 项，旧项移除 0 项。组件矩阵本轮更新 19 行，余下 89 行沿用历史证据。该数字表示验证范围，不能据此推算整体兼容率。

## 依赖复核

[当前构建清单](dependencies.csv)与 [M7 清单](../m7/dependencies.csv)相比，仅 Protobuf 的包数由 33 增至 35，订单服务使用 `structpb` 和 `wrapperspb`。主模块仍依赖 26 个外部模块，共 187 个包。36 份许可或通知文件摘要未变。`hf` 可执行文件仍只依赖 `golang.org/x/mod` 一个外部模块。清单按 Linux amd64、CGO 关闭的构建条件统计。

## 双版本实测

| 范围 | Go 1.26.12 | Go 1.27.0 | 断言 |
| --- | --- | --- | --- |
| 强类型、调用治理、流、指标、脚手架 | [通过](core-go126.txt) | [通过](core-go127.txt) | 12 个顶层测试。幂等请求遇 503 可重试，畸形结果记为失败并熔断。200 条未采样记录中 50 个错误，5 档累计桶 |
| 生成应用 | [通过](demo-go126.txt) | [通过](demo-go127.txt) | 两个服务、两套客户端共享一个入口，API 和任务命令仍可用。重复生成与命令冲突后原装配不变，搬迁后离线编译并发起真实请求 |
| JSON-RPC 双向调用 | [通过](php-go126.txt) | [通过](php-go127.txt) | Hyperf v3.2.9 路径与格式化器，PHP 发往 Go 4 次，Go 发往 Swoole 夹具 3 次，验证位置与命名参数、错误、追踪及错误回包 |
| 注册中心 | [通过](discovery-go126.txt) | [通过](discovery-go127.txt) | 11 个常规用例和 1 个真实 Nacos 心跳用例。Consul 本机使用 HTTP 夹具检查索引回退、坏响应、取消与退避 |
| 多进程路由 | [通过](nacos-go126.txt) | [通过](nacos-go127.txt) | Nacos 1.4.7、MySQL 8.4.13 与独立进程。空池、双节点、下线和新节点加入，网关持续运行 |
| Go 订单 gRPC | [通过](grpc-go126.txt) | [通过](grpc-go127.txt) | HTTP 写两张订单，独立服务读取。成功、参数错误、不存在对应 0、3、5。单流 3 次有序响应，取消后复用连接 |
| PHP 订单 gRPC | [通过](interop-go126.txt) | [通过](interop-go127.txt) | Hyperf BaseClient 实际调用一元和双向流，校验请求 ID、大整数和四位小数，正常排空退出 |
| M12 升级与回退 | [通过](upgrade-go126.txt) | [通过](upgrade-go127.txt) | 经本机模块代理安装 CLI，切换当前模块后恢复离线结构，原始装配清单逐字节一致 |

Linux amd64 本机记录来自隔离环境。日志中的临时构建和测试目录替换为 `<work>` 和 `<scaffold>`。PHP 8.4.27、Swoole 6.3.2、PHP protobuf 4.33.6。JSON-RPC 互通只使用所列 PHP 组件，未启动完整 PHP 项目。

## 故障与接管

[多进程脚本](../../scripts/m13-flow.py)通过 HTTP 创建合成订单。网关从注册中心收到的实例数依次为 0、1、2、1、0、1、0。两实例各处理一次查询，注销其中一个后存活者继续响应。节点全部注销时返回 503，第三个实例加入后恢复 200。另行验证非法订单号返回 400，缺失订单返回 404。查询始终保留超过 JavaScript 安全整数范围的订单号和金额字符串。

[Consul 测试](../../src/discovery/watch_live_test.go)在独立 Agent 上验证阻塞查询、2∶1 权重、关闭 TCP 监听器后的健康摘除和注销。当前本机环境不支持 Consul 启动所需的接口枚举，此项及真实 Consul 网关切换由 [GitHub Actions 的 Data 任务](../../.github/workflows/ci.yml)在带 `[m13-live]` 的提交上执行。上表不将 HTTP 夹具计作 Agent 实测。

## 复测方法

从仓库根目录运行。两版 Go 分别执行。适用的服务命令会在临时库建表并写入合成订单，只使用[隔离环境](../../docs/m4/infra/README.md)，MySQL 和 Redis 分别映射至回环端口 13306 和 16379。注册中心脚本校验固定版本的下载摘要，在临时目录内启动独立实例。需要 Linux amd64、C 工具链、Python 3、curl、unzip 和 JDK 21。

~~~bash
make services
python3 scripts/m13-records.py --check
GOWORK=off go run ./src/internal/apicheck -check plans/m13/api.txt
bash scripts/check.sh

# 以下命令依赖临时测试库
make services-live
make services-nacos
make services-consul

# 已有隔离 PHP 环境可直接设置 HYPERF_PHP_HOME
export HYPERF_PHP_HOME="$(mktemp -d)/runtime"
bash src/archive/m2/verify/php-runtime/setup.sh
make services-php
~~~

使用含 M12 历史的克隆验证回退。

~~~bash
export HF_UPGRADE_SOURCE="$(mktemp -d)" HF_UPGRADE_FROM=M12
git archive 452909c389a7df1fc736acc74aea83cc9fc00e08 | tar -x -C "$HF_UPGRADE_SOURCE"
GOWORK=off go run ./src/internal/apicheck -root "$HF_UPGRADE_SOURCE" -check plans/m12/api.txt
bash scripts/m7-release.sh
~~~

提交消息中的 `[m13-preview]` 启用 M6 至 M12 回退以及 Linux、macOS 双架构预览包校验。验证范围不含生产认证、多机容灾、流中断续传、无限期旧快照治理和正式版本发布。
