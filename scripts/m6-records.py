"""Generate or verify the M6 overlay from the M5 component list."""
import argparse
import csv
import io
from pathlib import Path

root = Path(__file__).resolve().parents[1]
out = root / "plans/m6"
# package | implementation | record | tested behavior | remaining boundary
scope = """websocket-server|websocket|connections|并发写、断线拒绝、Redis 跨实例推送和 1001 排空|Pub/Sub 不持久化，未验证跨主机容量
websocket-client|websocket/client.go|connections|重连预算、心跳、分片限长与按消息 ID 去重|单运行窗口，断点续读由业务负责
socketio-server|socketio|connections|官方 2.5.0 与 Hyperf 客户端实测，命名空间、房间、ACK 和广播|EIO3 直连 WebSocket，广播含发送者，未支持轮询及二进制附件
graphql|graphql|portal|变量、别名去重、单请求批加载、空值和字段错误，订单租户隔离|显式 schema，未做 GraphQLite 注解转换和查询成本治理
swagger|swagger|portal|按服务生成两份 OpenAPI 3.0.3，独立校验器、字段可空性及错误码|显式契约，仅覆盖两个入口，无自动推断与 UI
elasticsearch|elasticsearch|storage|8.17.0 严格映射、混合批量结果、查询和传输资源所有权|单节点，无全集群发现或通用 DSL
scout|scout|storage|MySQL 回滚与删除提交联动，版本墓碑和别名切换|显式提交回调，生产需补偿投递与重建期间的增量处理
filesystem|filesystem|storage|本地流式替换与 RustFS 预签名写读删、错误签名|签名由外部提供，未测公有云、ACL 或分片上传
watcher|watcher|portal|生成文件过滤、变更合并、删除与进程先排空后重启|轮询文件内容，只管理直接子进程
carbon|carbon|presentation|微秒 UTC、零时间、日历加天，PHP 引用与 Go 值语义差异|无可变对象共享或完整 Carbon API
constants|constants|presentation|类型化消息键、稳定编码和未知值回退|显式注册，未读取 PHP 注解
rpn|rpn|presentation|十进制逐步截断、绑定和除零错误，单项绑定行为不同|支持四则及索引绑定，限制长度与精度
translation|translation|presentation|语言包导入、占位符、复数，区域缺词优先回退至基础语言|PHP 语言包需先导出，复数规则有限
view|view|presentation|并发渲染、默认 HTML 转义与链接协议过滤，订单凭据落盘|进程内缓存，同步渲染，模板需可信
view-engine|viewengine|presentation|PHP Blade 实编译对照，支持简单变量、布尔条件、具名包含|拒绝 PHP、原样输出与组件槽位，复杂指令手动重写"""
entries = {"hyperf/"+key:rest for key,*rest in (x.split("|") for x in scope.splitlines())}
checks = {
 "connections":["TestConcurrentPushAndShutdown","TestShutdownBounded","TestLimitsAndOrigin","TestReconnectDeduplicatesAndStops","TestHeartbeatAndCancel","TestLiveRedisPush","TestRetryBudgetAndConsumerFailure","TestFragmentedInputIsBounded","TestNamespaceRoomAndACK","TestRejectProtocolMismatch","TestLiveSocketIOClient","TestLiveHyperfClient","receipt=42","Hyperf WebSocketClient"],
 "portal":["TestBatchAndPartialError","TestEndpointLimits","TestServiceIsolation","TestReload","TestInvalidChild","TestPortalDisabled","TestOpenAPI","TestLivePortal","SIGTERM drained both with 1001","orders.openapi.json: OK","portal.openapi.json: OK"],
 "storage":["TestBulkProtocol","TestClientOwnership","TestSnapshot","TestLiveMySQLAfterCommit","TestLiveElasticsearch","TestLocal","TestSignedURLPolicy","TestLiveS3","bulk=201+400","MySQL -> Elasticsearch","196608 bytes"],
 "presentation":["TestWireTime","TestCalendarDays","TestStableCodeAndUnknown","TestDecimalScaleAndBindings","TestRejectInvalid","TestImportFallbackAndPlaceholder","TestChoiceAndIsolation","TestConcurrentEscapingAndBuffer","TestHyperfPresentation","TestBladeIncludes","TestUnsupportedBlade","matched 8 fields","asserted delta alias","asserted delta binding","asserted delta region","asserted delta link"],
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
    rows=read_csv(next((out.parent/"m5").glob("*108*csv")))
    sources=read_csv(out/"sources.csv")
    if len(rows)!=108 or len({r["Composer 包"] for r in rows})!=108 or len(entries)!=15 or len(sources)!=15:
        raise SystemExit("component count mismatch")
    if {r["Composer 包"] for r in sources}!=set(entries) or {r["Composer 包"] for r in rows if r["阶段"]=="M6"}!=set(entries):
        raise SystemExit("M6 component set changed")
    if sum(int(s["源文件数"]) for s in sources)!=272 or len({s["在线文档"] for s in sources})!=15:
        raise SystemExit("M6 source count mismatch")
    for s in sources:
        if int(s["源文件数"])<=0 or len(s["源码摘要"])!=64 or not s["在线 SHA256"] or s["在线 SHA256"]!=s["固定 SHA256"]:
            raise SystemExit("Review documentation or source drift for "+s["Composer 包"])
    buf=io.StringIO()
    w=csv.writer(buf,lineterminator="\n")
    w.writerow(["阶段","Composer 包","领域","关键能力","M6 范围","源码","实测与对照","剩余边界","Go 1.26.12","Go 1.27.0","原始文档"])
    for r in rows:
        key=r["Composer 包"]
        status=["沿用前轮",*[r[k] for k in ("源码","实测与对照","剩余边界","Go 1.26.12","Go 1.27.0")]]
        if key in entries:
            pkg,group,result,limit=entries[key]
            if not (root/"src"/pkg).exists():
                raise SystemExit(pkg)
            status=["分项验证","src/"+pkg,result,limit,*[f"plans/m6/{group}-go{v}.txt" for v in (126,127)]]
        w.writerow([*[r[k] for k in ("阶段","Composer 包","领域","关键能力")],*status,r["原始文档"]])
    return buf.getvalue()

if __name__=="__main__":
    parser=argparse.ArgumentParser()
    parser.add_argument("--check",action="store_true")
    args=parser.parse_args()
    body=verify()
    target=out/"Hyperf_Go_M6_108组件迁移进度.csv"
    if args.check:
        if body!=target.read_text(encoding="utf-8-sig"):
            raise SystemExit("Stale M6 matrix. Run python3 scripts/m6-records.py")
    else:
        target.write_text(body,encoding="utf-8-sig")
    print("M6: 108 components, 15 scopes, 8 dual-version records and 15 source entries checked")
