# 本地开发进程与重建

开发时怎么同时跑服务与任务？生产启动与停机选 [hf-deployment](hf-deployment.md)。

Run HF dev with a companion worker and diagnose hot reload.

## 实施步骤

1. 确认 `hf list --app` 中存在伴随命令，再选 `hf dev --with 'jobs run'` 消费可靠任务或 `--with 'jobs work'` 消费普通任务。单次服务用 `hf serve 127.0.0.1:8080`，任意子进程监听用 `hf watch . -- go test ./...`，不混用三套启动逻辑。
2. 跟踪源码、模板、模块文件和有效配置目录的 JSON 变更。环境变量变化需重启工具。初次编译失败直接退出，重建失败看旧进程是否仍服务。成功编译后先停旧再启新，不能假定零中断。

## 核验

在目标版本运行 `hf help dev`，对照进程组合与实际应用命令，避免直接启动未知后台任务。

## 场景一 · 同时运行服务与任务

- 前置 有 `jobs run` 的开发副本，独享空 Redis 队列。
- 操作 `HF_HTTP_ADDR=127.0.0.1:8080 hf dev --with 'jobs run'`，查询 `/healthz`，修改有效配置 JSON，等新监听后复查。
- 预期 服务可达，伴随进程随配置修改重启，Ctrl+C 后均退出。
- 失败与清理 记录进程树，仅停止自身子进程，恢复配置和隔离队列。

## 场景二 · 失败重建与冲突

- 前置 最小应用及可回退业务文件。
- 操作 启动 `hf dev`，临时制造 Go 语法错误，恢复后再保存。保持首个占用该地址，用另一开发副本尝试启动同地址的第二个服务。
- 预期 重建失败时旧版仍响应，修复后切换，第二副本启动失败且首个不受影响。
- 失败与清理 核对监听者 PID，撤销语法改动，关闭测试进程并验证端口释放。

## PHP 对照边界

- 部分迁移 · `hyperf/watcher`

主线手册 · [hf 命令行](https://github.com/hyperf/hf-docs/blob/main/quick-start/cli.md)
