# M26 · 独立项目接入和发行核对

[上期](../m25/README.md) · [已验收提交 427945e](https://github.com/hyperf/hyperf-go/commit/427945e166552b2499e9e1eb25f88aced9f6989b) · [候选清单](candidate.json) · [108 组件矩阵](Hyperf_Go_M26_108组件迁移进度.csv)

本轮验证从 GitHub 直接安装和在独立项目使用框架的过程。沿用 M25 的组件记录和兼容性结论。项目保持私有，仅具备仓库读取权限的用户可以下载。仓库可见性、标签和 Pre-release 需要分别核对。

## 验收条件

- [独立发行工作流](../../.github/workflows/release.yml)在发行脚本或候选清单更新时只读验证已验收的源码与原始产物。检查目标提交属于主线历史，在原提交上核对版本，允许当前主线继续开发。使用 Go 1.26.12 和 1.27.0，在 Linux/amd64 关闭工作区，隔离 GOPATH 和模块缓存。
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

[发行入口](https://github.com/hyperf/hyperf-go/actions/workflows/release.yml)使用独立并发组。日常 CI 只读。更新发行工作流、候选清单或验证脚本时自动执行 verify。手工运行时选择 main，默认也是 verify。两套工具链直接安装 427945e，并用固定清单核对原包。允许 main 有更新的源码、依赖和版本。

授权仅限私有仓库 hyperf/hyperf-go 中的 v0.1.0-beta.1，对应提交 `427945e166552b2499e9e1eb25f88aced9f6989b`。Actions 无权为包含旧工作流的历史提交创建此标签。由具备相应权限的维护者创建指向该提交的轻量标签，工作流不会创建或移动标签。

确认标签后，在独立发行入口手动选择 publish。两套工具链先按提交验证，再按标签做全新安装。只有最终发布任务持有写权限。发布前后核对仓库可见性和标签，核对草稿中的四个 CLI 包、SHA256SUMS、candidate.json 共六份附件，设置 Pre-release。已有同名发布或草稿、标签错误、证据过期或摘要不符时停止。复核失败的草稿，不覆盖原记录。旧主线任务不再用于重试。
