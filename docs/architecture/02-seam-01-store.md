## 接缝 store（存储）

> 实现状态（11-06）：M59 第 2 步已在 `64eb25d` 落地（R2：钥匙与存活分开、进程自停、InTx 重做、去掉兜底轮询、SQLite 启动即接管、桌面单实例）。本节同时按第 3 步（arch-round2 3.2）写成：不透明事务句柄、`store/query`、开事务时声明围栏、Append 合一（D-r3-2、D-r3-4、D-r3-5），代码由 r3-handle 落地。

存储这条轴只有一个接缝，就是 store。接缝指的是可以换实现的边界，每种实现都要通过同一套测试。各上下文（一块独立的业务，有自己的数据和规则）的 data 层读写持久化数据时，只能经过 store。

store 管的事情有四类：

- 事务：一组写入要么全部提交，要么全部作废。
- 钥匙、存活和围栏：钥匙是数据库里的一行“这件事归谁、第几代”，没有到期时间；“持有者活没活着”是进程的事，每个进程一行存活记录；围栏是写入时附上的钥匙代号，代号过时的写入会被拒绝（M59 第 2 步，D-r2-1）。
- 追加日志：只往后追加、不改旧记录的事件流。
- 提交后唤醒：事务提交之后，提醒订阅的进程“有新东西了”。唤醒只由数据的拥有方显式发，store 自己不发。

store 没有“跨流事实”。一次写入要让别的上下文跟着变，由写者在自己的事务里直接调对方的写入函数，或经下层声明的登记点（M59，D-r1-1）。

每个部署只打开一个数据库引擎：

- cloud 用 PostgreSQL。
- desktop 用 SQLite。
- single 两者任选其一。

引擎之间不互相回落，也不同时存在。

包分成三类：

- `store` 是定义包。它只放接口、错误、值类型、`Migrations` 和 `IsolationID`，不 import 任何提供方。
- `store/pg` 和 `store/sqlite` 是提供方，也就是接缝的具体实现。两者互不 import。
- `store/storetest` 是契约套件，即所有提供方都必须通过的同一套测试。它的子包 `store/storetest/matrix` 同时提供两种引擎，只在测试中链接。
- `store/hintbus` 是唤醒传输的定义包，只给提供方、组合根和测试套件用；`store/storetest/bustest` 是它的契约套件。提供方按实例调用注入的构造函数造 bus，不传时用自己的（D-h1-3，见 03-context-01-store）。生产上的第二种传输是 `store/hintbus/redisbus`：默认不用，只有几个进程共用一个 PG 的部署配了 `--hint-bus-url` 才用（D-redis-1）。

下图箭头从“使用方”指向“被依赖方”。

```mermaid
flowchart LR
  host["host ProviderCatalog<br/>按连接串前缀选引擎"]
  def["store 定义包<br/>接口、错误、值类型"]
  pg["store/pg"]
  sq["store/sqlite"]
  st["store/storetest"]
  mx["store/storetest/matrix<br/>只在测试中链接"]
  ctx["各上下文 data 层"]
  host --> pg
  host --> sq
  pg --> def
  sq --> def
  st --> def
  mx --> pg
  mx --> sq
  mx --> st
  ctx --> def
```

### 契约

定义包里没有 `Open`。两个提供方各自导出一个 `Open`，签名完全相同。由 host 的 ProviderCatalog 看连接串（DSN）的 scheme 前缀，决定调用哪一个。

`Open` 在全局迁移锁下，按上下文执行数据库迁移，然后为本进程登记一行存活记录，并启动本进程唯一的续期计时器。SQLite 如果拿不到状态目录的排他锁，返回 `store.ErrLocked`。SQLite 拿到锁之后，在登记本进程之前把库里所有存活记录作废：锁保证不会有别的进程活着，崩溃前那次启动持有的钥匙因此立刻可被接管（M61，D-r2-10）。PG 不做这一步，上一次的持有者按存活行到期。

```go
// store/pg 与 store/sqlite 各导出一份，签名相同。
// Open 在全局迁移锁下按上下文执行迁移，登记本进程的存活行。SQLite 拿不到状态目录排他锁时返回 store.ErrLocked；
// 拿到锁后先作废所有不是本次启动的存活行。
func Open(ctx context.Context, dsn string, migs []store.Migrations) (store.DB, error)
```

存活行的 TTL 来自 DSN 参数 `liveness_ttl`，默认 45 秒，和旧系统工作项租约的默认长度一样。续期每 TTL/3 一次，续期累计失败超过 TTL 的 2/3 时进程自停（D-r2-12）。

打开后拿到的 `DB` 是存储句柄，下面是它的接口。要点如下：

- 写数据用 `InTx`。传进去的函数 fn 里的所有写入是一次原子提交。fn 只能用它收到的那个 ctx，这个 ctx 带着事务标记和事务时限。
- 不能嵌套。拿带标记的 ctx 再调 `InTx` 或 `Read`，直接返回 `ErrNestedTx`。
- 什么情况会回滚：fn 返回错误、panic、ctx 取消或超时。
- 事务重做只有一条规则，由 `InTx` 做（D-r2-6）：
  - 确定没提交（死锁、序列化失败、SQLite BUSY、锁或语句超时、连接在 COMMIT 之前断开）：整个 fn 重跑。
  - 提交结果未知：只有用 `Fenced(ref)` 声明了围栏的事务才重跑。重跑时代号没变、而这个围栏下的追加遇到期望序号已被占，说明上次已经写进去了，这次回滚并按成功返回；代号变了，返回 `ErrLeaseLost`。没声明围栏的，返回 `ErrCommitUnknown`，交给调用方。
  - 退避从 20ms 起翻倍，封顶 TTL/6；总时长不超过存活行 TTL 的 2/3，也不超过 ctx；本进程自停时立刻停止重做。用尽后返回最后一次的错误（`ErrRetryable` 或 `ErrCommitUnknown`）。
  - fn 可能执行多次，所以 fn 在事务和 `OnCommit` 之外不能留下效果，闭包里的变量每次开头重置。fn 自己返回的错误不重做。
- 围栏是事务的属性，不是每次追加的参数（D-r3-4）。`Fenced(refs...)` 声明“这个事务在这几把钥匙下写”：
  - 事务开头用一条语句对这些钥匙行加 FOR SHARE、核代号。有一把的代号已被推进，整个 `InTx` 返回 `ErrLeaseLost`，fn 不执行。
  - 事务的围栏集合 = 开事务时声明的，加上事务里 `Acquire` 成功的，加上事务里 `Check` 过的。后两种是事务里才知道的钥匙（刚取得的，或刚从行里读出来的调用方钥匙），自动并进来。同一个键在一个事务里只上一次库。
  - 带围栏的流追加只在内存里比对：流的 fenceKey 不在集合里，这一项返回 `ErrFenceMismatch`；在，就直接写。FOR SHARE 让之后的接管等到本事务提交，所以不用再核。
  - 提交未知的判定对每把声明的钥匙都适用：任一把代号变了返回 `ErrLeaseLost`；都没变、而声明的围栏下某项追加遇到期望序号已被占，就按成功返回。
- 只读用 `Read`。整个 fn 看到的是同一份一致的快照，不会挡住正在写的人。
- `Isolate` 按 id 派生或重新附着一个隔离实例，数据和生产完全分开。同一个 id 永远指向同一个实例，迁移重复执行也没有副作用。`cleanup` 销毁这个实例的全部数据。在隔离实例上再调 `Isolate`，返回 `ErrNestedIsolation`。

下面的代码里，`DB` 之后是两个句柄和一个 SQL 子包（D-r3-2）：

- `Snapshot` 和 `Tx` 是不透明句柄。app 可以持有、往下传，可以把它交给 `Leases`、`Logs`、`Hints` 这些有类型的操作，但拿不到执行 SQL 的方法。Tx 也是一个 Snapshot，事务里读得到自己的写。
- `Tx` 的 `OnCommit`：登记的回调只在 COMMIT 确认成功后，按登记顺序执行；回滚或 `ErrCommitUnknown` 时不执行。它只管本进程的内存，比如停掉本进程的 attempt、推实时帧；别的进程靠拥有方发的唤醒得知（D-r1-3）。`Tx` 只能由 `InTx` 创建。
- 执行 SQL 的东西都在子包 `store/query`：`Q`（Exec、Query、QueryRow）、`Result`、`Rows`、`Row`、`ExpectOne`、`Pick`，以及从句柄取出查询面的 `query.Of`。只有各上下文的 data 层和 store 的提供方能 import 它（archtest 第一条）。
- `ExpectOne` 用来做按版本号的条件更新（version CAS：只有版本号没变才更新成功）。影响的行数不是 1，就返回 `ErrVersionConflict`。这是一个 soft result，意思是正常的业务结果，不会让事务失效（见下文“词汇”）。
- `Pick` 按当前引擎返回对应的 SQL 片段。这是唯一允许写方言差异的地方。
- ctx 上只留 store 自己的“已在事务里”标记，用来拒绝嵌套，也是 SQLite 唯一写连接上防止自己等自己的检查；事务本身不经 ctx 传。

```go
type DB interface {
	// InTx 在一次原子提交内执行 fn。fn 收到的 ctx 带事务标记和事务时限，fn 内只能用这个 ctx。
	// 用带标记的 ctx 再调 InTx 或 Read，返回 ErrNestedTx。
	// fn 返回错误、panic、ctx 取消或超时，都会回滚。
	// 确定没提交时整个 fn 重跑；提交结果未知时只有声明了 Fenced 的才重跑，否则返回 ErrCommitUnknown。
	InTx(ctx context.Context, fn func(ctx context.Context, tx Tx) error, opts ...TxOption) error
	// Read 在整个 fn 内提供一致的只读快照，不阻塞写者。
	Read(ctx context.Context, fn func(ctx context.Context, s Snapshot) error) error
	// Isolate 派生或附着以 id 命名的隔离实例。同一个 id 始终指向同一个实例，迁移幂等执行。
	// cleanup 销毁该实例的全部数据。对隔离实例再调 Isolate 返回 ErrNestedIsolation。
	Isolate(ctx context.Context, id IsolationID) (db DB, cleanup func(), err error)
	Engine() Engine
	Leases() Leases
	Process() Process
	Logs() Logs
	Hints() Hints
	// Close 停掉续期计时器、关掉连接，不标死存活行：效果和进程崩溃一样。正常停机先调 Process().Retire。
	Close() error
}

// TxOption 目前只有 Fenced。
type TxOption interface{ txOption() }

// Fenced 声明这个事务在 refs 的围栏下写：开事务时一条语句 FOR SHARE、核代号，
// 有一把被推进就返回 ErrLeaseLost；提交结果未知时按重做规则重跑。可以给多次，取并集。
func Fenced(refs ...kernel.LeaseRef) TxOption

// Snapshot 是一次一致读的不透明句柄，app 只能持有和往下传。
type Snapshot interface {
	snapshot() // 只能由 Read 或 InTx 创建
}

// Tx 是一次原子提交的不透明句柄，也是一个 Snapshot（读得到自己的写）。
type Tx interface {
	Snapshot
	// OnCommit 注册的回调只在 COMMIT 确认成功后按注册顺序执行。
	// 回滚或 ErrCommitUnknown 时不执行。只用于本进程的内存效果。
	OnCommit(fn func())
	// fn 这一次运行结束后关闭；提交了的话在它的 OnCommit 之后，绝不更早（ctx 被取消也不提前关）。
	// 这是回滚一侧的原语（D-rt1-1）：为这个事务先拿了东西的持有者（execution 的 exec 钥匙
	// Hold、批量写入器切走的块），OnCommit 没跑就在这里放掉。
	Done() <-chan struct{}
	tx() // 只能由 InTx 创建，绑定 InTx 的 ctx
}
```

```go
// package query：只给各上下文的 data 层和 store 的提供方用。
type Q interface {
	Exec(sql string, args ...any) (Result, error)
	Query(sql string, args ...any) (Rows, error)
	QueryRow(sql string, args ...any) Row
}

// Of 取出句柄的查询面。句柄来自 Read 时只读。
func Of(s store.Snapshot) Q

// ExpectOne 用于 version CAS。影响行数不为 1 时返回 store.ErrVersionConflict，这是 soft result。
func ExpectOne(r Result) error

// Pick 返回当前引擎对应的 SQL 片段，是唯一的方言钩子。
func Pick(e store.Engine, pg, sqlite string) string
```

钥匙接口 `Leases`。钥匙行是 `(key, gen, holder)`，没有到期时间。代号 Gen 每次 Acquire 成功都加一。持有者一律是进程身份（`Process().Holder()`），调用方不传 holder，也没有按用途起名的持有者（D-r2-1）。“持有者活着”指持有者的存活行存在、没过期。各方法的意思：

- `Acquire`：钥匙没有活着的持有者时取得，即钥匙不存在、已放手，或持有者的存活行已过期或已作废。“没有活着的持有者”的判断和 Gen 加一在同一条条件 UPDATE 里。钥匙有活着的持有者时立刻返回 `ErrLeaseHeld`（soft），本进程自己持有也一样；失败不持有任何锁。调用前必须先 `Process().Hold(ctx, key)`，否则返回 `ErrUnregistered`；本进程身份已结束、或本进程自己的存活行已过期（同一条语句里判断）时返回 `ErrProcessStopped`，所以合盖醒来、还没续期的进程接不走自己的钥匙。
- `Steal()` 是 Acquire 的一个参数，不看持有者活没活，直接把 Gen 加一、换成本进程。只给 machine 和 egress 的连接用（同一台电脑、同一个标签页重连），工作项和 attempt 不准用。原来的 `Steal` 方法并进这里。
- `Check`：核 ref 是不是本事务围栏集合里的当前代号（D-r3-4）。键已在集合里（开事务时声明的、事务里 Acquire 的、之前 Check 过的），只在内存里比 Gen，不上库；第一次见到的键，对钥匙行加 FOR SHARE 核一次，再并进集合。Gen 被推进过返回 `ErrLeaseLost`（soft）。不看存活：持有者的存活行过期了、但还没人接管时，它仍是唯一的写者，写入是对的。FOR SHARE 让之后的接管等到本事务提交。事务开头就知道的钥匙用 `Fenced` 声明，不在事务里 Check；Check 只给事务里才读到的钥匙（machine 从 Call 行读出的调用方钥匙、批量落库时各流的父钥匙）。
- `Get`：按给定的键读持有者、Gen 和持有者是否活着。不存在的键不出现在结果里。
- `Release`：放手。Gen 对得上时清掉 holder，Gen 保留，钥匙立刻可被接管；对不上返回 `ErrLeaseLost`（soft）。
- `Forget`：钥匙没有活着的持有者时删掉这一行；持有者活着返回 `ErrLeaseHeld`（soft）；行不存在时什么也不做。

```go
type LeaseInfo struct {
	Holder string
	Ref    kernel.LeaseRef
	Live   bool // 持有者的存活行存在且没过期；已放手时 Holder 为空、Live 为 false
}

type AcquireOption interface{ acquireOption() }

// Steal 让 Acquire 不看持有者是否活着，直接 Gen 加一。只给 machine 和 egress 的连接用。
func Steal() AcquireOption

type Leases interface {
	// Acquire 在 key 没有活着的持有者时以本进程身份取得，Gen 加一；否则立即返回 ErrLeaseHeld（soft），不持有任何锁。
	// key 没有先 Hold 返回 ErrUnregistered；本进程身份已结束返回 ErrProcessStopped。
	Acquire(tx Tx, key string, opts ...AcquireOption) (kernel.LeaseRef, error)
	// Check 核 ref 是不是本事务围栏集合里的当前代号：集合里已有的键只在内存里比，第一次见到的键
	// FOR SHARE 一次再并进集合。Gen 不符返回 ErrLeaseLost（soft）。
	Check(tx Tx, ref kernel.LeaseRef) error
	// Get 读给定键的持有者、Gen 和持有者是否活着，不存在的键不在结果里，结果顺序不作保证。
	Get(s Snapshot, keys ...string) ([]LeaseInfo, error)
	// Release 放手：清掉 holder，Gen 保留。Gen 不符返回 ErrLeaseLost（soft）。
	Release(tx Tx, ref kernel.LeaseRef) error
	// Forget 在没有活着的持有者时删除行。持有者活着返回 ErrLeaseHeld（soft），行不存在时为空操作。
	Forget(tx Tx, key string) error
}
```

进程接口 `Process`。每个 DB 句柄（包括每个隔离实例）是一个进程身份：一行存活记录 `(holder, expires_at)`，一个计时器，一份进程内“正在用的钥匙”登记（D-r2-3）。

- `Holder`：当前身份。自停后换新身份，旧身份不再复用。
- `Hold`：登记“我要用这把钥匙”。必须在发出 Acquire 的事务之前调；Acquire 失败、或放手的事务提交之后，调返回的 `done`。同一把钥匙可以同时登记多次，最后一个 `done` 之后才算没在用。返回的 ctx 在本进程自停时以 `ErrProcessStopped` 取消，持有者在它上面跑 attempt、起工具进程、开连接。
- `Live`：读当前活着的持有者，和其中最早的到期时刻（DB 时钟）。给 work 挑接管候选用。
- `Alive`：当前身份有已登记的存活行。自停到重新登记之间、以及 Retire 之后为 false。host 的 `/readyz` 读它（D-mp40-1）。
- `StartedAlone`：本句柄第一次登记身份的那个事务里，没有别的进程的存活行还活着。之后重新登记不改它。SQLite 打开时持有状态目录锁，剩下的行都是本目录早先的启动，所以恒为真。run 启动时据此决定要不要重开待答问题的离开计时（D-away-1）。
- `Retire`：正常停机的最后一步，把本进程的存活行标死并发一条存活 Hint，别的进程立刻可以接管还没放手的钥匙。之后 Acquire 返回 `ErrProcessStopped`。

```go
type Process interface {
	Holder() string
	// Hold 在 Acquire 之前登记 key，done 在 Acquire 失败或放手的事务提交之后调用。
	// 返回的 ctx 派生自 ctx，本进程自停时以 ErrProcessStopped 取消。
	Hold(ctx context.Context, key string) (held context.Context, done func())
	// Live 返回活着的持有者，以及其中最早的存活行到期时刻（没有时为零值）。
	Live(s Snapshot) (holders []string, next time.Time, err error)
	// Alive：当前身份有已登记的存活行；自停到重新登记之间、Retire 之后为 false。
	Alive() bool
	// StartedAlone：第一次登记身份时没有别的活着的存活行；之后不变。
	StartedAlone() bool
	// Retire 标死本进程的存活行并发存活 Hint。数据库不可达时返回错误，别的进程按存活行到期接管。
	Retire(ctx context.Context) error
}
```

续期、对账和自停都在 store 里，消费方只管 Hold 和 done：

- 计时器每 TTL/3 跑一次续期事务：延长本进程的存活行（只在它没过期、没作废时成功），返回钥匙表里本进程名下的所有钥匙，以及活着的持有者。
- 对账：续期返回的钥匙里，在这次续期开始前已经不在登记里的，就地按 `(key, gen, holder)` 条件放手。这覆盖结束事务提交结果未知、协程 panic、导入中途出错又没放手。刚登记、正放手的钥匙都还在登记里，不会被误放。
- 自停：续期累计失败超过 TTL 的 2/3，或续期读到自己的存活行已过期、已作废（比如合盖醒来）。这时本进程身份立刻结束：所有 Hold 返回的 ctx 以 `ErrProcessStopped` 取消，Acquire 拒绝。等登记清空（attempt 都返回、工具进程都已杀掉、连接都已关上），再在一个事务里删掉旧存活行、登记新身份，并发存活 Hint。数据库不可达时按续期节奏重试。等登记清空，是为了不和接管它的新 attempt 同时跑同一个工具。
- 存活行过期即 Resync：计时器对准“本进程下次续期”和“别人最早的存活行到期”两者里较早的那个；收到存活 Hint 时立刻重读。发现有持有者不再活着，或对账放掉了钥匙，就在本进程的 HintBus 上发一次 Resync（D-r2-8）。正常情况下别人的存活行总比本进程的下次续期晚，所以空闲时只有续期这一条事务。

日志接口 `Logs`。一条“流”是同一个 key 下按 seq（序号）排好的一串事件。head 是这条流当前最后一条的 seq。

- `Create`：建一条流。建的时候绑定一个以后不能改的 fenceKey（围栏用的租约键）；传空串表示这是无围栏流。可以顺带写入初始事件 evs，seq 从 1 开始。流已存在时返回 `ErrStreamExists`（soft）。
- `Append`：给一条或多条流追加，每项一个结果，和输入按下标对应（D-r3-5，原来的 AppendBatch 并进来）。每项先检查 heads 行里的 head 是否等于调用方以为的 ExpectedSeq，相等才插入；带围栏的流（fenceKey 不为空）在本事务的围栏集合里比对，不在集合里是 `ErrFenceMismatch`。不带围栏参数（D-r3-4）。某项失败，这一项一条都不写，但不让事务失效，其他项照写。失败有 `ErrSeqConflict`、`ErrNotFound`、`ErrFenceMismatch`、`ErrEmptyAppend`，都是 soft result；调用方要整体回滚，返回这个错误即可（D-r2-5）。只追加一条流的调用方读 `[0]`；语句数和原来的单条 Append 一样。
- `Head`：返回当前 head 和 FenceKey。流不存在时返回 `ErrNotFound`。
- `Range`：按 seq 从小到大读 (after, upTo] 这一段。upTo=0 表示读到末尾。

```go
type Logs interface {
	// Create 创建流，绑定不可变的 fenceKey（空串表示无围栏流），可同时写入初始 evs，seq 从 1 起。
	// 流已存在时返回 ErrStreamExists（soft）。
	Create(tx Tx, table, key, fenceKey string, evs []Event) (kernel.Seq, error)
	// Append 按项分别对 heads 行做 CAS（head=ExpectedSeq）、在本事务的围栏集合里比对 fenceKey，
	// 成功才插入。失败的项一条都不写，也不让 Tx 失效。结果与输入按下标一一对应。
	Append(tx Tx, table string, items []AppendItem) []AppendResult
	// Head 返回当前 head 和 FenceKey。流不存在时返回 ErrNotFound。
	Head(s Snapshot, table, key string) (head kernel.Seq, fenceKey string, err error)
	// Range 按 seq 升序读 (after, upTo]，upTo=0 表示读到末尾。
	Range(s Snapshot, table, key string, after, upTo kernel.Seq) iter.Seq2[Record, error]
}

type AppendItem struct {
	Key         string
	ExpectedSeq kernel.Seq
	Events      []Event
}

type AppendResult struct {
	Head kernel.Seq
	Err  error
}
```

唤醒接口 `Hints`。Hint 是提交后才发的“醒一醒”信号：

- `Publish`：在事务里登记一条 Hint，COMMIT 确认成功后才发出去；回滚或 `ErrCommitUnknown` 时丢掉。payload 不超过 256 字节，只放 ID。
- `Subscribe`：收同一个数据库（或同一个隔离实例）里所有进程发的 Hint，包括本进程自己发的。订阅连接断开又恢复后，补发一个 Resync。ctx 结束时关闭 channel。

只有拥有方调 `Publish` 才会有 Hint。store 不会因为 Create、Append 或别的写入自动发任何 Hint。话题常量由发布方导出，订阅方 import（D-r1-2）。

```go
type Hints interface {
	// Publish 在 tx 内登记一条 Hint，COMMIT 确认成功后投递。回滚或 ErrCommitUnknown 时丢弃。
	// payload 不超过 256 字节，只放 ID。
	Publish(tx Tx, topic string, payload []byte) error
	// Subscribe 接收同一 DB（或同一隔离实例）中所有进程发布的 Hint，包括本进程。
	// 订阅连接恢复后补发 Resync。ctx 结束时关闭 channel。
	Subscribe(ctx context.Context, topics ...string) <-chan Hint
}
```

store 返回的错误都有明确类型，共有下面这些：

- `ErrSeqConflict`、`ErrLeaseLost`、`ErrLeaseHeld`、`ErrVersionConflict`
- `ErrNotFound`、`ErrStreamExists`、`ErrFenceMismatch`
- `ErrLocked`、`ErrCommitUnknown`、`ErrNestedTx`、`ErrNestedIsolation`、`ErrTxAborted`
- `ErrRetryable`：一个错误覆盖多种“确定没提交”的情况，包括死锁、序列化失败、SQLite BUSY、lock 超时、statement 超时和 COMMIT 之前断开。InTx 自己按重做规则重跑，用尽后才返回给调用方。
- `ErrUnregistered`：Acquire 的键没有先 Hold，是代码缺陷。
- `ErrProcessStopped`：本进程身份已结束（自停或 Retire 之后）。Hold 返回的 ctx 以它为取消原因。

### 词汇

**句柄与事务**

- **DB**：存储句柄，每个部署只有一个。它持有引擎独占的资源，并记住打开时用的 Migrations。
- **Tx**：一次原子提交的不透明句柄（D-r3-2）。app 可以持有、往下传、交给 store 的有类型操作；只有 data 层经 `query.Of` 在上面跑 SQL。
  - 它绑定 InTx 交给 fn 的那个带标记的 ctx。
  - 语义下限是 READ COMMITTED（只读到已提交的数据）加条件写（带条件的写，条件不满足就不写）。
  - 不可嵌套，不跨 goroutine，可以用 OnCommit 登记提交后的回调。
- **Snapshot**：一次一致读的不透明句柄，Read 给出；Tx 也是一个 Snapshot。
- **Q**（`store/query`）：执行 SQL 的接口，`query.Of(句柄)` 取得，Tx 和 Read 快照共用。SQL 一律用 `?` 当占位符，由提供方改成各引擎自己的写法。
- **围栏集合**：一个事务在哪几把钥匙下写。开事务时 `Fenced` 声明的，加上事务里 Acquire 成功的和 Check 过的；每个键一个事务只上一次库（D-r3-4）。
- **Poisoned Tx（失效事务）**：Tx 里只要出现一次 SQL 层面的错误，就进入失效状态，之后的调用一律返回 `ErrTxAborted`。两种引擎行为一样。
- **Soft result（软结果）**：条件不满足（代号、序号、版本号、存在与否对不上）一律是软结果，不会让 Tx 失效；只有 SQL 错误让 Tx 失效。这是一条规则，不按来源分（D-r2-5）。
  - 包括 `ErrLeaseHeld`、`ErrLeaseLost`、`ErrSeqConflict`、`ErrFenceMismatch`、`ErrVersionConflict`（来自 ExpectOne）、`ErrNotFound`、`ErrStreamExists`、`ErrEmptyAppend`，以及 Append 的逐项结果。
  - 提供方用“影响 0 行的条件写”或先读后判实现它们，不会触发 SQL 错误。
- **Engine**：取值 `pg` 或 `sqlite`。仓储代码只能用 `Pick(pg, sqlite)` 写少量方言片段。
- **Value types（值类型）**：两种引擎都接受的参数和读出类型：`time.Time`（UTC，精确到微秒）、`bool`、`int64`、`string`、`[]byte`、NULL 和 JSON 文本。

**钥匙、存活与围栏**

- **LeaseRef{Key, Gen}**：定义在 kernel 里，是唯一的围栏令牌。钥匙行存在期间，同一个 key 的 Gen 只增不减，永不复用。
- **Lease（钥匙）**：一行 `(key, gen, holder)`，没有到期时间。
  - 持有者没有活着的存活行时，由 Acquire 接管，Gen 加一。
  - 带 `Steal()` 的 Acquire 不看存活，只给 machine 和 egress 的连接用。
  - 以后不再用的键，用 Forget 删掉这一行。
- **Liveness row（存活行）**：每个进程身份一行 `(holder, expires_at)`，按数据库实时时钟计时，PG 上用 `clock_timestamp()`。每 TTL/3 续一次。过期、作废或不存在，都算持有者已死。
- **Holder（持有者）**：进程身份，每次 Open 和每次自停后各新建一个。
- **Hold 登记**：进程内“正在用的钥匙”，只在内存里，续期时用来对账。
- **FenceKey**：流在 Create 时绑定、之后不能改的租约键。
  - FenceKey 非空时，每次 Append 都必须带上 Key 相同的 LeaseRef。
  - FenceKey 为空的流是无围栏流，只检查 expectedSeq（CAS）。

**日志**

- **Log**：拥有方在自己的迁移里建 `<t>` 和 `<t>_heads` 两张表，表的形状由 store 规定。
  - 日志表是 `(key, seq, type, ver, data, at)`，`(key, seq)` 唯一，seq 从 1 起连续。
  - heads 表是 `(key, head, fence_key)`。
- **Event{Type, Ver, Data}**：Log 里的一条记录，store 不看里面的内容。编码和 upcaster（把旧版本记录升级成新格式的代码）都归拥有方。

**唤醒**

- **Hint{Topic, Payload}**：提交后才发出的唤醒信号，只由拥有方显式 Publish。可能丢、可能被合并、可能重复，不承载数据本身。读者收到后自己去库里读。
- **Resync**：本进程合成的一个 Hint，提醒读者把自己关心的东西全部重读一次。唤醒丢失只有四种情形，每种都以 Resync 补上，所以读者不需要兜底轮询（D-r2-8）：
  - 订阅连接断开又恢复；
  - 订阅缓冲溢出，丢了 Hint；
  - 发送方在提交后、发出前死了：任何进程看到一行存活记录过期或被标死，都在本进程发一次 Resync。对账放掉钥匙时也发。
  - 提交结果未知、其实已提交：那次的 Hint 和 OnCommit 都没发生。InTx 在其后的重做成功、或返回未声明围栏的 `ErrCommitUnknown` 时，经 HintBus 向所有进程发一次 Resync（PG 走 NOTIFY）。重做发现自己上次已结束的消费方，另把那次本该在 OnCommit 里做的本进程效果补上（如 RunEnd 重做时停掉本进程的根 attempt）。
  - 另有第五种，它不是唤醒丢了：Hint 或 Resync 已经到了，被叫醒的那次读自己失败。这时没有别的 Hint 会再来，只能读者自己再试：`kernel.ReadRetryDelay` 从 250ms 起，每次翻倍，封顶 8 秒，直到读成功。work 的认领循环（一轮读 Candidates 或 Acquire 失败）和 execution 的 `StopWatch`（重读 stopping 失败）都这样做；读失败可以返回给调用方的读者（如 Follow）不需要。
- **存活 Hint**：Retire 和自停后换身份时发的 Hint，话题 `store.liveness`，由 store 自己订阅，用来立刻重读活着的持有者。

**迁移与隔离**

- **Migrations{Context, PG, SQLite fs.FS}**：每个上下文的迁移，按引擎分目录存放，只往前走。
- **IsolationID**：调用方给的隔离实例名字，比如回放会话 id。同一个 id 永远指向同一个实例。
- **Isolated DB（隔离实例）**：由 `DB.Isolate` 派生的实例，供测试用（服务端回放已随 M47 删除）。
  - 数据、租约和 Hint 与生产完全隔开。
  - 在任何进程里、包括崩溃之后，都能凭 id 重新附着。
  - cleanup 销毁这个实例。

### 每个提供方必须保证

1. **原子性**。InTx 里的所有写入，包括 Log、Lease 和 Hint 登记，要么全部提交，要么全部消失。回滚时：不发 Hint，不执行 OnCommit 回调，也不留下任何看得见的写入。
2. **OnCommit**。回调只在 COMMIT 确认成功后按登记顺序执行，执行时已经在事务之外。回滚和 `ErrCommitUnknown` 时一律不执行。回调里 panic 不影响已经提交的结果。
3. **禁止嵌套**。拿带事务标记的 ctx 再调 InTx 或 Read，立即返回 `ErrNestedTx`，不另开连接，也不等待。跨上下文的写入函数一律接收 tx 参数，自己不调 InTx。
4. **两种引擎报错的行为一样**。
   - 任何 SQL 层面的错误都让 Tx 失效，之后的调用返回 `ErrTxAborted`。条件不满足是 soft result，不让 Tx 失效。
   - 仓储不能指望报错后还能接着执行。仓储自己预期的唯一冲突，要写成 `ON CONFLICT DO NOTHING` 加 `ExpectOne`。
5. **隔离下限**。
   - 写语句只看得到已提交的数据。
   - 所有不变量（任何时候都必须成立的规则）只靠这几样表达：heads CAS、`(key, seq)` 唯一、version CAS 和钥匙的 Gen。不依赖 SERIALIZABLE。
   - Read 在整个 fn 内是一致快照：PG 用 REPEATABLE READ READ ONLY，SQLite 用单个读事务。
6. **围栏只核代号，严格有先后**。
   - 围栏只要两样：Gen 相等，以及接管和带围栏的写严格排出先后。不核到期：持有者的存活行过期了、但还没人接管时，它仍是唯一的写者（D-r2-2）。
   - 对同一个 key，声明了它的事务（开事务时的 `Fenced`、事务里的 Check）与 Acquire（含 Steal）之间严格排出先后：钥匙行的 FOR SHARE 持有到提交。
   - 旧 Gen 的写入，要么在接管之前提交，要么返回 `ErrLeaseLost`。
   - PG 提供方对钥匙行加 `FOR SHARE`，接管是一条带 `FOR UPDATE` 语义的条件 UPDATE。SQLite 靠同一时刻只有一个写者来保证。
7. **Acquire 失败不留副作用**。失败的 Acquire 不持有行锁，不挡住持有者带 fence 的追加，也不会因为尝试的先后顺序不同而死锁。PG 上先执行 `INSERT … ON CONFLICT DO NOTHING`，再执行一条 `UPDATE … SET gen = gen+1, holder = $me WHERE holder 为空或 holder 没有活着的存活行`，同一条语句里核本进程自己的存活行没过期。
8. **围栏绑定**。
   - 流的 FenceKey 在 Create 时写进 heads 行，之后不能改。
   - 带围栏的流，只接受围栏集合里有它的 FenceKey 的事务的追加，否则这一项返回 `ErrFenceMismatch`（D-r3-4）。
   - 无围栏的流，任何事务都能追加，和事务声明了哪些钥匙无关。
   - 围栏集合里的键，一个事务只上一次库；之后的追加只在内存里比对。
   - 两种流共用同一套 seq 保证。
9. **Log 顺序**。
   - 同一个 key 的 seq 从 1 起连续，没有空洞。
   - expectedSeq 必须等于 head。大于或小于 head 都返回 `ErrSeqConflict`，而且一条都不写。
   - 并发追加时恰好一方成功；并发 Create 同一个 key，也恰好一方成功。
   - 已提交的记录不能修改。
10. **Append 的失败只影响本项**。某一项失败时，这一项一条都不写，同一次调用的其他项照常写，事务仍可用（D-r3-5）。
11. **没有跨流事实，也没有水位**。store 不提供跨流的全局顺序。一次写入的连带变化，由写者在同一个事务里做完，原子提交直接给出“恰好一次”，不需要游标、水位和至少一次投递（M59，D-r1-1）。
12. **唤醒只由拥有方发**。store 不自动发 Hint：Create、Append 和别的写入提交后都没有 Hint，除非拥有方在同一个事务里调了 `Hints.Publish`（D-r1-2）。
13. **Hint 只是提示**。
    - Hint 只在 COMMIT 确认成功后发出，可能丢、被合并或重复，但绝不会早于提交。
    - 订阅连接恢复、订阅缓冲溢出、看到存活行过期或被标死、对账放掉钥匙，一定在本进程补发 Resync。
    - 读者不做兜底轮询（D-r2-8）。以后才到期的事，由提交时的 Hint 带上到期时间，读者自己定计时器（D-r1-6）。
    - PG 提供方不在业务事务里执行 NOTIFY，热路径上的提交不会因此被排成一队。发送连接出错时，没发出的 Hint 留着，重连后重发（Hint 本来就可以重复）；只有发送进程死了才会丢，由存活规则补上。
14. **存活时钟**。
    - 存活行的续期、到期和“持有者活没活着”的判断，只用数据库的实时时钟：PG 上用 `clock_timestamp()`，不用 `now()`。
    - 替换应用时钟不影响存活判断。
    - 钥匙行存在期间 Gen 只增不减，经过 Release 和 Steal 也不复用。
15. **Get 只看传进来的键**。Get 只按主键查传入的 keys，不扫描其他键。
16. **Forget 回收**。Forget 只在钥匙没有活着的持有者时删行。持有者活着返回 `ErrLeaseHeld`，行不变。行不存在时什么也不做，可以重复调。删除后 Get 不再返回这个键。
17. **失败分类**。
    - store 只返回有类型的错误。条件不满足是 soft result，要不要回滚由调用方决定；只有 SQL 错误让 Tx 失效（D-r2-5）。
    - 业务事务只按第 25 条重做，不做别的重试。
18. **事务要短**。
    - 两种引擎都给每个 Tx 设时限，超时就中止并回滚，之后的调用返回 `ErrTxAborted`。SQLite 由 ctx 到期触发 interrupt。
    - 时限必须小于存活行 TTL 的三分之一。
    - Tx 里禁止做外部 I/O，这条由使用方自己遵守。
19. **批量写要分批**。拥有方的批量删除和迁移回填必须分批做，每批一个短事务。cloud 不再要求独占 PG 集群，超时也不再要求设在 ROLE 上：这两条只为事实水位存在（D-r1-1）。
20. **类型一致**。
    - 提供方只接受 Value types。
    - `time.Time` 在两种引擎上读回来都是 UTC 微秒，并且按时间正确排序。SQLite 上存成 INTEGER 微秒。
    - 含 NUL 字符的 string，以及 JSON 文本里的 `\u0000` 转义，在两种引擎上都先替换成 U+FFFD 再写入，读回来是 U+FFFD，不报错（M39，按旧系统）。
    - 不支持的类型仍然直接报错。
21. **迁移**。
    - 在全局迁移锁下，每个版本恰好执行一次。
    - 迁移只往前、只做扩展。需要收缩的改动，拆成 expand 和 contract 两次发布。
    - 滚动发布期间，旧二进制必须能在新 schema 上跑。
22. **单引擎、单进程独占**。SQLite 实例靠状态目录的排他锁，保证只被一个进程打开。一个 DB 只对应一个引擎，提供方之间不互相回落。
23. **链接隔离**。定义包不 import 任何提供方，提供方之间也互不 import。`cmd/desktop` 的依赖闭包里没有 `store/pg` 和 pgx，CI 用 `go list -deps` 检查。
24. **隔离实例**。
    - 隔离实例和父实例之间、隔离实例相互之间，数据、租约和 Hint 都互相看不见。其余保证和父实例完全相同。
    - 同一个 id，在任何进程里、重启或崩溃之后再调 Isolate，都附着到同一个实例，迁移重复执行没有副作用。
    - cleanup 删除这个实例，不留残余。
    - 每个隔离实例有自己的存活行、计时器和 Hold 登记。
25. **事务重做**（D-r2-6）。
    - 确定没提交的错误，InTx 整个重跑 fn。
    - `ErrCommitUnknown` 只在声明了 `Fenced(ref)` 时重跑：代号没变、这个围栏下的追加遇到期望序号已被占，就回滚并按成功返回，OnCommit 回调照常执行一次。代号变了返回 `ErrLeaseLost`。同一条流在一个 attempt 里只有一个写者，是这条判断的前提。
    - 没声明围栏的 `ErrCommitUnknown` 原样返回。
    - 退避 20ms 起翻倍、封顶 TTL/6，总时长不超过 TTL 的 2/3，自停时立刻停。
26. **存活与接管**（D-r2-1、D-r2-3）。
    - 接管的条件只有一个：钥匙没有活着的持有者。
    - 一个进程的存活行过期，它名下所有钥匙在同一时刻都可被接管。
    - 续期只在自己的存活行没过期、没作废时成功；过期后不“抢救”续上。
27. **对账**。续期时，本进程名下、在续期开始前已不在 Hold 登记里的钥匙，按 `(key, gen, holder)` 条件放手。还在登记里的一律不动。
28. **自停**（D-r2-4）。续期累计失败超过 TTL 的 2/3，或读到自己的存活行已过期、已作废：所有 Hold 的 ctx 以 `ErrProcessStopped` 取消，Acquire 拒绝；登记清空后才换新身份。
29. **SQLite 启动即接管**（D-r2-10）。sqlite.Open 拿到状态目录排他锁后，作废所有不是本次启动的存活行。PG 不提供这一条，上一次的持有者按存活行到期。
30. **空闲只有续期**。没有业务写入时，每个进程每 TTL/3 只有一个续期事务，没有别的查询。

### 各部署形态的提供方

| 提供方 | 部署形态 | 是什么 |
|---|---|---|
| `store/pg` | cloud、single | PostgreSQL 实现 |
| `store/sqlite` | desktop、single | SQLite 实现 |
| `store/storetest` | 三种形态共用（不是提供方） | 契约测试套件 |

**`store/pg` 的实现要点**

- Hint：经 `Tx.OnCommit` 交给每个进程的一条专用连接，合并后发 `pg_notify`。LISTEN 分发也由这条连接负责，按发送方 pid 去掉自己发出的回声。
- 迁移锁用 advisory lock。Read 用 REPEATABLE READ READ ONLY。
- Isolate：用以 IsolationID 命名的 schema（`CREATE SCHEMA IF NOT EXISTS`），Hint 通道加前缀。cleanup 执行 `DROP SCHEMA … CASCADE`。
- Get 用 `key = ANY($1)` 按主键查找，和存活表左连接算 Live。
- Forget 执行条件 DELETE。影响 0 行时再查一次这行在不在，以区分 `ErrLeaseHeld` 和空操作。
- 存活表 `store_processes(holder, expires_at)`。续期是一条 `UPDATE … WHERE holder=$me AND expires_at > clock_timestamp()`，加一条读本进程名下钥匙和活着的持有者的查询，在同一个事务里。过期很久的存活行由续期顺手删掉；删掉的行和过期的行一样算死。

**`store/sqlite` 的实现要点**

- WAL 模式。写事务用 `BEGIN IMMEDIATE`，保证同一时刻只有一个写者。
- 事务时限到期时，由 ctx 触发 interrupt 并回滚。
- time 存成 INTEGER 微秒。
- 任何 SQL 错误之后，提供方都主动把 Tx 标成失效，和 PG 的行为对齐。
- Hint 走进程内总线，按实例分区。
- 启动时对状态目录加排他文件锁，迁移锁也用这把锁。拿到锁后，在登记本进程的同一个事务里删掉存活表的所有旧行（D-r2-10）。
- Isolate 打开固定路径 `isolates/<id>.db`。cleanup 关闭并删除这个文件，以及它的 WAL 和 SHM 文件。

**`store/storetest` 的要点**

- 只 import `store`。
- `Run(t, open func(t) store.DB)` 跑完整契约。
- `Bench` 提供 Hint 和提交吞吐的基准，只作参考。
- 子包 `matrix` 的 `Engines(t)`，为各上下文的仓储测试同时提供两种引擎的隔离实例（R26 矩阵）。

host 的 ProviderCatalog 会按部署形态（form）拒绝“cloud 配 SQLite”这种组合。`cmd/desktop` 的 catalog 只链接 `store/sqlite`。

### 消费者

谁在用 store、各用哪些部分：

- **host**：
  - ProviderCatalog 按 DSN scheme 调 `pg.Open` 或 `sqlite.Open`，并汇总各上下文的 Migrations。
  - StackFactory 用 `DB.Isolate` 为回放建一套隔离栈。
  - `Purge(id)` 凭同一个 id 重新附着，再调 cleanup。
- **conversation**：
  - 新分支和导入时调 `Logs.Create`，`fenceKey=kernel.WriterKey(branch)`，并带上初始事件。导入先 Hold 再 Acquire 根分支的写者钥匙，持有者是进程身份，不再是 `"import:"+tree`；中途出错没放手，下一次续期时对账放掉。
  - 分支流的追加在 run attempt 的事务里，围栏是开事务时声明的 WriterKey 钥匙。
  - BranchMeta 用 version CAS。连带变化（会话列表、收件箱）在同一个事务里直接写，提交后要唤醒的读者由它 `Hints.Publish`。
  - purge 分支时 Forget `WriterKey(branch)`。
- **execution**：
  - run 根执行流的块 Log 带围栏，用 WriterKey 租约。
  - 工具 exec 流的 FenceKey 是 `kernel.ExecFenceKey(exec)`，由每个进程一个的批量写者用多项的 Append 写入。exec 钥匙由驱动它的 attempt 先 Hold 再 Acquire，不续租；批量写者不再逐个续子钥匙。
  - Pending 是无围栏流，由不持有租约的一方用 expectedSeq CAS 追加。
  - `Tx.OnCommit` 推进本进程内存里的编号，`Hints.Publish` 唤醒其他进程的读者。执行结束时还有前台子执行没结束，就在同一个事务里入队 `execution.cascade`。
  - Purge 时 Forget `ExecFenceKey(exec)`。
- **memory**：ObservationLog 用无围栏流。运行结束时，memory 经 run 的“运行结束”登记点，在 run 的事务里入队提取工作项。
- **capture**：客户端上传的录制流是无围栏流，seq 由设备给出，靠 expectedSeq CAS 去重。
- **run（含 loop）、tools**：开跨上下文的事务，在 `Fenced` 里声明自己持有的钥匙，往下调各方收句柄的写入函数（D-r3-1、D-r3-7）。
- **inbox、environment、model、usage**：提供收句柄的写入函数，参与上层开的事务。
- **work**：
  - Candidates 用 `Process.Live` 挑接管候选：运行中、持有者不在活着的持有者里（D-r2-7）。
  - 认领和接管都是 Hold 之后一次 Acquire，每个事务只认领一项。没有续租。
  - 用 `Leases.Get` 找到活着的持有者，并发出 cancel Hint。
  - 入队、重排和重试退避的提交，用 `Hints.Publish` 发一条带到期时间的 Hint，派活循环据此按时醒来（D-r1-6）。
  - attempt 结束的事务声明 `Fenced(lease)`，提交结果未知时由 InTx 重做。
  - Purge 时 Forget `work:ItemID`。
- **machine、egress**：
  - 连接上来时 Hold，再用带 `Steal()` 的 Acquire 拿 holder 钥匙；用 `Leases.Get` 的 Live 判断“已连接”，即钥匙在、持有者活着。用 Hints 加数据库行做跨进程的调用路由。
  - egress 在 SweepCalls 时 Forget `egress:req:RequestID`。
- **model、usage、files、agent、identity**：用小聚合的 version CAS 和读视图。
- **activity**：每条分支一行、每棵树一行版本号，由各写者在自己事务的最后一步直接调用更新。列表流在一个 Read 快照里读树的行和版本号（D-r1-4）。
- **host**：正常停机时，在各入口和 work 放手之后调 `Process().Retire`，最后才 Close（D-r2-9）。

### 契约测试用例

每个用例都在两种引擎上各跑一遍。

**事务**

- TxRollback：fn 返回错误、panic 或 ctx 取消之后，所有写入和 Hint 都看不见、不发出，OnCommit 回调不执行。
- TxOnCommit：提交成功后，OnCommit 回调按登记顺序各执行一次。回滚和人为制造的 `ErrCommitUnknown` 下都不执行。
- TxNested：拿 fn 收到的 ctx 再调 InTx 或 Read，立即返回 `ErrNestedTx`，不另开连接，也不等待。
- TxAbortedParity：一条语句触发唯一冲突后，下一条语句返回 `ErrTxAborted`，提交失败。
- SoftResultsKeepTx：出现 `ErrLeaseHeld`、`ErrVersionConflict`、`ErrStreamExists`、Append 某项失败（序号冲突、围栏不符）之后，同一个 Tx 仍能继续写入并提交。
- RetryableClassified：人为制造的 PG 死锁、lock timeout 和 SQLite BUSY，在 Engine 层都分类为 `ErrRetryable`。
- RedoNotCommitted：注入一次 40P01（SQLite 上一次 BUSY），InTx 重跑 fn 后成功，fn 执行两次，OnCommit 只执行一次。
- RedoCommitUnknownWritten：声明 `Fenced(ref)` 的事务注入一次 `ErrCommitUnknown`，其实已写入：重跑后按成功返回，记录不重复。
- RedoCommitUnknownNotWritten：同上，其实未写入：重跑后写入。
- RedoCommitUnknownTakenOver：同上，重跑前钥匙已被接管：返回 `ErrLeaseLost`。
- CommitUnknownUnfenced：没声明围栏的事务注入 `ErrCommitUnknown`：原样返回，fn 只执行一次。
- LongTxBound：事务超过时限后被中止，之后的调用返回 `ErrTxAborted`。SQLite 上其他写者随后可以继续写。
- VersionCAS：两个写者拿同一个 version 去更新，一个成功；另一个经 ExpectOne 得到 `ErrVersionConflict`。
- ReadSnapshotStable：Read 里两次查询之间，有并发写入提交了，两次读到的结果仍然一样。

**Hint**

- HintAfterCommit：提交前订阅者收不到 Hint，提交后能收到，回滚后永远收不到。payload 超过 256 字节时 Publish 报错。
- HintResync：强行断开订阅连接（PG 上用 `pg_terminate_backend`）后，订阅者收到 Resync，之后的 Hint 照常到达。
- bus 级用例在 `store/storetest/bustest`，直接拿一个 bus 跑，不经过 DB：Delivers、Topics、ResyncReachesAll、OverflowResyncs、CloseEndsSubscriptions、CloseDrains、OtherProcess、Isolated、ResyncAfterReconnect。matrix 的 `TestHintBusPerInstance` 验证提供方按实例造 bus、ID 稳定且各不相同、隔离实例的 Hint 走自己的 bus、由所属 DB 关闭。
- 劣化 bus（`bustest.Degraded`，只在测试里）是第二种实现的样本：包在真实 bus 外面，按契约允许的程度做到最坏，发送和接收两侧都会丢、合并、重复、延迟，本进程也从不立即送到，不去重，丢了以后 100ms 内补一个 Resync。它自己先跑过 bustest（两种引擎各一遍），再经 `matrix.HintBus` 注入，跑 ClaimLoop（`work/data` 的 `TestClaimLoopDegradedBus`，以及崩溃后接管的 `TestCrashThenReopenTakesOver` 换成劣化 bus 的 `TestCrashThenReopenDegradedBus`）和 Follow（`execution/data` 的 `TestFollowDegradedBus`）：每个到期条目恰好认领一次；读者不丢不重读到 Seal，包括另一个进程的读者，以及只在 cut 写库的 run 流（D-h1-4）。
- Redis bus（`store/hintbus/redisbus`，生产提供方，只在配置了时用）是一个什么都不存的第二种传输：每个实例一个 Redis 频道，Hint 都经 Redis pub/sub 送达（本进程也一样），Redis 对当时连着的订阅者至多送一次，断开期间发的全丢，重新订阅确认后发 Resync。它在 miniredis 上跑 bustest，也在它外面套劣化 bus 再跑一遍；真 Redis 容器上的 `TestRealRedisContract` 用杀掉重启来断线，CI 设 `MOCHY_REQUIRE_REDIS=1`，没 docker 就失败。重连后不发 Resync、共用一个频道、Close 不发完队列，这几种弄坏的变体都被 bustest 抓住。两个服务端经它共用一个 PG：e2e 的 `TestStopOnHolderAndOnPeerRedisBus`，含 Redis 清空重启之后的一次停止。archtest 只许 `cmd/server` 选它，`cmd/desktop` 不许链接它或 go-redis（D-h3-1、D-h3-2、D-redis-1 到 D-redis-3）。
- NoAutoHint：只做 Create、Append 和普通写入、不调 Publish 的事务提交后，订阅者收不到任何 Hint。

**Log**

- CreateWithEvents：Create 时带三条初始事件，Head 返回 3 和绑定的 FenceKey，Range 读回 seq 1..3。对同一个 key 再 Create，返回 `ErrStreamExists`，一条都不写。
- CreateRace：两个事务并发 Create 同一个 key，恰好一个成功。
- AppendSeq：从空的无围栏流开始连续追加，Range 读回的 seq 连续。两个追加者用同一个 expectedSeq 并发追加，恰好一个成功，另一个得到 `ErrSeqConflict`。
- AppendGap：expectedSeq 大于 Head 时，返回 `ErrSeqConflict`，一条都不写。
- AppendMissingStream：对没 Create 过的 key 追加，返回 `ErrNotFound`。
- FenceRequired：带围栏的流，在没有声明它的 FenceKey、或声明的是别的键的事务里追加，这一项返回 `ErrFenceMismatch`，一条都不写。
- UnfencedAnyTx：无围栏流在声明了别的钥匙的事务里也能追加，只按 ExpectedSeq CAS 判断。
- FenceDeclaredOnce：声明了一把钥匙的事务里追加十次、Check 同一个 ref 三次，钥匙表只被读一次（数语句，D-r3-4）。
- FencedOpenLost：开事务时声明的钥匙已被接管，InTx 返回 `ErrLeaseLost`，fn 一次都不执行。
- FenceJoinsOnAcquire：事务里 Acquire 一把钥匙，再给绑定这把钥匙的流追加，成功，不另读钥匙行。
- BatchStaleByOne：head=5、expectedSeq=4、批量写 3 条时，这条流一条都不写，同批其他流正常提交。
- AppendPartial：一次 Append 四项，分别是围栏不在集合里、seq 冲突、流不存在、正常。前三项各自返回对应的错误，第四项照常提交。
- AppendOneItem：只有一项的 Append，语句数和合并前的单条 Append 相同。
- LogShape：每张 Log 表和它的 heads 表（含 fence_key 列），都符合规定的列和唯一约束。

**钥匙、存活与围栏**

- FenceStale：A 持有 gen=1；A 的存活行过期后，B 用 Acquire 接管，得到 gen=2。A 再以 `Fenced(gen=1)` 开事务追加，InTx 返回 `ErrLeaseLost`，没有写入任何记录。
- FenceInterleaveAppendFirst：A 声明了钥匙的事务还没提交时，B 对持有者已死的钥匙 Acquire 在 200ms 内不返回。A 提交后，B 才拿到 gen=2。
- FenceInterleaveTakeoverFirst：B 的接管先执行但还没提交时，A 以 `Fenced` 开事务被挡在开头的 FOR SHARE 上。B 提交后，A 得到 `ErrLeaseLost`。
- FenceRace：让追加和接管并发 N 次，断言接管提交之后提交的记录都不带旧 Gen。
- TakeoverAfterExpiry：A 的存活行过期后，B 的 Acquire 成功，A 旧代号的写被拒。
- NoTakeoverWhileLive：A 的存活行没过期时，B 的 Acquire 返回 `ErrLeaseHeld`，A 的写成功。
- ExpiredHolderStillWrites：A 的存活行过期、但还没人接管时，A 带 fence 的追加成功。
- ProcessExpiryFreesAll：一个进程的存活行过期，它名下的所有钥匙在同一时刻都可被接管。
- LivenessClockRealtime：在一个已经开了很久的事务里判断存活，结果以实时时钟为准。替换应用时钟不影响判断。
- LeaseLifecycle：被活着的持有者持有时 Acquire 返回 `ErrLeaseHeld`。Release 后再 Acquire，Gen 严格大于之前。Get 返回的持有者、Gen 和 Live 都正确。
- AcquireLiveHeld：对持有者活着的钥匙 Acquire（本进程自己持有也一样），返回 `ErrLeaseHeld`，Gen 和持有者都不变，持有者随后的带 fence 追加照常成功（D-int-3）。
- AcquireUnregistered：没有先 Hold 的键 Acquire，返回 `ErrUnregistered`。
- AcquireOwnRowExpired：本进程自己的存活行已过期时 Acquire，返回 `ErrProcessStopped`，钥匙不变。
- LeaseGetKeys：传入四个键，分别是持有者活着、持有者已死、已释放和不存在；Get 返回前三个，Live 分别为 true、false、false。
- LeaseForgetHeld：对持有者活着的钥匙 Forget，返回 `ErrLeaseHeld`，行、持有者和 Gen 都不变，同一个 Tx 仍能提交。
- LeaseForgetIdempotent：对已释放的钥匙 Forget，会删掉这一行；再 Forget 是空操作，返回 nil。对持有者已死的钥匙 Forget，同样删掉这一行。
- FailedAcquireNoLock：A 持有钥匙、开着带 fence 的追加事务时，B 的 Acquire 失败返回，B 的事务不结束。这时 A 的提交不被挡住。
- LeaseContention：M 个事务并发 Acquire 同一个持有者已死的 key，恰好一个成功。其余的在获胜事务提交后立即返回 `ErrLeaseHeld`。
- StealFencesOld：持有者活着时带 `Steal()` 的 Acquire 让 Gen 加一，旧 Gen 的 Append 和 Check 返回 `ErrLeaseLost`。交错顺序与 FenceInterleave 用例一致。
- LeaseCheckLostKeepsTx：B 接管后，A 在自己的 Tx 里对旧 Gen 调 Check，返回 `ErrLeaseLost`。同一个 Tx 之后的普通写入成功，提交后看得见（D-int-74）。
- ForeignLeasesDoNotStarve：大量没人用的陈旧 exec 钥匙存在时，`Process.Live` 和 work 的接管候选不受影响。
- ReconcileLeaked：Acquire 成功后不放手就 done（模拟结束事务失败、导入中途出错）：下一次续期时就地放手，钥匙可被接管，本进程收到 Resync。
- ReconcileKeepsHeld：认领提交和协程启动之间注入延迟，同时触发一次续期：Gen 不变，钥匙不被放手。
- SelfStopOwnRowExpired：续期时读到自己的存活行已过期（模拟合盖超过 TTL）：所有 Hold 的 ctx 以 `ErrProcessStopped` 取消；登记清空之前不换身份，清空之后换新身份，新身份能 Acquire 旧钥匙，Gen 加一。
- SelfStopRenewFailing：续期连续失败超过 TTL 的 2/3（PG 上断开连接）：同上自停。
- ResyncOnExpiry：一个进程不 Retire 就停止续期，另一个进程在它的存活行到期后一个计时器周期内收到 Resync；丢掉一条业务 Hint 的读者因此补读到。
- RetireHandover：A Retire 后，B 在 1 秒内接管 A 没放手的钥匙，A 旧代号的写返回 `ErrLeaseLost`。
- BootTakeover：不 Retire 直接 Close 再 Open：SQLite 上 1 秒内接管旧钥匙；PG 上按存活行 TTL 接管。
- IdleOnlyRenewal：空闲 60 秒（假时钟），除了续期没有别的语句。

**类型、迁移、部署与隔离**

- TypeRoundTrip：每种 Value type 写进去再读出来都一样，包括 NULL、时区换算成 UTC、按时间 ORDER BY。含 NUL 的字符串读回来是 U+FFFD，不支持的类型报错。
- MigrateOnce：两个进程并发 Open 同一个 PG，每个迁移版本只执行一次。重复 Open 是空操作。
- MigrationParity：每个上下文的 PG 和 SQLite 迁移目录，版本号集合一致。这是静态检查，CI 对所有上下文执行。
- SQLiteExclusive：对同一个状态目录第二次 Open，返回 `ErrLocked`。
- Isolation：
  - 同一个 DB 派生的两个隔离实例之间、隔离实例和父实例之间，数据、租约和 Hint 互相看不见。
  - cleanup 后不留残余。
  - 对隔离实例再调 Isolate，返回 `ErrNestedIsolation`。
- IsolateReattach：
  - 用某个 id 派生实例并写入数据，然后关掉父 DB。重新 Open 后用同一个 id 再调 Isolate，读到原来的数据，迁移不重复执行。
  - cleanup 之后再用这个 id Isolate，得到空实例。
  - SQLite 上 cleanup 后 `isolates/<id>.db` 不存在。
- LinkClosure：静态检查 store 定义包和 storetest 不 import 任何提供方，`cmd/desktop` 的依赖闭包里没有 `store/pg` 和 pgx。

### 不在契约内

下面这些 store 不管：

- 业务表的结构、索引和查询语义，归各拥有方。拥有方只受 Log 表和 heads 表形状的约束。
- 按 DSN 选引擎，这由 host 的 ProviderCatalog 负责。跨引擎的数据迁移也不在契约内（D-store-4）。
- SERIALIZABLE 隔离、通用的锁原语、SKIP LOCKED 认领原语。拥有方对自己的行加 `FOR UPDATE` 是它自己的 SQL，经 `query.Pick` 写，store 不提供也不检查（D-r4b-5）。
- ORM 和查询构建器。方言差异只用 Pick 片段表达。
- 阻塞式的 Tail 或 Follow API。流的续读（读到末尾后接着等新记录）归 execution，用 Hint 加 Range 实现。
- 跨流的全局时间顺序、事实、水位、游标，以及 Hint 的可靠投递（D-r1-1）。
- down migration 和 OnRollback 回调。
- 重做规则之外的重试：没声明围栏的 `ErrCommitUnknown`、重做用尽后的错误，以及 fn 自己返回的错误，由调用方处理。
- 全文检索。activity 需要时，用 Pick 分别写 PG FTS 和 FTS5 两个片段，store 不提供这个原语。
- 吞吐目标。Bench 只作参考，不作为通过条件。
- 按前缀扫描钥匙，以及接管候选的排序和上限。这些归 work 自己的表和索引（D-r2-7）。
- 哪些键可以 Forget、键会不会被复用，由拥有方保证（D-int-30）。
- 每个持有者自己的 ctx 怎么停下工具进程、关掉连接。store 只负责在自停时取消 Hold 返回的 ctx。
- blob 的接口和 CAS 语义，属于独立的 blob 定义包（D-storeseam-24）。连接池的调优参数也不在契约内。
