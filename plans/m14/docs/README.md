# M14 · 配置热更新与跨进程观测

[配置与回滚](config.md) · [指标和日志](signals.md) · [OpenTelemetry 接入](otlp.md) · [验证结果](../README.md) · [示例代码](../../../src/modules/checkout/observe.go)

用一笔订单回执验证两件事。运维人员可以在进程运行时切换开关和超时预算，配置错误时保留上一个有效版本。开发者可以从 HTTP 请求一路查到异步消费，即使消费者在请求结束后才启动。

在仓库根目录执行 `make observe` 可先运行本地竞态测试和离线应用。`make config-centers` 启动隔离的 etcd、Nacos 和 Apollo 实例。`make observe-live` 使用[可丢弃的 MySQL 和 Redis 测试环境](../../m4/docs/infra/README.md)，自动下载并校验 Collector，运行[端到端断言](../../../scripts/m14-flow.py)。后两条命令面向 Linux amd64。

## 手动运行一笔回执

使用空的本机 MySQL 8.4（端口 13306、测试库 `m3test`）和 Redis（端口 16379、DB 0）。以下 Bash 命令在同一个终端中依次执行，需要 Go、Python 3 和 curl。先准备示例数据和策略文件。

~~~bash
export GOWORK=off M3_DB_PORT=13306
work=$(mktemp -d)
go build -o "$work/shop" ./src/cmd/shop
(
  cd src
  go run ./cmd/bridge init
  echo '{"id":"9901","tenant":"demo","note":null,"amount":"12.3400","placed_at":"2026-12-24 10:00:00.123456","payload":{},"version":1}' | go run ./cmd/bridge write
)
export HF_POLICY_KIND=file HF_POLICY_SOURCE="$work/policy.json"
export HF_POLICY_TOKEN="$(python3 -c 'import secrets; print(secrets.token_hex(24))')"
export HF_RPC_NODES='[{"url":"http://127.0.0.1:19531/rpc","weight":1}]'
printf '%s\n' '{"enabled":true,"timeout_ms":1200}' > "$HF_POLICY_SOURCE"
~~~

默认开启日志和指标。如果已启动本机 Collector，在启动三个进程前设置 `export OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=http://127.0.0.1:4318/v1/traces`。每个进程有独立的 SDK provider，服务名分别是 `shop.orders`、`shop.worker` 和 `shop.gateway`。

~~~bash
"$work/shop" observe orders 127.0.0.1:19531 2>"$work/orders.log" & orders=$!
"$work/shop" observe worker 127.0.0.1:19532 2>"$work/worker.log" & worker=$!
"$work/shop" observe gateway 127.0.0.1:19530 2>"$work/gateway.log" & gateway=$!
url=http://127.0.0.1:19530
for port in 19530 19531 19532; do
  curl --retry 8 --retry-connrefused --retry-delay 1 -fsS "http://127.0.0.1:$port/metrics" >/dev/null
done
job=$(curl -fsS -X POST -H 'X-Request-ID: demo-14' "$url/receipts/9901" |
  python3 -c 'import json,sys; print(json.load(sys.stdin)["job"])')
curl -fsS --retry 10 --retry-delay 1 --retry-all-errors "$url/results/$job"
echo
grep -h 'demo-14' "$work"/*.log
~~~

`202` 返回任务 ID 和本次使用的策略版本。通过 `GET /results/{job}` 读取 `{"id":"9901","amount":"12.3400","version":1}`，结果尚未写入或已过期时返回 `404`。回执按任务 ID 使用 Redis SET NX 保存 24 小时。重新提交 HTTP 请求会生成新任务。发布结果不确定时返回 `503`，不能据此假定队列中没有任务。

## 关闭、回滚、恢复

`GET /policy` 只返回版本列表和固定状态。第一个版本是当前版本。下面将启用的 A 改为停用的 B，再从 B 回到 A。文件内容仍是 B，只有调用恢复后网关才再次跟随它。

~~~bash
control() {
  curl -fsS -H "Authorization: Bearer $HF_POLICY_TOKEN" "$@" "$url/policy"
}
current_version() {
  control | python3 -c 'import json,sys; print(json.load(sys.stdin)["versions"][0])'
}
a=$(current_version)
printf '%s\n' '{"enabled":false,"timeout_ms":900}' > "$work/next"
mv "$work/next" "$HF_POLICY_SOURCE"
for i in {1..30}; do
  b=$(current_version)
  if [ "$a" != "$b" ]; then break; fi
  sleep 0.1
done
curl -sS -o /dev/null -w '%{http_code}\n' -X POST "$url/receipts/9901"
control --json "{\"expected\":\"$b\",\"rollback\":\"$a\"}"
control --json "{\"expected\":\"$a\",\"resume\":true}"
kill -TERM "$gateway" "$orders" "$worker"
wait "$gateway" "$orders" "$worker"
unset HF_POLICY_TOKEN HF_POLICY_SOURCE HF_POLICY_KIND HF_RPC_NODES
~~~

预期先看到 `503`，随后 `pinned` 由 `true` 变为 `false`。`expected` 过期或回滚目标不在历史中返回 `409`。恢复时来源不可用或不合法返回 `503`，继续使用固定版本。管理接口只在令牌至少 32 字节时启用，缺少有效授权返回 `403`。示例限制回环访问，业务路由和指标接口没有额外鉴权，请勿直接暴露到公网。

## 接入配置中心

网关每次请求只读一次策略快照，运行中切换只影响后续请求。策略必须恰好包含 `enabled` 和 `timeout_ms`。超时为 50 至 1,500 的整数毫秒，覆盖 RPC 和发布。Apollo 可以使用 `"true"`、`"1200"` 这样的规范字符串。启动时没有合法配置会拒绝启动。

| `HF_POLICY_KIND` | `HF_POLICY_SOURCE` 示例 | 读取位置 | 两次尝试间隔 |
| --- | --- | --- | --- |
| `file`（默认） | `/tmp/receipts.json` | 完整 JSON 文件 | 200 ms |
| `etcd` | `http://127.0.0.1:2379` | `/hyperf/receipts` | 2 s |
| `nacos` | `http://127.0.0.1:8848` | `DEFAULT_GROUP` 下的 `receipts.json` | 2 s |
| `apollo` | `http://127.0.0.1:8080` | `shop/default/receipts` | 2 s |

网关保留最近 8 个有效版本，固定期间跳过轮询。重启会丢失本地历史和固定状态。需要多实例一起恢复时，应重新发布源端配置，并逐个核对当前版本。

## 如何查一条链路

1. 分别抓取三个端口的 `/metrics`。按 `role` 查看操作总数、错误和耗时桶。RPC 逻辑调用和网络尝试各计一次，不能把各角色之和当作请求量。
2. 用请求编号从 JSON 日志中找到 `trace_id`，在 Collector 下游查询同一 ID。`http` 有两个子节点。`client → attempt → server → sql` 负责读订单，`producer → consumer → redis` 负责投递与写入回执。
3. 传入未采样的 `traceparent` 时，日志和指标仍然更新。没有开启 OTLP 时也可以按 `span_id`、`parent_span_id` 对照日志。采样、批量发送及失败边界见 [OTLP 导出](otlp.md)。

框架提供 `telemetry.Measure` 和显式接入点。本例跟踪订单摘要查询和回执写入，不会自动拦截项目中的所有 SQL 或 Redis 命令。离线模板包含配置中心和标准库观测接口，接入 SDK 的应用需引入主模块下的 `src/telemetry/otel` 和 `src/telemetry/otlp`。

## 上游对照

[Hyperf 在线文档](https://hyperf.wiki/3.2/) · [配置中心](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/config-center.md) · [链路追踪](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/tracer.md) · [指标](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/metric.md) · [日志](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/logger.md) · [OTLP 规范](https://opentelemetry.io/docs/specs/otlp/) · [Collector 配置](https://opentelemetry.io/docs/collector/configuration/)
