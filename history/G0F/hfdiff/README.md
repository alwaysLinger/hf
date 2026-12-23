# hfdiff 0.1.0-alpha.1

一个用于 PHP → Go 迁移验收的离线命令。给它两份 JSON 数组，核对接口响应、业务记录或停写时积压的通知。命令只读本地文件，无需接入项目运行时或服务账号。名称和模块地址为本地试用占位，尚未公开发布或授予开源许可。

## 先跑一个成功和一个失败

使用 Go 1.26 或 1.27，从本目录执行。命令只依赖 Go 标准库。Linux 与 Bash 已实测。

~~~bash
export GOWORK=off GOTOOLCHAIN=local GOPROXY=off
go test ./...
go build -trimpath -buildvcs=false -o ./hfdiff .
./hfdiff version
./hfdiff http examples/php.json examples/go-kit.json
./hfdiff http --paths examples/php.json examples/go-old.json
~~~

最后一条预期退出 1。第三条记录的 Content-Type 缺少 charset 参数。更多正反例可执行 `bash smoke.sh`，内含 8 个自动检查。不要用 go run 代替二进制接入 CI，它不能保留这里的 1、2 两种失败码。

## 输出怎么看

| 退出码 | 结论 | 建议 |
| --- | --- | --- |
| 0 | pass，按所选规则一致 | 继续下一项验收 |
| 1 | different，有差异 | 按 source、target 找原数组中的记录，先确认差异是否符合业务预期 |
| 2 | invalid，文件、格式、主键或请求不可比 | 调整输入后重跑，不能计为业务验证通过 |

标准输出为一个 JSON 对象。source_rows 和 target_rows 为进入比对阶段的数组长度，读取失败时均可为 0。details 中 source 与 target 是从 1 开始的记录序号，单边缺失时仅显示存在的一边。issues 是诊断条数，最多展开 100 条。每行 rows 只报告首个不同位置，每条 HTTP 响应最多分别报告状态、媒体类型和正文各一处。drain 一行可有多个诊断。输入错误会提前结束。

~~~json
{"mode":"http","outcome":"different","source_rows":3,"target_rows":3,"issues":1,"details":[{"code":"content_type","source":3,"target":3,"pointer":"/content_type"}]}
~~~

还可用 `./hfdiff http --paths reader/order-php.json reader/order-go.json` 试一笔订单。两边的状态都是 200，命令应退出 1 并指向 `/raw/order/items/0/price`。对照该位置可看到字符串 "19.95" 变成了数字 19.95。路径用于定位，类型和取值需回原文查看。`bash reader/run.sh` 可验证此例、记录换序和重复主键。

默认不输出业务键、请求或响应值。显式传 --paths 才显示 JSON 字段路径，数组下标从 0 开始。/raw 表示解析后的响应正文。字段名也可能包含业务数据，使用前先检查样本。采集文件本身仍含原始信息，套件没有自动脱敏、抓包、流量回放或数据库写入功能。

## 准备自己的数据

### http

两边都要是按调用顺序排列的数组。严格保留下列七个字段。status 为 100～599 的整数，其余为字符串。case 为唯一非空标识，path 以 / 开头，含可选查询串。body 与 raw 都填原始文本，不能直接放对象。

~~~json
[{"case":"item-01","method":"POST","path":"/orders","body":"{}","status":200,"content_type":"application/json","raw":"{\"accepted\":true}"}]
~~~

共同 case 的顺序、方法、路径和请求正文必须一致，否则返回 2。缺少或新增 case 返回 1。响应比较完整 Content-Type，含参数及大小写。没有这个响应头时请填空字符串，正文按原文比较。application/json 与 +json 按 JSON 值比较，对象无序，数组有序，数字 1 和 1.0 的字面写法不同。HEAD、1xx、204、205、304 要求空正文。其他请求头、鉴权身份和初始数据库状态由采集端保证一致；可在 case 中加入非敏感的场景编号，另用 rows 核验租户归属。时间戳等变化字段需由业务方明确约定。

### rows

两份对象数组通过指定字段组合对齐，不计行顺序。键的每一列都必须是非空字符串，保留空白、大小写及 Unicode 原值。键重复返回 2。除键之外所有字段均比较，缺失、null 和空串不同。仅投影需要核对的列，确保源、目标列名和类型一致。下列例子比较的是对同一个旧键的读回与更新结果。

~~~bash
./hfdiff rows --key tenant,id --paths examples/keys-want.json examples/keys-standard.json
./hfdiff rows --key tenant,id --paths examples/keys-want.json examples/keys-encoded.json
~~~

第一条预期退出 1，第二条预期退出 0。把实际返回的租户和 ID 存到另两列，可捕捉 HTTP 200 但归属错误的情况。

### drain

用于停写后向空目标迁移。左侧严格为若干字符串键列和布尔 done。右侧同键列和布尔 done，另有非负整数 attempts、receipts，表示导入后新增的领取次数和最终本地回执总数。完成历史在目标中有一条对应的回执记录，旧领取历史不计入 attempts。若你的服务不保存历史回执，需要先调整映射，不能据此直接套用。

~~~json
[{"tenant":"a","id":"42","done":false}]
~~~

~~~json
[{"tenant":"a","id":"42","done":true,"attempts":2,"receipts":1}]
~~~

~~~bash
./hfdiff drain --key tenant,id examples/pending.json examples/drained.json
./hfdiff drain --key sku,revision examples/stock-in.json examples/stock-stuck.json
./hfdiff drain --key sku,revision examples/stock-in.json examples/stock-ok.json
~~~

旧记录不得再领取，待处理记录至少领取一次，且最终每条均完成、有且仅有一条本地回执。允许重试。应从独立回执表计数并另排查孤立回执，不能直接把 done 转成 receipts。核对不证明外部通知恰好一次，也不核验跨事件顺序。

## 在 CI 中使用

~~~bash
rc=0
./hfdiff http source.json candidate.json > result.json || rc=$?
case "$rc" in
  0) echo '比较通过' ;;
  1) echo '发现响应差异' >&2 ; exit 1 ;;
  2) echo '输入无效或不可比' >&2 ; exit 2 ;;
  *) echo '工具执行异常' >&2 ; exit "$rc" ;;
esac
~~~

## 边界与移除

每份输入要求 UTF-8、普通文件、至多 8 MiB、10,000 行记录，非空源数组。单次 JSON 解析最多 150,000 个值，最大嵌套深度 64。拒绝重复 JSON 键、孤立代理码点、尾随 JSON 和重复的 --key 参数。键列至多 16 个，通过一个 --key 用逗号分隔。数值计数上限为有符号 64 位整数最大值。数据全部载入内存，仅适用于小批量、可复核的样本。移除时删除自行构建的二进制，撤掉 CI 调用，并按本地保留策略处理采集结果。无需对应用执行模块更新。
