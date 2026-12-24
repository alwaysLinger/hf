# M14 · 配置热更新、回滚和恢复

[配置中心实现](../../../src/configcenter/center.go) · [文件来源](../../../src/configcenter/file.go) · [M5 后端接入](../../m5/docs/configcenter.md) · [Hyperf 配置中心](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/config-center.md)

`New` 保留原有单快照行为。使用 `NewWithHistory` 可以在同一进程中保留多个通过应用校验的版本。配置中心、文件与自定义来源共享同一套刷新和回滚逻辑。回滚只改变本地进程，其他实例继续跟随各自的来源。

## 启动与刷新

下面的函数需要 `context`、`encoding/json`、`errors`、`sync/atomic`、`time` 和 `github.com/huangdijia/hyperf-go/src/configcenter`。示例接受 `{"timeout_ms":500}`。启动前同步读取一次，防止在尚无合法配置时接收请求。

~~~go
func load(ctx context.Context, source configcenter.Source,
    timeout *atomic.Int64) (*configcenter.Center, error) {
    c, err := configcenter.NewWithHistory(source, func(ctx context.Context, s configcenter.Snapshot) error {
        var v struct {
            TimeoutMS int64 `json:"timeout_ms"`
        }
        if json.Unmarshal(s.Data, &v) != nil || v.TimeoutMS < 1 || v.TimeoutMS > 30000 {
            return errors.New("invalid timeout")
        }
        if err := ctx.Err(); err != nil {
            return err
        }
        timeout.Store(v.TimeoutMS)
        return nil
    }, 4)
    if err != nil {
        return nil, err
    }
    if _, err := c.Refresh(ctx); err != nil {
        return nil, err
    }
    return c, nil
}

func watch(ctx context.Context, c *configcenter.Center, report func(error)) error {
    return c.Run(ctx, time.Second, report)
}
~~~

- 文件来源可用 `configcenter.File{Path: "/path/to/settings.json"}`。通过 `configcenter.WriteFile(path, data)` 在同一目录创建私有临时文件，写入、同步并替换。目录须可信，文件系统须支持原子重命名。目标已存在时必须为普通文件。工具不协调多写者，也不保证断电后目录变更持久化。单个配置文件最多 4 MiB。
- `Run` 会立即刷新一次，之后每轮结束再等待指定间隔。重复启动返回 `ErrRunning`。取消上下文后应等待 `Run` 退出，再释放它借用的资源。失败回调须快速返回，且不应记录配置原文。
- 先校验再发布。多字段配置可通过一次 `atomic.Pointer.Store` 替换不可变对象。请求处理时只读一次配置引用，避免同一请求混用两个版本。回调失败时不得留下部分变更。回调成功即视为应用已提交，即使此时收到取消信号也会同步中心状态。
- `Refresh`、`Rollback`、`Resume` 串行执行。回调可读取 `Current`、`Versions` 或 `Pinned`，不能递归调用写入方法。每次读取独立，连续多次读取可能跨越更新。历史和固定状态不写入磁盘，重启后应重新加载来源。

## 回滚操作

假设 `c.Versions()` 返回 `[B, A]`，首项是当前版本。保留条数包含当前版本，允许 2 至 64 项。只保留最近使用的不同版本号，单个版本号最多 4096 字节，每份数据最多 4 MiB。达到上限后淘汰最久未使用的版本。

| 调用或事件 | 应用状态 | 结果 |
| --- | --- | --- |
| `c.Rollback(ctx, "B", "A")` | A，已固定 | A 再次通过应用回调后替换 B |
| 仍用 B 作为当前版本重复操作 | A，已固定 | `ErrConflict`，状态不变 |
| `Run` 到期或调用 `Refresh` | A，已固定 | 跳过拉取，`Refresh` 返回 `false, nil` |
| `c.Resume(ctx, "A")`，远端读取或校验失败 | A，已固定 | 将错误返回调用方 |
| `c.Resume(ctx, "A")`，最新数据为合法 C | C，继续跟随 | 立即发布 C 并解除固定 |
| `c.Resume(ctx, "A")`，远端仍为 A | A，继续跟随 | 不重复回调，解除固定 |

目标版本已淘汰时返回 `ErrNotFound`。当前版本不符、回滚到自身、未固定就请求恢复，或保留期内同一版本对应不同数据时返回 `ErrConflict`。版本号按字符串精确比较，不表示单调递增的事务编号。若需要跨进程统一回滚，应在上游重新发布并通过各实例状态确认生效，或由应用自行协调。

## 来源差异与复测

| 来源 | 版本依据 | 本轮验证 |
| --- | --- | --- |
| 本地文件 | 内容 SHA-256 | 完整替换、无效数据保留旧值、超限、删除与取消 |
| etcd 3.5.21 | `mod_revision` | 真实 v3 JSON 网关写入，固定 A 时拒绝非法远端数据，发布有效 C 后恢复 |
| Nacos 1.4.7 | 原始内容 SHA-256 | 真实 HTTP v1 写入、等待内容可见、回滚、恢复 |
| Apollo Config Service 2.4.0 | `releaseKey` | H2 预置两个命名空间，测试选择不同版本，读取、固定、恢复、304 去重。未调用管理端发版 |

Apollo 返回 `configurations` 对象，示例环境的数值为字符串。应用需按来源解码。三种后端都使用单机隔离实例，按快照轮询时可能跳过中间版本，未验证集群故障转移或分布式事务。

在仓库根目录执行以下命令。真实后端脚本需要 Linux amd64、Go、C 编译器、Java 21、Python 3、curl、tar 和 unzip。脚本会校验发行包摘要。

~~~bash
GOWORK=off go test -race -count=1 -v ./src/configcenter -run '^Test(History|File|Center|Loop)'
bash scripts/m14-centers.sh
~~~

[本地测试](../../../src/configcenter/history_test.go) · [真实后端测试](../../../src/configcenter/history_live_test.go) · [三种后端复测脚本](../../../scripts/m14-centers.sh)
