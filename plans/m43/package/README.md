# M43 原包重建与消费验证

[实验方案](../protocol.md) · [演练脚本](../../../scripts/m43-package.py) · [沿用的安装与回退流程](../../m42/package/README.md) · [记录校验和](SHA256SUMS)

复测平台限原生 Linux/amd64。旧包来自 [M40 的 24295d0](https://github.com/hyperf/hyperf-go/commit/24295d040ecec190323796abc43b4f1e36a3fcf1)，候选来自 [M42 已验收主线 2b3e2cd](https://github.com/hyperf/hyperf-go/commit/2b3e2cd19e3fcaab91660e4b943ebb491d72ea48)。两者分别标为 `v0.1.0-beta.1+local.24295d040ece` 和 `v0.1.0-beta.1+local.2b3e2cd19e3f`。标识只用于本地演练，无对应的稳定版发行。

## 实测结果

| 工具链与消费记录 | 旧包 SHA-256 | 候选包 SHA-256 | 原包清单 |
| --- | --- | --- | --- |
| [Go 1.26.12](go1.26.12.json) | `7dad5ccd0d6cae502140997d51f16f58df9f312f4102207596e1fea41a97f427` | `fc450d14e7c9c11729880ae8b0d2381bac55dd82a03faa5b832b5a4d4f7535db` | [sha256sum](go1.26.12.sha256) |
| [Go 1.27.0](go1.27.0.json) | `b06e2816f9606e87e7cbfffd2600c7708c907de994da0eb7d27b0775b5f5d28f` | `5a20d13ab7b4a933c048a97f076dceba7fe73660940d34b01f3f6f731e3ef2cb` | [sha256sum](go1.27.0.sha256) |

两版 Go 各自用两个不同的临时路径重建旧包及候选包。相同工具链和源码的两个压缩包逐字节相同。每版有三个消费阶段。

| 阶段 | 运行时 | Redis 应用和随附框架选择的驱动 | 停机后保留的订单数 |
| --- | --- | --- | ---: |
| 安装 | 24295d0 | v9.17.2 | 1 |
| 升级 | 2b3e2cd | v9.17.3 | 2 |
| 回退 | 24295d0 | v9.17.2 | 3 |

1. 在独立的源目录和空的 Go 编译缓存中分别执行两轮制包。每轮用 `git archive` 导出固定祖先，运行 `go mod download`、`go mod verify`，设置 `GOWORK=off`、`GOTOOLCHAIN=local`、`CGO_ENABLED=0` 和 `GOAMD64=v1`。相同机器上的两轮共享工具链和已验证的 Go 模块缓存。按文件名排序，使用固定时间和属主的 USTAR 与 `gzip -n`。
2. 分别对照[旧清单](../../m20/dependencies.csv)和[候选清单](../../m42/dependencies.csv)，核对主模块源码引用的 34 个外部模块和 44 份声明。每包 50 个文件，含框架许可、Go 的 LICENSE 与 PATENTS、外部模块声明、依赖清单、构建信息与 hf。用 `go version -m` 核对 hf 仅链接一个外部模块 `golang.org/x/mod`。
3. 第一次制包后，使用 GNU `sha256sum` 计算整包摘要，与 Python `hashlib` 的结果比对。第二轮在安装前核对第一轮的整包和所有成员摘要，另把候选包的一个比特翻转，确认解包前拒绝且目标目录未创建。安装、升级与回退结束后，用 `cmp` 逐字节比较两次制包产物。稳定版 Go 后续实测还要求两轮都符合本目录固定的原包清单。旧包须匹配上期记录。本次候选取自 M42 最终交付提交，上期原包取自该提交的父提交 `df357ce`。升级阶段仅允许来源提交和压缩包摘要变化，三个阶段的应用二进制、项目、随附框架、配置、Redis 选版与业务账本仍须逐项匹配上期同一工具链的观察结果。
4. [安装器和业务探针](../../../scripts/m42-package.py)在每个阶段使用空的 HOME、GOPATH、编译缓存和模块缓存，关闭模块代理与直接下载回退。用第二轮的原包运行 `hf version`、`hf new --preset orders`。升级和回退仅替换随附的 framework，保留业务模块。执行生成、检查、构建及应用校验和检查。候选还执行分区用例。orders 项目不依赖模块下载。另建的 Redis 项目使用预先核验的模块缓存，只验证模块解析，未在此演练中连接 Redis。
5. 从部署目录启动单独的服务进程，保留同一份配置和账本。核对健康检查、请求大小限制、HTTP 与 CLI 回执、重放返回 200、同 ID 不同金额返回 409 和正常退出。回退后的原包、应用、随附框架及项目目录摘要与初装时一致，三笔订单均可读。每个阶段的收据摘要可按[合成数据格式](../../m42/package/README.md#原包-sha-256)复算。

## 复核步骤

从仓库根目录运行。离线命令需要 Python 3.10 及以上，检查两版记录的完整性、包成员、许可、来源、配置、收据及回退。记录中的 `independent_sha256` 来自第一次制包的外部工具，`packages` 和 `stages` 来自第二次制包及实际消费。离线检查不会启动服务。

```sh
python3 -B scripts/m43-package.py check
(cd plans/m43/package && sha256sum -c SHA256SUMS)
```

实测需要包含两个固定祖先的 Git 检出、Linux/amd64、Go、Python、GNU tar、gzip、sha256sum 和 cmp。临时目录须位于仓库外。按两版稳定 Go 分别运行。Go 1.28 RC1 仅在 CI 矩阵内执行本轮两次构建与三阶段实测，未纳入稳定版固定清单。

```sh
go env GOVERSION
python3 -B scripts/m43-package.py live
```

**分发准入仍有阻塞。** 不同路径与空编译缓存能检查构建是否依赖原路径或旧编译结果。独立工具核对相同字节的摘要，信任起点仍是当前仓库和所选工具链。没有获准的稳定版候选、由独立发布方认证的校验和或可供外部用户验证的发行来源。其他体系结构、生产数据库迁移、在线切换和法律合规审查均在本次范围外。没有创建标签、上传压缩包或发布版本。
