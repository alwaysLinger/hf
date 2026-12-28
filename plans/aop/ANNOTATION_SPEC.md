# Go Native Annotation 实施规格与 TODO

对标 PHP Hyperf 的 `Annotation + Aspect` 组合能力，在 `github.com/hyperf/hf/src/aop` 内提供 **100% Go Native、零反射、编译期校验** 的结构体注解方案。

---

## 1. 设计目标与原则

- **结构体即注解**：用普通 Go `struct` 表达注解元信息（无需基类、Docblock 解析或反射），原生支持 `time.Duration`、切片、枚举、函数字段与常量表达式。
- **正向显式关联，无全局扫描**：遵守 Go 按包编译和显式依赖图。组件包导出“注解类型 + 切面实现”的绑定定义；业务包只需 `import` 该组件包并传入结构体实例，无需感知内部切面函数名。
- **编译期全量校验，运行时零反射**：字段名、字段类型、目标签名兼容性、`context.Context` / `error` 约束全部在织入构建期检查；生成普通 Go 代码。
- **最大化复用现有织入管线**：复用 `aop.Bind` / `aop.BindWithContext`、`aop.Match`、跨包源码加载、文件内表达式保序提升（`provider`）、`hf aop explain`/`usages`/`preview` 与跨包缓存失效戳机制。

---

## 2. 公开 API 草案（`src/aop`）

```go
// AnnotationSpec 将注解类型 A 与一组静态 Hook 关联，声明为包级只读变量：
//   var Cache = aop.Annotate[Cacheable](aop.Around(cacheAdvice, 40))
type AnnotationSpec[A any] struct{}

func Annotate[A any](hooks ...Hook) AnnotationSpec[A]

// 在 Bind / BindWithContext 中挂载注解实例（支持静态值与动态求值）：
func (AnnotationSpec[A]) With(value A) Hook
func (AnnotationSpec[A]) WithFunc(fn func() A) Hook
func (AnnotationSpec[A]) WithMetaFunc(fn func(Meta) A) Hook

// Tag 仅挂载纯元数据注解，不绑定额外切面，供其他切面通过 Annotation[A](p) 读取。
func Tag[A any](value A) Hook

// Annotation 在 Point 切面内按强类型读取目标上的注解值。
// 目标未标注类型 A 或 Point 已失效时返回 (zero, false)。
func Annotation[A any](p Point) (A, bool)
```

> **Go 1.26 / 1.27 / 1.28 CI 兼容说明**：`AnnotationSpec[A]` 的类型参数定义在**类型本身**上（不是方法级泛型参数），因此在 Go 1.26、1.27、1.28 上公开签名完全一致，可无缝通过官方 `apicheck` 矩阵校验。

### 使用示意

```go
// 1) 组件包 cache：定义注解 struct + 切面 + 绑定关系
package cache

import (
	"time"

	"github.com/hyperf/hf/src/aop"
)

type Cacheable struct {
	Prefix string
	TTL    time.Duration
}

type Public struct{}

func advice(p aop.Point, ann Cacheable) error {
	// 方式 A：形参直接强类型注入（Before / 强类型 Around / Point 均支持）
	_ = ann.Prefix
	// 方式 B：按需读取目标上的其他可选辅助注解（如 Tag）
	if _, pub := aop.Annotation[Public](p); pub {
		return p.Proceed()
	}
	return p.Proceed()
}

var Cache = aop.Annotate[Cacheable](aop.Around(advice, 40))
```

```go
// 2) 业务包 service：100% 原生 Go 写法，IDE 补全字段并实时类型检查
package service

import (
	"time"

	"example.org/app/modules/cache"
	"github.com/hyperf/hf/src/aop"
)

// 批量（类级）默认注解
var _ = aop.Bind(
	aop.Match("UserService.*"),
	cache.Cache.With(cache.Cacheable{Prefix: "user", TTL: 10 * time.Second}),
)

// 方法级显式注解：同类型 Cacheable 覆盖上面的 Match 默认配置；额外附加纯元数据 Tag
var _ = aop.Bind(
	(*UserService).GetUser,
	cache.Cache.With(cache.Cacheable{Prefix: "user:detail", TTL: time.Minute}),
	aop.Tag(cache.Public{}),
)
```

---

## 3. 语义与校验规则

### 3.1 注解定义（`aop.Annotate[A]`）
- 必须声明为包级 `var Name = aop.Annotate[A](hooks...)`（禁止函数内局部变量、禁止被重新赋值或取地址、禁止动态构造）。
- 注解类型 `A` 必须为非接口的具名类型（推荐 `struct`），禁止 `any`、裸接口或匿名类型，以免在形参注入与 `Annotation[A]` 查找时产生歧义。
- `hooks...` 至少包含一个静态 `Before` / `Around`（可带 `.With` / `.WithFunc` / `.WithMetaFunc` 固定配置）。
- 支持跨包定义与消费：业务包引用 `cache.Cache.With(...)` 时，织入器通过 `deps.source` 加载 `cache` 包源码解析其内部 Hook 列表与切面定义。

### 3.2 注解挂载与覆盖（方法级 > 批量级）
- `Spec.With(val)` / `Spec.WithFunc(fn)` / `Spec.WithMetaFunc(fn)` 与 `aop.Tag(val)` 只能直接作为 `aop.Bind` 或 `aop.BindWithContext` 的 Hook 实参使用。
- **覆盖优先级**：
  - 同一目标上，若同时命中一条 `Match(...)` 规则和一条显式单目标 `Bind` 且注解类型 `A` 相同，**显式单目标绑定覆盖 `Match` 规则**（对应 Hyperf 的 `method > class` 行为），最终只织入一次并使用显式注解值。
  - 同级别冲突（两条独立显式 `Bind`、或两条独立 `Match` 命中同一目标且类型 `A` 相同）**编译期直接报错**，拒绝静默覆盖。
- **Tag 与 Annotate 同类型冲突**：同一目标上对同一类型 `A` 同时声明 `Tag(A{...})` 与 `Spec.With(A{...})` 属于同级重复声明，遵循上述覆盖/冲突规则（显式覆盖批量，同级报错）。
- **执行顺序**：展开后的各 Hook 仍统一按 `priority` 降序、同级按源码声明位置排序；不同注解展开后指向同一切面函数时遵循现有重复绑定报错规则。

### 3.3 切面读取注解的两种方式
1. **形参按类型直接注入**（适用 `Before`、`Guard`、强类型 `Around`、`Point`）：
   - 当 `Annotate[A]` 展开到其所属切面时，若切面声明了类型为 `A`（或 `aop.Lazy[A]`）的形参，则直接绑定该注解值（支持静态提升值与 `WithFunc`/`WithMetaFunc` 延迟求值）。
   - 该形参不得与目标业务参数同名冲突；若切面未声明 `A` 形参也合法（仅用注解做触发标记）。
2. **`aop.Annotation[A](p)` 运行时查询**（适用 `Point` 切面）：
   - 纳入 `pointUse` 静态检查：必须同步直接传入 `p`，禁止异步、别名或传递给辅助函数。
   - **按需传槽位**：仅当切面体实际调用 `aop.Annotation[A](p)` 且目标标注了 `A` 时，生成的 `Invoke*` 才传入该注解项；目标未标注 `A` 时返回 `(zero, false)`（不报错，允许读取可选辅助 `Tag`）。
   - 值传递语义：注解作为只读快照传入，不在运行时提供写回接口。

### 3.4 代码生成与构建缓存
- **表达式提升**：复用现有 `provider` 机制，将 `With(expr)` / `Tag(expr)` / `WithFunc(expr)` / `WithMetaFunc(expr)` 的实参在**原声明文件**临时副本中按 `Pos()` 源码顺序提升为 `var hf_annN = <expr>`，并替换原调用实参为 `hf_annN`，确保：
  - 完整保留原文件 `import` 与未导出符号作用域；
  - 包初始化顺序与源码完全一致且只求值一次；
  - `Match` 命中多目标时共享同一包级变量。
- **跨包缓存失效**：若本模块内某包导出 `var X = aop.Annotate[A](...)`，像 `pointStamp` 一样在编译临时目录注入私有零大小哈希符号 `var hf_ann_<hash> struct{}`，保证修改 `Annotate` 定义（如增删 Hook、调整优先级或切面实现）时，上游调用方必然触发重编与重新校验。

---

## 4. 明确的非目标（首版不做）

- 不做 PHP 式的跨包隐式全局注解扫描（禁止无 `import` 反向劫持其他包）。
- 不支持结构体字段级注解（Go 无属性访问拦截语义）。
- 不新增注释 DSL 语法（如 `//hyperf:annotate ...`）；注解强调 Go 原生强类型结构体，统一走 Go 声明。
- 不支持将 `AnnotationSpec` 存入 map/切片后在运行期动态组装。

---

## 5. 实施 TODO 清单

### Phase 1 · 运行时与声明 API（`src/aop`）
- [ ] 在 `src/aop/annotation.go` 新增 `AnnotationSpec[A]`、`Annotate[A]`、`With` / `WithFunc` / `WithMetaFunc`、`Tag[A]`、`Annotation[A]` 及静态槽位 `Ann[A]` 桥接构造器。
- [ ] 在 `src/aop/point.go` 的 `call` 中增加只读注解切片字段（无注解或切面未读取时为 `nil`，零额外分配），并在 `runCall` `defer` 中清空引用。
- [ ] 在 `src/aop/point_test.go` 补充 `Annotation[A]` 命中、未命中、类型不匹配与过期 `Point` 回归测试，更新 `plans/api.txt`。

### Phase 2 · 声明解析与跨包加载（`src/internal/aop`）
- [ ] 在 `declaration.go` 扩展 `marker` 识别 `Annotate`、`Tag` 及 `AnnotationSpec.{With,WithFunc,WithMetaFunc}`；解析包级 `var X = aop.Annotate[A](...)` 定义，禁止局部/重赋值/取地址误用。
- [ ] 校验注解类型 `A` 为非接口具名类型；支持跨包引用 `pkg.Spec.With(...)`，在 `dependencies.go` 中加载声明包源码并解析其 `AnnotationSpec`。
- [ ] 在 `compile.go` 扩展 `pointStamp()`（重命名或扩展为 `exportStamp()`），对导出 `AnnotationSpec` 的本模块包注入私有零大小缓存戳；扩展 `-importcfg` 快路径检测覆盖间接 `AnnotationSpec` / `Tag` 调用。

### Phase 3 · 覆盖合并、绑定校验与 `Point` 分析（`src/internal/aop`）
- [ ] 实现注解展开与同类型覆盖/冲突合并逻辑（显式单目标覆盖 `Match` 批量规则；同级重复同类型报错；保留 `BindWithContext` 约束透传）。
- [ ] 在 `bind.go` / `options.go` 支持 `Annotate[A]` 所属切面的按类型形参注入（`A` 与 `aop.Lazy[A]`），并校验跨包未导出类型与内置名遮蔽。
- [ ] 在 `point.go` 支持 `aop.Annotation[A](p)` 同步性静态分析，记录切面实际查询的注解类型集合。

### Phase 4 · 代码生成与可观测性（`src/internal/aop`）
- [ ] 在 `emit.go` 复用保序表达式提升（`provider` / `hoisted`）输出 `var hf_annN = <expr>`，生成切面形参注入实参与 `Invoke*` 所需的注解槽位（未读取时零生成）。
- [ ] 在 `inspect.go` 更新 `hf aop explain`、`usages`、`preview`：
  - `explain` 展示生效的注解类型、来源（显式 / `Match` / 覆盖信息）与展开后的切面；
  - `usages` 支持按切面或注解名反查命中目标；
  - `preview` 输出对应的 `// Annotation` 提升声明且保证输出为合法可解析 Go 代码。

### Phase 5 · 验收测试与专家审核
- [ ] 单元测试（`src/internal/aop/annotation_test.go`）：覆盖非法 `Annotate` 定义（非包级、被重赋值、接口类型 `A`）、同级冲突报错、异步/别名 `Annotation[A](p)` 拒绝、跨包未导出类型、内置名遮蔽。
- [ ] 端到端织入与消费项目测试（`src/cmd/hf/aop_test.go`）：覆盖结构体字段（含 `time.Duration`、闭包字段）、`Before`/`Around`/`Point` 形参注入、`WithFunc`/`WithMetaFunc` + `Lazy[A]`、`Match` 批量默认注解被方法级覆盖、纯元数据 `Tag` 被另一切面通过 `Annotation[A](p)` 读取、未标注时返回 `(zero, false)`、保序单次 `init`、跨包热缓存戳失效与 `hf aop explain`/`usages`/`preview`。
- [ ] 执行 `gofmt`、`go vet`、`go fix -diff`、`apicheck -check plans/api.txt`、`scripts/check-layout.py`、全量 `-race` 测试与独立 Go 专家审核通过，同步更新 `docs/core/aop-examples.md`。
