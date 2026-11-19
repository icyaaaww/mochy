## 上下文 usage

> M59 第 3 步（arch-round2 3.2，11-06 定，代码由 r3-handle 落地，r3-move 只落了一部分，未落的见 D-r3-16）对本节的统一改写，正文里旧写法以这里为准：本上下文的 `Atomic` 删掉，独立命令在用例里持有 `store.DB` 直接 `InTx`；data 层导出 `Bind(tx)` 和 `ReadBind(snapshot)`，经 `store/query` 跑 SQL，app 只持有和往下传不透明句柄（D-r3-2、D-r3-3）；追加不带围栏参数，围栏在开事务时用 `Fenced` 声明（D-r3-4）；对下层的读写直接 import 下层的 app 和 domain，用下层的类型，原来“由使用方声明、host 适配”的端口和翻译删掉，只留真有多个实现的和登记点（D-r3-1、D-r3-8）；worker 包导出完整的工作项登记，host 只收集（D-r3-10）；调参常数放在本上下文的 domain（D-r3-12）。 本上下文特有：AttemptEndHook 由 usage/worker 导出，host 按列表顺序交给 work（D-r3-10）；model 直接调 usage 的用例，`UsageRecorder` 的适配删掉（D-usage-28 被修订）。

usage 负责计量：记下每次调模型用了多少 token。

这里的“上下文”指一块独立的业务，有自己的数据和规则。

- 每个真正发出去的模型请求，恰好对应一条用量记录。
- 记录可以按用户、模型、渠道、会话和 run 谱系汇总。
  - run 是用户发一条消息后，助手完整回答一次的过程。
  - run 谱系指 run 之间的父子关系，比如一个 run 派生出子 run。
- usage 不负责选渠道。部署渠道的余额是用量的一个视图：扣款就是记用量，在同一个事务里完成（D-mp47-3）。

usage 依赖两样东西：

- `work`：提供“attempt 结束”时的钩子。
  - attempt 是 run 的一次执行。进程崩溃后换个进程接着跑，就是下一个 attempt。
  - 这个钩子经 host 适配后接过来，usage 不 import `work`。host 是负责把各上下文组装起来的地方。
- `store`：提供事务、围栏和迁移。围栏指写数据时附上租约代号，代号过时就拒绝写入。

谱系 ID 在 Begin 时就冗余写进记录，所以 usage 不需要依赖 execution。

### 领域

#### 聚合 `UsageRecord`（小聚合，Get/Save 加 version）

一条记录就是一个“聚合”：一组总是整体读、整体改的数据。一个 RequestID 对应一个聚合。读写方式是整条 Get 出来、改完再 Save，Save 时带上 version 防止并发覆盖。

为什么用这种形状（D-usage-2）：

- 一条记录最多只经历三次状态变化。
- 判断“是不是重复请求”和“能不能升级”，都要按 RequestID 来。
- 没有现成的“单写者流”可以挂靠，也就是没有一个保证只有一个人在写的事件流。

不变式（任何时候都必须成立的规则）：

- 每个 RequestID 恰好一条记录。
  - RequestID 由 model 在每次真正发送前生成。
  - 故障切换时，会换一个新的 RequestID。所以失败的请求和成功的请求，各自记在自己的渠道上。
- Begin 之后，Attribution（这次请求记在谁头上、用了什么）不能再改。
  - 必填字段：Owner、CatalogModelID、ChannelID、UpstreamModel、AttemptID、Purpose。
  - ChannelID 用稳定 ID，不用渠道名（D-usage-29）。
- Lineage（谱系）的规则：
  - RunID 为空时，RootRunID 和 ParentRunID 都必须为空。
  - RunID 非空时，RootRunID 必填。
  - RunID 非空时，ParentRunID 为空当且仅当 `RootRunID == RunID`，也就是这个 run 自己就是根。
- AttemptID 只能由 `AttemptIDOf(kernel.LeaseRef)` 算出来，不能用别的办法产生。
- token 数的规则：
  - `Usage.Known=false`（不知道用了多少）时，所有 token 字段都为 0。
  - `Known=true` 时，只要求每个字段不为负。字段之间是否对得上，不做校验（D-usage-24）。
- 进入终态后，Usage 和 Outcome 不再变化。
  - 只有 Interrupted 可以被迟到的 Finish 升级，升级后置 `Late=true`。
- Interrupt 只接受 AttemptID 和记录里一致的请求。

命令（改动一条记录的操作）：

| 命令 | 用途 |
|---|---|
| `Begin(id, a, at)` | 请求发出前登记 |
| `MatchBegin(a)` | 处理重复的 Begin |
| `Finish(f, at)` | 请求结束时记结果 |
| `Interrupt(attempt, at)` | attempt 被放弃时标记中断 |

各命令的行为：

- `Begin(id, a, at)`：校验 Attribution 和 Lineage。通过后产生三样东西：一条 Open 记录、一个 `UsageBegun` 事件、一个 nil→Open 的 Transition。
- `MatchBegin(a)`：同一个 RequestID 又来一次 Begin 时调用。Attribution 每个字段都相同，就什么也不做（no-op）；否则返回 `ErrBeginConflict`。
- `Finish(f, at)`：
  - Open→终态，产生 `UsageFinished`。
  - Interrupted→终态，产生 `UsageUpgraded`。
  - 记录已经是终态时：f 相同返回 changed=false；f 不同返回 `ErrFinishConflict`。
- `Interrupt(attempt, at)`：
  - attempt 和记录里的不一致，返回 `ErrAttemptMismatch`。
  - Open→Interrupted，产生 `UsageInterrupted`。
  - 记录已经是 Interrupted 或终态时，什么也不做（D-usage-4）。

```mermaid
stateDiagram-v2
    [*] --> Open: Begin
    Open --> Completed: Finish
    Open --> Failed: Finish
    Open --> Cancelled: Finish
    Open --> Interrupted: "Interrupt(同 attempt)"
    Interrupted --> Completed: "Finish 迟到, Late=true"
    Interrupted --> Failed: "Finish 迟到, Late=true"
    Interrupted --> Cancelled: "Finish 迟到, Late=true"
```

同一个请求重复收到 Finish 时，以先到的终态为准。

迟到的 Finish 允许把 Interrupted 升级成真实用量。原因是厂商已经扣掉的费用撤不回来（D-usage-3）。

#### 视图（同事务内联更新，D-usage-5）

视图是按不同维度预先汇总好的用量表。写记录时，在同一个事务里顺手把视图也改掉（D-usage-5）。

| 视图 | 键 | 收录哪些记录 |
|---|---|---|
| `OwnerHourlyRollup` | (Owner, HourBucket UTC, CatalogModelID, ChannelID) | 全部记录 |
| `TreeRollup` | (Owner, TreeID, CatalogModelID) | TreeID 非空的记录 |
| `RunRollup` | (RunID, ScopeSelf) 与 (RootRunID, ScopeLineage) | RunID 非空的记录，同时计入两个键（D-usage-12） |

TreeID 指会话树：一个对话是一棵树，每次重新生成或分叉都长出新分支。

视图的规则：

- 每个视图只有一个命令 `Apply(d RollupDelta)`，作用是把增量加上去。
- 它只做加法，不返回错误，数据库里也不加 CHECK 约束（D-usage-25/30）。
- 每个计数，等于这个键下处于对应状态的记录条数。
- 每个 token 合计，等于这个键下所有 Known 记录对应字段之和。
- 读的一方不能假定字段之间有包含关系。
- 中间层子树的合计，在查询时沿 ParentRunID 求和得出。

#### 值对象

值对象是只看取值、没有自己身份的小类型。

- `RequestID`：一次真正发出的请求的幂等键。同一个 RequestID 再来一次，凭它认出是同一个请求，不会记两条。
- `AttemptID`：取值是 LeaseRef 的 Key 加 Gen，例如 `key#gen`。
  - LeaseRef 指一份租约（“这件事现在归我管”）。Gen 是租约的代号，只增不减。
  - 这个字符串类型由 usage 自己定义，不 import work。
- `Lineage`：RunID?、RootRunID?、ParentRunID?（带 ? 的可以为空）。
- `Attribution`：Owner、TreeID?、BranchID?、Lineage、AttemptID、Purpose、CatalogModelID、ChannelID、UpstreamModel、ThinkingLevel。
- `Purpose`：用途标签，不能为空，例如 `run`、`compaction`、`memory.extract`。
- `TokenUsage`：Input（含缓存）、CachedInput、CacheWrite、Output、Reasoning，加一个 Known 标志。
  - 各字段的含义由 model 的上游适配器统一好，usage 只认一种含义（D-usage-9）。
  - 上游没报用量时记 `Known=false`，不记 0。这样“免费”和“不知道”不会混在一起（D-usage-10）。
- `Outcome`：Completed | Failed | Cancelled。
- `Finish`：Outcome 加 TokenUsage。判断两次 Finish 是否相同，就是比较这一对。
- `Status`：Open | Interrupted | Completed | Failed | Cancelled。
- `Transition`：一次状态变化。包括变化前和变化后的 (Status, TokenUsage)，加上 Attribution 和 StartedAt。
- `HourBucket`：StartedAt 按 UTC 截断到小时（D-usage-8）。
- `RollupKey`：三个视图的键。
- `RollupDelta`：RollupKey 加各计数的增量和 TokenUsage 的增量。单个字段的增量可以是负数。

汇总（三个视图）不存金额，只存原始 token 数和各维度。每条记录在 Begin 时把单价冻结进 Attribution（`Price`，micro-credit 每百万 token，各种 token 各一个价），它的花费就是单价乘用量（`Price.Cost`）；用户自己的渠道单价为零（D-mp47-3、D-mp47-4，改写 D-usage-7）。

#### 余额（`usage_balances`）

部署渠道可以给每个用户一份余额。余额就是发放额减去这个用户在这条渠道上各条记录的花费，和记录在同一个事务里维护，所以用量记录是唯一的账本：

- `Begin` 带 `Metered{Grant}` 时，在自己带围栏的事务里读余额。一条 upsert 加 RETURNING，第一次读同时写入发放额，并锁住这一行到事务结束。读到不大于 0 就返回 `ErrCreditsExhausted`，事务回滚，记录和汇总都不写，请求不发。读出错就是存储错误，同样不发。
- `Finish` 在更新汇总的同一个事务里扣掉 `Transition.Charge()`：新用量的花费减旧用量的花费，只有 Finish 有用量，所以就是这次请求的全部花费。迟到的 Finish 升级 Interrupted 时照样扣，因为上游已经收了钱。没有余额行（不计费的渠道）就什么也不扣。
- 透支的上界是同时在途的请求各一次：放行时余额为正，结束时全额扣。
- 锁顺序：租约行、记录、汇总行、余额行。
- `Balance` 用例给列表读余额，和第一次使用一样发放。

没配部署渠道、或这次调用的渠道没有余额，`Begin` 就不读余额：只看这次用的是哪条渠道，和部署形态无关。

#### 事件（只在内部使用，D-usage-6）

`UsageBegun`、`UsageFinished`、`UsageInterrupted`、`UsageUpgraded`。

别的上下文都不读这些事件，所以不对外发布。

#### 领域服务（纯函数）

下面几个是纯计算的函数，不读写任何外部状态。

```go
func AttemptIDOf(ref kernel.LeaseRef) AttemptID          // 唯一映射方式。Begin 和钩子都调用它
func RollupKeys(a Attribution, startedAt time.Time) []RollupKey
func RollupDelta(t Transition) []RollupDelta             // 新贡献减旧贡献。Begin、Finish、Interrupt、升级共用
func SameFinish(a, b Finish) bool
```

#### 错误

`ErrInvalidAttribution`、`ErrInvalidUsage`、`ErrBeginConflict`、`ErrNotBegun`、`ErrFinishConflict`、`ErrAttemptMismatch`、`ErrCreditsExhausted`。

### 用例

用例是一个完整的操作，比如“登记一次请求”。usage 有两个命令、一个反应（别处出事时被动执行）和四个查询。

| 名称 | 类型 | 用到的端口 |
|---|---|---|
| Begin | command（命令） | Atomic, Fence, Records, Rollups, kernel.Clock |
| Finish | command（命令） | Atomic, Records, Rollups, kernel.Clock |
| MarkInterrupted | reaction（对别处事情的反应） | Records, Rollups（通过 `Bind(tx)` 绑定） |
| OwnerStats | query（查询） | Views |
| ConversationUsage | query（查询） | Views |
| RunUsage | query（查询） | Views |
| ListRequests | query（查询） | Views |
| Balance | query（读时发放） | Balances（经 `Bind(tx)`） |

各用例的输入和输出：

- Begin
  - 输入：`BeginInput{RequestID, Lease kernel.LeaseRef, Attribution, Metered *Metered}`。AttemptID 由用例自己调用 `AttemptIDOf(Lease)` 算出，调用方不传。
  - 输出：`error`，可能是 `store.ErrLeaseLost`、`ErrBeginConflict`、`ErrInvalidAttribution`、`ErrCreditsExhausted`、存储错误或 nil。
  - 返回 nil 表示已经提交。model 要等到这之后才能发送请求。
- Finish
  - 输入：`FinishInput{RequestID, Usage app.Usage, Failure *app.Failure}`。
  - 输出：`error`，可能是 `ErrNotBegun`、`ErrFinishConflict`、`ErrInvalidUsage` 或 nil。
- MarkInterrupted
  - 输入：`tx store.Tx`、被放弃的那个 attempt 的旧 `Lease`、`at`。
  - 输出：`error`，只在存储出故障时返回。
- OwnerStats
  - 输入：Principal.Owner、时间范围 [from, to)。必须是 UTC 整点，跨度不超过 400 天。
  - 输出：`[]HourRow`。
- ConversationUsage
  - 输入：Owner, TreeID。
  - 输出：`[]TreeRow`。
- RunUsage
  - 输入：Owner, RunID, Scope(Self\|Lineage\|Subtree)。
  - 输出：`RunTotals`。
- ListRequests
  - 输入：Owner, Filter{From, To, Purpose?, TreeID?, RunID?}, Cursor, Limit≤200。
  - 输出：`[]RequestRow`, NextCursor。

各命令的关键步骤：

- **Begin**：全部步骤在一个事务（`Atomic.Do`）里完成。
  1. 先过围栏 `Fence.Check(r.Tx(), Lease)`，确认租约还有效，再 Get 记录。
  2. 记录不存在：执行 `domain.Begin`，然后 Insert。
  3. Insert 返回 `ErrExists`（这个 RequestID 已经有记录）：在同一个事务里重读，转入“记录已存在”的分支，由 `MatchBegin` 判断。
  4. 新建了记录时，调用一次 `Rollups.Apply` 更新视图。
  5. 带 `Metered` 时最后读余额，不大于 0 就以 `ErrCreditsExhausted` 回滚。记录已经存在（重做）时不再读。
  - 围栏的作用：每个 Begin 要么在 attempt 结束钩子之前提交、被钩子看到，要么被拒绝。
- **Finish**：
  1. 先把 Failure 换成 Outcome：nil→Completed，`Cancelled`→Cancelled，其余→Failed。
  2. Finish 不过围栏，迟到的升级照常接受。
  3. Save 遇到 `ErrVersionConflict`（版本对不上）时，在同一个事务里重读一次，交给状态机决定是升级还是什么也不做。
  4. 更新汇总之后，把这次变化的花费扣进余额。
- **MarkInterrupted**：
  1. 不做 Fence 校验。因为 gen 已经推进，校验一定失败。
  2. `OpenByAttempt(AttemptIDOf(Lease))` 按 RequestID 升序返回这个 attempt 下还 Open 的记录，对每条执行 Interrupt。
  3. 所有增量收集完后，只调用一次 Apply。

### 端口

端口是用例自己声明的接口，说明“我需要外面提供什么”，由外面接上具体实现。下面这段代码定义了 usage/app 的端口：

- `Atomic`：把一组读写放进同一个事务。
- `Repos`：事务里能用的仓储。
- `Fence`：检查租约是否还有效。
- `Records`：读写用量记录。
- `Rollups`：给视图加增量。
- `Views`：查询。
- `Usage`、`Failure`：Finish 的入参类型。

```go
package app

type Atomic interface {
	Do(ctx context.Context, fn func(ctx context.Context, r Repos) error) error
}
// fn 内的读写在同一个 store.Tx 中原子提交。fn 返回错误时整体回滚，不自动重试。Tx 不放进 ctx。

type Repos interface {
	Tx() store.Tx // 不透明令牌，只交给 Fence.Check
	Records() Records
	Rollups() Rollups
}

// 逐字取自 store.Leases.Check。ref 已失效时返回 soft 的 store.ErrLeaseLost，之后的接管要等本事务提交。
// host: var _ app.Fence = (store.Leases)(nil)
type Fence interface {
	Check(tx store.Tx, ref kernel.LeaseRef) error
}

type Records interface {
	Get(ctx context.Context, id domain.RequestID) (*domain.UsageRecord, int64, error) // 找不到时返回 (nil, 0, nil)
	Insert(ctx context.Context, r *domain.UsageRecord) error                          // 唯一键冲突返回 ErrExists，事务不失效
	Save(ctx context.Context, r *domain.UsageRecord, expectedVersion int64) error     // CAS，失败返回 ErrVersionConflict，事务不失效
	OpenByAttempt(ctx context.Context, a domain.AttemptID) ([]Versioned, error)       // 只返回 Open 记录，按 RequestID 升序
}

// 每个事务最多调用一次。先按键合并增量，再按键排序做加法 upsert，只在存储故障时返回错误。
// 全局加锁顺序：lease 行 → usage_records（按 RequestID）→ 视图行（按键）。
type Rollups interface {
	Apply(ctx context.Context, ds []domain.RollupDelta) error
}

// 在 store.DB.Read 快照内只读已提交数据。每个查询都按 Owner 过滤。
type Views interface {
	OwnerHourly(ctx context.Context, o kernel.OwnerID, from, to time.Time) ([]HourRow, error)
	Tree(ctx context.Context, o kernel.OwnerID, t kernel.TreeID) ([]TreeRow, error)
	Run(ctx context.Context, o kernel.OwnerID, r kernel.RunID, s domain.Scope) (RunTotals, error)
	Subtree(ctx context.Context, o kernel.OwnerID, r kernel.RunID) (RunTotals, error) // 递归 CTE，两种引擎共用同一份 SQL
	Requests(ctx context.Context, o kernel.OwnerID, f Filter, c Cursor, limit int) ([]RequestRow, Cursor, error)
}

// Finish 入参为 usage 自有类型，由 host 从 model/app 的类型逐字段映射（D-usage-33）
type Usage struct {
	Known                                          bool
	Input, CachedInput, CacheWrite, Output, Reasoning int64
}
type Failure struct{ Cancelled bool }
```

另外还有两个端口：

- `kernel.Clock`：只有 `Now() time.Time`。测试里可以换成逻辑时钟。
- 向 work 注册的钩子，形状如下：

```go
package worker

// host 把它适配成 work 的 func(ctx, tx, ev work.AttemptEnded, lease kernel.LeaseRef) error，at 取自 ev
func OnAttemptEnd(ctx context.Context, tx store.Tx, lease kernel.LeaseRef, at time.Time) error
```

钩子在 attempt 结束的那个事务里执行，时间点在 gen 推进之后。

它拿到的 lease，和这个 attempt 里 Begin 收到的是同一个令牌。所以两边经 `AttemptIDOf` 算出的 AttemptID 一定相同（D-usage-27）。

### 入口

外面有三条路进到 usage：HTTP 接口、attempt 结束钩子、host 里的适配器。

- `usage/httpapi`：四个查询接口。
  - `GET /api/usage/stats` 调用 OwnerStats。
  - `GET /api/usage/trees/{tree}` 调用 ConversationUsage。
  - `GET /api/usage/runs/{run}?scope=self|lineage|subtree` 调用 RunUsage。
  - `GET /api/usage/requests` 调用 ListRequests。
  - Owner 一律取自 `kernel.Principal`（当前登录身份）。
- `usage/worker`：`OnAttemptEnd` 用 `sql.Bind(tx)` 拿到绑在 work 事务上的 Repos，然后调用 MarkInterrupted。
- host 接线（这部分不在 usage 里）：一个薄适配器，实现 model 声明的 `UsageRecorder`。
  - Begin：逐字段映射到 `BeginInput`。
  - Finish：把 `model/app.Usage` 和 `*model/app.Failure` 映射成 usage/app 里的同名类型。
  - `ErrLeaseLost` 原样透传。
  - usage 不 import model、work 和 eino。

### 数据适配器 `usage/data`

这个包是存储的具体实现。

- 实现 Atomic、Records、Rollups、Views，并导出 `Bind(tx store.Tx) app.Repos`。
- 没有 Fence 端口：Begin 开事务时用 `store.Fenced(lease)` 声明围栏（D-r3-4，修订 D-usage-31）。

表：

- `usage_records`：用量记录。
  - `request_id` 主键，一列 `version`，`lease_key` 和 `lease_gen` 两列。
  - 索引：`(lease_key, lease_gen) WHERE status='open'` 部分索引，以及 `(owner, started_at, request_id)` 索引。
- 视图表：`usage_owner_hourly`、`usage_tree`、`usage_run`（`usage_run` 含 `owner` 和 `parent_run_id`）。
  - 计数列不加 CHECK。

写法：

- Insert 用 `ON CONFLICT DO NOTHING`，再用 `store.ExpectOne` 检查。
- Rollups 用加法 upsert（有就累加，没有就插入）。
- 读走 `store.DB.Read`，写走 `store.DB.InTx`。

迁移和测试：

- 迁移以 `store.Migrations` 的形式交给 Open，分 pg 和 sqlite 两个目录。
- 仓储测试经 `store/storetest/matrix.Run` 在两种引擎上都跑。PG 没配 DSN（连接串）时跳过。

会话树被删除后，用量记录照样保留（D-usage-11）。

### 包与允许的 import

| 包 | 内容 | 允许 import |
|---|---|---|
| `usage/domain` | 聚合、视图、值对象、事件、领域服务 | 标准库、kernel |
| `usage/app` | 每个用例一个类型，端口，Usage/Failure | usage/domain、kernel、store（只用 Tx 类型和错误值） |
| `usage/data` | 端口实现、Bind | usage/app、usage/domain、kernel、store |
| `usage/httpapi` | HTTP 入口 | usage/app、usage/domain、kernel、net/http |
| `usage/worker` | attempt 结束钩子入口 | usage/app、usage/data、store、kernel |

model、work、eino 一律不准 import。

```mermaid
flowchart TB
    host["host 适配器<br/>UsageRecorder / AttemptEnd"]
    httpapi["usage/httpapi"]
    worker["usage/worker"]
    app["usage/app<br/>用例 + 端口"]
    domain["usage/domain"]
    data["usage/data"]
    store["store<br/>Tx / Leases / Migrations"]
    kernel["kernel"]
    host --> app
    host --> worker
    httpapi --> app
    worker --> app
    worker --> data
    app --> domain
    data --> app
    data --> domain
    data --> store
    app --> store
    domain --> kernel
```

### 决策要点

**AttemptID 从哪来（D-usage-27）**：选“由 `AttemptIDOf(LeaseRef)` 映射成 Key 加 Gen”。

- 有三种方案：
  1. work 另外传一个 attempt 序号。
  2. model 自己生成。
  3. 由 `AttemptIDOf(LeaseRef)` 映射成 Key 加 Gen。
- 选第三种的理由：
  - 同一个 key 的 gen 只增不减，(Key, Gen) 能唯一标识一次 attempt。
  - Begin 和钩子拿到的是同一个令牌，两边一定算出同一个值。
- 第一种不可行：钩子拿不到 work 的 attempt 序号。

**Recorder 接口签名归谁（D-usage-28 和 D-usage-33）**：端口由使用它的 model 声明；usage/app 保留自己的入参类型；host 逐字段映射。

- 原因：usage 在 L2 层，不能 import model（L4）或 eino。
- lease、ChannelID、Purpose 必须沿调用链显式传下来，main 没法凭空补出。

**视图不加非负约束（D-usage-25 和 D-usage-30）**：不加 CHECK，也不保留 underflow（减成负数）错误。

- 升级时 Interrupted 计数会减一，增量合并之前的中间值可能暂时为负。
- 如果拦下负数，一旦触发，attempt 结束的事务每次都会回滚，接管就永远卡住。
- 最终值不为负，由 RollupDelta 的性质测试保证。

**事务与钩子的形状（D-usage-32）**：统一用 Atomic、Repos、Bind 这套命名。钩子保持 usage 自己的形状，由 host 适配。这样 usage 不用依赖 work 的事件类型。

**待对齐**：Attribution 里有 ThinkingLevel，但 Begin 用例的输入映射清单里没列这个字段。要么在 model 的 UsageBegin 里补上，要么从 Attribution 里删掉。
