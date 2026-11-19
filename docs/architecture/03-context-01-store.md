## 上下文 store

> 实现状态（11-06）：M59 第 2 步已在 `64eb25d` 落地（R2：钥匙与存活分开、进程自停、InTx 重做、去掉兜底轮询、SQLite 启动即接管、桌面单实例）。第 3 步（不透明句柄与 `store/query`、开事务时声明围栏、Append 合一，D-r3-2、D-r3-4、D-r3-5）的设计也写在本节，代码由 r3-handle 落地。

store 是存储的底座。PG 和 SQLite 的差别只在 store 里出现，别的上下文看不到。

store 属于 durable-infra（持久化基础设施）这个子域，只依赖 kernel。它对外提供下面这些能力：

- 事务，以及“提交成功后再执行”的回调。
- 带围栏的追加。钥匙是数据库里的一行“这件事归谁、第几代”，没有到期时间。围栏是写数据时附上的钥匙代号，代号过时的写入会被拒绝。
- 钥匙本身，以及进程存活：每个进程一行存活记录、一个续期计时器、一份进程内“正在用的钥匙”登记。
- 事务重做：确定没提交的整个重跑，提交结果未知的在声明了围栏时重跑（D-r2-6）。
- Hint：提交后才投递的唤醒信号，只由数据的拥有方显式发。
- Pick：按引擎挑选 SQL 写法。
- 按引擎分目录的迁移。
- Isolate：隔离实例，凭 id 能重新连回同一个。

PG 和 SQLite 真正不同的只有这些：锁、认领、通知、围栏、迁移锁，以及少量方言写法。这些差异只在本上下文里处理。其他上下文的仓储（读写自己表的代码）只写一份，在两种引擎上都跑一遍测试（矩阵测试）。

store 没有“事实”这个概念，也没有水位、游标和尾随。一次写入要让别的上下文跟着变，由写者在自己的事务里做完（M59，D-r1-1）。

store 不管三件事：

- 业务表结构和查询语义。
- 用哪种引擎。由 host 按 DSN 决定。
- 钥匙键怎么起名。由拥有方提供，store 不解析。
- 持有者怎么停下自己的工具进程和连接。store 只在自停时取消 Hold 返回的 ctx。

### 领域

这一层是纯规则，不碰数据库，也不读时钟。

#### 聚合与日志

聚合是一组要整体读写、有自己规则的数据；日志是只追加、写入后不能改的记录序列。

**Lease（aggregate）：钥匙**

钥匙只记“归谁、第几代”，“活没活着”是进程的事（M59 第 2 步，D-r2-1）。

规则（不变式，任何时候都必须成立）：

- 一行是 `(key, gen, holder)`，没有到期时间。holder 为空表示已放手。
- 每个 key 同一时刻最多一个持有者。持有者一律是进程身份。
- gen（代号）每次 Acquire 成功就加一（带 Steal 的也一样）。钥匙行存在期间，同一个 key 的 gen 只增不减。Release 之后 gen 不回退，也不复用。
- 带 fence 的写入在同一个 Tx 里只校验两项，任一项不满足就拒绝（D-r2-2）：
  1. `ref.Key` 等于这条流的 FenceKey；
  2. `ref.Gen` 等于当前 gen。
- 不核到期。持有者的存活行过期了、但还没人接管时，它仍是唯一的写者，写入是对的。接管和带围栏的写靠 FOR SHARE 对条件 UPDATE 严格排出先后。
- 接管的条件只有一个：钥匙没有活着的持有者（holder 为空，或 holder 的存活行过期、已作废、不存在）。“没有活着的持有者”的判断和 gen 加一在同一条语句里，所以还活着的持有者不会被误拦。
- 本设计不提供 Revoke（强制收回）。要让持有者停下，走 work.Cancel 发 cancel Hint。进程变成僵尸时，等它的存活行过期、被接管，它的写入自然失败。
- Steal 是 Acquire 的一个参数，不看存活，直接抢。它只用于 `machine:` 和 `egress:` 的连接（持有者代次），run attempt 不得使用。
- 存活一律按调用方传进来的 DB 时钟 `now` 判断。domain 不读时钟。
- Forget 只删没有活着的持有者、而且以后不再用的键。持有者活着时 Forget，返回 `ErrLeaseHeld`。

命令：

下文说的“soft 错误”，指不会让整个事务作废的错误，调用方可以在同一个 Tx 里接着写。

- `Acquire(key, me, holderLive, now)`：key 不存在、已放手，或持有者不活着时成功，gen+1，holder=me，产出 LeaseAcquired。gen>1 且上一任没有 Release，就标 `Takeover=true`（接管）。其他情况返回 soft 的 `ErrLeaseHeld`，什么都不改。
- `Steal(key, me)`：不管当前状态，gen+1 并换成 me，`Takeover=true`。
- `Check(ref)`：gen 不一致返回 `ErrLeaseLost`。
- `Release(ref)`：gen 一致时清掉 holder，gen 保留；否则返回 `ErrLeaseLost`。
- `Forget(holderLive)`：
  - 已放手或持有者不活着：删掉这一行，gen 一起丢掉；
  - 持有者活着：返回 soft 的 `ErrLeaseHeld`；
  - Absent：什么都不做，可以重复调用。
- `Info(holderLive)`：给 `Leases.Get` 用，返回持有者、gen 和 Live。

```mermaid
stateDiagram-v2
    [*] --> Free0
    Free0 --> Held: "Acquire gen+1"
    Held --> Free: "Release gen 保留"
    Held --> Orphaned: "持有者存活行过期或作废 派生状态"
    Orphaned --> Held: "持有者自停前仍可写 同一 gen"
    Orphaned --> HeldNext: "Acquire 任何人 gen+1"
    Free --> HeldNext: "Acquire gen+1"
    Held --> HeldNext: "Acquire+Steal gen+1"
    Free --> Absent: "Forget"
    Orphaned --> Absent: "Forget"
    Absent --> Absent: "Forget 空操作"
```

读图说明：

- Absent 与 Free(0) 等价。Free0 是第一次 Acquire 之前的状态。
- Orphaned（无主）是推算出来的状态，不存进库：钥匙行没变，只是持有者不活着了。Check 不拒绝它，只有 gen 被推进才拒绝。
- Held 状态下 Forget 返回 `ErrLeaseHeld`。
- gen 一旦加一，旧的 ref 就永远失效。

**Liveness（aggregate）：进程存活行**

每个进程身份一行 `(holder, expires_at)`（D-r2-3）。

- Open 和每次自停后各新建一行，holder 不复用。
- 续期 `Renew(now, ttl)`：只在 `now < expires_at` 时成功，expires_at=now+ttl。已过期返回 `ErrProcessStopped`，不“抢救”续上：过期之后别人可能已经接管，本进程必须先自停。
- `Retire()`：标死（expires_at 改到过去，或删掉这一行，两者等价）。
- `Alive()`：当前身份有已登记的存活行时为 true。自停（续期发现本行过期或已标死，或续期失败满 TTL 的 2/3）到新身份登记成功之间为 false，Retire 之后一直为 false。它是 store 自己对“本进程现在能不能持有钥匙”的判断，host 的 `/readyz` 读它（D-mp40-1），不另发查询。
- 活着 = 行存在且 `now < expires_at`。行不存在、过期、标死，都算死。
- SQLite 拿到状态目录排他锁后，`ExpireAllBut(boot)` 把不是本次启动的行全部作废（D-r2-10）。

**Registry（进程内）：正在用的钥匙**

不存进库，只在 app 层。`Hold(key)` 加一个令牌，`done` 去掉这个令牌；一把钥匙只要还有令牌就算在用。续期对账 `Reconcile(owned, snapshot)`：返回 owned 里、在续期开始前的快照中没有令牌的那些钥匙，由续期事务按 `(key, gen, holder)` 条件放手。

**Log（log）：流日志**

一条流是同一个 key 下按 seq（序号）排好的条目。

规则：

- `(key, seq)` 唯一。seq 从 1 开始，连续、没有空洞。条目写入后不能改。
- 追加时要求 `expectedSeq == head`（调用方以为的末尾等于实际末尾）。大了小了都返回 `ErrSeqConflict`，一条都不写。所以同一条流的提交顺序就是 seq 顺序，读者续读时直接按 seq 读，不需要水位。
- 每条流在 Create 时绑定一个 FenceKey，之后不能改，写在 heads 行上（heads 行是每条流一行、记着末尾序号的那张表）。
  - 空串表示这条流没有围栏，例如 Pending、capture。
  - 有围栏的流：只有围栏集合里有这个 FenceKey 的事务能追加（M59 第 3 步，D-r3-4）。集合里的键在本事务里已经核过 gen 并加了 FOR SHARE，追加只在内存里比对，不再核一次。
  - 没围栏的流：任何事务都能追加。
  - 不符合时这一项返回 `ErrFenceMismatch`。
- Create 不需要租约，靠 heads 行唯一来互斥。两个人同时创建同一个 key，恰好一个成功，另一个得到 `ErrStreamExists`。已存在的流不能重建，所以导入数据的一方没法绕过当前持有者。
- 一次 Append 至少写一条。新条目的 seq 依次是 expectedSeq+1 到 expectedSeq+n。

命令：

- `Create(table, key, fenceKey, evs)`
- `Append(table, items)`：一项或多项，每项一个结果（D-r3-5，原 AppendBatch 并进来）。失败的项不写，也不让 Tx 作废。不带围栏参数。
- `Head` 和 `Range(after, upTo]`

状态变化：Absent -Create-> Open(head=n)，Open -Append-> Open(head+n)，删除后进入终态，key 不再复用。删除由拥有方在自己的表里做，store 不提供 Drop。

**MigrationLedger（aggregate）：迁移台账**

台账记着库里已经执行过哪些迁移。规则：

- 每个引擎、每个上下文各有一个迁移目录。
- 已执行的版本必须是目录从头开始的连续一段，已知版本的 checksum 不能变。
- 库里有本程序不认识的更高版本时，照样容忍。前提是迁移只做扩展，这样滚动发布期间旧进程还能跑。
- 每条迁移都在一个事务里、拿着全局迁移锁执行，所以不存在“执行到一半”（dirty）的状态。
- Open 和 Isolate 返回的 DB 一定已经迁移完。

命令是 `Plan(known, applied)` 和 `Apply(m)`，状态只有 Pending -Apply-> Applied。

**Versioned（aggregate）：带版本号的小聚合**

这是小聚合的 CAS（比较后再写）：新建时 expected=0；保存时 expected 必须等于当前 version，成功后 version+1。单行的并发改写只用这一种乐观并发手段。先读一组行或一个计数、再据此写的不变量，CAS 挡不住，拥有方可以在同一 Tx 里对自己的行加 `FOR UPDATE`，锁子句只经 `query.Pick` 拿，SQLite 上为空（D-r4b-5）。data 层用 `ExpectOne(r)` 表达，冲突时返回 soft 的 `ErrVersionConflict`，Tx 不作废。

#### 值对象

值对象是只看内容、不看身份的小数据类型。

| 名称 | 含义 |
|---|---|
| `Key` | 流或租约的键，由拥有方构造，store 不解析（例子见表下） |
| `Seq` | kernel 的流内序号，0 表示空流 |
| `LeaseRef{Key, Gen}` | kernel 的围栏令牌 |
| `LeaseInfo{Holder, Ref, Live}` | 当前谁持有、持有者活没活着，用于路由、cancel Hint 和“已连接” |
| `FenceKey` | 流创建时绑定、之后不变的租约 key，空串表示无围栏 |
| `HolderID` | 进程身份，每次 Open 和每次自停后新建；钥匙行和存活行都按它记 |
| `Version` | 小聚合的乐观并发版本号 |
| `Event{Type, Ver, Payload}` / `Record` | 流条目，store 只存不解；Record 是读回时带 seq 的条目 |
| `Hint{Topic, Payload}` | 提交后投递的唤醒信号（见表下） |
| `Engine` / `EngineCaps` | pg 或 sqlite，以及能力位（见表下） |
| `IsolationID` | Isolate 的命名空间（见表下） |
| `Migration{Version, Name, Checksum, Engine}` | 迁移目录中的一条 |

补充说明：

- `Key` 的例子：`kernel.WriterKey(branch)`、`kernel.ExecFenceKey(exec)`、`"work:"+ItemID`。
- `Hint`：可能丢、可能被合并、可能重复。Payload 只放 ID，不超过 `MaxHintBytes=256`。
- `EngineCaps`：能力位是 `{MultiProcess, CrossProcessHints}`，即“能否多进程共用”和“Hint 能否跨进程”。PG 为 true/true，SQLite 为 false/false。
- `IsolationID`：PG 下是以 id 命名的 schema，SQLite 下是 `isolates/<id>.db`。钥匙、存活行和 Hint 通道都放在这个命名空间里，每个隔离实例有自己的进程身份。

#### 事件

store 自己不对外发任何 Hint。Create 和 Append 提交后不自动唤醒读者；要唤醒，由流的拥有方在同一个事务里 `Hints.Publish`（D-r1-2）。下面的事件只写日志，或只在 domain 内部产出。

- `MigrationApplied{Engine, Component, Version}`：只写日志。
- `LeaseAcquired` 和 `LeaseReleased`：只在 domain 内产出，给参考模型比对用。不对外发 Hint，因为没人消费。

#### 领域服务

领域服务是不属于某一个聚合、但仍是纯规则的函数。

- `CheckFence(stream, set) error`：唯一的一条围栏规则，Append 用。流无围栏就放行；有围栏时 FenceKey 必须在事务的围栏集合里，否则 `ErrFenceMismatch`。gen 只在键进集合时核一次（开事务、Acquire、第一次 Check），规则是 `Lease.Check`：只核 key 和 gen。
- `SplitBatch(streams, set, items) (accepted, rejected)`：每项各自核对末尾序号（head CAS）并做 CheckFence，互不影响。一项和多项走同一个函数。
- `Classify(err) Class`：失败分类只有一条规则。条件不满足（代号、序号、版本号、存在与否对不上）是 soft；SQL 错误让 Tx 作废；作废的里面再分“确定没提交”（可整个重做）和“提交结果未知”（D-r2-5、D-r2-6）。
- `RedoBackoff(n, ttl) time.Duration`：20ms 起翻倍，封顶 TTL/6。总时长上限 TTL 的 2/3。
- `CoalesceHints(hs) []Hint`：同一个事务里按 (Topic, Payload) 去重，超过 256 字节的 Hint 拒绝。
- `EngineOf(dsn)`：只看 DSN 的 scheme。
- `RequireMultiProcess(e)`：多实例形态配了 SQLite 时返回 `ErrEngineSingleProcess`。host 在 Open 之前调用。
- 表名和隔离 id 的合法性校验也放在 domain 里。

#### 错误

标了 soft 的错误不会让 Tx 作废。

| 错误 | 什么时候出现 |
|---|---|
| `ErrLeaseHeld` | soft。Acquire 时钥匙有活着的持有者；或 Forget 时持有者活着 |
| `ErrLeaseLost` | soft。gen 已被推进 |
| `ErrFenceMismatch` | soft。有无围栏对不上，或 Key 不等于 FenceKey |
| `ErrSeqConflict` | soft。`expectedSeq != head` |
| `ErrUnregistered` | Acquire 的键没有先 Hold，代码缺陷 |
| `ErrProcessStopped` | 本进程身份已结束（自停或 Retire），或自己的存活行已过期 |
| `ErrStreamExists` | soft。Create 的流已存在 |
| `ErrEmptyAppend` | soft。evs 为空 |
| `ErrVersionConflict` | soft。小聚合 CAS 失败 |
| `ErrNotFound` | 聚合、流或租约不存在，包括 Forget 之后的 Get |
| `ErrMigrationGap` / `ErrMigrationChecksum` | 台账不是从头连续的一段；或已执行迁移的 checksum 被改 |
| `ErrUnknownEngine` / `ErrEngineSingleProcess` | DSN scheme 不认识；或多实例形态配了 SQLite |
| `ErrLocked` | SQLite 状态目录已被另一个进程锁住 |
| `ErrHintTooLarge` | Hint payload 超过 256 字节 |
| `ErrNestedTx` / `ErrTxAborted` / `ErrCommitUnknown` / `ErrRetryable` / `ErrNestedIsolation` | 事务和隔离框架的错误 |

条件不满足一律是 soft，不按来源分（D-r2-5）。原来“来自 AppendLog 的 `ErrLeaseLost` 让 Tx 作废”那一条删掉：Append 某项的条件不满足只算到那一项上，事务还能用；调用方要整体回滚，返回这个错误即可。

### 用例

用例是一个完整操作。每个用例一个类型，`store.DB` 除 Isolate 以外的方法都由这些用例实现。表里的“端口”是用例需要的接口，定义见“端口与契约”一节，由“数据适配器”一节的代码实现。

| 用例 | 类型 | 输入 | 输出 | 端口 |
|---|---|---|---|---|
| Bootstrap | command | Ports、`[]store.Migrations`、Config{MaxTxDuration, LivenessTTL, ExclusiveBoot} | `*app.DB` 或迁移错误 | Engine, HintBus, MigrationLock, LedgerRepo, ProcessRepo |
| Migrate | command | `[]store.Migrations`（调用前 Bootstrap 已拿到锁） | 已执行的迁移列表 | LedgerRepo, Engine |
| RunTx | command | ctx, `func(ctx, store.Tx) error`, `Fenced(refs...)` 可选 | error（含 ErrNestedTx、ErrTxAborted、ErrCommitUnknown、ErrRetryable、ErrLeaseLost） | Engine, LeaseRepo |
| RunRead | query | ctx, `func(ctx, store.Snapshot) error` | error | Engine |
| AcquireLease | command | tx, key, steal | LeaseRef、ErrLeaseHeld、ErrUnregistered 或 ErrProcessStopped | LeaseRepo, Registry |
| CheckLease | command | tx, ref | soft 的 ErrLeaseLost；集合里已有的键不上库 | LeaseRepo |
| ReleaseLease | command | tx, ref | soft 的 ErrLeaseLost | LeaseRepo |
| ForgetLease | command | tx, key | nil 或 soft 的 ErrLeaseHeld | LeaseRepo |
| GetLeases | query | snapshot, keys | `[]LeaseInfo`，不存在的键不在结果里 | LeaseRepo |
| HoldKey | command | ctx, key | held ctx, done | Registry |
| LiveHolders | query | snapshot | 活着的持有者、最早到期时刻 | ProcessRepo |
| RenewLiveness | job | 计时器 | 无；对账放手、自停、Resync | ProcessRepo, LeaseRepo, Registry, HintBus |
| Retire | command | ctx | error | ProcessRepo, HintBus |
| CreateLog | command | tx, table, key, fenceKey, evs | Seq 或 soft 的 ErrStreamExists | LogRepo |
| AppendLog | command | tx, table, `[]AppendItem` | `[]AppendResult`，与输入按下标对应；失败只算本项 | LogRepo |
| ReadLogHead | query | snapshot, table, key | head, fenceKey | LogRepo |
| ReadLogRange | query | snapshot, table, key, after, upTo | `iter.Seq2[Record, error]` | LogRepo |
| PublishHint | command | tx, topic, payload | ErrHintTooLarge | HintBus |
| SubscribeHints | stream | ctx, topics | `<-chan Hint`（含 Resync） | HintBus |
| Close | command | 无 | error | Engine, HintBus |

关键步骤：

**Bootstrap（启动）**

1. 拿迁移锁，执行 Migrate。
2. 释放锁，启动 HintBus。
3. ExclusiveBoot（只有 SQLite，状态目录锁已拿到）时，在一个事务里作废所有旧存活行（D-r2-10）。
4. 新建本进程的存活行，启动续期计时器，订阅 `store.liveness`。

Isolate 第一次创建和之后重新连回，都走 Bootstrap。迁移按台账执行，重复执行不会多做。

**RunTx（执行写事务）**

1. ctx 上已经带着事务标记，直接返回 ErrNestedTx（不允许嵌套）。
2. 截止时间取 ctx 的截止时间和 MaxTxDuration 里较早的那个。
   声明了 `Fenced(refs...)` 时，开头用一条 Share 读出这些键的 gen，放进本事务的围栏集合（D-r3-4）；有一把的 gen 被推进，回滚并返回 ErrLeaseLost，fn 不执行。
3. 任何 SQL 错误或硬错误都把 Tx 标成 aborted，之后再调用都返回 ErrTxAborted，两种引擎表现一致。soft 结果不标。
4. OnCommit 回调和 Hint 先只放进缓冲区。提交成功后按注册顺序执行；回调里的 panic 被吞掉并记日志。OnCommit 只做本进程内存里的事，跨进程一律靠拥有方登记的 Hint（D-r1-3）。
5. 不知道提交到底成没成功时，不执行回调。
6. 按重做规则重跑（D-r2-6）：
   - Classify 判为“确定没提交”：退避后整个 fn 重跑。
   - 提交结果未知、而且声明了 `Fenced(refs...)`：退避后重跑。重跑开头任一把声明的钥匙 gen 变了，返回 ErrLeaseLost；都没变、而声明的围栏下某项 Append 遇到 ErrSeqConflict，说明上次已写入，回滚并返回 nil，再执行本次登记的 OnCommit。
   - 提交结果未知、没声明围栏：返回 ErrCommitUnknown。
   - 总时长到 TTL 的 2/3、ctx 结束或本进程自停，返回最后一次的错误。fn 自己返回的错误不重做。

**AcquireLease（拿钥匙）**

1. key 没有 Hold 令牌，返回 ErrUnregistered；本进程身份已结束，返回 ErrProcessStopped。不碰数据库。
2. 执行 `INSERT gen=1, holder=me ON CONFLICT DO NOTHING RETURNING`。
3. 没返回行，再执行一条条件 `UPDATE gen=gen+1, holder=me WHERE holder IS NULL OR holder 没有活着的存活行 RETURNING`，同一条语句里核本进程自己的存活行没过期。带 Steal 时去掉 holder 的条件。
4. 都没返回行：本进程自己的存活行已过期，返回 ErrProcessStopped；否则返回 ErrLeaseHeld。这时不持有任何行锁。

这条 SQL 条件就是 domain 里 Acquire 的前置条件。

**CheckLease（校验）**

键已在本事务的围栏集合里（开事务时声明、事务里 Acquire 过、之前 Check 过），只在内存里比 gen。第一次见到的键，按主键的条件 `SELECT gen … FOR SHARE` 读一次，并进集合（D-r3-4）。gen 被推进时只表现为读到不同的值，不报 SQL 错误，所以 PG 事务不会中止，app 也不标 aborted。调用方可以在同一个 Tx 里接着写，例如 machine 落库 `Cancelled(CallerLost)`。集合是事务的显式属性：读过 FOR SHARE 的行在本事务结束前不会被别人改；本事务自己 Acquire、Release 这一行时，集合跟着更新。原来 `leaseshare.go` 的逐次共享读和时钟外推都删掉。

**ForgetLease（删除钥匙）**

先执行 `DELETE … WHERE holder IS NULL OR holder 没有活着的存活行 RETURNING`。没返回行，再按主键区分：持有者活着，返回 ErrLeaseHeld；不存在，什么都不做。这条 DELETE 会等着那些持 FOR SHARE 的在途写入做完，所以它和带围栏的写入是线性化的。

**HoldKey（登记）**

给 key 加一个令牌，返回派生自 ctx 的 held ctx 和 done。本进程身份已结束时，held ctx 一出来就已经以 ErrProcessStopped 取消。

**RenewLiveness（续期，一个进程一个计时器）**

计时器对准“本进程下次续期（上次成功 + TTL/3）”和“别人最早的存活行到期”两者里较早的那个；收到 `store.liveness` Hint 时立刻跑一次。

1. 先取 Registry 的快照。
2. 一个事务里：`UPDATE store_processes SET expires_at = now+ttl WHERE holder=me AND expires_at > now`；读本进程名下的所有钥匙 `(key, gen)`；读活着的持有者和最早到期；顺手删掉过期很久的存活行。
3. UPDATE 影响 0 行（自己的行已过期或作废）：进入自停。
4. 对账：本进程名下、快照里没有令牌的钥匙，在同一个事务里按 `(key, gen, holder=me)` 条件放手。
5. 提交后：放掉了钥匙，或活着的持有者比上次少了，在本进程的 HintBus 上发一次 Resync。
6. 事务失败：记下失败。距上次成功超过 TTL 的 2/3，进入自停；否则按 TTL/3 内的退避重试。

自停：本进程身份结束，所有 held ctx 以 ErrProcessStopped 取消，Acquire 拒绝。等 Registry 清空，再在一个事务里删掉旧存活行、新建一行新身份、发 `store.liveness` Hint，然后在本进程发 Resync。数据库不可达时按续期节奏重试。

**Retire（正常停机的最后一步）**

一个事务里标死本进程的存活行，并发 `store.liveness` Hint。之后 Acquire 返回 ErrProcessStopped，计时器停下。

**AppendLog（追加日志，一项或多项）**

1. evs 为空的项返回 ErrEmptyAppend，不碰数据库。
2. 一条查询取出所有项的 heads（head 和 FenceKey）。
3. 调 SplitBatch：每项按 head CAS 和本事务的围栏集合判定，不读钥匙表（D-r3-4）。
4. 用一条 `UPDATE heads … FROM (VALUES …) RETURNING` 推进末尾序号，用一条 Insert 写条目（D-store-app-6 的锁下预检加首条占位）。

被拒的项单独返回 soft 错误，不写入，Tx 还能用（D-r2-5）。只有 SQL 错误让 Tx 作废。一项时的语句数和原来的单条 Append 一样，不为一项另写一条路（D-r3-5）。追加不登记 Hint；要唤醒读者，由拥有方自己 Publish。

**PublishHint（发 Hint）**

先只放进缓冲区。提交后经 CoalesceHints 去重，再交给 HintBus.Publish，不阻塞。

### 端口与契约

下面是 app 层需要的接口，由“数据适配器”一节的代码实现。注释里写的是每个接口必须满足的约定。

```go
package app

type EngineTx interface {
	query.Q
	Commit() error
	Rollback() error
}

// PG：写 READ COMMITTED，读 REPEATABLE READ READ ONLY。
// SQLite：唯一写连接 BEGIN IMMEDIATE，读走 WAL 连接池。
// 错误已分类：死锁、序列化失败、BUSY、超时 -> ErrRetryable；
// Commit 时连接失败 -> ErrCommitUnknown。
// time 读回为 UTC 微秒，含 NUL 的值替换为 U+FFFD（M39），SQLite 把 $n 改写成 ?n。
type Engine interface {
	Begin(ctx context.Context) (EngineTx, error)
	BeginRead(ctx context.Context) (EngineTx, error)
	Engine() store.Engine
	Close() error
}

// HintBus 的定义在 store/hintbus（hintbus.Bus），store/app 用别名接住。
// 契约见下文“HintBus 按实例注入”。
type HintBus = hintbus.Bus

// 同一实例（含每个隔离实例）内全局互斥。PG 用 advisory lock；SQLite 不做事。
type MigrationLock interface {
	Lock(ctx context.Context) (unlock func(), err error)
}

// “持有者活着”一律按 DB 实时时钟、对 store_processes 判断。冲突和失效都用返回行数表达，不报 SQL 错误。
// 行存在期间 gen 单调，行只由 Forget 删除。
type LeaseRepo interface {
	// TryAcquire 返回 ok=false 时，selfLive 说明本进程自己的存活行是否还活着。
	TryAcquire(tx query.Q, key, me string, steal bool) (ref kernel.LeaseRef, ok, selfLive bool, err error)
	Release(tx query.Q, ref kernel.LeaseRef, holder string) (ok bool, err error)
	Share(tx query.Q, keys []string) (map[string]domain.LeaseState, error)
	Get(q query.Q, keys []string) ([]store.LeaseInfo, error)
	Owned(q query.Q, holder string) ([]kernel.LeaseRef, error)
	Forget(tx query.Q, key string) error
}

// 存活表 store_processes(holder, expires_at)。到期按 DB 实时时钟。
type ProcessRepo interface {
	Register(tx query.Q, holder string, ttl time.Duration) error
	Renew(tx query.Q, holder string, ttl time.Duration) (ok bool, err error) // 自己的行已过期或作废时 ok=false
	Live(q query.Q) (holders []string, next time.Time, err error)
	Retire(tx query.Q, holder string) error
	ExpireAllBut(tx query.Q, holder string) error // 只在 SQLite 拿到状态目录锁之后调用
	Prune(tx query.Q, olderThan time.Duration) error
}

// 拥有方建 <table>(key, seq, ...) 和 <table>_heads(key, head, fence_key)。
// table 名先校验再拼进 SQL。冲突表现为没有返回行。
type LogRepo interface {
	CreateHead(tx query.Q, table, key, fenceKey string, head kernel.Seq) (created bool, err error)
	Heads(q query.Q, table string, keys []string) (map[string]domain.StreamState, error)
	Advance(tx query.Q, table string, adv []domain.Advance) (advanced map[string]bool, err error)
	Insert(tx query.Q, table string, rows []domain.KeyedEvent) error
	Range(q query.Q, table, key string, after, upTo kernel.Seq) iter.Seq2[store.Record, error]
}

// 键为 (engine, component, version)，Record 与 DDL 在同一个 Tx 里提交。
// 台账存在实例内部，隔离实例重新附着后能识别已应用的版本。
type LedgerRepo interface {
	Ensure(q query.Q) error
	Applied(q query.Q, e store.Engine, component string) ([]domain.AppliedMigration, error)
	Record(tx query.Q, component string, m domain.Migration) error
}
```

### 入口

别的上下文只看到 `store` 这个定义包。具体打开哪种数据库，由 host 调对应提供方的 Open。

```go
package store // 定义包，逐字采用 seams 节

type DB interface {
	InTx(ctx context.Context, fn func(ctx context.Context, tx Tx) error, opts ...TxOption) error
	Read(ctx context.Context, fn func(ctx context.Context, s Snapshot) error) error
	Isolate(ctx context.Context, id IsolationID) (DB, func(), error)
	Engine() Engine
	Leases() Leases   // Acquire(tx, key, Steal()?)、Check、Get(q, keys...)、Release、Forget
	Process() Process // Holder、Hold、Live、Alive、Retire
	Logs() Logs
	Hints() Hints
	Close() error
}

type Tx interface {
	Q
	OnCommit(func())
}

func ExpectOne(r Result) error
func Pick(e Engine, pg, sqlite string) string

type Migrations struct {
	Component  string
	PG, SQLite fs.FS
}
```

定义包不提供 Open，也不包含 Dialect、Revoke、`Tx.Leases()` 和 SaveVersioned。

```go
package pg
func Open(ctx context.Context, dsn string, migs []store.Migrations) (store.DB, error)

package sqlite
func Open(ctx context.Context, dsn string, migs []store.Migrations) (store.DB, error)

package storetest
func Run(t *testing.T, open func(t *testing.T) store.DB)

package matrix
func Run(t *testing.T, migs []store.Migrations, fn func(t *testing.T, db store.DB))
```

**pg.Open**（用于 cloud 和 selfhost(pg)）

- 从 DSN 的查询参数里读 `max_tx`、`hint_flush`、`liveness_ttl`，都有默认值（`liveness_ttl` 默认 45s），然后调 Bootstrap。上一次启动的存活行按到期处理，不提前作废。
- 连接池也从 DSN 读：`max_conns`（默认 25；0 表示不设，任意正数都可以，D-r4b-9）、`max_idle_conns`（不设时等于 `max_conns`）、`max_conn_lifetime`（默认 300s）、`max_conn_idle_time`（默认 120s）。负数照 database/sql 的语义：连接数不限、空闲不保留、时长永不过期（旧系统原样传给 database/sql）。默认值沿用旧系统 `database` 段（MP-40）：连接按生命周期轮换、按空闲时间回收，所以空闲上限不必小于打开上限。迁移的 advisory 锁在 Bootstrap 期间独占一条池外连接，所以启动时一个实例最多占 `max_conns`+1 条服务端连接，另加 LISTEN 那条（D-r4b-9）。旧文件的 `database.max_open_conns` 等字段由 cmd/server 换成这几个键（D-mp40-4）。
- `On(dsn, name)` 返回同一服务器上另一个库的 DSN：设 `dbname` 参数，它优先于路径，其余设置不变（旧 `conf.Database.On`）。只接受 `postgres://` URL，因为只有这种 DSN 会走到 store/pg。
- `Isolate(id)` 先校验 id，再执行 `CREATE SCHEMA IF NOT EXISTS`。所以同一个 id 不管在哪个进程、重启还是崩溃之后，都连回同一个 schema。
- cleanup 执行 `DROP SCHEMA … CASCADE`。
- 在隔离实例上再调 Isolate，返回 `ErrNestedIsolation`。

**sqlite.Open**（用于 desktop 和 selfhost(sqlite)）

- 先拿状态目录的排他锁，拿不到返回 `ErrLocked`。拿到之后以 ExclusiveBoot 调 Bootstrap：崩溃前那次启动的钥匙立刻可被接管（M61，D-r2-10）。
- `Isolate(id)` 打开或创建 `<statedir>/isolates/<id>.db`，配一条独立的总线。
- cleanup 删掉 db、-wal 和 -shm 三个文件。

**storetest.Run**（存储接缝的契约测试）

接缝是可以换实现的边界；契约测试是所有实现都必须通过的同一套测试。storetest.Run 逐条覆盖存储接缝（seam）的保证，用 domain 的 Lease 和 Log 当参考模型来比对结果。主要用例：

- 钥匙与存活：
  - WriterKey 围栏接管；持有者存活行过期后接管成功、旧代号的写被拒；没过期时接管失败、旧持有者的写成功；
  - 持有者活着时 Acquire 返回 ErrLeaseHeld，且不阻塞持有者；
  - 持有者已死的 Acquire 会等在途的带 fence 写入；
  - Steal 与写入线性化；
  - Get 只判断传进来的键；
  - Check 和 Append 返回 ErrLeaseLost 之后，同一个 Tx 仍能写入并提交；
  - Forget 的持有中、幂等和不存在；
  - 对账、自停、Resync、Retire 交接、两种引擎的启动接管、空闲只有续期（逐条见 seams 节）。
- 事务重做：确定没提交的重跑；声明了围栏的提交未知，已写入按成功返回、未写入重跑写入、被接管返回 ErrLeaseLost。
- 流日志：FenceKey 不在围栏集合里；并发 Create；Append 部分失败；一个事务里同一个键只读一次钥匙表。
- 事务：SQL 报错后两种引擎都返回 ErrTxAborted；嵌套事务；OnCommit 的顺序和回滚。
- Hint：只在提交后投递、合并、超长被拒、重连后 Resync；不调 Publish 的提交不产生任何 Hint。
- 迁移：前缀、checksum 和未知的高版本。
- Isolate：重新附着，清理后不留残留。
- 编码：time 的 UTC 微秒往返；NUL 替换为 U+FFFD。

CI 上必须同时跑 PG 和 SQLite。PG 那一侧被跳过，算失败。

**matrix.Run**：在两种引擎上各开一个已迁移好的隔离实例，在上面跑 fn，给各上下文的仓储测试用。只在测试里链接。

**blob**（文件存储）

- 定义包包含 `Store{Put, Get, Stat, Delete, List, SignedURL, Capabilities}` 和 `Caps{PublicURLReachable}`，不包含 CAS、PutIfAbsent 和 GetRange。
- `blobtest.Run` 是它的契约测试套件。
- `localfs.New(cfg)` 返回的 Store 带 `Handler()`。host 把它挂在免认证的 `/blob/` 下，由 Handler 自己校验 HMAC 签名。
- `s3.New(ctx, cfg)` 创建 S3 提供方。host 启动时校验 S3 端点和应用不同源。
- blob 没有 app 层，因为它除了提供方契约之外没有别的规则。

### 数据适配器

**store/data**：三个 Repo 的共用实现

- 用两种引擎都能跑的 SQL 写四个 Repo（钥匙、存活、日志、台账）。
- 引擎差异只通过 `store.Pick` 取得，包括：DB 实时时钟表达式、`FOR SHARE`（SQLite 为空）、JSON 数组展开。
- 可能冲突的写入一律写成 `ON CONFLICT DO NOTHING`、条件 UPDATE 或 DELETE 加 `RETURNING`，或者看影响行数，不靠语句报错。原因是 PG 上任何一条语句报错都会让整个事务中止，SQLite 却不会。
- store 自己的表（leases、store_processes、元数据、台账）的迁移放在 `migrations/pg` 和 `migrations/sqlite`。原来的 `store_facts` 表由一条新迁移删掉，新库不再建它（新系统没有已部署的数据）。leases 表删掉 `expires_at` 列，`holder` 可空并建索引；新建 `store_processes(holder PRIMARY KEY, expires_at)`（D-r2-1）。

**store/pg**

- Engine：pgx 连接池。SQLSTATE 40P01、40001、55P03、57014 映射为 ErrRetryable。
- 协议：保持 pgx 默认的 extended protocol 加语句缓存，不改 simple protocol（D-mp40-3）。仓储都用占位符，同一条语句文本在一条连接上第二次起命中缓存，每条语句 1 次往返，加上 BEGIN、COMMIT 各 1 次；首次使用多 1 次 Parse 往返。旧系统改 simple protocol 是因为 bun 把参数内联进 SQL，缓存几乎不命中；这个成因在新系统不存在，而 simple protocol 每次都要重做执行计划（perf#13）。`TestRoundTripsPerStatement` 经计数代理盯住稳态的往返数和零 Parse。
- 同集群其他库的长事务：不检测、不告警（D-mp40-2）。原来担心的是事实水位 `pg_snapshot_xmin` 按集群计算，被 M59 第 1 步删掉之后，store 没有任何读路径依赖集群级快照。
- HintBus：
  - 先分发给本进程的订阅者，再按时间片用 `SELECT pg_notify(c, p) FROM unnest($1, $2)` 批量发出。
  - payload 带来源进程 id，LISTEN 连接丢掉自己发出的 Hint。重连时发 Resync。
  - 业务事务里不执行 NOTIFY，避免所有提交都在 PG 的通知锁上排队。
- MigrationLock：advisory lock。
- 隔离：以 id 命名的 schema。

**HintBus 按实例注入（D-h1-3）**

- 定义包 `store/hintbus`：`Bus`（Publish、Resync、Subscribe、Close）、`Instance{ID, Builtin}`、构造函数类型 `New`，以及各实现共用的 `Deliver`（订阅缓冲满时把最后一格留给 Resync）。
- `pg.OpenWith(newBus)`、`sqlite.OpenWith(newBus)` 返回一个和 `Open` 同形的打开函数。提供方每打开一个实例（Isolate 出来的也算）就调一次 `newBus`，`Instance.ID` 是这个实例在所有进程里都一样的名字（PG：库名加 schema；SQLite：库文件的绝对路径），`Builtin` 按需起提供方自己的 bus。造出来的 bus 归这个实例的 DB，DB 关闭时关它。不传就是 `Open`，各用自己的 bus，行为不变。
- 契约（bustest 逐条验证）：可丢、可合并、可重复、可晚到，但订阅者（本进程或同实例的别的进程）在有界时间内收到这个 Hint 或一个 Resync；订阅缓冲溢出退化成 Resync；订阅连接断开恢复后每个订阅者收到 Resync；Close 先把还排着的发出去再关订阅；按实例隔离。不保证只收到一次，也不保证不收本进程的回声（那是 PG bus 自己的优化）；发送方在提交后、发出前死了归存活规则管，不归 bus。
- 只有 store 的提供方、组合根和测试套件能 import `store/hintbus`（archtest 第一条）。业务代码只拿得到 `store.Hints`，它的 Publish 只往事务里登记，所以“Hint 只在提交后发”仍是结构保证。
- host 经形态表的唤醒一轴选 bus（D-redis-1）：不配就把 nil 交给 `OpenWith`，用引擎自己的；single 在 PG 上配了 `--hint-bus-url` 就用 `store/hintbus/redisbus`。

**store/hintbus/redisbus**（Redis pub/sub，D-redis-1、D-redis-2）

- `redisbus.New(url)` 解析 go-redis 的 URL（`redis://`、`rediss://`），返回每实例的构造函数；URL 解析不了在这里报错，报错不带密码。
- 每个实例一个频道 `mochy:hints:<Instance.ID>`。Hint 都经 Redis 送达，本进程也一样，不在进程内直送：Redis 只给当时连着的订阅者送、每个至多一次，断开期间发的全丢。
- 造 bus 时等到订阅确认才返回，所以连不上 Redis 就开库失败，进程启动失败。运行中发送失败重新排队、退避重发；订阅断了就重连，除第一次外每次重新订阅确认后给每个订阅者发 Resync。不退回 NOTIFY。
- `Instance.ID` 只有库名加 schema，不含 PG 主机：库名相同的两个部署要各用一个 Redis，或各用一个 Redis 库号。

**store/sqlite**

- Engine：WAL 加 busy_timeout。唯一的写连接用 `BEGIN IMMEDIATE`；读连接池用 deferred 事务拿住快照。ctx 截止时 interrupt 并回滚。time 存成 INTEGER 微秒。
- HintBus：进程内总线。
- 状态目录用 flock 加锁，同时管住 `isolates/` 子目录。
- 要求 SQLite 至少 3.42，因为要用 RETURNING、`unixepoch('subsec')` 和 `json_each`。

**blob/localfs**（本地文件，`PublicURLReachable=false`）

- Put 先写临时文件，边写边校验 Size 和 SHA256，fsync 后用 link 原子地放到位。已存在时返回 ErrExists。
- 签名 PUT 只能创建对象。
- 非 InlineSafe 类型强制按 attachment 下载，并加 nosniff 和 CSP sandbox。

**blob/s3**（`PublicURLReachable=true`）

- Put 用带 `If-None-Match:*` 和 SHA256 校验和的 PutObject 或 CompleteMultipartUpload。
- 签名 PUT 把 Size、ContentType、SHA256 和 `If-None-Match:*` 都签进请求。
- 只对 409 ConditionalRequestConflict 做有限次重试。

### 包与允许的 import

| 包 | 允许 import |
|---|---|
| `kernel` | 标准库 |
| `store/domain` | 标准库、kernel |
| `store` | 标准库、kernel、store/domain（只用于类型和错误别名）；不 import 任何提供方 |
| `store/query` | 标准库、store（只取句柄和 Engine）。执行 SQL 的 Q、Result、Rows、Row、ExpectOne、Pick 和 `Of` |
| `store/hintbus` | 标准库、store。只给 store 的提供方、组合根和测试套件 import |
| `store/app` | 标准库、kernel、store、store/query、store/domain、store/hintbus |
| `store/data` | 标准库、kernel、store、store/query、store/app、store/domain |
| `store/pg` | 标准库、pgx、kernel、store、store/app、store/domain、store/data |
| `store/sqlite` | 标准库、SQLite 驱动、kernel、store、store/app、store/domain、store/data |
| `store/storetest` | testing、kernel、store、store/domain |
| `store/storetest/matrix` | testing、store、store/hintbus、store/pg、store/sqlite（只在 _test 中链接） |
| `store/storetest/bustest` | testing、store、store/hintbus。bus 级契约套件，pg、sqlite、redisbus 各跑一遍 |
| `store/hintbus/redisbus` | 标准库、go-redis、store、store/hintbus。只由 `cmd/server` 选 |
| `blob`, `blob/blobtest` | 标准库；blobtest 另可 import blob |
| `blob/localfs`, `blob/s3` | 标准库、blob；s3 另可 import S3 SDK |

约束：

- 其他上下文的 app 只能 import `store` 和 `blob`；data 层另外可以 import `store/query`（D-r3-2，archtest 第一条）。测试里另外可以 import storetest、matrix 和 blobtest。
- 只有 host 能 import 四个提供方包。
- `cmd/desktop` 的非测试依赖闭包（含间接依赖）里，不得出现 store/pg、pgx 和 blob/s3。CI 用 `go list -deps` 检查。

```mermaid
flowchart TB
    Other["其他上下文的仓储"] --> Def["store 定义包"]
    Host["host"] --> PG["store/pg"]
    Host --> SQ["store/sqlite"]
    PG --> App["store/app 用例"]
    SQ --> App
    PG --> DS["store/data"]
    SQ --> DS
    DS --> App
    App --> Dom["store/domain"]
    App --> Def
    Def --> Dom
    Dom --> K["kernel"]
    Test["storetest 与 matrix"] --> Def
    Test --> Dom
```

### 文档内的修订痕迹

store.json 的 decisions 列表里有几条早期决定，已被后来的决定和 entries 取代。正文按最终形态写：

- D-store-dom-1 引入了 Revoke。最终不提供，改用三项校验加 cancel Hint 解决。
- D-store-app-5 用 `max(seq)` 维护 head。最终改为 `_heads` 表，因为 FenceKey 需要一个存放的地方。
- D-store-app-15 对外暴露 Dialect。最终不暴露，SQLite 占位符由提供方改写（D-store-app-26）。
- D-store-app-16 的 SaveVersioned，最终改为 `ExpectOne`。
- D-store-dom-4 要求无 fence 创建时租约 gen=0。最终由 Create 的 heads 行唯一性加不可变的 FenceKey 取代。
- 每把钥匙的到期时间与续期、围栏里的到期判断和时钟外推、`Steal`/`Renew`/`Expired`/`Relinquish`/`RelinquishHolder` 作为接缝方法、进程内放手集合、按来源区分的软硬错误，都被 M59 第 2 步删掉（D-r2-1 到 D-r2-6）。
- 事实、提交安全水位、FactCursor、Epoch 与 EpochBase、事实清理、`ErrCursorPruned`、`Lag`，以及 store 自动发的 `log:<表名>` 和 `facts` 两种 Hint，都被 M59 删掉（D-r1-1、D-r1-2）。
- `Tx` 内嵌 `Q`、追加上的围栏参数、`AppendBatch` 作为单独的方法、`leaseshare.go` 的逐次共享读，都被 M59 第 3 步删掉（D-r3-2、D-r3-4、D-r3-5）。

请 owner 确认按最终形态定稿。
