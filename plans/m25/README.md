# M25 · v0.1.0-beta.1 发行准备

[上期](../m24/README.md) · [固定 Alpha 基线 e2ba5cc](https://github.com/hyperf/hyperf-go/commit/e2ba5cc30caf9436ee5c855b5087d266edef239b) · [108 组件矩阵](Hyperf_Go_M25_108组件迁移进度.csv) · [变更记录](../../CHANGELOG.md) · [安装与回退](../../docs/quick-start/install.md) · [Release 草稿](release-notes.md)

范围为 Linux/amd64 的单服务应用。沿用 M24 的 15 个 P0 代表测试和 93 项历史记录。矩阵描述范围，通过情况看同一提交的 Actions。单独修改 VERSION 不会发布模块。

## 验收

用 `[m24-rc] [m20-live]` 触发[工作流](../../.github/workflows/ci.yml)。核对同一提交在 Go 1.26.12 和 1.27.0 的全套检查、真实依赖、PHP 差分和两个候选任务。任何必需任务失败、取消或跳过都需复核。历史预览任务不作为本次验收依据。

- 固定 M24 源码，比较原公开类型契约和 [API 快照](../m23/api.txt)。从干净模块缓存经临时文件代理执行固定版本安装。用旧 CLI 生成离线工程，解除本地替换，切换至 Beta 模块并检查版本、测试与 notify 命令。回退后核对整个工程与装配清单。
- 复跑 [M24 压测、P0 和流式超时检查](../m24/README.md)。证据放在 `hf-candidate-<SHA>-go<版本>`。校对 result.json 中的 baseline、commit、toolchain、rollback、p0、load 和对应日志。这里的 cli 目录保留预览标记。
- 两套工具链各自生成 `hf-beta-candidate-<SHA>-go<版本>`，包含四个压缩包、SHA256SUMS、candidate.json 和 RELEASE.md。复核依赖清单、许可文件、校验和、架构、版本、工具链与提交。解出 Linux/amd64 程序，关闭代理、使用空模块缓存，生成并测试最小应用。其余三个目标仅交叉构建。两组产物均保留 14 天。

## 复测

[完整环境要求](../m24/README.md)包括 Linux/amd64、完整提交历史、临时 MySQL 与 Redis。仅检查文档和矩阵可运行 `make beta-check` 与 `python3 scripts/check-layout.py`。打包需要 GNU tar 及可获取的 Go 依赖，无需数据库。请从干净检出执行，输出目录必须位于仓库外。

~~~sh
bash scripts/check.sh
reports=$(mktemp -d)
python3 scripts/m24-candidate.py all --from-m24 --out "$reports/evidence"
OUT="$reports/beta" make beta-stage
python3 scripts/m25-release.py verify --out "$reports/beta"
~~~

## 发布前人工核对

1. 仅使用可信 Actions 来源。核对候选 SHA 与两份报告、支持范围和已知限制。选用 Go 1.27.0 产物，保留 Go 1.26.12 作兼容性对照。两个工具链的二进制及校验和不能混用。选择对应工具链运行 verify，它会执行归档内的程序。校验和不能证明来源。
2. 本工作流无发布操作。取得发布授权后，先确认仓库可见性和渠道，核对目标标签未被占用。只在验收通过的 SHA 标记版本。使用草稿准备 GitHub Pre-release，复核链接、四个压缩包和对应校验清单。
3. 标签可见后，在隔离环境用空模块缓存、目标代理和正常的校验设置执行[安装指南](../../docs/quick-start/install.md)中的固定版本安装，核对模块来源和示例应用。公开代理可用性需要单独验证。安装失败时暂停发布，保留错误记录和旧版本，避免移动已分发的标签。
