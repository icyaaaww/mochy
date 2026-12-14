## 上下文 activity

activity 只负责“读”：维护每个账户的会话列表，并把列表的变化推给这个账户的各台设备。上下文指一块有自己数据和规则的独立业务，代码里对应一个顶层目录。

它的数据从哪来：conversation（会话历史）、run（一次运行）、inbox（待处理的输入）这些写者，在自己的事务最后一步直接调 activity 的更新函数，把“这次改了哪几条分支、改成什么”交过来。activity 在同一个事务里改掉涉及的分支行，再给这棵树的版本号加一。写者提交了，列表就已经变了；写者回滚，列表也不变。这份专门给读用的数据叫投影（M59，D-r1-4）。

旧系统就是这样做的：`recordActivityChanges` 在写者事务里被直接调用（旧 `internal/data/activity_repo.go:284-290`）。原来“写者写事实、activity 在 work 的尾随事务里按水位追”的做法删掉了。

列表的变化通过 SSE（服务端持续往浏览器推事件的长连接）发出去，分两种：Snapshot（整份列表）和 Trees（变了的几棵树，每棵整棵替换）。没有跨树的游标增量。

用户直接写进 activity 的数据只有一种：已读回执。

account-pref-changed Hint（偏好变了的提醒信号）只在这里转发，不落库。开关的值和核心数据都不归 activity 管。

activity 在分层里放在 L1，和 work 同层、互不 import。它的代码只 import `kernel`、`msg/wire`、`store` 和能力定义包 `identity`，不依赖任何上下文，所以 conversation（L2）、inbox（L3）和 run（L7）都可以向下调它。原来放在 L8，是因为要读所有人的事实；事实没了，这个理由也没了（D-r1-4）。

### 领域层

#### 聚合与视图

聚合是一组必须一起改、一起校验规则的数据，存成一行；视图是由写者交来的变化折出来的读用数据。

**TreeVersion（聚合，每个 (Owner, TreeID) 一行）**

TreeVersion 是一棵树在列表里的版本号。流记着自己看到的每棵树的版本号，凭它判断哪棵树变了。

不变量（任何时候都必须成立的规则）：
- Version 只增不减。这棵树在列表里每发生一次看得见的变化，在这次事务里恰好加一，不管这次事务改了树里几条分支。变化包括：Entry 变了、Entry 被移除、已读状态变了。
- 加一用行锁：`UPDATE … SET v = v + 1`，不用 CAS。行锁只持有到提交。不同的树互不挡；同一棵树里的并发写（比如几个子 agent 同时提交）在这一行上排队，和旧系统一样。
- 这一行是写者事务的最后一把锁（arch-round2 3.3 的加锁顺序）。
- 树的第一条分支出现时建行；整棵树删掉，或树里最后一条进列表的分支删掉时，删掉这一行。流读不到这一行，就认为这棵树已删除。

命令：
- `Bump() kernel.Seq`：返回 Version+1。调用方把新版本号写进这棵树里改过的 Entry 的 ChangedAt。

不用每个账户一行的 AccountFeed 做 CAS（原 D-act-1）：放进写者事务后，同一个用户所有并行分支的 round 提交和运行结束都要在这一行上排队，CAS 失败时整笔写入回滚重来。原来选 CAS 的前提是“只有一个尾随在写”，这个前提没了（D-r1-4）。

**Entry（视图，每个用户可见的叶分支一行，以 BranchID 为键）**

Entry 就是会话列表里的一行。一个对话是一棵分支树，列表里显示的是用户可见的叶分支。

不变量：
- 只有 Origin 为 user 或 import 的分支才有 Entry。每个 Entry 只属于一个 Owner 和一个 TreeID。委派开出的子 agent 分支不进投影、不进快照、也搜不到（D-act-27）。
- ActiveRunID 最多一个。只有 RunID 相同的 RunEnded 才能把它清空。
- PendingQuestions 是待答问题 id 的集合。只有 ActiveRunID 非空、并且等于变化里的 RootRunID 时，才往里加问题。ActiveRunID 为空时，这个集合一定是空的（D-act-28）。
- LastActivityAt 和 LastEndedSeq 只增不减。
- 整行都由写者交来的变化折出来，不存任何只来自用户写入的状态。

命令：`Apply(e Entry, found bool, c Change) (Entry, Effect)`。它是纯折叠函数：拿当前这一行和一条变化，算出新的一行，不碰任何外部东西。Effect 表示这一行怎么变了，取值为 None（没变）、Upsert（新建或更新）或 Removed（删除）。各类变化的处理：
- 这一行还不存在（found=false）时，只有 Origin≠delegation 的 BranchForked 能新建一行，其他变化一律返回 None（D-act-12）。委派分支上的变化靠这一条挡住，不用另写规则。
- MessageCommitted（消息已提交）更新 Preview 和 LastActivityAt。
- TitleSet（改标题）和 PinSet（置顶）更新元数据。
- RunStarted 设置 ActiveRunID。
- RunEnded 在 RunID 对得上时，清空 ActiveRunID 和 PendingQuestions，并把 LastEndedSeq 设为这个 run 结束时的分支 seq。
- QuestionAsked 在 RootRunID == ActiveRunID 时把 QuestionID 加进集合，否则返回 None。
- QuestionSettled 按 id 从集合里删掉。id 不在集合里就返回 None。
- BranchDeleted 和 TreeDeleted 返回 Removed。
- 只有 Effect 不是 None 的树才 Bump，也就是只有真变了才加版本号。

状态机（EntryStatus 是算出来的，不单独存）：

```mermaid
stateDiagram-v2
  [*] --> Idle: "BranchForked"
  Idle --> Running: "RunStarted"
  Running --> AwaitingInput: "QuestionAsked"
  AwaitingInput --> Running: "QuestionSettled 后集合为空"
  Running --> Idle: "RunEnded"
  AwaitingInput --> Idle: "RunEnded 并清空集合"
  Idle --> Removed: "BranchDeleted 或 TreeDeleted"
  Running --> Removed: "BranchDeleted 或 TreeDeleted"
  AwaitingInput --> Removed: "BranchDeleted 或 TreeDeleted"
  Removed --> [*]
```

**ReadReceipt（聚合，每个 (Owner, BranchID) 一行）**

ReadReceipt 记的是“用户在这个分支上读到哪了”，算未读状态时要用到它。

不变量：
- 行里存 ReadSeq 和 ManualUnread（用户手动标的未读）。读写用 Get/Save，带 rev 做 CAS。
- ReadSeq 只增不减。MarkRead 传进来一个更小的值时，取两者中较大的，不报错。
- 这是用户写入的原始数据，不属于投影（D-act-2）。

命令：
- `MarkRead(upTo kernel.Seq) (ReadReceipt, bool)`：令 ReadSeq=max(ReadSeq, upTo)，并清掉 ManualUnread。状态真变了才返回 true，调用方据此给这棵树 Bump。
- `MarkUnread() (ReadReceipt, bool)`：设 ManualUnread=true。本来就是 true 时返回 false。

状态机：只有 Read（已读）和 Unread（未读）两个状态，可以互相转换。
- 分支上有 run 结束，并且 LastEndedSeq > ReadSeq 时，自动从 Read 变成 Unread，不需要任何人操作。
- MarkUnread 让 Read 变成 Unread，MarkRead 让 Unread 变成 Read。

只用一个“读到哪了”的整数，就能表示每个 run 是否已读。结果跟请求到达的先后顺序无关，几台设备同时标记也不会冲突（D-act-3）。

#### 值对象

值对象是只看内容、没有独立身份的小类型。

- `Change`：写者交给 activity 的一条变化，是一组固定的类型，每种只带折叠时用得上的字段。成员有：
  - BranchForked{Owner, TreeID, Parent 可空, Origin}
  - MessageCommitted、TitleSet、PinSet、BranchDeleted、TreeDeleted
  - RunStarted、RunEnded
  - QuestionAsked{QuestionID, RootRunID, RootBranch}、QuestionSettled{QuestionID, RootBranch}
  - InboxPending、InboxSettled：收件箱条目的进出（排队、撤回、被认领），用于列表上的排队计数。
- `Origin`：分支从哪来，取 user | delegation | import。
- `Preview`：列表里显示的最后一条可见消息，截断后的文本加上角色，长度上限固定。
- `EntryStatus`：idle | running | awaiting_input。先看 ActiveRunID，再看待答集合。
- `ListItem`：Entry 加一个 Unread bool，是对外给出的列表行。
- `Effect`：Apply 对一行的结果，None | Upsert | Removed。
- `TreeView{TreeID, Version, Deleted, Items []ListItem}`：一棵树在列表里的整份内容。
- `TreeCursor{Pinned, LastActivityAt, Tree}`：树级键集分页游标，对应排序键 `(any_branch_pinned DESC, max_last_activity_at DESC, tree_id DESC)`。
- `Snapshot{Trees []TreeView, NextCursor *TreeCursor}`：一个账户的列表视图（整份列表或一页锚定窗口，还有下一页时带 `NextCursor`）。
- `TreeStamp{TreeID, Version}`：Resync 时比对用的一小列。
- `PrefChanged{Owner, Topic}`：通用的“偏好变了”提醒，只转发、不保存。

#### 事件

- `TreeChanged{Owner, TreeID}`：一次事务改了某棵树之后，在同一个事务里登记的 Hint，提交后才发。它只说“这棵树变了”，不带内容。SSE 读者被它叫醒后，自己去重读这棵树。

真正发到外部的只有 TreeChanged。一次事务改了几棵树，就登记几条；同一棵树在一个事务里只登记一条。

#### 领域服务（纯函数）

- `Unread(e, r) bool`：判断是否未读。满足任一条件就是未读：r.ManualUnread 为真；或者 e.ActiveRunID 为空且 e.LastEndedSeq > r.ReadSeq。正在运行的分支不算未读。
- `Status(e) EntryStatus`：按上面 EntryStatus 的规则算状态。
- `Order(a, b) bool`：列表排序。置顶的在前，其余按 LastActivityAt 从新到旧，时间相同再按 BranchID 排。这样各台设备看到的顺序一样。
- `RouteChange(c) BranchID`：决定一条变化落到哪个分支。Question 类变化落到变化里带的 RootBranch，其他变化落到它自己带的分支。
- `Diff(seen map[TreeID]Version, now []TreeStamp) (changed, removed []TreeID)`：Resync 时用。版本号变了或新出现的树算 changed，流记着、库里没有的树算 removed。

#### 错误

- `ErrEntryNotFound`：对不存在、已删除或委派分支调 MarkRead 或 MarkUnread。
- `ErrVersionConflict`：ReadReceipt 的 CAS 失败，也就是写回时发现被别人改过。

原来的 `ErrCursorAhead` 随游标一起删掉。

### 用例层

用例是一个完整操作。类型一栏的意思：command 是写操作；query 是只读查询；stream 是持续推送。

| 用例 | 类型 | 输入 | 输出 | 端口 |
|---|---|---|---|---|
| Begin | 开事务的一方调 | `tx store.Tx` | `*Listing` | 无 |
| Flush | command（在写者事务里，最后一步） | `ctx`，`*Listing` | `error` | Binder, Repos |
| MarkRead | command | `principal, branch, upTo kernel.Seq` | `error`：nil / ErrEntryNotFound / ErrVersionConflict | Transactor, Binder, Repos |
| MarkUnread | command | `principal, branch` | 同 MarkRead | Transactor, Binder, Repos |
| GetList | query | `principal` | `domain.Snapshot` | ListView |
| Search | query | `principal, q string, limit int` | `[]domain.ListItem` | ListView |
| FollowFeed | stream | `principal` | `iter.Seq2[Frame, error]` | FeedSubscriber, ListView |

表里省掉的输入输出细节：
- Begin：开事务的一方拿到这次事务的列表收集，往下传给参与的写者（经它们的 Binder）。写者把自己的变化翻成 `domain.Fact` 交给它，按调用的先后排好（D-r3-14）。
- Flush：经 Binder 绑到收集所属的事务上折叠。返回错误时写者的整个事务回滚。
- MarkRead：`upTo` 是客户端看到的 LastEndedSeq。
- FollowFeed：输出的 Frame 是 Snapshot、Trees 或 PrefChanged 之一。

各用例的要点：

- **Flush**（把一次事务里各写者的变化折进列表，原 run/commit 的 listing.go）：
  1. 用 RouteChange 找到每条变化所属的分支。TreeDeleted 通过 `Entries.ListByTree` 展开成树下的每个分支。
  2. 只读、只改涉及的分支：逐条 Get、Apply，有变化就 Put 或 Remove。不对整棵树重算。分组如果需要整棵树的信息，在同一个事务里只算一次（D-r1-4，修掉 15 号审计 P3 的“每次写重算整棵树”）。
  3. 每棵有变化的树，最后调一次 `Trees.Bump`，并在同一个 tx 里登记 `Publisher.Changed`。整棵树删掉，或树里已经没有进列表的分支时，改调 `Trees.Drop`，同样登记 Changed。
  4. Bump 和 Drop 是本事务的最后一把锁，锁到提交为止。

  Flush 在开事务的一方的最后一步调，同一事务里几个写者碰同一棵树，也只折叠一次。用例自己不开事务，也不做 I/O，守 D-int-40 那条限制。“恰好一次”由写者事务的原子提交直接给出：写者提交，列表跟着变；写者回滚，列表不变。不需要游标、水位和幂等去重（D-r1-1）。
- **MarkRead / MarkUnread**（标已读 / 标未读）：经 Transactor 开自己的事务，经 Binder 拿 Repos，依次做：
  1. 读 Entry。Owner 对不上时也返回 ErrEntryNotFound。
  2. 读回执，调对应命令。状态没变就直接返回。
  3. 状态变了：Save 回执，给这棵树 Bump，登记 Changed。

  遇到 ErrVersionConflict 时整体最多重试 3 次。重试是安全的：MarkRead 取最大值，MarkUnread 幂等，做几次结果都一样（D-act-25）。

  upTo 由客户端传。如果改成服务端读当前值，会出错：用户看了列表之后、请求发出之前，又有 run 结束了，这个新结束的 run 会被误标为已读（D-act-16）。
- **GetList**（取列表）：支持三种只读查询，都在单个 `db.Read` 快照里完成：
  - `Do`：读该账户全部列出树（无参 `GET /activity/list` 与兼容层沿用，保向后兼容）。
  - `Page(after, limit)`：按树级键集 `(any_branch_pinned DESC, max_last_activity_at DESC, tree_id DESC)` 分页（`GROUP BY tree` + `(pinned, ts, tree) < (?, ?, ?)` + `LIMIT limit+1` 探下一页），时间转成 UTC 固定九位小数，树 ID 按字节序比较，保证两种数据库与游标的顺序一致。再在同一个只读快照里取出这页树的全部列出分支；默认 50、封顶 200，不加新表、新列、迁移或锁（Anchored Window，取代原不分页约定 D-act-24）。
  - `Tree(treeID)`：按 `ListView.Trees` 查单棵树（用于点开窗口外的深链会话），不存在或不属于调用者返回空集合。
- **Search**（搜索）：搜投影里的 `title`、`line_title`（`body` JSON 内）和 `preview`，不搜消息正文（D-act-22）；在 SQL 里按列表顺序 `pinned DESC, last_activity_at DESC, branch ASC`（与 `domain.Order` 一致）排序后再截断 `LIMIT`。
- **FollowFeed**（持续推送列表变化）：每个 Owner 一条单 reader goroutine，内部状态只有整账户的 `seen map[TreeID]Seq`（与客户端窗口大小 K 无关）和客户端集合，不再缓存整份 `latest` 快照，也去掉“只在快照里存在才发”的过滤条件。按下面的顺序执行：
  1. `start`：先 `Subscribe` 再调用 `Stamps()` 填满 `seen`（冷启动不跑整库 `All()`）。
  2. `join(c, limit)`：在 reader goroutine 里执行——读顶部 `limit` 页（旧 `GET` 客户端 `limit==0` 时读 `All()`），若有树版本号领先于 `seen` 则先推给既有活跃客户端并推进 `seen`；再把共享的 `&snap` 与 `PrefChanged{"*"}` 发给 `c` 并把 `c` 加入活跃广播集合。客户端 `known` 版本比对留在 `activity/sse` 编码 `EventSnapshot` 时经 `app.SnapshotView(snap, known)` 完成，不进入 `domain` 和 `FollowFeed`。因为 `join` 跑在 `Subscribe` 之后的同一条 reader goroutine 里，首帧窗口严格排在后续 `Trees` 增量之前。
  3. 进入循环：
     - 收到 `Changed(ts)`：按唤醒里带的树 id 调 `Trees(ts)`；版本号严格大于 `seen[t]` 就广播给全部活跃客户端并更新 `seen`；读不到且在 `seen` 里的树按 `Deleted`（版本号 `seen[t]+1`）广播并从 `seen` 删除。
     - 收到 `Resync`：先广播 `PrefChanged{"*"}`，再调 `Stamps()` 用 `Diff(seen, stamps)` 算出 `changed` 和 `removed`；仅对 `changed` 调 `Trees(changed)`，把变更与删除广播给全部活跃客户端并更新 `seen`。
     - 收到 `Pref`：直接转发。
     - 最后一个客户端离开时结束该 Owner 的 feed。
  4. 多次唤醒合并成一次读取。不做定时轮询（D-act-23）。

  不做跨树的游标增量。原因：PG 上编号先拿、提交后到，读者按编号续读会漏掉“先拿号、后提交”的那次写；要防就得把水位请回来。每棵树的版本号在行锁下加一，同一棵树的版本号顺序就是提交顺序，唤醒又一定晚于提交，所以收到唤醒后重读，一定能看到那次写（D-r1-4）。

  补发 `PrefChanged{"*"}` 的原因：PrefChanged 没有游标，可能在某段时间里丢掉，补发就是为了盖住这个窗口（见下文第二个 D-act-26）。

原来的 CompactTombstones（定期清理墓碑）删掉了。墓碑只为跨账户游标的增量存在，没有游标就没有墓碑：删除由“这棵树读不到了”表达。这里也不提供重建投影的用例（D-act-21，YAGNI：现在用不上就不做）。

### 端口契约

端口是用例层自己声明的接口，写明“我需要什么”，由数据适配器去实现。activity 的端口如下：

```go
package app

// Transactor 开标已读这类命令自己的事务，store.DB 就是它。fn 出错或 panic 时整体回滚；
// Publisher 登记的 Hint 只在提交后投递。写者不用它：写者在自己的事务里 Begin、Flush（D-r3-3）。
type Transactor interface {
	InTx(ctx context.Context, fn func(ctx context.Context, tx store.Tx) error, opts ...store.TxOption) error
}

// Binder 返回绑定 tx 的 Repos；activity/data 的 Bind 就是它，由 host 注入。
type Binder func(tx store.Tx) Repos

// Listing 是一次事务的列表收集：开事务的一方 Begin(tx) 拿到它，往下传，最后一步 Flush。
// 写者交来的是 activity 的词汇（domain.Fact），翻译在写者自己（D-r3-14）。只在 tx 存活期间有效。
type Listing struct { /* tx 和按调用顺序排好的 []domain.Fact */ }

// 绑定到同一个 store.Tx 的一组仓储，只在该 tx 存活期间有效，不得逃出 fn。
// tx 由签名显式给出，不经 ctx 传递（D-int-26）。
type Repos struct {
	Entries   EntryRepo
	Receipts  ReceiptRepo
	Trees     TreeRepo
	Publisher TreePublisher
}

type Rev uint64

type EntryRepo interface {
	Get(b kernel.BranchID) (domain.Entry, bool, error)
	ListByTree(t kernel.TreeID) ([]domain.Entry, error)
	Put(e domain.Entry) error
	// 删除 Entry 和对应的 ReadReceipt。
	Remove(o kernel.OwnerID, b kernel.BranchID) error
}

type ReceiptRepo interface {
	// 行不存在时返回零值回执和 rev=0；投影的任何写入都不覆盖它。
	Get(o kernel.OwnerID, b kernel.BranchID) (domain.ReadReceipt, Rev, error)
	Save(r domain.ReadReceipt, expected Rev) error
}

type TreeRepo interface {
	// UPDATE … SET v = v + 1，行不存在时建行；行锁持有到提交。
	Bump(o kernel.OwnerID, t kernel.TreeID) (kernel.Seq, error)
	// 删掉这棵树的版本行，幂等。
	Drop(o kernel.OwnerID, t kernel.TreeID) error
}

type TreePublisher interface {
	// 在所绑定的 tx 内登记 Hint，提交后才投递，回滚不发；Hint 可能丢失或被合并，只用于唤醒。
	Changed(o kernel.OwnerID, t kernel.TreeID) error
}

// 事务外只读，每次调用是一个 store.DB.Read 快照，行和版本号在同一个快照里读。
type ListView interface {
	All(ctx context.Context, o kernel.OwnerID) (domain.Snapshot, error)
	Page(ctx context.Context, o kernel.OwnerID, after *domain.TreeCursor, limit int) (domain.Snapshot, error)
	// 读不到的树不出现在结果里，调用方据此判定已删除。
	Trees(ctx context.Context, o kernel.OwnerID, ts []kernel.TreeID) ([]domain.TreeView, error)
	Stamps(ctx context.Context, o kernel.OwnerID) ([]domain.TreeStamp, error)
	Search(ctx context.Context, o kernel.OwnerID, q string, limit int) ([]domain.ListItem, error)
}

// 每个订阅者一个容量为 1 的缓冲，非阻塞发送并合并：多条 Changed 合并成一组树 id；
// 合并不下，或 Pref 与 Changed 合并时，降级为 Resync。
// 每个进程只开一条底层订阅，按 Owner 扇出；底层订阅恢复时向全部订阅者发 Resync；ctx 结束时关闭通道。
type FeedSubscriber interface {
	Subscribe(ctx context.Context, o kernel.OwnerID) <-chan Signal
}

type SignalKind uint8 // Changed | Pref | Resync

type Signal struct {
	Kind  SignalKind
	Trees []kernel.TreeID // 只在 Changed 时有值
	Topic string          // 只在 Pref 时有值
}

const PrefTopicAll = "*"

type Frame struct { /* Snapshot | Trees{Changed []TreeView, Removed []TreeID} | PrefChanged 三选一 */ }
```

### 入口

外部有两种方式进到 activity：普通 HTTP 接口、SSE 推送流。写者的调用不算入口，见“对上游的要求”。

- **activity/httpapi**（HTTP 接口）：
  - `GET /activity/list` 调 GetList：无参返回整份列表；`?limit=&after=` 返回键集分页页（带可选 `next_cursor`）；`?tree=<id>` 按单树查询。
  - `GET /activity/search?q=` 调 Search。
  - `POST /activity/branches/{id}/read {upTo}` 调 MarkRead。
  - `POST /activity/branches/{id}/unread` 调 MarkUnread。

  Principal（当前登录身份）来自 host 中间件。ErrEntryNotFound 映射成 404，ErrVersionConflict 映射成 409，非法游标（ErrInvalidCursor）和坏参数映射成 400。
- **activity/sse**（推送流）：`POST /activity/stream` 与 `GET /activity/stream` 均挂在 `stream` 路由组并调 FollowFeed。
  - `POST /activity/stream` 接收 JSON `{ "limit": 50, "known": { "<tree>": 12 } }`（默认 50、封顶 200），首帧 `snapshot` 带 `trees`（匹配 `known` 版本的树输出 `{version, unchanged: true}` 并省略 `branches`）与可选 `next_cursor`；`GET /activity/stream` 保留无请求体的整份快照模式用于回滚与旧客户端兼容。
  - 事件类型有 `snapshot`、`trees`、`pref-changed`。topic="*" 表示客户端要去各个拥有方把全部偏好重读一遍。
  - 不带事件 id，也不读 Last-Event-ID。断线重连就重新从 Snapshot（或带 `known` 的顶部窗口）开始。
  - 每 2 秒发一次注释心跳，不读库。
  - Feed health（live | syncing | offline，即连接状态）由客户端根据 SSE 状态自己算，后端不存连接状态（D-act-6）。
- **旧前端的兼容流**（`host/compat/activity`）：帧的形状不变，仍是先发整份列表（snapshot:true），之后每帧带变了的整棵树。新的 Trees 帧本来就是整棵树，兼容层不用再把增量拼回整棵树。
- 原来的 activity/worker（尾随任务 `activity.project` 和每日任务 `activity.compact`）删掉了。

### 数据适配器

数据适配器是端口的存储实现。`activity/data` 导出这些：
- `Bind(tx store.Tx) app.Repos`：即 app 的 Binder，把一组仓储绑到给定的 tx 上，实现 EntryRepo、ReceiptRepo、TreeRepo 和 TreePublisher。Flush 和标已读都经它。
- `NewReader(db)`：实现 ListView，基于 DB.Read。
- `NewSubscriber(db)`：实现 FeedSubscriber。

表：
- `activity_entries`：每条分支一行，以 branch 为主键，按 (owner, tree) 建索引。
- `activity_receipts`：每个 (owner, branch) 一行。
- `activity_trees`：每个 (owner, tree) 一行，只有一列版本号。
- 原来的 `activity_feeds`（每账户一行的 AccountFeed）和 `activity_tombstones` 由一条新迁移删掉，新库不再建它们。

SQL 只写一份，PG 和 SQLite 两种引擎通用。用到的 store 原语：
- Tx。
- 回执的 rev CAS 加 `store.ExpectOne`；树版本号用行锁加一，不用 CAS。
- `store.Hints`：发布和订阅 topic `activity.tree`（载荷是 owner 和树 id），并订阅 `kernel.TopicAccountPrefChanged`。PG 上用 LISTEN，SQLite 上用进程内总线。话题常量由 activity 导出。
- `store.Pick`：Search 时选用 LIKE 或 ILIKE。
- `migrations/{pg,sqlite}`。

仓储测试用 `storetest/matrix.Run` 在两种引擎上都跑一遍，PG 没配 DSN 时跳过。部署时 PG 和 SQLite 二选一。切换只发生在 store 这一层，activity 的代码不用为此分情况写。

测试怎么证明：
- 每个写者路径：写者事务提交后，列表行和树版本号可见；写者回滚后都不存在。Flush 返回错误时，写者事务回滚。
- 同一事务里几个写者交来同一棵树的变化，Flush 只给这棵树 Bump 一次（原 run/commit 的 listing 测试，搬来后断言不变）。
- 删除返回之后马上重读列表，列表里已经没有它；置顶之后马上重读，已经置顶（M52 的读后写用例），两种引擎都稳定通过。
- 同一用户多棵树、同一棵树多分支并发写时的锁等待；“先拿号后提交”交错时流不漏写；丢一条唤醒后 Resync 补上。

### 包与允许的 import

| 包 | 职责 | 允许 import |
|---|---|---|
| activity/domain | 聚合、视图折叠、纯规则 | stdlib, kernel, msg/wire |
| activity/app | 用例（每个一个类型）、列表收集和端口 | stdlib（context, iter, time）, kernel, store（只用不透明的事务句柄）, activity/domain |
| activity/data | 出站实现（存储） | stdlib, kernel, msg/wire, store, activity/domain, activity/app。测试额外 import store/storetest/matrix |
| activity/httpapi | REST 入口 | stdlib（net/http）, kernel, identity, activity/app, activity/domain |
| activity/sse | 账户活动流入口 | stdlib, kernel, identity, activity/app |
| host（组合根，不属于 activity） | 构造 data/store，注入 Bind，挂载入口 | 全部 |

表里压缩掉的职责细节：
- activity/app 除了用例，还声明了端口和 Repos、Rev、Signal、Frame、PrefTopicAll。
- 写者直接 import activity/app 和 activity/domain（activity 在 L1，写者都在它上面）：开事务的一方 Begin，各写者把自己的变化翻成 domain.Fact 交给收集，最后 Flush（D-r3-14）。翻译在写者自己：conversation、inbox、run 各翻各的，委派 fork 的谱系由 run 补上。activity 的类型改了字段，写者直接编译失败（D-act-11）。
- `identity` 只在 httpapi、sse 两个入口里，它是能力定义包，不是上下文，不影响 activity 的层号。

```mermaid
flowchart TB
  host["host 组合根<br/>注入 + 挂载"]
  writers["开事务的一方和写者<br/>Begin … Flush"]
  subgraph entries["入口"]
    http["activity/httpapi"]
    sse["activity/sse"]
  end
  app["activity/app<br/>用例 + 端口"]
  domain["activity/domain<br/>TreeVersion / Entry / ReadReceipt"]
  data["activity/data<br/>Bind / NewReader / NewSubscriber"]
  store["store<br/>Tx / Hints"]
  host --> http
  host --> sse
  host --> data
  writers -->|"同一个 tx，最后一步"| app
  http --> app
  sse --> app
  app --> domain
  data -.->|"实现端口"| app
  data --> domain
  data --> store
```

### 对上游的要求（挑战固定的战略设计）

下面这些写者，都要在自己事务的最后一步把变化交给 activity（D-r1-4）：

- **conversation**：改标题、fork、导入、round 提交、删分支、置顶。
  - BranchForked 带 Origin（D-act-27）。
  - 树的根分支也要交 BranchForked：不带 parent，带 Owner 和 TreeID。
  - MessageCommitted 带角色、可见性，以及有长度上限的文本开头部分。
  - 交 PinSet（D-act-17）。
- **run**：准入和运行结束。准入事务先交 BranchForked，再交 RunStarted，按调用顺序折叠（第一个 D-act-26）。
- **inbox**：条目排队、撤回、被认领；提问和结算。QuestionAsked 和 QuestionSettled 带 QuestionID、RootRunID 和 RootBranch。问题不管以哪种方式结束都要交 QuestionSettled，包括被回答、超时、Supersede（被新问题取代）和撤回（D-act-7）。
- 每个写者都配契约测试：提交后可见、回滚后不存在、activity 出错时整笔回滚。
- **kernel**：定义常量 `TopicAccountPrefChanged`。memory 和 capture 在自己的事务里直接发 store.Hints，activity 只订阅（D-act-18）。

### 战术稿中待修正的两处

- **D-act-10 已被 M59 第 3 步取代**：不经 ctx 传事务；标已读经 Transactor 开自己的事务，写者路径经列表收集（D-r3-2、D-r3-14）。本文按此写。
- **D-act-26 编号重复**：一条讲 RunStarted 和 BranchForked 的写入顺序，另一条讲 PrefChanged 的丢失窗口。建议把后一条改编号为 D-act-29。
