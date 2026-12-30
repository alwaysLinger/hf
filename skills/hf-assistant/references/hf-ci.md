# 让独立应用的验收可复现

让独立项目每次合并都能验证？线上制品核对选 [hf-deployment](hf-deployment.md)。

Validate generated HF wiring, Go toolchains and pinned module consumption in CI.

## 实施步骤

1. 按 go.mod 最低版和项目流程选工具链，候选版单列。记录 `go env GOVERSION GOWORK` 和 `hf version`，锁定构建工具及依赖。独立消费项目先 `GOWORK=off GOTOOLCHAIN=local hf check .`，不要先生成掩盖过期文件。
2. 干净副本中生成再比对受管文件、未跟踪项及 `go mod tidy -diff`。区分随附运行时与固定版本消费，均需编译测试。框架仓库另保留自身工作区验证。竞态需要支持平台和 C 编译器，切面用 hf go 路径。

在 HF 框架源码中，分别核对 `make workspace` 和 `make test` 的实际选版、顶层用例与必跑子例。仅看父用例通过会漏掉跳过的子例。用公开行为的最小反例检查门槛是否生效。构建失败和超时单列，真实服务另核对同一版本的专项结果。

## 核验

在目标版本运行 `go env GOVERSION GOWORK`，在各任务的实际工作目录分别记录工具链与工作区。

## 场景一 · 原样消费

- 前置 独立临时目录、已解析的精确模块版本及匹配 Go 工具链。
- 操作 `hf new --preset minimal --require "$version" demo example.org/demo`，进入 demo 关闭工作区，跑 `hf check .`、`go test -race -count=1 ./...` 和 `hf build .`。若支持覆盖，记录旧摘要，在临时 `dist/` 添加无关文件，执行 `hf build --force .`。
- 预期 无框架工作树替换，构建输出可验证，逐版本记录运行测试名，零测试不能算行为覆盖。覆盖检查应报错，旧摘要与目录内容保持不变。
- 失败与清理 比对模块来源、缓存和工具链，销毁临时目录。

## 场景二 · 暴露污染

- 前置 测试应用在本地 go.work 下可构建，另备隔离缓存。
- 操作 移走测试用本地替换来源，在空缓存用 `GOWORK=off GOPROXY=off hf check --json .`。另令一项必测用例跳过，查 go test -json。
- 预期 依赖不可用时明确失败。即使进程成功，验收清单也要识别 skip 或漏跑。
- 失败与清理 恢复隔离副本，按每个提交的实际作业重测，不拼接不同提交结论。

主线手册 · [应用测试](https://github.com/hyperf/hf-docs/blob/main/quick-start/testing.md)
