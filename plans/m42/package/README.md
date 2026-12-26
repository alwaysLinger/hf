# M42 本地原包安装与回退

本次在 Linux/amd64 机器上演练 [M40 分发准入项](../../m40/README.md)。用旧包全新安装，切换到包含 Redis 拨号队列修复的 M42 运行时，再用第一次安装的旧包回退。全部产物都留在临时目录，结束后删除。仓库只保存校验和与观测记录。

| 用途 | 源提交 | 本地 hf 标识 |
| --- | --- | --- |
| 安装及回退 | [24295d040ecec190323796abc43b4f1e36a3fcf1](https://github.com/hyperf/hyperf-go/commit/24295d040ecec190323796abc43b4f1e36a3fcf1) | `v0.1.0-beta.1+local.24295d040ece` |
| 升级 | [df357ce818b7b8d5dd9e5b176302b0c1b2c936b8](https://github.com/hyperf/hyperf-go/commit/df357ce818b7b8d5dd9e5b176302b0c1b2c936b8) | `v0.1.0-beta.1+local.df357ce818b7` |

## 原包 SHA-256

按工具链分别核对 `hf-<本地标识>-linux-amd64.tar.gz`，制包与消费使用相同的 Go 版本，同一轮回退复用旧包的原始字节。记录的 `packages` 包含每个包及全部 50 个文件的摘要，`stages` 将安装包、源码、应用、配置和每笔收据关联起来。每个阶段的 `redis` 项另存独立 Redis 应用与内置框架的 go.mod 摘要、所选驱动版本及模块校验值。

| 工具链及逐项记录 | 原包 | SHA-256 |
| --- | --- | --- |
| [Go 1.26.12](go1.26.12.json) | 旧包 | `7dad5ccd0d6cae502140997d51f16f58df9f312f4102207596e1fea41a97f427` |
| Go 1.26.12 | 候选 | `ca7380e0c5ff399647a8bd9ff03834dadcb469d7f7a9b282a9aedf0aa142ac79` |
| [Go 1.27.0](go1.27.0.json) | 旧包 | `b06e2816f9606e87e7cbfffd2600c7708c907de994da0eb7d27b0775b5f5d28f` |
| Go 1.27.0 | 候选 | `b2d4d5dc577cd82c7df321f6eb707aaf7fe820a0d79caa2316376237fd1e7734` |

配置文件包含 `HF_HTTP_ADDR=127.0.0.1:0`、`HF_HTTP_MAX_JSON_BYTES=512`、`HF_ORDER_DIR=data`、`HF_SHUTDOWN_GRACE=5s`。订单 ID 依次为字符串 1、2、3，金额为 1.25、2.25、3.25，标签为 `order-cn-<ID>`。目录摘要按相对文件名排序，用两格缩进和末尾换行将路径与文件 SHA-256 的映射编码成 JSON，再取 SHA-256。应用的 dist 已单独校验，不在项目目录摘要中。

## 复核

从仓库根目录执行。离线检查只需 Python 3.10+，逐份对比 [JSON 校验清单](SHA256SUMS)、固定提交、包内文件列表与许可摘要、三次安装来源、配置和业务数据。可根据合成订单复算每笔收据的 SHA-256。离线检查无法重建或启动已删除的程序。

```sh
python3 -B scripts/m42-package.py check
```

实测用原生 Linux/amd64、含上表两个祖先的完整 Git 检出、Go、Python、tar、GNU gzip 和 sha256sum，临时目录在仓库外。本机为 Debian 13、Python 3.12.14、gzip 1.13。分别用两版稳定 Go 运行以下命令，脚本逐字节核对各自的包摘要和成员摘要，最后比对三次安装的全部记录。Go 1.28 RC1 使用本轮生成的摘要执行相同的安装、升级和回退检查，不纳入双稳定版归档。

```sh
go env GOVERSION
python3 -B scripts/m42-package.py live
```

1. [演练脚本](../../../scripts/m42-package.py) 以 `git archive` 导出固定提交。仅制包时可下载 Go 依赖，执行 `go mod verify`。关闭工作区、自动工具链切换和 cgo，选择 amd64 v1。沿用 [hf 构建参数](../../../scripts/m7-dist.sh) 和目录布局，版本后缀标明本地来源。写入完整提交和工具链，按文件名排序、统一时间与属主，使用 USTAR 和 `gzip -n`。构建后移除两个源码目录和未打包的 hf。
2. 使用各自提交中的 [依赖检查器](../../../scripts/m7-licenses.py)。旧包对照 [M20 清单](../../m20/dependencies.csv)，修复包对照 [M42 清单](../dependencies.csv)。两份清单各有 34 个外部模块，go-redis 从 v9.17.2 升至 v9.17.3，许可证文件摘要不变。`go version -m` 确认 hf 直接或间接链接的外部模块只有 `golang.org/x/mod`。保留框架许可、Go 和 x/mod 的 LICENSE 与 PATENTS。额外随包附上清单和主模块 `./src/...` 其他依赖的声明原文，包括 MySQL 驱动的 MPL 2.0 许可和 gRPC NOTICE。外部模块合计 44 份文件，逐个核对相对路径与 SHA-256。
3. 用临时 `SHA256SUMS` 校验两包。翻转候选压缩包中间一个比特，要求安装器在创建目标目录前拒绝。每次安装先校验实际读取的整包字节，再核对所有文件名、类型和摘要。每一阶段都换用空的 HOME、GOPATH、GOCACHE、GOMODCACHE，关闭模块代理与直接下载回退。解包运行 `hf version` 和 `hf new --preset orders`。升级和回退仅替换应用内随附的 framework，业务模块保留。候选阶段将[分区示例](../../../src/queue/example_partitions_test.go)放入随包运行时，执行并确认通过后删除。三个阶段均执行 `hf generate`、`hf check`、`hf build` 及应用校验和检查。orders 项目完全离线构建，阶段结束时其模块缓存仍为空。
4. 从独立部署目录运行应用，仅从保留的 settings.json 传入四项环境配置。复用 [HTTP 和进程探针](../../../scripts/m7-demo.py) 检查随机回环端口、健康检查、512 字节请求上限、订单目录和正常退出。每阶段先确认一个新 ID 不存在，再创建一笔订单。对全部历史和当前 ID 验证 HTTP 与 CLI 回执一致、同额重试返回 200、异额冲突返回 409。停机后逐文件清点并复算，安装、升级、回退后分别保留 1、2、3 笔。每版 Go 回退后的原包、应用二进制、framework 和整个消费项目摘要与安装时一致。
5. 每个阶段另外用刚安装的 hf 执行 `hf new --with redis`。Redis 组件依赖第三方驱动，单独复用制包时下载并核验的 Go 模块缓存。检查应用 `go.mod` 与 `framework/go.mod` 的显式要求和 `go list -mod=readonly -m -json` 选择结果一致，拒绝驱动替换。两处都执行 `go mod verify`，模块摘要须与对应的依赖清单一致。安装、升级、回退三次独立生成的骨架应分别使用 v9.17.2、v9.17.3、v9.17.2。此项验证模板与依赖解析，不连接 Redis，也不改写已有应用的依赖。

**分发准入仍需独立验收。** 这些校验和的信任起点是当前仓库和本地工具链。没有获准的稳定版版本号、独立签署的发行校验和或公开托管的同一份包。声明清单覆盖指定平台与模块图，许可文本标记不能代替正式发行时的合规审查。实测覆盖单机 orders 文件账本，不涵盖数据库模式回退、在线无损切换、其他平台和发布渠道。本次未创建标签，未上传或发布产物。
