# HF 仓库工作指引

适用范围为本仓库。优先执行本轮任务的具体要求。以下路径与命令均相对于仓库根目录。

## 工作前

1. 读取当前任务、`git status --short --branch`、远端 `main` 的最新提交和相关包。保留用户改动。阶段开发从 [GitHub Issue 总索引](https://github.com/hyperf/hf/issues/65) 和对应 Issue 找目标、上期遗留、验收记录及固定提交。
2. 主仓库为 [hyperf/hf](https://github.com/hyperf/hf)，主模块为 `github.com/hyperf/hf`，根包名为 `hf`，CLI 入口为 `./cmd/hf`。根 `go.work` 包含主模块及 `labs/` 的独立模块。单模块命令用 `GOWORK=off GOTOOLCHAIN=local`。工具链矩阵以 `.github/workflows/ci.yml` 为准。
3. 按能力查找实现和现有测试。先查 `cmd/hf/main.go` 中的 CLI 语法，以及目标包导出类型。区分仓库主应用、`hf new` 生成的消费项目和实验模块。

## 修改位置

| 任务 | 路径及规则 |
| --- | --- |
| 框架实现 | 仓库根目录下的 `<能力>/`。在单一主线增量修改，同包或相邻测试包补回归，禁止按阶段复制运行时 |
| 装配 | `internal/compiler/` 解析声明和生成装配，`weaving/` 生成方法，`kernel/` 持有运行时。检查兼容已有应用的生成结果 |
| CLI 与模板 | `cmd/hf/`、`scaffold/`、`templates/`、`bundle.go`。新增依赖要验证随附运行时、独立消费项目与固定模块安装 |
| 测试输入 | 能力包的 `testdata/` 放专属夹具，`.github/checks/application/testdata/` 放跨包应用检查模板，Go 基准随被测包保存，`labs/` 放隔离协议实验，`php/runtime/` 固定 PHP 对照环境，`snowflake/testdata/` 保存 ID 向量与对照程序 |
| 面向开发者 | 根 `README.md` 只给简介和上手入口。[hyperf/hf-docs](https://github.com/hyperf/hf-docs/blob/main/README.md) 按主题维护 Go 开发手册，索引为该仓库的 `README.md`。示例从真实应用验证，写清前置条件、输出和限制。禁止阶段目录、迁移结论、验证日志及 AI 指令 |
| 阶段记录 | 在对应 GitHub Issue 维护目标、范围、判据、证据、阻塞和后续动作。保留历史提交的原模块路径、原始数据和校验清单。只将当前需要的契约和最小夹具放在能力包的 `testdata/` |
| 检查 | `.github/checks/`、`Makefile`、`.github/workflows/ci.yml`。阶段能力应有可独立运行的命令，区分离线回归和需要外部依赖的验证 |

## 编码和测试

- 新增、修改或移除功能时，必须在同一任务中更新 `hyperf/hf-docs` 的对应章节和索引，同步更新受影响的 HF 技能主题（`skills/hf-assistant/references/`）、模板、README、CHANGELOG 与相关说明。核对命令、配置、示例、预期输出和限制。技能变更先升级 `skills/catalog.version`。入口约定写在 `internal/skills/SKILL.md.tmpl`，主题对应关系在 `internal/skills/testdata/routing.json`。按旧主题名维护参考页和验收场景，在 `example-*.md` 维护可运行示例。执行 `python3 .github/checks/skills/skills-catalog.py --write` 生成唯一的 `skills/hf-assistant/SKILL.md` 和清单，复核索引与摘要。无参数运行该命令只检查差异。以根目录 `skills/` 为唯一来源，保留 `hf skills` 离线安装和 `npx skills` 发现能力。两种工具须在独立目录验证。
- 同步手册前，核对两仓身份、分支和本地改动。手册在目标仓提交并回读后，更新 `.github/workflows/ci.yml` 中的 `HF_DOCS_SHA`，用 `make handbook HF_DOCS=/path/to/hf-docs HF_DOCS_SHA=<已审阅的完整提交号>` 检查链接、示例和 Skills。只执行可信提交中的验证代码。交付说明列出两仓提交、各自的验证和回退方式。如果权限受限，保留已有内容与可用入口，在 Issue 中列出未同步章节、原因和补做步骤。
- 使用 `context.Context` 传递取消信号和调用范围。明确请求、子任务及应用资源的所有者。并发与资源改动要覆盖失败、取消、逆序释放及重复关闭。同步回调内部用 `RequestShutdown`，避免阻塞等待自身。
- 修改声明、模板或生成器后，用 `make generate` 更新主应用需要变动的生成物。不要手改 `zz_hyperf*.go` 和装配清单。运行 `GOWORK=off go run ./cmd/hf check .`，在临时目录生成独立应用验证升级或新功能。
- 先 `gofmt` 本次修改的 Go 文件，再执行 `GOWORK=off go test -race -count=1 ./<包>`。修改 Go 模块时检查 `go mod tidy -diff`，公开接口变化与 `internal/apicheck/testdata/api.txt` 比较，复核新依赖及许可。
- 除下述纯文档变更外，阶段交付前用两个目标 Go 版本分别执行 `bash .github/checks/core/check.sh`，有针对性复跑真实依赖。`make verify` 检查当前静态契约，不能代替实测。上游 PHP 对照使用固定来源和隔离目录。不得将跳过、旧记录、模拟或已知行为差异记成实测等价。
- 仅使用合成数据和明确授权的隔离服务。遵守软件许可的授权范围。不要提交令牌、凭据、数据库内容、私有配置、缓存、二进制和临时工作目录。迁移验收聚焦框架行为。

## 纯文档变更

仅修改根目录的 `README.md`、`README.zh-TW.md`、`README.en.md`、`AGENTS.md` 或 `CHANGELOG.md` 时，运行 `bash .github/checks/core/check.sh docs`，检查本地链接、代码围栏、Shell 和 JSON 示例语法及版本信息。新增或改动可运行示例时，另行验证对应命令和输出。无需为纯文档改动运行 Go 核心、竞态或服务集成测试。

CI 比较整次主线推送前后的文件，或比较 PR 的目标提交与合并结果。重命名同时检查新旧路径。差异非空且只涉及上述文档时，CI 仅运行文档检查，包括用固定版本的 `hf-docs` 核对手册链接。涉及 Skills、模板、工作流等其他文件，或差异为空、基线缺失、无法判定时，沿用常规回归。手动触发的专项不受分流影响。

## Go API 参考手册同步

公开包、类型、字段、函数、方法、常量或变量新增、改名、调整或移除时，在同一任务中更新 [API 参考手册](https://github.com/hyperf/hf-docs/tree/main/api/go) 的对应分组页和 `api/go/README.md`。同步检查手册首页、相关教程和三个语言版本的框架 README。新增分组页须从手册首页直接链接，删除或移动接口须修正旧链接并说明替代方式。

即使签名不变，默认值、错误语义、取消与并发、资源归属、事务或重试行为有变化时，也要核对 Go Doc、参考页和受影响的示例。依据实现和测试说明调用条件、返回值及失败后的处理，标明适用版本，避免把主线能力写成旧版保证。更新索引中的框架依据，使用包含所述接口的可回读提交。

在框架根目录运行以下命令，将 `HF_DOCS` 指向已核对的手册工作区。分组页用二级标题标识模块内包路径（根包为 `hf`），`text` 代码块逐行保留快照声明，允许缩进和空行。两次比较分别核对源码与快照、快照与参考页，不能代替行为验证。

~~~sh
HF_DOCS=../hf-docs
GOWORK=off GOTOOLCHAIN=local go run ./internal/apicheck -check internal/apicheck/testdata/api.txt
awk '
  /^## / {pkg = ($2 == "hf" ? "." : $2)}
  /^~~~text$/ {decl = 1; next}
  /^~~~$/ {decl = 0; next}
  decl && NF {sub(/^[[:space:]]+/, ""); print pkg "\t" $0}
' "$HF_DOCS"/api/go/*.md | LC_ALL=C sort | diff -u internal/apicheck/testdata/api.txt -
python3 "$HF_DOCS/scripts/check-links.py" --framework .
~~~

对变更的接口用 `go doc` 核对实际依赖，复跑相关用例和手册示例。按上文的两仓流程用已审阅的手册提交运行 `make handbook`，在对应 Issue 记录两仓版本、核对结果及未测边界。

## 验证入口

- `make dependencies` 在已预热依赖的主模块中离线检查包边界，并在临时目录验证直接和传递违规。需要完整图时，先准备主模块和各 labs 独立模块的依赖，运行 `python3 -B .github/checks/core/dependencies.py --base "$HF_BASE" --json`，将结果重定向到仓库外。省略 `--json` 查看差异摘要。核对实际构造来源时同时查看 `wired/manifest.json` 和 `hf explain`。
- `make starter` 覆盖随附和固定模块应用的离线选项。运行 `make starter-live` 前准备独占的 MySQL 8.4 和 Redis 8，沿用下文的 CI 端口与配置。单独运行 `python3 -B .github/checks/application/starter-options.py live` 只需上述隔离 Redis，可验证缓存读写与 Streams 重试和确认。
- `make verify` 执行本地静态检查与反例。`make check` 还运行工作区、竞态、适配器、API、独立应用和本地模块代理安装。先准备各模块所需依赖。两者均不读取相邻仓库或历史提交。
- `make parity-audit` 核对组件用例的实际执行和跳过。`make skills` 在隔离目录测安装、更新、回退、消费项目和五份示例。可用 `python3 .github/checks/skills/skills-discovery.py /path/to/hf` 对照本地 Codex 的项目与全局发现结果，单独报告模型是否实际选用了技能。CI 的 `workflow_dispatch` 可按能力选择专项。真实服务只在独立、已授权的环境执行。
- 在新建的独占 MySQL 8.4 实例（回环地址 `127.0.0.1:13306`，使用 CI 数据服务的测试配置）串行执行 `make skills-orders` 和 `make test-refunds`。前者检查退款回滚和支付重放，后者生成独立应用，检查事务提交前后的通知、工厂批次失败及 PATCH 的实际写入列。均会创建并清理测试表，禁止对业务库运行。
- 在空的独占 MySQL 8.4（`127.0.0.1:13306`）与 Redis 8（`127.0.0.1:16379`）上先运行 `make test-outbox`。使用 CI 测试配置，提前完成 `GOWORK=off GOTOOLCHAIN=local go mod download`。离线和固定模块应用都会显式建表，模拟提交及消费后进程退出，检查重投、重放和清理。已有表时停止，禁止连接业务库。
- 综合验收用同样的全新隔离服务运行 `make test-order-flow`，已包含 `make test-outbox` 场景。在临时生成的离线应用内逐个注入并恢复五处错误，再对离线和固定模块应用执行退款、账本对账与跨进程恢复。仅按约定断言失败才算检测出错误。
- 先执行 `GOWORK=off GOTOOLCHAIN=local go mod download` 预热依赖。设置 `HF_BASE=$(mktemp -d)`，用 `git worktree add --detach "$HF_BASE" 10de0a0dfe7514deb86b77adf61aee9f32fefea8` 检出引进前的提交。运行 `make test-app-compat HF_BASE="$HF_BASE"` 检查三种离线骨架和两个独立本地模块代理，确认生产入口不依赖测试包。完成后用 `git worktree remove "$HF_BASE"` 清理。此检查不发布模块。另可将 `HF_BASE` 指向 `8e0379e425c1a411c53c6b993849e15177df5672` 的独立检出，使用同一 Make 命令验证组件选项拆分前的七种应用从随附运行时升级到当前固定模块。主线推送和 PR 在影响应用时由 Go 1.27.0 自动执行，变更基线不可用时也执行。纯文档变更跳过此项。其余变更按 `.github/checks/cli/app-compat-paths.sh` 判断，保留对实验模块和历史检查的豁免。手动 data/all 专项保留三版工具链。
- 用 `make consul-interop` 和 `make nacos-interop` 分别验证 PHP Hyperf 与 Go 经真实注册中心发现后双向调用 JSON-RPC。Nacos 1.4.7 HTTP v1 使用 JDK 21，另测权重、命名空间、分组、心跳恢复和常驻客户端在查询失败、有效空表及回补时的实际去向。通过 `php/runtime/setup.sh` 准备独立的 `HYPERF_PHP_HOME`。检查会在临时目录安装额外的锁定依赖，在回环地址启动对应的单机服务，核对健康状态、实际接收端和退出清理。
- 用 `make orders-interop` 验证独立 Go 消费模块、两个 PHP 报价进程与 Nacos 策略回退、Redis 共享限流和链路实收。需要相同的 PHP 环境、JDK 21、`redis-server` 和 `redis-cli`，回环端口 16379 必须空闲。脚本只操作本次启动的 Redis，另跑共享配额与遥测专项。
- 用 `make multiplex-interop` 单独验证 PHP Hyperf 与 Go 互为多路复用 RPC 客户端和服务端。按[双向互通说明](https://github.com/hyperf/hf-docs/blob/main/services/rpc.md#在本机验证双向互通)准备隔离的 `HYPERF_PHP_HOME`。两个方向都要实际执行，`php/m5.php` 的手工回包仅验证编解码。
- `make history` 从固定提交在临时目录校验文件和复算历史。浅检出须先按 `python3 .github/checks/history/replay-history.py -h` 准备对象。需要旧版构建和故障脚本时，在完整克隆执行 `python3 .github/checks/history/replay-history.py --verify-only --worktree /new/external/path`。历史校准另需 `605c4902` 和 `04db61fd` 的固定对象，按 `python3 .github/checks/history/prepare-calibration.py -h` 准备，在完整克隆中构建。历史短测从独立的 HF historical checks 工作流启动。历史回放不能替代当前验收，不得由短测自动启动正式长测。
- 发行核查只运行 `verify`。原始 Beta 包的离线校验使用 `python3 .github/checks/release/original.py --archive /path/to/original.zip`，仅需当前检出与原始 ZIP。使用完整克隆运行同一脚本的 `--module` 或 `--private-notes`，分别从 `427945e1` 的模块声明和 `04db61fd` 的说明恢复原始信息。历史 API 比对还需要 `efcb5545` 的模块声明。下载失败、缺卷或校验不一致时停止，保留现场。

## 恢复早期验证材料

主线不再随附 `archive/`。需要查看早期评估和 M1–M3 原始文件时，先获取固定提交对象，在仓库根目录执行下列命令。请为输出选择仓库外尚不存在的目录。校验会读取原始 Git 对象并核对整份快照的 SHA-256 清单。恢复结果在 `$dest/src/archive`，保留原始模块路径和文件模式。

~~~sh
rev=605c4902d67394b73957589905a822fc78899ff1
dest="$(mktemp -d)/snapshot"
test "$(git --no-replace-objects rev-parse "$rev:src/archive")" = 151c531a5a44867a121e09da8dd4c79077762ed6 &&
  python3 -B .github/checks/history/replay-history.py --verify-only --output "$dest" &&
  (cd "$dest" && sha256sum -c --quiet SHA256SUMS)
~~~

恢复只覆盖原提交收录的材料。旧脚本另需的服务、工具链或当时未提交的文件须单独核对。当前 PHP 对照环境用 `bash php/runtime/setup.sh` 初始化。后续运行 `bash .github/checks/application/parity-php.sh` 会校验 Snowflake 上游源码，再按同一批向量和状态转换对照 Go 与 PHP。

## 注解与切面对照

- 在空的独占 MySQL 8.4（与 `make test-outbox` 同一测试配置）和 Redis 8（`127.0.0.1:16379`）上串行执行 `make test-component-examples`。仅用于临时实例。命令在独立应用中检查[组件示例](https://github.com/hyperf/hf-docs/blob/main/quick-start/testing.md#运行组件示例)，会新建并清理测试表。
- `make test-aop` 运行生成包装、编译绑定与命令行诊断的竞态测试。在应用模块运行 `hf aop check --json`，先看 `ok` 和 `compile_checked`，再区分生成包装与编译绑定。若项目要求每条编译期切面绑定都由 `aop.Require` 保护，使用 `hf aop check --strict`。仍需通过实际构建产物验证放行和拒绝路径。
- `make verify` 离线核对 `internal/acceptance/testdata/annotations/` 中的 108 包判断、声明、注册、用例和摘要，并对照当前源码中的装配位置与探针。矩阵仅评价注解和切面能力。清单中的引用不能证明切面已执行。修改结论时先复查固定版本、用例和对应源码，再通过 `python3 -B .github/checks/application/check-annotations.py --write` 重算派生列和摘要。
- Linux x86-64 下导出环境变量 `HYPERF_PHP_HOME` 为尚不存在的绝对目录，运行 `bash php/runtime/setup.sh` 和 `GOWORK=off GOTOOLCHAIN=local go mod download`。然后运行 `make annotations` 比对当前装配、固定归档、PHP 正反例和 Go 生成应用。若已有 `tag.tgz`、`master.tgz`、`swagger4.tgz`、`swagger6.tgz`，可用 `python3 -B .github/checks/application/annotation-sources.py --archives <目录>` 单独复核来源。仅在 127.0.0.1:16379 有专用临时 Redis 时运行 `make annotations-redis`。

## 阶段提交

- 目标为 `hyperf/hf` 的 `main`。按用户持续授权，完成每个阶段后自动提交并推送本阶段相关源码、测试、文档、记录和工作流。仅讨论、只读审阅或用户指定不推送时，不执行阶段发布。
- 推送前逐项核对差异和暂存文件，运行 `git diff --cached --check`。使用能说明改动范围的提交信息。检查 CI 触发条件，需要专项验证时使用工作流定义的相应标记。
- 只允许基于核对过的父提交快进更新。远端变化时先检查并整合并发变更，再复测。禁止强推、覆盖他人提交或绕过保护。不要自行打标签或发布正式版本。
- 推送后回读远端 SHA，跟踪该提交的 Actions，处理本次变更引入的失败。交付说明给出结果、提交及运行链接，明确未执行的验证和范围限制。若受阻，保留未发布改动并准确报告。

## 云端接续和阶段推进

1. 用户说“开始 M<N>”时，在云端从最新已验收主线接续。以用户本次范围、上期遗留和路线表依次确定目标，明确组件、非目标、失败场景及可观察的通过条件。先查上期功能提交和最终修正提交的 CI。若同一阶段已在主线，先检查现有运行、文档与差距，避免重复提交。仅按本次指令推进，不自动开启下一阶段。
2. 记录开发起点的完整 SHA。区分代码基线和中间的文档提交。中断恢复先读远端、阶段 Issue 和对应 SHA 的 Actions，再决定继续等待、修复或收尾。跨会话以仓库证据为准。默认直接更新 main，不另建分支或 PR，不操作个人电脑。云端无法直连时可用已授权的 GitHub 接口按固定 SHA 读写，在临时目录核对原文件和拟提交差异，由 Actions 补齐全仓验证。
3. 先补可复现用例，再改实现。尽量保留现有默认行为和公开接口，新策略按需启用。破坏兼容的方案先说明影响、迁移路径和回退方式，取得明确同意后实施。新增依赖优先隔离在可选组件。避免把实验代码、生成项目或模拟服务算作主线实现。
4. 在对应 Issue 记录上期链接、完整基线、变更、环境、命令、判据、结果、差异、遗留与回退提交。涉及迁移判定时沿用 108 个包的顺序，区分本次直接验证与历史证据。保留可长期回读的原始证据和复算程序，不能只依赖会过期的附件。不要在主线重建过程目录。
5. 收尾报告包含提交、对应运行链接、实测结果、未测边界及下一阶段建议。运行结束后才能给出最终数字。可直接引用固定 SHA 的 Actions 日志，避免为写入同一次提交的运行编号循环提交。

## 验收判据

- 工作区和独立模块按各自选版运行。静态定义只说明能找到入口。需要跨包验收的行为，在阶段 Issue 写明责任组件、环境、正常结果、最小反例和未测边界。离线必跑的子例在 `support.py` 维护，日常竞态与对应专项共用。外部服务用例按独立环境验收。变异只在临时副本执行，只认预先指定的业务断言，编译错误、跳过和超时单独归类。

- 纯文档变更按上文验收。其余变更运行静态契约、文档和 CI 矩阵中的工作区、核心、适配器、生成应用回归，记录当前矩阵版本。代码变更增加直接受影响的专项、竞态和错误路径。依赖服务变更用隔离实例验证成功、故障和恢复。CLI、模板和模块变更验证独立消费项目、固定版本和失败后文件状态。纯审计校验输入来源、逐行证据、分类与汇总，可复用未改动的 API 快照。
- 固定 PHP 参照版本及归档标识，列出对照输入、可观察结果和已知不同。矩阵使用完整迁移、部分迁移、Go 原生替代、无需迁移、尚未实现五类。完整迁移须有明确的上游职责范围和可复核行为对照。原生替代给出 Go 路径、验证及限制。无需迁移说明消失的运行时前提。证据不足时保留缺口，不能据文件数或测试通过率推导迁移比例。
- 逐项区分本轮实测、历史实测、静态核对、模拟和未验证。对照预期测试清单核实实际执行，跳过、取消、缺项均不得计入通过数。按最终提交核对工作流结论和各必需任务。修复后复跑并跟到结束，不跨提交拼接结果。若仅剩外部阻塞，列出失败步骤、已完成项与可恢复入口。
- 主线阶段验收与版本发行独立。常规开发不触发写入型发行操作，不改可见性。打标签、发布预览版或正式版须另有明确授权，按独立发行流程核对获准版本、固定提交及产物。阶段通过不代表已经发布或达到稳定版标准。
