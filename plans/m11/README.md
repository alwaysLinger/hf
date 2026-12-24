# M11 · Web 应用验收

[接入指南](../../docs/m11/README.md) · [108 组件矩阵](Hyperf_Go_M11_108组件迁移进度.csv) · [API 清单](api.txt) · [新增项](api-additions.txt) · [前一阶段](../m10/README.md)

以 [M10 主线](https://github.com/huangdijia/hyperf-go/commit/7abf9d9443c0d735371f741c5fb078902a8c00d6) 为起点，保留主模块和原有生成路径。60 个受检包的公开声明和字段从 1,006 项增至 1,042 项，新增 36 项，旧项移除 0 项。清单检查签名和公开字段，不代表行为完全兼容。

## 可复核结果

| 用例 | Go 1.26.12 | Go 1.27.0 | 判定依据 |
| --- | --- | --- | --- |
| Web 和内核专项 | [通过](core-go126.txt) | [通过](core-go127.txt) | 每版 29 个顶层测试，均启用竞态检测，子测试不重复计数 |
| Hyperf v3.2.9 对照 | [通过](php-go126.txt) | [通过](php-go127.txt) | 每版 3 个顶层测试。实际执行 PHP 8.4.27 和 Hyperf 组件，差异有断言 |
| 离线生成和回环 HTTP | [通过](demo-go126.txt) | [通过](demo-go127.txt) | 空模块缓存、禁用模块代理，移动目录、编译后仅部署二进制，实际发送 HTTP 请求 |
| M10 应用升级并恢复 | [通过](upgrade-go126.txt) | [通过](upgrade-go127.txt) | 本地模块代理安装、切换到当前模块、回退到旧版离线运行时、原清单逐字节一致，两次项目测试通过 |

原始记录按 Linux amd64、Go 小版本和测试集分开保存。日志中的下载来自本地模块代理和依赖缓存。演练没有向公开模块代理发布版本。当前矩阵更新 HTTP 服务、HTTP 消息、分派、异常处理、校验、限流、框架装配和开发工具共 8 行。其余 100 行继承 M10 的证据和边界。身份解析和权限控制记在分派与应用验证中，没有增加虚构的 Hyperf 组件。

## 关键断言

1. [路由](../../src/web/testdata/router.php)调用 Hyperf RouteCollector、MiddlewareManager 和 FastRoute。GET、HEAD 回退、POST 原始转义路径、405 方法列表、空参数和未知地址这 6 例与 Go 一致。这里对照的是 PHP 注册的中间件顺序，Go 另测进入与退出次序。遇到与原路由冲突的命名路由，内核启动失败且已构造资源只关闭一次。
2. [请求](../../src/web/testdata/bind.php)中同名 `id` 在路径、查询和表单分别为 1、2、3。PHP `input` 选择 2。新接口要求选择来源，重复标量直接返回 400，PHP `parse_str` 保留最后一个。另测全局大小限制对带空白的媒体类型生效，校验按原始标量进行。
3. [文件](../../src/web/testdata/upload.php)声明为图片，实际是 18 字节纯文本。两端的存在性、大小、嗅探类型和内容一致。PHP `moveTo` 可保留目标，Go 在处理器返回后清理临时文件。对照使用实际 PHP 请求和文件对象，未验证 Swoole 网络 multipart 解析器。
4. [并发限流](../../src/web/ratelimit_test.go)中两个凭据映射到同一身份，80 个并发调用中成功 9 个，71 个返回限流。补充、容量用尽和过期回收另用 Go 虚拟时钟验证。没有测试跨进程配额或外部身份服务。
5. [应用演练](../../scripts/m11-flow.py)检查空配置默认拒绝、相同凭据启动失败、鉴权与作用域、401/403/405/429 响应头、JSON 和表单读写、上传限额与清理。合成笔记只存在内存中。旧订单路由继续独立运行。

## 复测

在仓库根目录使用两个受支持的 Go 版本分别执行。需要本地 Go 工具链、竞态检测所需的 C 编译器、Python 3、Bash 和已下载的项目依赖。

~~~bash
make web
python3 scripts/m11-records.py --check
GOWORK=off go run ./src/internal/apicheck -check plans/m11/api.txt
bash scripts/check.sh
~~~

首次构建 PHP 对照环境时，使用新的绝对路径。已有 [M2 隔离运行时](../../src/archive/m2/verify/php-runtime/setup.sh) 可以直接设置变量并运行 `make web-php`。

~~~bash
export HYPERF_PHP_HOME="$(mktemp -d)/runtime"
bash src/archive/m2/verify/php-runtime/setup.sh
make web-php
~~~

回退演练需要仓库历史。仅把旧运行时和示例输入放入临时目录。

~~~bash
export HF_UPGRADE_SOURCE="$(mktemp -d)" HF_UPGRADE_FROM=M10
git archive 7abf9d9443c0d735371f741c5fb078902a8c00d6 | tar -x -C "$HF_UPGRADE_SOURCE"
GOWORK=off go run ./src/internal/apicheck -root "$HF_UPGRADE_SOURCE" -check plans/m10/api.txt
bash scripts/m7-release.sh
~~~

[CI](../../.github/workflows/ci.yml) 的两个 Go 任务运行独立应用演练，记录任务复核矩阵和日志。推送消息中的 `[m11-live]` 开启 PHP 对照，`[m11-preview]` 开启 M6–M10 兼容性演练和 CLI 预览打包。M11 未重跑 SQL Server。
