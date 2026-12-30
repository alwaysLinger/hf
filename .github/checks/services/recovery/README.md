# 同机 HTTP 与 RPC 故障恢复验证

在空闲的 Linux amd64 临时环境中用 Go 1.27.0 运行。只使用合成请求。预先安装 Go、Python 3、curl、dpkg、unzip 和常规 Linux 工具。仓库根目录执行以下命令。准备脚本在新目录解压已校验的 Redis 8.0.2 和 Consul 1.20.6，不安装系统服务。

```bash
set -euo pipefail
export GOWORK=off GOTOOLCHAIN=local
d=$(mktemp -d)
r=.github/checks/services/recovery
go mod download
go test -race -count=1 "./$r"
bash "$r/prepare.sh" "$d/deps"
source "$d/deps/env.sh"
bash "$r/run.sh" "$d/evidence" score
```

离线快速验证可在模块缓存就绪后直接运行 `bash "$r/run.sh" "$d/contract" contract`，只测本地对照。两轮 `rehearse` 只供调试。正式 `score` 使用非竞态构建、每进程一个 Go 逻辑处理器和独立回环服务，先对照再注入故障。两组各 2,175 个计划请求。按[预登记预算](https://github.com/hyperf/hf/issues/159#issuecomment-8224606556)逐段判定，漏发或迟发照录，超限即失败。进程异常、缺少数据、构建或校验出错都不能计为通过。

保留整个证据目录和对应提交。先核对 `build.txt`、`contracts.log` 和 `runner.log`，再查看分段报告 `report.txt`。用以下命令独立复算，三项均须通过。反例只在内存中修改副本。

```bash
python3 -B "$r/verify.py" "$d/evidence" score
python3 -B "$r/trace.py" "$d/evidence"
python3 -B "$r/mutations.py" "$d/evidence" score
```

在两组目录内按请求 ID 关联 `samples`、`http-wire`、`gateway`、`rpc-wire`、`receipts`、`peer-wire` 和 `executions` 的 JSONL 记录。重试还要对照 Traceparent 中的尝试 ID。不要用异步日志的写入顺序推断传输顺序。调用方超时无法证明对端未执行。检查 `timing.txt` 中的切段间隔，若切回前已过冷却期，不能据此推断探测提前成功。共享宿主调度迟到也计入失败，诊断时另用空载对照，不能扣除抖动或拼接不同轮次。
