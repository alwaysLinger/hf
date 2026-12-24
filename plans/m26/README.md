# M26 · 独立项目接入和发行核对

[上期](../m25/README.md) · [已验收提交 427945e](https://github.com/hyperf/hyperf-go/commit/427945e166552b2499e9e1eb25f88aced9f6989b) · [候选清单](candidate.json) · [108 组件矩阵](Hyperf_Go_M26_108组件迁移进度.csv)

本轮验证从 GitHub 直接安装和在独立项目使用框架的过程。沿用 M25 的组件记录和兼容性结论。项目保持私有，仅具备仓库读取权限的用户可以下载。仓库可见性、标签和 Pre-release 需要分别核对。

## 验收条件

- [工作流](../../.github/workflows/ci.yml)在主分支推送包含 `[m26-check]` 的提交时启动两套只读安装任务。检查发行提交是当前历史的祖先，源码、依赖清单和版本保持一致。使用 Go 1.26.12 和 1.27.0，在 Linux/amd64 关闭工作区，隔离 GOPATH 和模块缓存。
- [安装脚本](../../scripts/m26-consumer.sh)从 GitHub 获取完整提交，核对 Go 模块的来源哈希，安装该版本的 hf。生成 example.org/shop，确认无本地替换或随附框架。添加 catalog、检查装配和模块校验和，离线运行竞态测试并编译部署。
- 用[独立进程](../../scripts/m7-demo.py)检查健康探针、金额和大整数 ID、重放与冲突、错误响应、命令行读取、停机时完成在途写入、重启恢复和无效目录拒绝启动。
- [产物脚本](../../scripts/m26-evidence.py)检查[原始 CI](https://github.com/hyperf/hyperf-go/actions/runs/51570981140)的状态、提交、Go 1.27.0 产物 ID、ZIP 摘要、候选清单和四份归档摘要。使用原提交中的验证脚本复核元数据，在 Linux/amd64 解包运行。其余三个平台只做交叉构建与文件核对。原产物过期后此检查会停止，需另行验收新的来源。

## 复测

离线检查矩阵和候选清单可运行 `python3 scripts/m26-evidence.py`。联网验收需要已配置 Git 读取权限、对应 Go 版本与 Python 3。在干净检出中运行以下命令。

~~~sh
bash scripts/m26-consumer.sh revision
~~~

标签创建后，用 `bash scripts/m26-consumer.sh tag` 在全新环境核对版本和提交。仅通过提交号验证时，不能据此认定标签已发布或公共代理可用。发行说明见[私有预发布说明](release-notes.md)，安装方法见[开发手册](../../docs/quick-start/install.md)。

## 私有预发布

授权范围限定在 `hyperf/hyperf-go` 的 `v0.1.0-beta.1`，目标为上述 427945e。工作流只对包含专用标记、父提交匹配且仓库仍为私有的这次推送开放打标操作。已存在的引用不会移动。原始候选包仍来自 M25，发布说明补充了私有安装配置。

按提交验收通过后创建标签。两套工具链各自按标签重新安装，并核对 Go 返回的源提交。标签安装、主线回归及真实依赖通过后，在草稿中核对四个 CLI 包、SHA256SUMS、candidate.json 共六份附件，再设为 Pre-release。检查仓库仍为私有、标签目标不变、发布状态及所有文件摘要。失败时保留已创建的标签或草稿供复核。未经授权不得覆盖已有发布。
