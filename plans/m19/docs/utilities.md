# M19 · 集合和雪花 ID

这两个包已进入 [离线运行时](../../../src/bundle.go)，也可以从主模块直接导入。应用无需依赖历史实验工程。

## 列表变换

[Go 实现](../../../src/collection/collection.go) · [Go 样本](../../../src/collection/collection_test.go) · [PHP 对照](../../../src/collection/testdata/reference.php) · [上游 Collection](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/collection/src/Collection.php)

~~~go
type Line struct {
    SKU string
    Count int
}
lines := []Line{{"B", 1}, {"A", 0}, {"B", 3}}
kept := collection.Filter(lines, func(x Line) bool { return x.Count > 0 })
totals := collection.Map(kept, func(x Line) int { return x.Count })
bySKU := func(x Line) string { return x.SKU }
groups := collection.GroupBy(lines, bySKU)
latest := collection.KeyBy(lines, bySKU)
batches := collection.Chunk(lines, 2)
~~~

- `totals` 为 `[1,3]`。`groups` 先 B 后 A，B 组保留两项。`latest["B"].Count` 为 3。`batches` 包含 2 项和 1 项两个分块。
- 列表函数创建新切片并浅拷贝元素。空输入返回非 nil 空切片，分块大小小于等于零时也返回空切片。键使用 Go 可比较类型。迁移动态 JSON 时应先提取字符串等标量键。若返回 `any` 且动态值为切片或 map，Go 映射操作会 panic。`KeyBy` 的结果是 map，遍历顺序没有保证。
- PHP 的稀疏索引在 `filter` 后以及每个分块内通过 `values()` 转为连续列表。需要原始键时应将键作为字段传递。未迁移惰性集合、PHP 松散键转换或完整 `Arr` 工具集。

## 雪花 ID

[Go 实现](../../../src/snowflake/id.go) · [边界与并发测试](../../../src/snowflake/id_test.go) · [PHP 固定向量与时钟](../../../src/archive/m3/idcheck/reference.php) · [上游说明](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/docs/zh-cn/snowflake.md)

~~~go
// 在应用装配时创建一次。dc 和 worker 来自外部唯一的节点分配。
ids, err := snowflake.New(dc, worker)
if err != nil {
    return err
}
ctx, cancel := context.WithTimeout(parent, 50*time.Millisecond)
defer cancel()
id, err := ids.Next(ctx)
if err != nil {
    return err
}
meta, err := snowflake.Decode(id, snowflake.EpochMS)
~~~

| 边界 | 对外行为 |
| --- | --- |
| 默认布局 | 自 1560960000000 毫秒起的时间差占 41 位，机房、节点各 5 位，序列 12 位。使用规范十进制字符串，拒绝负数、前导零和溢出 |
| 时钟 | 构造时读取一次毫秒值。同毫秒首次发号从 1 开始，下一毫秒从 0 开始。`NewWithClock` 允许显式纪元与非阻塞时钟 |
| 序列 | 与上游的模 4095 计算对齐。自动发号最多到 4094，显式 `Encode` 允许 4095。耗尽后释放锁并等待新毫秒，调用方可用 context 停止等待 |
| 失败 | 早于纪元或超范围返回 `ErrRange`。运行期间时钟回退返回 `ErrBackward`，失败不重置已发序列。恢复后按原状态继续 |

每个活跃生成器必须独占 `(dc, worker)`，并在所有互通端统一纪元。重启复用节点前要确认当前时间超过该节点最后发号的毫秒值。多实例、滚动部署和快照恢复时，节点重复可能产生相同 ID。本包无 Redis 租约和持久时间水位，单进程并发测试不能证明跨实例唯一性。
