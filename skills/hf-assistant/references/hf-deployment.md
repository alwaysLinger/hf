# 从独立制品预检、停机与回退

交付不依赖源码工作区的应用？只定位旧命令选 [hf-debug](hf-debug.md)。

Build, preflight and roll back an HF binary without a source workspace.

## 实施步骤

1. 确认 `hf doctor .` 和 `hf check .` 后在无 dist 的构建副本运行 `hf build .`。连同 `SHA256SUMS` 验证制品。容器核对目标架构、CGO 动态库、证书和时区，配置与凭据从只读挂载提供，保留旧制品和相容配置。
2. 先用 `hf help build` 确认是否支持覆盖。默认构建拒绝已有 `dist/`。仅在确认可替换的构建副本中运行 `hf build --force .`（简写 `-f`）。要求旧目录仅含普通文件 `app` 和匹配的 `SHA256SUMS`，拒绝符号链接与额外文件。编译失败保留旧版，替换失败时核实回滚结果。替换期间目录可能短暂不可用，勿直接覆盖线上目录。
3. `./dist/app --help --json` 和 `./dist/app version --json` 可离线核对，注意 init 或重名业务命令。仅项目支持时运行 `./dist/app app preflight`，它会装配并检查依赖。先让替代实例就绪并撤下旧地址。将 HTTP 入口的 503 与实际业务处理次数分开核对，留足在途处理和清理时间，回退前检查数据库兼容性。
4. 若直接挂载 `*rpc.Server` 提供 HTTP 服务，调用 `srv.BeginHTTPDrain()`。若为 Consul 配置了 HTTP 检查，独立服务还需让同端口的就绪路径返回 503。`app.HTTP` 的 `/readyz` 则随 `app.BeginDrain()` 切换。等待节点刷新期间继续拒绝旧地址上的新请求。在处理器外限时等待响应写回，再用剩余预算调用 `http.Server.Shutdown`。共享端口时确认其他路由也能停服。强制关闭可能截断响应，退出前确认处理器已停止。
5. 独立 TCP 监听器不受 HTTP 摘流控制。对 `rpc.Server` 调用 `BeginTCPDrain()`，对 `rpc.MultiplexServer` 调用 `BeginDrain()`。先通知所有监听器，再在处理器之外按同一停机预算等待各完成通道关闭。完成或超时后取消 `ServeTCP` 的上下文并等待它返回。过早取消可能截断在途响应，处理器也必须响应取消。参见 [hf-rpc](hf-rpc.md)。

## 核验

在目标版本运行 `hf help build`，确认实际输出路径与构建参数。

## 场景一 · 无工作树启动

- 前置 在独立 minimal 应用中用 `hf build .` 构建。确认支持覆盖后用 `hf build -f --json .` 重建，核对返回的 sha256。临时运行目录只保留制品与挂载配置。
- 操作 在部署副本用 `sha256sum -c SHA256SUMS`，检查 `./app --help`。按模板设置 HF_CONFIG_DIR、HF_ENV=production、HF_CFG__APP__NAME 后 `./app app preflight`。
- 预期 校验通过，帮助无需外部依赖，预检成功且不监听。另启动服务核对 /healthz 与 /readyz。
- 失败与清理 核对环境名和挂载，停止服务，不复制开发凭据。

## 场景二 · 故障与回退

- 前置 有真实隔离 Redis 依赖的服务，准备上一版已验证程序和配置。
- 操作 撤销测试依赖运行 `./app app preflight`，恢复后启动并发在途请求，摘流后发 SIGTERM，切回上一版再预检。
- 预期 故障预检非零，退出满足预算，旧版命令按自身能力核对，恢复后就绪且无重复工作。
- 失败与清理 未通过则保持摘流，恢复依赖和授权配置，核实子进程与监听均已释放。

## PHP 对照边界

- Go 原生替代 · `hyperf/phar`

主线手册 · [构建、部署与优雅停机](https://github.com/hyperf/hf-docs/blob/main/services/deployment.md)
