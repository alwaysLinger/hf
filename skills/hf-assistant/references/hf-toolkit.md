# 订单批处理、金额与标识符

批量处理订单字段、时间和业务编号？存储分页选 [hf-database](hf-database.md)。

Transform HF collections and serialize decimal values, times and Snowflake IDs.

## 实施步骤

1. 先用 `stringable.Value(s).Trim().Upper()` 规范 SKU，`collection.Filter` 后按仓 `GroupBy`，再 `Chunk`。`KeyBy` 同键保留最后值，不能替代分组。用 `constants.New` 集中状态文案，用 `macro.Registry` 注册强类型扩展，同名注册会替换旧函数。
2. `rpn.Calculate("7 2 /", nil, 2)` 使用十进制。JSON 编解码用 `github.com/hyperf/hf/codec/json` 的 `json.Encode` 和 `json.Decode[T]`。同一文件还用标准库 `encoding/json` 时，把 HF 包导入为 `hfjson`，调用 `hfjson.Decode[T]`。给 `snowflake.New(dc, worker)` 分配不冲突的节点号，调用 `Next(ctx)` 后保留字符串精度。
3. 用 `carbon.Parse(value)` 读取 RFC 3339。按业务地区计算账期时，用 `carbon.ParseInLocation(layout, value, loc)` 解析当地时间，或用 `carbon.CreateSafe` 拒绝无效日期和夏令时跳过的时刻。先检查错误，再从原始账单日调用 `AddMonthsNoOverflow(n)`。保留地区到计算结束，JSON 输出统一为 UTC 六位微秒。
4. 按业务日筛选订单时，先用 `carbon.Clock{Location: loc, NowFunc: read}` 读取一次 `clock.Now()`，用 `DayBounds()` 得到起点和下一日起点。如果边界为空，先排查缺失读数或历史时区回拨，跳过查询。查询用 `created_at >= ? AND created_at < ?`，绑定 `start.UTC()` 和 `end.UTC()`。不要按固定 24 小时切分当地日期。
5. 计算耗时用 `end.Sub(start.Time)`，按起点地区数跨过的日期和完整账月用 `start.CalendarDaysUntil(end)` 与 `start.FullMonthsUntil(end)`。用 `carbon.WorkCalendar{}` 的 `Add` 从次日开始找工作日，`Count` 按较早日期含、较晚日期不含统计。用 `IsWorkday` 覆盖节假日和补班规则，检查扫描超限等错误。
6. 用 `carbon.Period{Start: first, End: last, Step: carbon.Interval{Months: 1}}` 按月遍历账期。在 `for date, err := range period.Dates()` 中先检查错误。默认从首期定位，`Cumulative` 改为逐项累加。用 `Limit` 限制输出条数，需要时提前退出。
7. 可空时间列按需导入 `github.com/hyperf/hf/carbon/carbonsql`。用 `carbonsql.NullTime{}` 写入 SQL NULL，有时间时填入 `Time: carbon.New(t), Valid: true`。ORM 的 `Values` 传值，`Dest` 传指针。读写都转成 UTC 并截断到微秒，无时区文本按 UTC 解释。检查扫描错误后再读 `Valid`，非空零时刻会报错。已有显式 `t.Time` 映射可保留。
8. 给用户显示相对时间时导入 `github.com/hyperf/hf/carbon/locale`，每个请求创建 `locale.Formatter{Locale: lang, Clock: clock, JustNow: 10 * time.Second}`。用 `DiffForHumans(t)` 显示经过时长，恰好相差 10 秒时已超出“刚刚”窗口。用 `ISOFormat(t, "LL dddd HH:mm")` 显示当地时间，检查两个调用的错误。语言支持简体中文和英文，其他语言回退到英文，地区留空使用 UTC。

## 核验

在目标版本运行 `go doc github.com/hyperf/hf/snowflake.NewWithClock`，用独立可控时钟复现相同毫秒内的连续发号。

## 场景一 · 去重与分批

- 前置 准备 A、B、A 三行及空集合。
- 操作 用 `collection.GroupBy` 和 `collection.KeyBy` 对照，按大小 2 分块，修改浅拷贝中共享指针的值。
- 预期 分组保留两条 A，索引只剩最后一条，空输入不产任务。共享对象变化可见。
- 失败与清理 并发前复制可变字段，恢复测试数据，拒绝非正批大小。

## 场景二 · 金额和时间往返

- 前置 固定非 UTC 时区及含纳秒时间，隔离 ID 生成器。
- 操作 从 2025 年 1 月 31 日分别计算后两期账单日，用按月遍历核对。用纽约 2025 年 3 月 9 日的日界限过滤订单，另从周六中午计算一个工作日后的发货时间。编码后解码订单，对比微秒、字符串 ID 和 `rpn.Calculate("9007199254740993.01 .02 +", nil, 2)`，另测超长数字和除零。
- 预期 两期账单日为 2 月 28 日和 3 月 31 日。改用逐期累加则第三期为 3 月 28 日。当天跨度为 23 小时，次日零点的订单只属于次日。默认发货时间为周一中午。金额为 9007199254740993.03，时刻按微秒一致，超限与除零返回错误。
- 失败与清理 保留合成失败样本，取消生成上下文，检查是否经 float64 丢失精度。

## PHP 对照边界

- 部分迁移 · `hyperf/collection`、`hyperf/stringable`、`hyperf/macroable`、`hyperf/codec`、`hyperf/serializer`、`hyperf/snowflake`、`hyperf/carbon`、`hyperf/constants`、`hyperf/rpn`
- Go 原生替代 · `hyperf/conditionable`、`hyperf/tappable`

主线手册 · [集合](https://github.com/hyperf/hf-docs/blob/main/core/collection.md)
