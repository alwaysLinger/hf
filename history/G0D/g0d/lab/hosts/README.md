# 两个已有 Go 服务能否独立采集接口快照

输入是已固定版本的开源项目和合成数据。两组使用实际 Gin 处理函数、项目原有的数据层和临时 SQLite，测试进程用 httptest 取得 HTTP 响应。项目本身没有引入 hfdiff 依赖。比较器在进程外读取采集结果。

| 宿主 | 请求和验证 | 数据变动只应影响 |
| --- | --- | --- |
| [New API v1.0.0-rc.53](https://github.com/QuantumNous/new-api/blob/v1.0.0-rc.53/controller/prefill_group.go) | 查询模型组、无匹配类型、提交重复组、缺少类型、删除、删除后再查。验证两个业务错误在 HTTP 200 中均返回 success=false，最终物理行 1 条，可见行 0 条 | group-list 的 data[0].items[1]，把 B 改为“变更” |
| [Gotify v3.2.0](https://github.com/gotify/server/blob/v3.2.0/api/message.go) | 消息分页的首屏、下一页、最小限制、空页、limit=0、limit=201。核查返回的消息 ID、下一页路径和错误码。另一个用户的数据未出现在结果中 | page-first 的 messages[1].title，把第 3 条消息标题改为“已修改” |

先固定 plan.json 和摘要，再独立启动三次测试进程。a、b 使用同一组固定种子，drift 只改预先指定的数据库字段。每次新建 SQLite 库，保留原始状态码、完整 Content-Type 和未修改的文本正文。时间戳在写入种子前固定。三个场景的请求顺序一致。每个服务的 6 个请求构成有序序列，部分依赖前面的数据库状态。

两套各 6 条，a 与 b 的快照文件分别逐字节相同。drift 与 a 的 12 对比较中，2 对只改变预定字段，另外 10 对没有变化。New API 的 2,885 个原始文件、Gotify 的 286 个原始文件均恢复，安装前和拆除后的原生回归各通过 1 次。New API 日志里有唯一性冲突日志，测试主动发起重复写入以确认数据库拒绝，测试结果为 PASS。

## 采集后修正的假设

Gotify 两条超限请求均返回 400 和可解析的 JSON。第一次采集假定 JSON 必定带 Content-Type，在第 5 条中止，见 gotify-initial.log。后续保留原始响应头，使用 httptest.ResponseRecorder.Result() 读取提交时的值，两处均为空字符串。首次采集没有覆盖到完整冷启动服务和反向代理，不能据此推断公网会看到相同响应头。中间页的 next 字段有值，末页省略该字段。核验脚本按实际结构检查末页省略，未将其补为空字符串。

预注册只包含用例名、状态码、种子变动位置。媒体类型和末页的详细结构属于观测后补充的回归断言。实验没有对输出做时间、字段或错误头的修饰。

## 接入与恢复

- 在临时解压副本中加入两个测试文件。共用采集模板 common.go.in 为 46 个非空行，New API 和 Gotify 的准备、路由、样例与检查分别占 56 和 41 行。计数包含 import、括号和断言，不含运行脚本。真实接入需要为每个项目准备数据和采集适配器。
- Go test 按指定源文件编译，New API 选择 controller/prefill_group.go，Gotify 选择 api/message.go、internalutil.go、errorHandling.go，并接入原有 error.Handler。仅在测试中注册所选路由。Gotify 用上游 test.WithUser 提供合成用户上下文。未运行完整路由树、鉴权、代理、TLS 或服务进程。
- 既有项目不改源文件或 go.mod。脚本核对临时副本装入前、装入时排除两份新增文件、移除后全部路径、文件类型、执行位、普通文件内容和链接目标。拆除前后的原项目回归分别选定 TestMigratePrefillGroupUniquenessSQLite、TestDatabaseSuite/TestGetMessagesSince，日志保留在 before、after 文件中。
- verify.py 使用独立的业务预期验证每份记录，并检查变更位置。它作为实验对照，不是一般化比较器。仅按状态和 Content-Type 判断会放过两处变动。对确定性的 JSON 响应，普通 JSON 比较也可发现这两处，不能将其归为专有能力。

## 复跑

进入本目录，离线复核已有样本可执行以下命令。

~~~bash
python3 verify.py
~~~

重新生成需 Go 1.26.12、CGO、GCC、Linux、Python 3.12、Bash、tar、sha256sum、curl 和可用的项目依赖。选取一个还不存在的目录作为结果路径。首次获取需能访问 GitHub 和 Go 模块仓库。已缓存 Go 模块及两个归档时，可指定 S1_ARCHIVE 和 S2_ARCHIVE 为源压缩包的绝对路径，并设置 GOPROXY=off。脚本严格校验两份源包摘要，未通过时停止。

~~~bash
export GOTOOLCHAIN=local
out="$(mktemp -d)/result"
bash run.sh "$out"
for app in newapi gotify; do
  for trial in a b drift; do
    cmp "$app-$trial.json" "$out/$app-$trial.json"
  done
done
~~~

已固定依赖版本、时区和查询顺序。上游原测试的临时路径、用时和数据库日志可能变化。产出的六份 HTTP 快照不含正式用户或生产请求。归档摘要、运行版本见 environment.txt。该试验覆盖两个宿主上的受控集成与退出，没有覆盖两个真实使用方的工时或采用意愿。
