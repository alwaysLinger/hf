"""Generate or verify the M5 overlay from the M4-B component list."""
import argparse
import csv
import io
from pathlib import Path

root = Path(__file__).resolve().parents[1]
out = root / "plans/m5"
# package | implementation | record | tested behavior | remaining boundary
scope = """socket|rpc/tcp.go|rpc|真实 TCP 读写、超时、重连和停机|不提供通用 Swoole Socket API
protocol|protocol/frame.go|rpc|大端长度前缀，分片、短写、超长和截断|不处理原生 PHP 对象编码
guzzle|rpc/client.go|rpc|HTTP 连接复用、断线重连、拒绝重定向及写重试|受限 RPC 消息体，未覆盖流式上传
http2-client|httpclient|grpc|TLS h2 同连接 3 个流，取消隔离与 trailers|未测 GOAWAY 风暴及过载上限
rpc|rpc|rpc|JSON-RPC ID 与上下文分离，子调用缩短剩余预算|不接受批处理和无 ID 通知
rpc-client|rpc/client.go|rpc|同 ID 跨进程，业务错误与传输错误分别处理|显式调用，未实现动态代理
rpc-server|rpc/server.go|rpc|路由、参数、panic、响应大小与错误映射|需显式注册与校验参数
json-rpc|rpc|rpc|PHP 与 Go 经 HTTP 双向调用，原版 PHP TCP 客户端连续调用 Go|HTTP 侧用真实格式化器与轻量收发夹具
rpc-multiplex|protocol/mux.go|rpc|真实 PHP 封包，心跳、乱序、extra 与 error.data|仅客户端与 JSON 分支，重连由调用方发起
grpc|grpc/frame.go|grpc|Hyperf 报文逐字节匹配，拒绝长度不符|单帧解析器未实现压缩
grpc-client|grpc/grpc.go|grpc|Go 调 PHP，成功、未找到、截止时间、请求 ID|未验收双向流和生产证书
grpc-server|grpc/grpc.go|grpc|PHP 调 Go，状态码、超时、请求 ID、生成服务|需区分 RST_STREAM 取消与 grpc-status
resource-grpc|grpc/frame.go|grpc|映射字段、64 位编号、嵌套和失败保留原值|未覆盖任意 ORM 关系和所有字段类型
load-balancer|discovery/pool.go|discovery|权重 3:1 配比一致，顺序不同，节点池独立|未覆盖会话粘滞
service-governance|discovery|discovery|快照替换、空列表摘除、迟到响应保护、停机注销|无跨区容灾保证
service-governance-consul|discovery/consul.go|discovery|注册、健康摘除与注销，实服务结果见 M5 CI|本机只测 HTTP 协议桩
service-governance-nacos|discovery/nacos.go|discovery|Nacos 1.4.7 注册、心跳与注销，PHP 读 Go 节点|仅 HTTP v1，未覆盖 v2 长连接
consul|discovery/consul.go|discovery|KV 读写，真实单节点执行见 M5 CI|未实现索引阻塞订阅
etcd|configcenter/etcd.go|config|etcd 3.5.21 前缀、修订、租约发放与撤销|未覆盖压缩后的增量 Watch
nacos|discovery/nacos.go|discovery|Nacos 注册与按协议过滤，权重归一化|未测多个服务端和鉴权续期
retry|governance|rpc|总次数、幂等限制、退避与截止取消|幂等性由业务声明
circuit-breaker|governance|rpc|连续失败熔断、单探针半开、迟到隔离|按策略实例统计，无分布式窗口
rate-limit|governance|rpc|进程内令牌桶，实际尝试逐次扣减|每实例独立，拒绝不排队
config-center|configcenter/center.go|config|版本校验，错误保留最近一次成功值，支持回滚|应用自行决定能否继续使用旧值
config-apollo|configcenter/sources.go|config|真实 Apollo 2.4.0 的 200、304 与通知变更|H2 内存库，未测多命名空间合并
config-etcd|configcenter/etcd.go|config|etcd 修订变更，非法节点拒绝，合法空数组摘流|按快照拉取，不承诺逐事件送达
config-nacos|configcenter/sources.go|config|真实 Nacos 1.4.7 两次配置变更与重复去除|未测多节点长轮询
config-zookeeper|configcenter/sources.go|config|真实 ZooKeeper 3.8.4 经官方 Java CLI 读两次 mzxid|依赖注入读取函数，未实现原生会话与 Watch
metric|telemetry|rpc|延迟累计桶、调用错误计数、无采样时仍计数|进程内统计，无持久化或后端导出
tracer|telemetry|rpc|请求三段关联，消息经编码和协程保留父链且丢弃原截止时间|可选消息包装，未对接 OTLP"""
entries = {"hyperf/"+key:rest for key,*rest in (x.split("|") for x in scope.splitlines())}
checks = {
 "rpc":["TestTCPReconnect","TestTCPReadTimeout","TestMultiplex","TestHyperfMultiplex","TestDeadlineOpensCircuit","TestSnapshotFailover","TestRPCConsumer","TestDelayedTrace","3 linked Go spans","errors=5","Hyperf JsonRpcTransporter -> Go TCP: 2/2"],
 "grpc":["TestGeneratedService","TestHTTP2Multiplex","Hyperf BaseClient -> grpc-go","[8,-3,8,null]","grpc-go -> Hyperf CoreMiddleware + ResponseEmitter","Go rejected"],
 "discovery":["Hyperf RoundRobin two instances=AB","smooth 3:1=AABAAABA","TestLateRefreshCannotRestoreDrainedPool","TestConsul","TestLiveNacos","Hyperf NacosDriver read Go service"],
 "config":["TestLiveNacos","TestLiveEtcd","TestLiveEtcdRouting","TestLiveApollo","TestLiveZooKeeper","Hyperf KV: modRevision","explicit empty drained"],
}

def read_csv(p):
    with p.open(encoding="utf-8-sig") as f:
        return list(csv.DictReader(f))

def verify():
    for group,terms in checks.items():
        for tag,version in (("126","1.26.12"),("127","1.27.0")):
            file=out/f"{group}-go{tag}.txt"
            raw=file.read_text()
            need=["--- PASS: "+v+" " if v.startswith("Test") else v for v in terms]
            missing=[v for v in [*need,"go version go"+version] if v not in raw]
            if missing or "FAIL" in raw or "--- SKIP" in raw:
                raise SystemExit(f"{file.name}: review results {missing}")
    rows=read_csv(next((out.parent/"m4-b").glob("*108*csv")))
    sources=read_csv(out/"sources.csv")
    if len(rows)!=108 or len({r["Composer 包"] for r in rows})!=108 or len(entries)!=30 or len(sources)!=30:
        raise SystemExit("component count mismatch")
    if {r["Composer 包"] for r in sources}!=set(entries) or {r["Composer 包"] for r in rows if r["阶段"]=="M5"}!=set(entries):
        raise SystemExit("M5 component set changed")
    for s in sources:
        if int(s["源文件数"])<=0 or len(s["源码摘要"])!=64 or not s["在线 SHA256"] or s["在线 SHA256"]!=s["固定 SHA256"]:
            raise SystemExit("Review documentation or source drift for "+s["Composer 包"])
    buf=io.StringIO()
    w=csv.writer(buf,lineterminator="\n")
    w.writerow(["阶段","Composer 包","领域","关键能力","M5 范围","源码","实测与对照","剩余边界","Go 1.26.12","Go 1.27.0","原始文档"])
    for r in rows:
        key=r["Composer 包"]
        status=["沿用前轮",*[r[k] for k in ("源码","验证结果","剩余边界","Go 1.26.12","Go 1.27.0")]]
        if key in entries:
            pkg,group,result,limit=entries[key]
            if not (root/"src"/pkg).exists():
                raise SystemExit(pkg)
            status=["分项验证","src/"+pkg,result,limit,*[f"plans/m5/{group}-go{v}.txt" for v in (126,127)]]
        w.writerow([*[r[k] for k in ("阶段","Composer 包","领域","关键能力")],*status,r["原始文档"]])
    return buf.getvalue()

if __name__=="__main__":
    parser=argparse.ArgumentParser()
    parser.add_argument("--check",action="store_true")
    args=parser.parse_args()
    body=verify()
    target=out/"Hyperf_Go_M5_108组件迁移进度.csv"
    if args.check:
        if body!=target.read_text(encoding="utf-8-sig"):
            raise SystemExit("Stale M5 matrix. Run python3 scripts/m5-records.py")
    else:
        target.write_text(body,encoding="utf-8-sig")
    print("M5: 108 components, 30 scopes, 8 dual-version records and 30 source entries checked")
