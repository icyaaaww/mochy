## 上下文 execution

> M59 第 4 步（arch-round2 3.3，11-07 定，代码按 D-r4-24 依序落地）对本节的改写，正文已按它改过：
>
> - 执行树是一次运行唯一的业务状态：一次运行的业务状态在执行行上，调度状态在工作项上，互不复制（D-r4-1）。运行就是根执行，RunID 就是根 ExecID（D-r4-10）。kind 只剩 run、tool、command、question：`delegation` 并成 `run`（有 parent 即委派），question 是提问和审批的子执行（D-r4-6）。
> - 状态 live、stopping、ended、delivered。stopping 就是原来的 CancelRequested 状态，改了名，是唯一的取消标记；只有 execution 写它（D-r4-2）。代码里事件 `CancelRequested`、错误 `ErrCancelRequested` 的名字还在，指的是进入 stopping。
> - 运行附表 `execution_runs`（id 主键 = 根执行 id；owner、admit_key、request_hash、run_kind、mode、配置快照、fg_window_ms、root_branch、woken_for、admitted_at；唯一 `(owner, admit_key)`），`executions` 加 `started_at`，写者槽是 `executions(branch) WHERE kind='run' AND state IN ('live','stopping')` 上的部分唯一索引（D-r4-1、D-r4-23）。execution/app 导出 `AdmitRun`、`RunByKey`、`ActiveRun`、`LastRun`、`ListActiveRuns` 给 run/app 用。保留期按 kind 分开：run 的执行行和附表永久保留，tool、command 的行随流一起清，question 的行永久保留，结果槽是它的结论（D-r4-11）。
> - 停止只有一条路（D-r4-2）：`cancelOne` 写 stopping；有工作项的，没启动过的 `VoidTx` 作废，其余 `WakeTx`；在跑的由进程级 `StopWatch` 取消 attempt 的 ctx（D-r4-16）；本进程的 attempt 在写 stopping 之前就停，写库失败也已停，用户停止、Deleted、ParentCascade 一样（D-r4b-7）。`WatchCancel` 并进 `StopWatch`。EarlyStop 保留：停止可能先于准入提交。work 不存取消，`Work` 端口里的 `CancelTx` 换成 `VoidTx`、`WakeTx`。
> - 新增 `EndTree(tx, id, outcome, result)`：结束执行的唯一函数，一条递归查询沿 `delivery='foreground'` 的边收掉整棵没结束的子树，遇到后台边停；没有工作项的就地中断，有工作项的写“已中断”结果再按停止路径停（D-r4-3）。删 `cancelDescendants`、`Cascade`、`queueCascade`、`OnEnded`、`KindCascade`（`execution.cascade`）和 `CascadeTargets`；`CancelDeletedIn` 的后代遍历只留后台边（D-r4-25）。
> - 新增 `LockRoots(tx, ids...)`：按 id 排序对根执行行 FOR UPDATE，SQLite 上是空操作；动执行树的事务在 `Fenced` 的钥匙核对之后第一条就调它（D-r4-7）。
> - 不变式“只有租约持有者能写 Ended，且和 Seal 同事务”有一个例外：kind 为 question 的执行没有流、没有钥匙，结束靠根锁下的 version CAS（D-r4-9）。
> - Pending 日志删掉：`execution_pending`、`execution_pending_heads`、`PendingLog`、`AppendPending`、`AbsorbPending`、`NextAbsorb`、`ErrPendingGap`、Absorbed 块和它在 `sse/frames.go` 里的显示，`End` 里的吸收也删（D-r4-5）。`Start{gen, round}` 不动。
> - 前台截止 = 子执行 `started_at` + 父运行的 `fg_window`，不存（D-r4-19）。

execution 给每一次“执行”发一个持久保存的身份编号。执行分四类：一次运行（根执行；委派就是带 parent 的运行）、一次工具调用、一条命令、一次提问或审批（D-r4-1、D-r4-6）。

每个执行都带着这几样东西：

- 交付模式：前台（foreground）或后台（background），决定结果交给谁。
- 谱系：它的父执行是谁。
- 结束子树：父执行结束时，`EndTree` 沿着前台的父子关系把整棵没结束的子树一起收掉（D-r4-3）。
- 结果槽：结果只交付一次。
- 一条事件流：游标是 `(gen, offset)`，换了进程也能接着读。gen 是租约每被重新拿到一次就加一的代号，offset 是流里的序号。

execution 只依赖 store 和 work。执行的归属方（owner）在 Start 时就抄一份写进执行记录，所以它不用反过来依赖 run。

### 领域

#### 聚合、日志与视图

这一节有三种东西。聚合：一组必须一起改、一起校验的数据。日志：只往后追加、不改写的一串记录。视图：从别的数据算出来、只供查询的数据。

**Execution（聚合）**

不变式（任何时候都必须成立的规则）：

- 一个 ExecID 只有一条记录。父执行（Parent）在创建时定下，之后不再改，所以父子关系不会绕成环。
- 位置信息 `Placement{Owner, Branch, RootRun}` 在 Start 时写入，之后不变。
  - 有父执行时，Owner 和 RootRun 必须和父执行一样。
  - Branch 是驱动这个执行的那个 run 所在的分支，子 run 用子分支。
  - Follow、GetStatus、Lineage 鉴权只看这三列，不回头查 run。
- 围栏键 FenceKey 在 Start 时定下，之后不变。写事件流时要持有这个键上的租约。
  - 带工作项启动时，取这个工作项的 kind（工作项类型）对应的 FenceKey。run.attempt 的 FenceKey 是 `kernel.WriterKey(branch)`。
  - 不带工作项启动时，FenceKey 必须等于 `ExecFenceKey(id) = "exec:"+ExecID`。
- 工作项编号 WorkItemID（工作项：存在数据库里、可被进程认领的待办任务）：
  - 可以为空，最多绑定一次，绑定后不变。
  - run、委派和转后台的工具执行各有自己的工作项。前台工具调用没有工作项。
  - `Delivery=background` 时，WorkItemID 必须非空。
  - WorkItemID 由调用方随机生成，不能是零。调用方在同一个事务（Tx）里先 `work.Enqueue`，再调 Start 或 SetDelivery。
- 没有工作项的执行，由父执行当前的 attempt（一次具体的运行尝试）驱动，凭 `ExecFenceKey(id)` 上的钥匙写入。驱动它的 attempt 先 Hold 再 Acquire，不续租：钥匙跟着持有进程的存活行走（D-r2-1）。父执行被接管后，新 attempt 在旧持有者不活着、或钥匙已放手时用 `Leases.Acquire` 接过来（gen 加一），不用 Steal（强抢）。
- 交付模式只能从 foreground 改成 background，不能反过来。
  - 改的时候，执行必须处于 Live（运行中），父执行要么不存在，要么还没 Ended（结束）。
  - 执行 Ended 后，交付模式冻结。
  - 执行还没有工作项时，转后台必须同时带上续作的 WorkItemID。续作就是转后台后接着跑的那个工作项，它必须已经在同一个事务里入队。续作 kind 的 FenceKey 必须等于 `e.FenceKey`。
- 结果的交付路线：
  - 前台子执行从不经过 inbox。父执行没 Ended 时走 ToParent（交给父执行），父执行已 Ended 时走 ToNone（不交给谁）。
  - 只有 background 子执行走 ToInbox。
  - 根执行一律走 ToNone。
- 结束子树：父执行不管以什么结局 Ended，它所有还没 Ended 的前台后代都在同一个事务里由 `EndTree` 收掉（D-r4-3，原来是进入 stopping、原因 `parent_cascade`，再由级联工作项逐个停）。父执行处于 stopping 时新建的前台子执行，一建出来就是 stopping。
- 绑定了工作项的执行进入 stopping 时，它的工作项在同一次提交里被作废（没启动过）或叫醒（D-r4-2）。work 不存取消。
- 停止只记下请求，不直接结束执行。
  - 只有租约持有者才能写 Ended，条件是 `lease.Key == e.FenceKey` 且 `lease.gen == StreamHead.Gen`。
  - 写 Ended 必须和事件流的 Seal 块（封口的最后一块）在同一个事务里提交。
  - 不持有租约的人只能通过 version CAS 改 Delivery 和 stopping。CAS 指带着读到的版本号去写，版本变了就写不进去。
- 结果只交付一次：只有 Ended 的执行能进入 Delivered（已交付），走 ToNone 也算交付。Delivered 是终态。

命令：

- `Start(id, kind, parent, at Placement, d, drv Driver, stop *EarlyStop)`：创建执行。下列情况报错：
  - 父执行已 Ended：ErrParentEnded。
  - Placement 和父执行不一致，或 EarlyStop 的 owner 不同：ErrPlacementMismatch。
  - 没有工作项，FenceKey 却不等于 ExecFenceKey(id)：ErrFenceKeyInvalid。
  - background、run 或 delegation 缺工作项：ErrWorkItemRequired。

  有 EarlyStop（比 Start 先到的停止请求），或者前台启动且父执行处于 stopping 时，执行一建出来就是 stopping。
- `SetDelivery(parent, d, work)`：只接受前台改后台（fg→bg），值没变时重复调用无副作用（幂等）。后台改前台（bg→fg）返回 ErrDeliveryIrreversible。另外还会校验 ErrWorkItemRequired、ErrWorkItemBound、ErrCancelRequested（已在 stopping）、ErrAlreadyEnded、ErrParentEnded。这次调用顺带绑定了工作项时，事件里的 Handoff 为真。
- `RequestCancel(r, at)`：执行进入 stopping，记下原因和时间。已 Ended 或已在 stopping 时，重复调用无副作用，也不发事件。事件里的 WorkItemID 非空时，调用方必须在同一个事务里调 work/app 的 `VoidTx`（没启动过的）或 `WakeTx`（其余）。
- `End(head, lease, o, result)`：键不符返回 ErrFenceMismatch，gen 不符返回 ErrStaleGen，重复调用返回 ErrAlreadyEnded。
- `ClaimDelivery(parent, route)`：认领交付。要求执行已 Ended，且 `route == DeliveryRoute(e, parent)`。

```mermaid
stateDiagram-v2
    [*] --> Live
    [*] --> Stopping: "EarlyStop 或父执行正在停止"
    Live --> Stopping: RequestCancel
    Live --> Ended: End
    Stopping --> Ended: End
    Ended --> Delivered: ClaimDelivery
    Delivered --> [*]
```

交付模式和上图的状态各管各的，互不影响。只有在 Live 状态下才能从 foreground 改成 background，改的同时可以绑定工作项。Ended 之后交付模式冻结。

**Stream（日志）**

Stream 是执行的事件流，按 `(gen, offset)` 游标续读。

不变式：

- 一条流对应一个 ExecID。创建时绑定 `FenceKey = Execution.FenceKey`，之后不变。每次追加都要求 `ref.Key == FenceKey`。
- seq（序号）在整条流里只增不减，它就是游标里的 offset。换 gen 时接着编号，不从头开始。
- Gen 是 FenceKey 上那把 `store.Lease` 的 gen。
  - 每个 gen 的第一块是 `GenStart{gen, round}`（round 是轮次），必须在任何实时推送之前落盘。
  - 之后每一块的 gen，等于最近一个 GenStart 的 gen，也等于追加时租约的 gen。
- 作废规则：gen 为 g、round 为 r 的块，如果后面出现了 gen > g 且 round ≤ r 的 GenStart，这个块就作废。
  - 例子：某个进程写到第 3 轮时挂了，新进程接管后从第 3 轮重来，旧进程第 3 轮写的内容就作废。
  - 读者读到 GenStart 时，显示成 round-reset(round)，也就是“从这一轮重来”。
  - GenStart 和 Seal 永远不作废。
- 转后台移交时，原来的持有者先把所有块落盘，再在 Yield 事务里 Release（释放）租约。续作 attempt 开的新 gen，round 比已有的都大，所以不作废任何内容。
- 块有四种：`gen_start`、`data`、`round`、`seal`。`round` 块在一个 gen 里开一个新的轮次，带着开轮次之前最后提交的节点（After），之后同 gen 的块都带这个轮次，所以新 gen 只作废它重来的那些轮次。`gen_start` 可以带 Kept：被这个 gen 取代的输出所在的节点，读者显示成“保留”，而不是“重来”。
- Seal 是最后一块，之后不允许再追加。Seal 和 `Execution.End` 在同一个事务里提交。

命令：

- `Open(head, lease, round)`：写出 GenStart。要求 `lease.gen > head.Gen`，只通过 BeginAttempt 调用。
- `Emit(head, lease, round, payloads)`：从 `head.Next` 起连续编号，要求 round 不小于当前 round。
- `OpenRound(head, lease, round, after)`：写出 round 块。要求 round 不小于当前 round，可以等于它（一个 attempt 的第一轮就是 GenStart 的那一轮）。
- `Seal(head, lease, o)`：写出终止块，即 RUN_FINISHED，或带 FailureKind 的 RUN_ERROR。
- `Fold(control, tail)`：由控制块和已落盘的尾部推算出 StreamHead（流的当前状态）。

```mermaid
stateDiagram-v2
    [*] --> Empty
    Empty --> Streaming: "Open(g1)"
    Streaming --> Streaming: "Open(g2 大于 g1)<br/>接管、移交或收尾"
    Streaming --> Sealed: Seal
    Sealed --> [*]
```

执行处于 stopping 时，新 attempt 照样开 gen（BeginAttempt 只写 GenStart，执行已 Ended 才拒绝）；返回的 Attempt 带 `CancelRequested`，停止本身经 StopWatch 送到这个 attempt。流的收尾由持有者结束时的 `EndTree` 或 work 放弃时的 `Abandon` 写 Seal。

**Pending（日志）**（M59 第 4 步删掉，D-r4-5）：原来是别处发给某个执行、等它来处理的输入，由 `Absorbed` 块记处理到哪。没有生产写者，运行中的输入只走 inbox，所以整套删了：`execution_pending`、`execution_pending_heads` 两张表（迁移 0006）、`PendingLog`、`Absorb`、`NextAbsorb`、`ErrPendingGap`，`End` 和 `Abandon` 里也不再吸收。

**EarlyStop（聚合）**：根执行的停止请求可能比它的 Start 先到。这条记录把这种提前到的停止请求存下来。

- 按 `(Owner, ExecID)` 区分，只写一次。不同 owner 的停止请求互不影响。
- Start 时把它取走，之后只读，过了保留期清掉。
- 命令：`Record(owner, id, r)`，已存在时重复调用无副作用。

**Lineage（视图）**：执行的父子关系图，只用于查询，不作为写入依据。

- 父子边从 Execution 行里的 Parent、Root、Owner、Branch、RootRun、Delivery、State、WorkItemID 算出来。
- 查询只按行里的 Owner 鉴权，不匹配的行当作不存在。
- 命令：`Descendants(root) []EdgeRow`。

#### 值对象

值对象指只看取值、没有独立身份的小数据。

| 名称 | 含义 |
|---|---|
| ExecID | kernel 里的执行 ID，run、工具调用、命令和委派共用 |
| Kind | `run \| tool \| command \| question`（M59 第 4 步：delegation 并进 run，D-r4-1），用来标注和定保留策略；规则只在 question 的结束上分叉（D-r4-9） |
| Placement | `{Owner, Branch, RootRun}`，Start 时写入，不变 |
| Driver | `{Work *WorkItemID, FenceKey}`；Work 为 nil 表示由父执行的 attempt 驱动 |
| ExecFenceKey(id) | `"exec:"+ExecID`，没有工作项的执行写流用的租约键，可以移交 |
| Delivery | `foreground \| background` |
| Route | `ToParent \| ToInbox \| ToNone`，认领时由 DeliveryRoute 算出 |
| Outcome | `{Status: completed\|cancelled\|failed\|interrupted, FailureKind, Reason}`，FailureKind 来自 agui |
| ResultRef | 结果内容，或指向结果的引用；内联内容不设上限，由产生结果的一方自己控制大小 |
| CancelReason | 即 `execution/domain.ErrStopped` 的原因：`user_stop \| parent_cascade \| superseded \| deleted \| model_stop`（D-r4-2；model_stop 是模型用 TaskStop 停后台工具调用） |
| Gen / RoundIndex / Cursor | 租约 gen；round 计数；`kernel.Cursor(gen, offset)` |
| Chunk | `{Seq, Gen, Round, Kind: gen_start\|data\|round\|seal, Payload, Outcome, After, Kept}`，domain 不解析 Payload；Outcome 在 seal 上，After 在 round 上，Kept 在 gen_start 上 |
| StreamHead | Fold 的结果：Gen、Next、Tail、Round、GenStarts、LastRound、Sealed、SealSeq |
| EdgeRow | `(root, parent, child, owner, branch, rootRun, delivery, state, hasWork)` |
| AttemptStart | `{Chunks, Ended *ExecutionEnded}`，必须在一个事务里整体提交 |
| ResumePlan | `{Mode: Read\|Wait\|Done, FromSeq}` |
| RetentionPolicy | `{StreamTTL: 1m}`，从 EndedAt 开始算 |

#### 事件

- `ExecutionStarted{ExecID, Kind, Parent, Root, Owner, Branch, RootRun, Delivery, WorkItemID?, FenceKey, CancelRequested}`：CancelRequested 为真表示一建出来就在 stopping。
- `DeliveryChanged{ExecID, From, To, WorkItemID, Handoff}`
- `CancelRequested{ExecID, Reason, WorkItemID?}`：进入 stopping 时产出。WorkItemID 非空时，调用方在同一个事务里调 work/app 的 `VoidTx` 或 `WakeTx`。
- `ExecutionEnded{ExecID, Parent, Root, Outcome, Delivery, EndedAt}`：执行结束时产出，只在本上下文的事务里用，不再写成事实（M59）。它不带 Route。原因是前台子执行的路线取决于父执行之后有没有结束，End 时算出来的值会过时。
- `ResultDelivered{ExecID, Route}`

#### 领域服务

领域服务是不属于某一个聚合、但属于业务规则的操作。

- `BeginAttempt(e, head, lease, round)`：开始一个新的 attempt，只写出 GenStart；执行已 Ended 返回 ErrAlreadyEnded。执行正在 stopping 时也照样开 gen。取消后的收尾不在这里：持有者结束时由 `EndTree` 写 Seal，work 放弃时由 `Abandon` 按 cancelled 封口。
- `AttemptRound(head, round)`：决定新 attempt 从第几轮开始，BeginAttempt 调它。round 为 0 时接在流头后面（`head.Round+1`）；大于 0 时是调用方（run 的 loop）的已提交轮数加一，但不能低于流上已证明提交的轮次（最近一个 GenStart 的 round 减一），否则 ErrRoundRegress。这样移交和接管都不会作废已经落盘的输出。
- `DriverOf(e, parent)`：有工作项时由工作项驱动，否则由父执行当前的 attempt 驱动。
- `CascadeTargets(root, desc)`（M59 第 4 步删掉，由 `EndTree` 的递归查询代替，D-r4-3）：算出级联取消要停哪些执行。从 root 出发，只沿 foreground 边一层层往下找全部后代（传递闭包），跳过已 Ended 的节点。
- `DeliveryRoute(e, parent)`：算出结果交给谁。
  - 没有父执行：ToNone。
  - background：ToInbox。
  - foreground 且父执行没 Ended：ToParent。
  - foreground 且父执行已 Ended：ToNone。
- `CanAccess(e, owner)`：只比较 `e.Owner`。
- `Resume(c, h)`：根据读者的游标 c，决定从哪里接着读。
  - 设 G 为第一个 gen > c.gen 的 GenStart。G.seq ≤ c.offset 时，从 G.seq 读；否则校验 c.offset 处的 gen。
  - offset 超过尾部时，返回 Wait（等新内容）。
  - 流已 Sealed 且读者已经读过 Seal 时，返回 Done。
- `Number`：把一批 payload 连续编号成 Data 块的纯函数。
- `PurgeableAt(e, p)`：只有 Delivered 之后才能清理，清理时刻是 `EndedAt + StreamTTL`。

#### 错误

ErrParentEnded、ErrPlacementMismatch、ErrAlreadyEnded、ErrCancelRequested（进入 stopping 后还要转后台）、ErrDeliveryIrreversible、ErrWorkItemRequired、ErrWorkItemBound、ErrFenceKeyInvalid、ErrFenceMismatch（租约键和 FenceKey 不符）、ErrStaleGen（gen 过时的“僵尸写者”）、ErrNoGenStart（当前 gen 还没有 GenStart）、ErrStreamSealed、ErrRoundRegress、ErrNotEnded、ErrAlreadyDelivered、ErrRouteMismatch、ErrInvalidCursor。

### 用例

有些用例可以和别的写操作放进同一个事务（组合事务）。这些用例另有一个 In 形式，接收调用方给的 Unit（事务内的一组仓库），自己不开事务，由上层用例（run，含它的 loop；tools）在自己的事务里经 execution 的 Binder 拿到 Unit 调用（D-r3-1）。它们是：StartIn、SetDeliveryIn、OpenAttemptIn、CutRoundIn、EndIn、ClaimDeliveryIn、CancelIn。独立形式持有 Transactor（`store.DB`），自己 `InTx`，经 Binder 拿 Unit，再调 In 形式（D-r3-3）。

类型说明：command 是写操作，query 是只读查询，stream 是持续推送的读，reaction 是对回调的反应，job 是后台任务。

| 名称 | 类型 | 输入 | 输出 | 端口 |
|---|---|---|---|---|
| Start | command | `StartCmd{ID, Kind, Parent, Delivery, Work, Owner, Branch, RootRun}` | `*Execution, *LeaseRef` | Transactor, ExecutionRepo, EarlyStopRepo, StreamLog, Leases, Work |
| SetDelivery | command | `SetDeliveryCmd{ID, D, Handover{Lease, Item}, Handle}` | error | Transactor, ExecutionRepo, StreamLog, StreamBatcher, Leases |
| AcquireDriver | command | ExecID | LeaseRef | Transactor, ExecutionRepo, Leases |
| Cancel | command | `CancelCmd{Owner, ID, Reason}` | error | Transactor, ExecutionRepo, EarlyStopRepo, Work |
| StopWatch | stream（进程级，D-r4-16） | 登记的 ExecID | 取消对应 attempt 的 ctx；本进程发起的停止由 `cancelOne` 在写 stopping 之前直接调用（D-r4b-7） | Tail, ExecutionRepo |
| EndTree | command（In 形式，D-r4-3） | `tx, id, Outcome, ResultRef` | error | ExecutionRepo, StreamLog, Work, Leases |
| LockRoots | command（In 形式，D-r4-7） | `tx, ids...` | error | ExecutionRepo |
| AdmitRun、RunByKey、ActiveRun、LastRun、ListActiveRuns | command 与 query（D-r4-1） | 运行附表 | 根执行和附表 | ExecutionRepo |
| OpenAttempt | command | `u, exec, lease, round, canceled, parent` | `*Attempt{Head, CancelRequested}` | Transactor, ExecutionRepo, StreamLog, StreamBatcher, Leases |
| Emit | command | `a, round, payloads` | error | StreamBatcher |
| CutRound | command（In 形式，D-rt1-1） | `u, a` | error | StreamBatcher, StreamLog |
| End | command | `a, Outcome, ResultRef` | error | Transactor, ExecutionRepo, StreamLog, StreamBatcher, Leases |
| ClaimDelivery | command | `Child, Route` | error | Transactor, ExecutionRepo |
| ReadResult | query | ExecID | `Settlement{Ended, Result, Delivery, Delivered, Handle}` | ExecutionRepo |
| Await | stream | `[]ExecID` | `iter.Seq2[*Execution, error]` | Tail, ExecutionRepo |
| Follow | stream | `Principal, ID, Cursor` | `iter.Seq2[FollowItem{Reset, Chunk}, error]` | ExecutionRepo, StreamLog, Tail |
| GetStatus | query | `Principal, ID` | StatusView | ExecutionRepo |
| Lineage | query | `Principal, root` | `[]EdgeRow` | ExecutionRepo |
| Abandon | reaction | `u, work.AttemptEnd` | error | ExecutionRepo, StreamLog |
| Purge | job | 批次上限 n | 清理数量 | Transactor, PurgeStore, ExecutionRepo, Leases, Clock |

几条关键流程（原来的 WatchCancel、AbsorbPending、AppendPending、OnEnded、Cascade 四行随 M59 第 4 步删掉，D-r4-2、D-r4-3、D-r4-5、D-r4-16）：

- **Start**
  - 调用方先在同一个事务里 `work.Enqueue(id)`，再调 StartIn，并带上这个 Work。
  - 根执行先 `ClaimStart(owner, id)`，取走 EarlyStop。
  - 子执行先读父执行，调 `domain.Start`，创建执行行和流，再按父执行原来的 version 保存（Save）父执行。
  - 没有 Work 的前台 tool 或 command，在同一个事务里拿到（Acquire）exec 租约，把 LeaseRef 交给驱动它的 attempt。
- **SetDelivery**：没有工作项的执行转后台时，顺序固定：
  1. BindWork（绑定工作项）。
  2. Cut（截下还没写出去的块），用旧租约把剩余块带围栏地追加（fenced Append）。
  3. Release 旧租约。
  4. CAS 保存（Save）。
  5. 写入 Handle。

  之后续作项被认领时，work 在同一个键上 Acquire，gen 加一。
- **Cancel** 是唯一的停止入口（D-r4-2）。一个事务里：根锁（`LockRoots`）、写 stopping、有工作项的 `VoidTx`（没启动过）或 `WakeTx`（其余）；在跑的 attempt 经进程级 `StopWatch` 停下，本进程的在写记录之前就停（D-r4b-7）；后代由持有者结束时的 `EndTree` 收，不再逐个停子执行（D-r4-3）。
  - owner 不符时返回 ErrNotFound。
  - 执行已 Ended 或已在 stopping：什么也不做，返回当前状态。
  - 执行还不存在：写入 EarlyStop；这时它刚好 Start 了，返回冲突，重试后改停那一行。
  - 进入 stopping 的提交向 `StopTopic` 发 Hint，载荷是执行 id，别的进程的 StopWatch 据此停下它们的 attempt。
- **OpenAttempt**：接管和续作都只用这个用例。
  - `round=0` 表示用 `head.Round+1`，不作废任何已落盘的块。工具续作、AdoptExecs、Abandon 都传 0。
  - `round>0` 时由调用方指定。run 传 `CommittedRounds+1`，而且必须大于已确认提交的 round。
  - 这个用例在任何实时推送之前，同步提交 GenStart（或 GenStart 加 Seal）。提交后在 OnCommit 里向 StreamBatcher 登记 Opened。
- **Emit**：先交给 LiveHub（进程内实时推送），再交给 StreamBatcher.Write。
  - 遇到 ErrLeaseLost 或 ErrStaleGen：把这个 attempt 和它的子 Attempt 一起标记为已失去租约，并取消它们的 ctx。
  - 当前 gen 没有 GenStart 时，Write 返回 ErrNoGenStart，这个错误原样往上抛。
- **End**
  - 先把还活着的子 Attempt 以 interrupted 结束。
  - 再 Cut，执行 End 和 Seal，然后一起提交。
  - 路线为 ToNone 时，在同一个事务里 ClaimDelivery。
  - exec 键的执行，在同一个事务里 Release 租约。
- **EndTree**（D-r4-3）是结束执行的唯一函数，运行结束、Abandon、重试预算用尽、工具结束、提问收尾都调它。它在同一个事务里结束这个执行，和沿 `delivery='foreground'` 的边一路往下的整棵没结束的子树，遇到后台边就停。本进程持有这个 attempt 时走 `EndIn`，先把没切出去的块写掉；否则在 lease 的 gen 还没有 GenStart 时先写一个，再在 lease 下 Seal。没有工作项的执行就地中断；有工作项的写“已中断”的结果，再按停止的路径停。没有级联工作项，也没有 OnEnded。
- **LiveHub**：本进程写的每条流在内存里留一个窗口。窗口最多留 1024 块，超出部分只裁已落盘的块，而且总留着持久尾那一块：读者停在持久尾之后的任何位置，都能从 LiveHub 接着读，不论 batcher 是每个周期写还是只在 cut 写。落盘由 attempt 告诉 LiveHub（batcher 应答成功、GenStart 提交、扣住的块随 cut 提交）。崩溃时没写的块随进程丢掉，新 gen 的 GenStart 让读者撤掉它们（D-h1-2）。
- **Follow**：先按游标读已落盘的块；本进程持有这条流时，再接 LiveHub 的实时推送；否则订阅 Tail，醒来后按游标重读。收到 Resync 也重读一次。没有定时兜底轮询（D-r2-8）：丢掉的唤醒只有四种情形（见 [02-seam-01-store.md](02-seam-01-store.md) 的 Resync），每种都会让本进程的订阅者收到 Resync。Follow 的读失败把错误交给调用方并结束；被叫醒后读失败又没有调用方可报的，是进程级的 `StopWatch`：重读 stopping 失败时，它按 `kernel.ReadRetryDelay` 自己排一个重试计时器，直到读成功，因为错过的那次停止没有别的 Hint 会再送来。
- **Abandon**：在 work 的 AttemptEnd 事务里执行，时机在钥匙释放之前。
  - 只有 Final 为真、执行存在且还没 Ended 时才动手。
  - 死掉的 attempt 没开过 gen 时，先按需 OpenAttemptIn（round 为 0），再用 `Seal` 封口并结束它和它的前台子树。结局：默认 interrupted；超时 timed_out；后台执行的持有者丢了 lost；已在 stopping，或工作项已取消，cancelled。run 的根执行不在这里结束，由 run 在同一个 work 事务里自己的放弃收尾。
- **Purge**：只清理已 Delivered 且超过 StreamTTL 的执行。
  - exec 键的执行先 `Leases.Forget`。返回 ErrLeaseHeld 时，这一批跳过这个 id。
  - WriterKey 不在这里 Forget，它归 conversation 的分支清理管。

### 端口

端口是 execution 自己声明的“我需要什么”的接口，由适配器实现。下面这些端口各管一件事：

- Transactor、Binder：独立形式开自己的事务（`store.DB` 就是 Transactor），经 Binder 拿到绑定这个事务的 Unit。
- Unit：一个事务里能用的全部仓库。
- ExecutionRepo、EarlyStopRepo：执行记录和提前停止记录的存取。
- StreamLog：带围栏的事件流，要持有租约才能写。
- Leases：租约的拿、续、放、删。
- StreamBatcher：本进程写事件流的唯一入口，攒批写入。Opened 时带上流的种类。
  - 默认每 50ms 把所有流的队列写一次库。
  - 部署计划的 StreamFlush 是 cut（库只有一个进程能开，即 SQLite；`BatchOptions.RunsAtCut`）时，run 流只在 cut 时写库：round 提交本来就把还没写的块切进提交事务，而所有读者都在本进程、从 LiveHub 读。队列攒到 LiveHub 窗口的一半（512 块）或一次刷盘的字节预算（1 MiB）时提前写一次，让窗口和单个 cut 事务都有界。tool、command 流不变：模型要在执行中按偏移读回它们（D-h1-1）。
  - 停机时 Run 最后一次写库照旧写所有流。
- Tail：提交后的唤醒通知。这里的 Tail 是“跟读流”的端口，靠 execution 自己发的 Hint，和已删除的事实尾随无关。
- Work：work/app 的事务内写入（M59 第 4 步之后是作废没启动过的工作项、叫醒持有者，D-r4-2），用 work 自己的类型，由 work 的 store 直接满足，没有适配器（D-r3-1）。
- PurgeStore：清理过期数据。

```go
package app

// 独立形式经它开事务，store.DB 就是它；遇 CAS 冲突最多重试 3 次，写在独立形式里。
// In 形式不开事务、不重试，冲突直接上抛。Hint 和 OnCommit 只在最外层提交后生效（D-r3-3）。
type Transactor interface {
	InTx(ctx context.Context, fn func(ctx context.Context, tx store.Tx) error, opts ...store.TxOption) error
}

// Binder 返回绑定 tx 的 Unit；execution/data 的 Bind 就是它，由 host 注入。上层用例在自己的事务里也经它拿 Unit。
type Binder func(tx store.Tx) Unit

// 所有方法都在同一个 store.Tx 内，由 sql.Bind(tx) 直接返回。没有 OnRollback：事务提交才算数的东西，没提交就在 Tx.Done 放掉（D-rt1-1）。
type Unit interface {
	Executions() ExecutionRepo
	EarlyStops() EarlyStopRepo
	Stream() StreamLog
	Purges() PurgeStore
	Runs() RunRepo // 运行附表 execution_runs（D-r4-1）
	Tx() store.Tx
	OnCommit(f func())
}

// Create 按 ExecID 唯一，重复时返回 ErrExists。Placement 只在 Create 时写入。
// WorkItemID 只能由空设为非空，非空时唯一。Save 按 version CAS。
// 每次写入都在事务内对 exec/<id> 发 Hint；Save 的事件里有 CancelRequested 时，另对 StopTopic 发 Hint，载荷是执行 id。
type ExecutionRepo interface {
	Get(ctx context.Context, id kernel.ExecID) (*domain.Execution, kernel.Version, error)
	ByWorkItem(ctx context.Context, item kernel.WorkItemID) (*domain.Execution, kernel.Version, error)
	Create(ctx context.Context, e *domain.Execution, ev domain.ExecutionStarted) error
	Save(ctx context.Context, e *domain.Execution, ifVersion kernel.Version, evs ...domain.Event) error
	SetHandle(ctx context.Context, id kernel.ExecID, h []byte) error
	Settlement(ctx context.Context, id kernel.ExecID) (Settlement, error)
	Children(ctx context.Context, parent kernel.ExecID) ([]*domain.Execution, error)
	Descendants(ctx context.Context, root kernel.ExecID) ([]domain.EdgeRow, error)
}

// 只用于根执行，按 (owner, id) 唯一，靠唯一键插入冲突串行化。
type EarlyStopRepo interface {
	Record(ctx context.Context, owner kernel.Owner, id kernel.ExecID, r domain.CancelReason) (started bool, err error)
	ClaimStart(ctx context.Context, owner kernel.Owner, id kernel.ExecID) (*domain.EarlyStop, error)
}

// fenced append：键不符返回 ErrFenceMismatch，gen 不是当前值或租约按 DB 时钟已到期返回 ErrLeaseLost，
// expectedSeq 不符返回 ErrSeqConflict。提交后对 stream/<id> 发 Hint。
type StreamLog interface {
	Create(ctx context.Context, id kernel.ExecID, fenceKey string) error
	Head(ctx context.Context, id kernel.ExecID) (domain.StreamHead, error)
	ReadRange(ctx context.Context, id kernel.ExecID, from int64, limit int) ([]domain.Chunk, error)
	Append(ctx context.Context, id kernel.ExecID, expectedSeq int64, lease kernel.LeaseRef, cs []domain.Chunk) error
}

// 逐字取 store.Leases 的方法子集。不用 Steal。只对 ExecFenceKey 调 Forget，且只在 Purge 中调用。
// Acquire 之前由调用方 store.Process().Hold 这个键。
type Leases interface {
	Acquire(tx store.Tx, key string, opts ...store.AcquireOption) (kernel.LeaseRef, error)
	Release(tx store.Tx, ref kernel.LeaseRef) error
	Forget(tx store.Tx, key string) error
}

// 每个进程一个实例，是已登记流在本进程内唯一的写入口，每个周期合成一次 AppendBatch。
// Write 的 lease.Gen 没有登记过 Opened 时立即返回 ErrNoGenStart，不入批。
// Adopt 的子钥匙只登记“由谁驱动”，批量事务里不再逐个续子钥匙（D-r2-1）。
// Cut 把队列交给 tx：tx 提交即确认；tx 结束而没提交（Tx.Done），下一次 Cut 或落盘
// 不阻塞地发现并放回队列，所以同一事务的重做会再切到同一批块。调用方不再手动 resume（D-rt1-1）。
type StreamBatcher interface {
	Write(id kernel.ExecID, lease kernel.LeaseRef, cs []domain.Chunk) <-chan error
	Opened(id kernel.ExecID, lease kernel.LeaseRef)
	Cut(tx store.Tx, id kernel.ExecID) (cs []domain.Chunk, expectedSeq int64, err error)
	Adopt(parent, child kernel.ExecID, lease kernel.LeaseRef)
}

// 只在提交后唤醒，唤醒可能合并或丢失；丢失时一定会收到 Resync（store 契约第 13 条）。
// 调用方醒来后重读，不做定时兜底（D-r2-8）。
type Tail interface {
	Subscribe(ctx context.Context, keys ...string) (wake <-chan struct{}, cancel func())
}

// work 的事务内写入，用 work/app 的类型，work 的 store 直接满足。VoidTx 把没启动过的工作项就地作废
// （其余返回 workdomain.ErrNotVoidable）；WakeTx 叫醒活跃工作项的持有者。work 不存取消（D-r4-2）。
type Work interface {
	VoidTx(ctx context.Context, tx store.Tx, ref workapp.ItemRef) error
	WakeTx(ctx context.Context, tx store.Tx, ref workapp.ItemRef, at time.Time) error
}

// Candidates 只返回 Delivered 的执行。Purge 删除该 ID 的全部行，可以重复调用，不碰租约行。
type PurgeStore interface {
	Candidates(ctx context.Context, endedBefore time.Time, limit int) ([]kernel.ExecID, error)
	OrphanStops(ctx context.Context, before time.Time, limit int) ([]kernel.ExecID, error)
	Purge(ctx context.Context, id kernel.ExecID) error
}
```

两种“到期”用的时钟不一样：

- StreamTTL 这类业务上的到期，用 `kernel.Clock.Now()`。它由 seam（可替换实现的接入点）提供 wall（真实时间）或 logical（逻辑时间）实现。
- 持有者活没活着由 store 在 SQL 里用数据库的时钟、按存活行判断。钥匙本身没有到期。

端口由谁实现：

- Leases 直接由 `store.DB.Leases()` 实现。host 里写了编译期断言 `var _ app.Leases = (store.Leases)(nil)`。
- Work 由 work 的 store 直接满足，host 只把它交给构造函数。
- 其余端口都由 `execution/data` 实现。

### 入口

- **execution/sse**：`GET /v1/executions/{id}/events`，客户端读事件流的接口。
  - Last-Event-ID 的格式是 `"gen.offset"`。
  - 它调 Follow，用 agui 编码输出，Reset 显示成 round-reset。
  - 遇到 ErrInvalidCursor 时从头重放，并发出 round-reset(0)。
- **execution/httpapi**：
  - `GET /v1/executions/{id}` 调 GetStatus。
  - `GET /v1/executions/{id}/lineage` 调 Lineage。
  - `POST /v1/executions/{id}/cancel` 调 Cancel。cancel 接口是唯一的停止入口，执行还没 Start 的情形（EarlyStop）也走它。
- **execution/job**：Purge 的处理函数。
- **execution/worker**：导出 execution 完整的工作项登记（D-r3-10）：周期任务 `execution.purge` 的 kind 名（原来的 `execution.cascade` 随 M59 第 4 步删掉，D-r4-3）、规格（并发、超时、保留期、退避、哪些错误不重试）和处理函数，purge 链的钩子和入队（原 run/commit 的 purge.go），以及 execution 的 AttemptEndHook（原 hooks.go 里 execution 的部分）。host 只收集，按列表顺序把钩子交给 work，execution 在 usage 前面。
- 原来的 **execution/tail**（ExecutionEnded 的尾随处理函数）删掉了（D-r1-1）。
- **execution/hook**：AttemptEnd 处理函数，内部通过 `sql.Bind(tx)` 调 Abandon；execution/worker 把它放进自己导出的钩子，覆盖每个绑定了执行的 kind：run.attempt、委派、tools.await。
- **给上层直接调用**：run（含 run/app/loop）和 tools 直接 import execution/app，调这些用例：Start、SetDelivery、AcquireDriver、Cancel、OpenAttemptIn、Emit、CutRound、End、EndTree、LockRoots、ClaimDelivery、ReadResult、Await、StopWatch，以及运行附表的 AdmitRun、RunByKey、ActiveRun、LastRun、ListActiveRuns 和读执行行的 GetIn、LockIn、ByIDsIn、ClaimStartIn（D-r4-1、D-r4-17）。上层不经 `Unit` 的仓储读写，`Unit` 只用来把这些 In 形式绑在调用方的事务上。组合事务里调 In 形式，Unit 经 execution 的 Binder 绑在调用方的事务上（D-r3-1）。
- **工具执行流**（原 run/commit 的 toolexecs.go）：execution/app 自己的服务，给工具的执行流用：Emitter、Watch、OpenAttempt，以及 `ProgressEvent`、`OutputEvent`。shell 工具要的会话查找、读游标和停止（只认本会话树的后台任务，D-mp35-3）也在这里：`BeginRead`、`Running`、`StopTask`、`WaitRead`、`ReadOf`，tools 的 write_stdin、TaskStop、exec_command 直接调它（D-r3-11）；读的结果由 run 在提交结果的事务里调 `RecordReadIn`（D-mp35-2）。

### 数据适配器

- **execution/data**：PostgreSQL 和 SQLite 共用这一份代码。
  - 实现 Unit、ExecutionRepo、EarlyStopRepo、StreamLog、RunRepo、StreamBatcher、Tail、PurgeStore，并导出 `Bind(tx store.Tx) app.Unit`（即 app 的 Binder）。
  - 只用 store 提供的基本能力：InTx（批量落库声明围栏）、OnCommit、Logs（带 FenceKey 绑定和钥匙围栏）、Leases.Check、Hints、DB.Read。
- **migrations/{pg,sqlite}**：
  - `executions` 表有 root、parent、fence_key、owner、branch、root_run 列和可空的 handle 列，owner 加了索引。可空的 work_item 用部分唯一索引 `WHERE work_item IS NOT NULL`。
  - 另有表：`stream_chunks`（kind 加索引）、`early_stops`、运行附表 `execution_runs`（D-r4-1）。`pending` 两张表由 M59 第 4 步删掉（D-r4-5，迁移见 D-r4-23）。`early_stops` 的主键是 `(owner, exec_id)`。
  - 迁移由 store 的 Open 和 Isolate 执行。
- **测试**：用 `storetest/matrix.Run` 在两种数据库上各跑一遍。覆盖这些情形：
  - CAS 冲突。
  - gen 过时的僵尸写者追加时返回 ErrLeaseLost，键不对时返回 ErrFenceMismatch。
  - 转后台移交之后，用旧租约追加会被拒。
  - 父流失去钥匙后，子流的批量写入随之被拒。
  - Cancel 和 Start 抢同一行 early_stops。
  - 跨 owner 读取返回 ErrNotFound。
  - In 形式的事务回滚或被 InTx 重做后，下一次切流拿回同一批块，只写一次（D-rt1-1：Abandon、OpenAttemptIn、run 的 EndRunIn 和放弃钩子各有一条重做用例）。
  - Purge 时租约还被持有，跳过这个 id。
  - 当前 gen 没有 GenStart 时，Write 返回 ErrNoGenStart。
  - round 的作废规则，以及 ErrRoundRegress。

  另外，用真实的 work 验证三件事：同一个事务里 Enqueue 加 StartIn 一起成功或一起回滚；Cancel 和作废或叫醒工作项一起成功或一起回滚；转后台时工作项先于 SetDeliveryIn 入队。原来在组合根里的这几条测试，随代码搬到 execution 的 app 测试（工具执行流的测试随 toolexecs.go 一起搬），断言不变。

### 包与允许的导入

| 包 | 职责 | 允许导入 |
|---|---|---|
| execution/domain | 规则 | stdlib, kernel, agui（只用 FailureKind） |
| execution/app | 用例（含 In 形式）、端口、Settlement、进程内 LiveHub、工具执行流 | stdlib, kernel, store（只用不透明的事务句柄）, work/app, work/domain, execution/domain |
| execution/data | 对外的存储实现，导出 Bind | stdlib, kernel, store, execution/domain, execution/app |
| execution/httpapi | REST 入口 | stdlib, kernel, execution/app |
| execution/sse | AG-UI 事件流入口 | stdlib, kernel, agui, execution/app, execution/domain |
| execution/job | Purge 处理函数 | stdlib, kernel, execution/app |
| execution/hook | AttemptEnd 处理函数 | stdlib, kernel, store, execution/app, execution/data（只用 Bind） |
| execution/worker | 工作项登记、purge 链、AttemptEndHook | stdlib, kernel, store, work/app, work/domain, execution/app, execution/job, execution/hook |

execution/app 和 execution/worker 直接调 work/app（work 在 L1）。host 只收集 execution/worker 导出的登记，交给 work。

```mermaid
flowchart TB
    subgraph entries["入口"]
        sse["execution/sse"]
        http["execution/httpapi"]
        job["execution/job"]
        hook["execution/hook"]
    end
    app["execution/app<br/>用例与端口"]
    domain["execution/domain<br/>规则"]
    data["execution/data<br/>Bind(tx)"]
    store["store<br/>InTx Logs Leases Hints"]
    work["work/app"]
    worker["execution/worker<br/>登记"]
    sse --> app
    http --> app
    job --> app
    hook --> app
    hook -.->|"只用 Bind"| data
    app --> domain
    data --> app
    data --> store
    app -.->|"Leases 端口"| store
    app -->|"VoidTx WakeTx"| work
    worker --> app
    worker --> work
```
