## 上下文 run

> 2026-12-10 对照：本节是重构期的冻结快照，之后 run 有五处变化没有写进正文，以右边指向的文档为准。①上下文由 epoch 与 delta 条目构建，快照是请求正文开头的一条 user 消息，见 [`docs/context-construction.md`](../context-construction.md) 和 `docs/decisions.md`“上下文快照是正文开头的一条 user 消息”。②同一批工具调用按调用顺序分段、写操作是串行屏障，`queueAsks` 已删除，见 `docs/decisions.md`“同轮工具调用按顺序写串行屏障调度”。③断流和长度截断时保留完整的工具调用前缀，见 [`docs/interrupted-output.md`](../interrupted-output.md) 和 `docs/decisions.md`“流中断与长度截断保留完整工具前缀”。④压缩是主动阈值加手动加被动兜底，见 06-decisions 的 D-c28-1。⑤Monitor 的定时拍和进程流经收件箱唤醒分支，见 [`docs/monitor.md`](../monitor.md)。

> QIN（11-08，D-qin-1、D-qin-3）：作答、在场、超时、启动重开离开计时、问题的查询和三条路由归 inbox（`inbox/app.Questions`、`inbox/httpapi`），超时工作项由 inbox/worker 登记（名字仍是 `run.question_timeout`）。run 的运行结束（`end_questions.go`）、send-now（`sendnow_tx.go`）、本轮写入（`loop/writes_results.go`、`loop/settlements.go`）调 inbox 的 `ConcludeIn`、`PendingIn`、`QuestionExec`、`QuestionOutcome`。作答不再往下调 environment 写挂载意图。下面用例表里的 `AnswerQuestion`、`QuestionTimeout`、`GetQuestion`、`ListQuestions` 和“作答”一段以这里为准。

> MP-28（11-08）：压缩只由超长报错触发，本节关于主动阈值、`CompactionPolicy`、`ShouldCompact`、`OnOverflow`、`SegmentRange`、段的 From/To 与提示词版本、`WrapModel` 里压缩的写法作废，以 06-decisions 的 D-c28-1 到 D-c28-6 为准。

> I（11-08，backlog MP-26、MP-27，决策 D-i-3、D-i-8）对 loop 的补充：模型在同一轮里重试或换渠道时，loop 的 teeModel 每次新尝试前撤回上一尝试已显示的半轮（`round_reset`，换到新节点），只提交完整的那一次；停在渠道上的失败在提交不完整的半轮、关闭本轮的流之后发 `run_stopped`，再由 RUN_ERROR 结束，文字相同。重试和换渠道以旧前端的 `run_retry`、`provider_fallback` 形状发出。run_stopped 的值随 run 的结束写进失败记录（`wire.Failure.Stop`）和活动条目的 run 记录，RUN_ERROR 用 loop 算出的同一段文字（D-ifu-2、D-ifu-4）；assistant 节点的 `Origin.Upstream` 记实际服务的上游模型名（D-ifu-3）。绑定模型时带上 admit key，attempt 结束时释放调用（Bound.Release）。运行结束不再清理模型的渠道固定，渠道链属于分支（D-i-4）。

run 这个上下文管的是：一次运行在分支上从开始到结束的全过程，以及运行里每一轮怎样驱动、怎样提交。它在依赖图的最上面，是编排层。

- “上下文”指一块有自己数据和规则的独立业务。
- “run”指助手的一次运行，比如回答一条用户消息。

它负责这些事：

- 准入：决定这次运行能不能开始。同一请求重发只算一次（幂等）。准入时把第一条消息直接写进分支历史，顺带继承焦点，也处理委派出的子运行。
- 驱动一轮和本轮写入：原来的 agentloop 并进来了（M59 第 4 步，D-r4-17），规则在 `run/domain/loop`，驱动和本轮写入在 `run/app/loop`，见第 4 节。
- 续跑、send-now（用户在助手回答时插话）、唤醒（有新输入或上一次运行结束后，开出新运行）、接管（原来的执行没了，另一个 attempt 接着跑）、作答、结束、删分支。
- “运行结束”登记点：run 声明它，运行结束的事务里调它，让上层（目前只有 memory）在同一个事务里做自己的事（D-r1-5）。

它不负责这些事：编码流、做列表投影（给列表读用的数据）、提供停止入口（停止统一走 execution 的取消，D-r4-2）、存运行的状态。

运行的状态不在 run 里（D-r4-1）。一次运行在库里只有两样东西：执行树（业务状态，归 execution）和工作项（调度状态，归 work），两者不互相复制。运行就是根执行，RunID 就是根 ExecID（D-r4-10）；运行独有的东西（准入幂等键、配置快照、前台窗口）放在根执行的附表 `execution_runs`，也归 execution。run 只有规则，没有自己的表。

依赖图里没有环。原因是下游上下文都不声明需要 run 满足的端口；上层只经 run 声明的“运行结束”登记点接进来。

- 端口：一个上下文写给别人实现的接口。
- 登记点：下层声明的一个有类型的回调位置，上层把自己的函数登记进去，下层在自己的事务里调用。

run 不发布事实，也没有别人尾随它（M59）。连带变化都在 run 自己的事务里做完：列表交给 activity，唤醒直接入队，记忆经登记点。

> 实现状态（11-07）：本节按 M59 第 4 步（arch-round2 3.3，加 D-r3-16 的 B 组）写成，代码按 D-r4-24 的九项依序落地：r4-stop、r4-loop、r4-usecases、r4-tree、r4-end、r4-wait、r4-ask、r4-input。落地之前，代码里还有 Run、Delegation 两个聚合和 `run/data/sqlstore`、`run/commit`、`agentloop/*`；第 3.1 表的“状态”一列写着每一块由哪一项搬。每项交付时每轮语句数不高于 R3b 结束时的值（D-r4-20）；r4-tree 超出 3 小时就先落身份和附表，委派边和停靠原因在同一项里续做（D-r4-21）。

### 1. 领域

`run/domain` 只有纯规则，没有聚合（D-r4-1）。

#### 1.1 一次运行在执行树上的样子

- 根执行：kind 为 `run`、没有 parent 的执行行。它的状态（live、stopping、ended、delivered）、结局、结果槽、谱系都是 execution 的（03-context-10-execution）。
- 委派：kind 也是 `run`，有 parent。子运行的根执行 id 就是委派调用的 `Deferred.Exec`，由（父运行、调用位置）派生，所以主键本身保证一个调用只有一个子运行（D-r4-1）。前台还是后台就是这个执行行的 delivery，结果就是它的结果槽。
- 工具调用、后台命令：kind 为 tool、command 的子执行，和今天一样。
- 提问和审批：kind 为 question 的子执行，父是运行的根执行，前台，没有工作项、没有流（D-r4-6）。它的结论（作答、超时、被顶替、运行结束时中断）写进它的结果槽，只交付一次。
- 运行附表 `execution_runs`：id 等于根执行 id；owner、admit_key、request_hash、run_kind、mode、配置快照（body、hash、schema）、fg_window_ms、root_branch、woken_for、admitted_at。由 execution 存，run/app 经 execution/app 的 `AdmitRun`、`RunByKey`、`ActiveRun`、`LastRun`、`ListActiveRuns` 读写。

不变式（任何时候都必须成立的规则）：

- 写者槽：每个分支同时最多有一个 live 或 stopping 的运行。领域里用 `CheckSlot` 检查；库里由 `execution_executions(branch) WHERE kind='run' AND state IN ('live','stopping')` 上的部分唯一索引原子地保证。PG 和 SQLite 都支持这种索引，不另建 WriterSlot 行。
- `AdmitKey` 在同一个 owner 内唯一：同一个 key、相同的 `RequestHash` 返回原来的运行；不同的 `RequestHash` 拒绝。`RequestHash` 只算客户端输入（Kind、Target、消息、Agent 选择），不算配置快照。
- 配置快照和谱系（Root、Parent、RootBranch）在准入时定下，之后不能改。
- 结局只写一次，只由 `execution/app.EndTree` 写（D-r4-3）。
- 取消只在执行行上（stopping）。attempt 开始时读一次根执行行；读到 stopping 就以 stopped 结束，不停靠（D-r4-2）。
- 写分支时的围栏是 `kernel.WriterKey(branch)` 的钥匙，由 attempt 持有，开事务时用 `store.Fenced` 声明（D-r3-4）。接管不改变任何业务状态。
- 停靠不是业务状态：只有 work 的 Parked 加 WaitGen（D-r4-4）。

停止不经 run（D-r4-2）：execution 的取消把执行行标成 stopping；没启动过的工作项作废，其余叫醒；在跑的由持有进程的 `StopWatch` 取消 attempt 的 ctx。attempt 读到 stopping，由 `Finish` 裁定 stopped，再经运行结束的事务调 `EndTree`。

子运行继承什么，由委派用例一次算好写进准入计划：默认从树根分叉，`fork=true` 时从父分支最后一个闭合点分叉；没选 agent 时用父运行的配置快照；环境不继承。子运行结束时，结果正文在结束事务里写进子执行的结果槽一次，前台和后台都从结果槽取。

#### 1.2 值对象

准入相关：

- `AdmitRequest`：Owner、Target、AdmitKey、RequestHash、Kind、Mode、ConfigSnapshot、Lineage。这是准入的唯一输入。
- `AdmitTarget`：`ExistingBranch(BranchID) | Fork(fromNode NodeID) | NewTree`。
- `AdmitKey`：客户端生成的幂等键，在 owner 内唯一。`RequestHash` 是客户端输入的哈希。
- `RunKind`：`user | continue | wake | delegated`。`Mode`：`chat | agent`，从快照中取出。
- `ConfigSnapshot`：不透明的字节，加内容哈希和 schema 版本，另外带 run 自己要读的 Mode 和 FgWindow。
- `Lineage`：Root RunID、Parent *RunID、RootBranch。

计划值（领域服务算出“下一步做什么”，用例照着执行）：

- `AttemptPlan`：Done（根执行已结束）、EndStopped（stopping）、Drive。
- `FinishPlan`：End(Outcome)、Wait(Next)、Retry。Outcome 用 execution 的结局，失败文案放在 run/app。
- `SendDecision`：Admit、Enqueue。
- `WakeDecision`：Admit、None（分支忙时输入留在收件箱，由当前运行在回合边界认领）。

#### 1.3 领域服务

只靠值就能做出的判断，都放在领域里。用例只负责读数据和提交。

- `CheckSlot(active, branch)`：分支已删除返回 ErrBranchDeleted；已有活跃运行返回 ErrSlotBusy。
- `MatchAdmitKey(existing, req)`：existing 为空返回 nil；哈希相同返回原运行；不同返回 ErrIdempotencyConflict。
- `DecideSend(active, branch)`：分支空闲返回 Admit，有活跃运行返回 Enqueue。
- `CanContinue(last, active)`：没有活跃运行，并且上一次运行以 stopped、failed 或 budget_exhausted 结束。
- `PlanAttempt(root)`：根执行已结束返回 Done（也覆盖运行结束事务已提交、`work.End` 还没提交时崩溃）；stopping 返回 EndStopped；否则 Drive。没有停靠分支：要不要接着跑，只由 loop 的 `NextStep` 判（D-r4-4）。
- `Finish(o, stopping)`：yielded 返回 Retry；stopping 为真时其余结局一律 End(stopped)；loop 返回等待时给 Wait，带等待中前台子执行最早的截止（子执行 `started_at` 加 FgWindow，D-r4-19）；其余映射到同名结局。
- `DecideWake(active, pendingWake)`：分支空闲且有待唤醒条目返回 Admit(kind=wake)，否则 None。
- `ChildLineage(parent)`：由父运行推出子运行的谱系。

#### 1.4 错误

`ErrSlotBusy`、`ErrBranchDeleted`、`ErrIdempotencyConflict`、`ErrRunFinished`、`ErrNotContinuable`、`ErrAlreadySettled`（重复作答，D-r4-6）。原来的 `ErrInvalidTransition`、`ErrOutcomeMismatch`、`ErrDelegationRequired`、`ErrDelegationMismatch`、`ErrDelegationSettled`、`ErrParentNotRunning` 随 Run、Delegation 聚合删掉。

### 2. 用例

用例是一个完整操作。类型说明它从哪里触发：command 是命令，job 是后台工作项，callback 是登记点回调，query 是查询。

| 用例 | 类型 | 输入 | 输出 | 用到的下层 |
|---|---|---|---|---|
| Send | command | P、Branch、AdmitKey、Message、Agent? | AdmitOutput{Run, Branch, Queued, Replayed} | execution（附表读、AdmitRun）、conversation、agent、environment、inbox、work |
| AdmitRun | command | P、Target(Fork 或 NewTree)、AdmitKey、Message、Agent? | AdmitOutput | 同上 |
| ContinueRun | command | P、Branch、AdmitKey | AdmitOutput | 同上 |
| SendNow | command | P、Branch、AdmitKey、Message | AdmitOutput（分支空闲时等同于 Send） | execution、inbox、work |
| RunAttempt | job（run.attempt） | Attempt{Exec, Lease, WaitGen} | Done、Wait(gen, Next)、Retry 或 Lost | execution、`run/app/loop`、conversation、work |
| AnswerQuestion | command（原 inbox 的作答，D-r4-6） | P、Question、Answer | 无，重复作答返回 ErrAlreadySettled | inbox/domain、execution、environment、work |
| QuestionTimeout | job（run.question_timeout，D-r4-12） | Question | 无 | inbox、execution、work |
| FailAbandonedRun | job（重试预算用尽） | GiveUp{Run, Lease} | 无 | execution、conversation |
| Awaits.Run | job（tools.await，D-rt1-2） | AwaitPayload、Lease、yield | 无；nil 表示调用的结局、提醒、交付认领已在同一 Tx 里落地 | tools（续等调用）、execution、conversation、inbox、work |
| WakeJobsFor | 纯映射 | 输入进收件箱、运行结束 | []WakeJob | 无 |
| WakeOnFacts | job（run.wake） | WakeJob、ItemID | 无 | execution、inbox、conversation、agent |
| DeleteBranch | command | P、Branch | 无 | conversation、execution、inbox |
| StopByKey | command | P、AdmitKey | 无 | execution、inbox |
| GetRun、ListActiveRuns | query | P、RunID 或 TreeID? | RunView{Status, Outcome, Kind, Mode, Lineage} | execution |
| GetQuestion、ListQuestions | query（原 inbox 的问题视图，D-r4-6） | P、Question 或 Run | 问题行加结果槽 | inbox、execution |

`RunView.Status` 从根执行行推：live → running，stopping → stopping，ended、delivered → ended。停靠是调度状态，不进这个字段；兼容层要 parked 时按工作项状态拼（D-r4-11）。

删掉的用例：BackgroundDueDelegation 和 run.fg_deadline（截止从执行行算，D-r4-19）；OnQuestionSettled 和 WakeParkedOnSettle（作答直接唤醒父，D-r4-6）。

主要流程：

Send（发消息）：

1. 先按 (owner, key) 查附表，是重发就重放原来的结果。
2. 读分支和它的活跃运行。分支空闲：Resolve 配置、铸 id、准入（第 3 节）。分支忙：消息写进收件箱，由当前运行在下一个回合边界认领（D-r4-5）。
3. 提交时遇到 ErrSlotBusy（被并发的准入抢先），重试一次，这一次走排队。

RunAttempt（跑一次 attempt）：

1. 读根执行行（一次，D-r4-2），执行 `PlanAttempt`。Done 直接返回。
2. 已过截止的前台子执行，在本 attempt 的第一个事务里调 `backgroundForeground` 转后台，给模型的结果用旧系统的自动转后台回执（D-r4-19）。
3. Drive：直接调 `loop.Driver.Drive`，读 `loop.AttemptOutcome`，执行 `Finish`。
4. End：走运行结束的事务。
5. Wait：本次要准入的子运行，全部在一个 `Fenced(WriterKey 钥匙)` 事务里准入（D-r4-4），返回 Wait(waitGen, Next)；Next 是等待中前台子执行最早的截止。
6. 任何一步出现 ErrLeaseLost，返回 Lost。

唤醒（D-r1-8）：

- 入队的地方就是 run 自己的事务，去重键 `wake:branch:<BranchID>`：把输入放进收件箱的事务（排队、send-now、后台完成的 TaskNotice、运行结束时写进父分支的通知），以及运行结束的事务。每次入队都无条件 `work.Wake`。
- 作答和超时不经 run.wake：它们在自己的事务里直接唤醒父的工作项（D-r4-6）。
- 准入放在事务外，由 job 处理器完成：准入自己开事务，不能嵌套进写者事务。wake 准入把最早的待处理 Turn 在准入事务里移进历史（D-r4-5）。

### 3. 事务

跨上下文的原子写由 run/app 自己做（D-r3-1）：用例持有 `store.DB`，`InTx` 开事务（attempt 路径用 `Fenced` 声明 WriterKey 钥匙，D-r3-4），往下调 execution、conversation、inbox、environment、model、work 收句柄的写入函数，最后把列表变化交给 activity（D-r3-14）。原来 run/app 声明、host 实现的 AdmissionTx、ReleaseTx、RunEndTx 和 Waker 端口删掉（D-r4-24）；AdmissionPlan、RunEndPlan 这些 Plan 类型留作 run/app 内部函数的输入。哪些写放进同一个事务，按 D-r3-6 判断。

**加锁顺序**（D-r4-7、D-r4-8）。凡是动到执行树的事务（准入、本轮写入、记录结果、作答、停靠、转后台、运行结束、删分支）都守这一个顺序：

1. 开事务时 `Fenced` 声明的钥匙行 FOR SHARE（store 做，按键排序）。
2. 根执行行 FOR UPDATE，按 id 排序：`execution/app.LockRoots(tx, ids...)`，SQLite 上是空操作。“根”是谱系根（`Lineage.Root`）的执行行。能并进已有的第一条读就并，不加语句。
3. 其余行：执行行、工作项、inbox、conversation。
4. activity 的树版本行最后。

事务里新 `Acquire` 一把钥匙，只允许在第 2 步之后，而且只对没启动过的工作项（`VoidTx`）、准入写第一条消息或新建的分支。新建的根运行没有行可锁：准入只锁父（委派）或什么都不锁（新根）。死锁和序列化失败由 `InTx` 整事务重做（D-r2）。

**准入**（覆盖 Send、AdmitRun、ContinueRun、wake 准入和委派）：

- 委派时事务以 `Fenced(父钥匙)` 打开，先锁父的根。一次停靠的所有子运行在同一个事务里准入。
- 有消息时，在 `Acquire(WriterKey(branch))` 下把消息写成分支历史节点，同事务 `Release`（D-r4-5、D-r4-13）。钥匙被占（上一次运行刚结束、还没 `work.End`），或 QueueIfBusy 为真且读到了活跃运行：只把消息按 (branch, key) 幂等写进收件箱，入队这条分支的 run.wake，返回 Queued。
- 否则依次：conversation 建树或 fork；`environment.InheritFocus`；execution 的 `AdmitRun`（根执行行、附表、写者槽索引）；`work.Enqueue(WorkItemID, run.attempt, WriterKey(branch))`；最后把 BranchForked（新建或 fork 时）和 RunStarted 交给 activity。
- 错误为 ErrLeaseLost、ErrSlotBusy 或 ErrAdmitKeyTaken，出错整体回滚。
- **第一个 attempt 在本进程跑**（D-r4b-1，M67，恢复成旧行为：旧系统 `internal/service/chat.go` 的 startRun）：Send、AdmitRun、ContinueRun 和 run.wake 准入出新运行时，在准入事务里写完输入后调 `work/app.ClaimLocal.In(tx, run.attempt, WriterKey(branch))`，认领和运行一起提交，提交后在进程的运行 ctx（不是请求的 ctx）上跑（D-ci-2）。`ErrNoLocalSlot`（没空槽、正在 drain）或 `ErrLeaseHeld`（被停的上一个 run 还没交出写者钥匙）就不管，条目留在 Scheduled，由任意实例的 ClaimLoop 认领；别的错误让准入失败。委派的子运行、停靠后的续跑和接管不调它，照旧由 ClaimLoop 认领。返回 Queued 或重放时没有新运行，不调。

**send-now**（一个事务）：先锁根；消息按 key 幂等写进收件箱，入队 run.wake；`backgroundForeground(tx, parent)` 把所有前台子执行转后台（D-r4-15）；父的问题子执行以 superseded 为原因 `EndTree`（D-r4-6）；有子执行离开前台或问题被顶替，就唤醒父的工作项。截止转后台调同一个 `backgroundForeground`，由持租约的 attempt 调（D-r4-19）。转后台和停靠都不数后台名额：新系统没有上限、也没有配置项，恢复与否由负责人定（D-r4-18）。

**运行结束**（一个事务，以 `Fenced(Lease)` 打开）：

1. 锁根，读根执行行。结局不是 stopped 而根已是 stopping：改为 stopped（D-r4-2）。
2. 关闭悬空调用：给没有结果的工具调用追加 interrupted 结果节点。
3. `EndTree(根执行, 结局, 结果)`：写结局和结果槽，同一事务里沿前台边收掉整棵子树，问题子执行在这里就地中断（D-r4-3）。写 Failure 或终局事件。
4. `model/app.ReleaseRunPinsIn`。
5. 子运行：前台模式唤醒父的工作项；后台模式交给 `deliverBackground`（见下面的后台交付），报告是子运行最后一个节点的回答。交付父结果时先锁根，再写子、再唤醒父（D-r4-7）。
6. 给这条分支入队 run.wake；调“运行结束”登记点；最后把 RunEnded 交给 activity。

这个事务不写工作项终态，也不释放 WriterKey，这两件事由 `work.End` 负责（D-runapp-34）。

**后台工具结束**（`tools.await` 作业，D-rt1-2）：tools 的 `AwaitBackground.Await` 续等调用，交回 `Completion{正文, 结局}`；ok 为 false（执行已结束）就什么都不做。之后 run 在自己的事务里提交，作为 `CutTx` 以 `Fenced(工作项的租约)` 打开（它切调用的流：输给本进程落盘的流 CAS 等落盘完再跑），ctx 和作业的 ctx 脱钩，限时 `commitGrace`（10s）：用户停止时作业的 ctx 早已取消，被杀调用的结果才到，租约照样挡得住过期的提交。事务里：执行已结束就什么都不写（崩溃后重做）；结局是 `awaitOutcome`：结果到达前已记下停止的，以停止为准；`EndTree(调用, 结局, 结果正文)`；然后 `deliverBackground`，正文为空时提醒写 `(no output)`。这个事务不结束 tools.await 工作项，也不释放租约，由 `work.End` 负责。

**后台交付**（`deliverBackground`，后台调用和后台委派共用这一条规则）：分支已删就只 `ClaimDelivery(ToInbox)`，不发提醒，已删的分支上没有人要通知，报告也不读；模型用 TaskStop 停掉、结局已在 TaskStop 的结果里给了模型的（`StopShows`，D-rt1-3），同样只领交付、不发提醒；否则经 `queueInput` 在分支 inbox 排一条 TaskNotice（`IdempotencyKey=ExecID`，来源和状态是 tools 的 `TaskNotice`），只有新插入时才入队这条分支的 run.wake，再 `ClaimDelivery(ToInbox)`。每次都推进任务列表版本（`TaskChanged`）。它只依赖执行已结束、还没认领，所以 Abandon 先结束执行、之后的结束钩子再交付也成立：工作项被放弃（持有者失联或最终失败）时，work 先跑 Abandon，再跑 run/worker 登记的 tools.await Terminal 钩子 `AwaitGivenUpTerminal`，它调 `Awaits.GivenUpIn` 在同一个事务里交付，提醒正文是结果文本，没有就是结局原因（D-mp34-3）。

**作答**（`AnswerQuestion`，一个事务）：锁根；`inboxdomain.ValidateAnswer`；`EndTree(问题执行, answered, 答案)`，已结束返回 ErrAlreadySettled；审批时往下调 environment/app 写挂载意图（D-r4-22）；唤醒父的工作项。超时（`run.question_timeout`）走同一个形状，结局 timed_out。问题执行没有钥匙，结束靠根锁下的 version CAS（D-r4-9）。

**删分支**：读出要停的根，按序锁住，再锁分支行；锁完重读一次活跃运行，变多了就整事务重来（`deleteTries`）。对每个根以 deleted 为原因停止，子树由 `EndTree` 收；持有者经 `StopWatch` 停下；之后对该分支的追加由 `ErrBranchDeleted` 拒绝（D-r4-2）。

**“运行结束”登记点**（D-r1-5）：

```go
// RunEnded 是登记点收到的值，只带上层用得上的身份。
type RunEnded struct {
    Run kernel.RunID; Owner kernel.Owner; Branch kernel.BranchID; Tree kernel.TreeID
    Outcome execdomain.Outcome
}

// OnRunEnded 由上层实现、经 host 收集登记，在运行结束的事务里按登记顺序调用。
// 只能写本上下文自己的表，或入队一个带去重键的工作项；不开事务，不做 I/O。
// 返回错误时整个运行结束事务回滚。
type OnRunEnded func(ctx context.Context, tx store.Tx, e RunEnded) error
```

目前只有 memory 登记：入队 `memory.extract`，去重键是 run id。回调守 D-int-40 的限制。

读的依赖（D-r3-8，直接调下层的服务，不再声明端口）：配置由 agent/app 的 Resolve 给；分支状态、叶、悬空调用由 conversation/app 给；待唤醒条目由 inbox/app 给；运行附表由 execution/app 给。`StopByKey` 用到的 `ExecStopper`、`QueuedTurns` 留作窄接口，由下层服务直接满足（D-r3-8 允许）。

#### 3.1 从 host/txcompose 搬来的用例（M59 第 3 步，D-r3-7；第 4 步改了 B 组的去向）

规则：一个跨上下文的写，放进参与方里层号最高的那个上下文的 app，由它开事务、往下调。几方都用的辅助函数，放进比它用到的所有类型都高的最低一层（D-r3-15）。下表是 txcompose 逐文件的去向，测试随代码搬到新主人的测试里，断言不变；靠假端口的测试改写到真 store（SQLite 和 PG，经 storetest）。“轮次”一列：A 是 R3b，已搬完；B 是 R4（D-r3-16），去向按 D-r4-17、D-r4-24 改成 run 下面的包，“状态”一列写由 R4 的哪一项搬。

| 原文件 | 去向 | 轮次 | 状态 | 说明 |
|---|---|---|---|---|
| `admission.go`、`fork.go`、`queue.go` | run/app（`admit*.go`） | B | r4-usecases | 准入、fork 的落点、排队并入队 run.wake。准入写第一条消息由 r4-input 改（D-r4-5） |
| `txcompose.go` 的 `content`、`turnMessage`、`imageFile` | run/app/loop | B | r4-loop | 准入、send-now 和本轮写入共用的消息编码。现在在 `run/commit/commit.go` |
| `release.go` | run/app（`sendnow.go`） | B | r4-usecases | send-now。`ReleaseTx` 删掉；截止转后台由 r4-wait 并进 `backgroundForeground`（D-r4-15、D-r4-19） |
| `runend.go`、`runendq.go` | run/app（`end.go`） | B | r4-usecases | 运行结束。`AbandonRunQuestionsIn` 由 r4-ask 删掉，问题子执行在 `EndTree` 里收（D-r4-6） |
| `notice.go` 的 `childReport`、`answerText` | run/app（`end.go`） | B | r4-usecases | 委派结束时给父分支的报告 |
| `notice.go` 的 `taskNotice`、`orNoOutput` | tools/app | A | 已搬 | 后台任务的提醒正文 |
| `deletebranch.go` | run/app | A | 已搬 | r4-usecases 只把它对 run/commit 的引用改掉；r4-end 改成对每个根调停止（D-r4-3） |
| `committer.go`、`adopt.go`、`results.go`、`commit.go` 的其余部分 | run/app/loop | B | r4-loop | 本轮写入：`OpenStream`、`ClaimInputs`、`CommitRound`、`AdoptExecs`、`RecordResults`、`FlushStream`，自己 `InTx(..., store.Fenced(WriterKey 钥匙))`。`Committer`、`RoundOpener` 删掉；`CallID` 进 run/domain/loop（D-r4-17） |
| `toolawait.go` | run/app（`await.go`） | A | 已搬，rt1 改归 run | 后台工具结束；tools 只续等调用（D-rt1-2） |
| `toolexecs.go` | execution/app | A | 已搬 | 工具执行流的 Emitter、Watch、OpenAttempt |
| `inboxevents.go` | inbox/app | A | 已搬 | inbox 条目在流里的编码 |
| `listing.go` | activity/app | A | 已搬 | 一个事务的列表收集（D-r3-14） |
| `listing_translate.go`、`listing_translate_run.go` | 拆给写者 | A | 已搬 | 委派 fork 的 Spawn 由 run 补 |
| `listing_atomic.go` | 删掉 | A | 已删 | |
| `settled.go` | inbox/app | A | 已搬，r4-ask 删 | “问题已结算”登记点；作答归 run 后删掉（D-r4-6、D-r4-22） |
| `hooks.go` | execution/worker、usage/worker | A | 已搬 | 各自导出 AttemptEndHook |
| `purge.go` | execution/worker | A | 已搬 | purge 按 kind 分开候选（D-r4-11） |
| `work.go` | 删掉 | A | 已删 | `KindCascade` 在 execution/worker，r4-end 删掉（D-r4-3） |
| host/wire 的 `adapt_driver.go` | 删掉 | B | r4-loop | run/app 直接调 `loop.Driver.Drive`；`DriveInput`、`DriveResult`、`DriveKind`、`DriveOutcome`、`driveResult` 删掉，`park()` 的映射暂放 run/app，r4-tree 删 |
| host/wire 的 `localstop.go`、`compat_sessions.go` 的 halt | 删掉 | — | r4-stop | 进程级 `StopWatch` 代替（D-r4-16） |

这几个用例原来在组合根里，所以没有自己的 domain 测试；搬过来后，各自的规则按“领域放 domain、编排放 app”拆开，测试跟着规则走。

### 4. loop：驱动一轮（原 agentloop，D-r4-17）

loop 负责把一次 attempt 跑完。它从已经提交的历史里“折叠”出当前状态，在 eino ADK 的 `ChatModelAgent` 上跑模型调用和工具调用，在带 fence 的事务里写下四类事实：输入认领、round 提交、工具结果、压缩段。它没有自己的表，也不用 eino 检查点；任何进程接管同一分支，从同一段历史折叠出的状态都一样。运行是停下来等还是结束，只由 run/app 判：loop 只把 `AttemptOutcome` 交回去。

规则和驱动原样从 agentloop 搬来，只改了这几处：结算从子执行的结果槽读（D-r4-6）；停止从根执行行和 `execution/domain.ErrStopped` 来（D-r4-2）；`Committer` 端口换成本包自己的本轮写入（D-r4-17）；认领只在回合边界（D-r4-5）。

#### 4.1 规则（run/domain/loop）

##### 4.1.1 视图与聚合

**AttemptView（视图）**

AttemptView 是本次 attempt 眼中的当前状态。它由两样东西折叠得到：分支日志里已经提交的事实，和 `DriveInput` 交来的冻结配置 `RunConfig`。冻结的意思是准入时定下来，运行中不再变。

必须一直成立的规则：

- 只读已提交的事实，不读内存里的残留。所以不管哪个进程接管，得到的结果都一样。
- `CommittedRounds(runID)` 只数本 run 已提交的 round；默认不设固定轮数上限（`MaxRounds = 0`），仅在调用方显式指定 `MaxRounds > 0` 时计算剩余轮数 `RemainingRounds` 封顶。
- `OpenCalls` 是已提交 round 里还没拿到结果的调用，用 `CallKey` 标识。同一个 `CallKey` 最多只有一条结果。
- `Settled(key)` 判断调用是否已结算，只认已经存下来的结算。结算指停靠中的调用等到了外部给的结论。它有两个来源：
  - execution：`ReadResult` 给出的子执行结果槽，包括问题和审批子执行的结论（作答、超时、被顶替、中断，D-r4-6）、委派子执行结果和后台结果；
  - inbox：只给“已提问”，即问题行存在。

  AttemptView 自己不产生结算。
- 停靠调用有没有拿到 Deferred（工具给出的“结果稍后再给”的凭据），不算分支事实。这只由本 attempt 的 `StepInput.Dispatched` 告诉它。新 attempt 一律当作还没派发。重新派发拿到的是同一个 Deferred。
- 不包含 run 的状态（等待中、结局）。

命令：

- `Fold(snapshot RunConfig, entries []wire.Entry) AttemptView`：把 msg/wire 里带版本号的条目折叠成视图。upcaster 负责把旧版本条目升级成新格式，由 msg/wire 提供。遇到某个版本没有 upcaster，报 `ErrUnknownEventVersion`。
- `NextStep(v AttemptView, in StepInput) Step`：决定下一步做什么，返回 Cancel、Resume、Dispatch、Park、Claim、Compact、Call、Finish 之一。
  - 返回 Park 要同时满足两条：剩下没结算的调用全是停靠类（question、delegation，或等审批答复的普通调用）；而且它们都在 `in.Dispatched` 里。
  - Park 和 Finish 只产出 `AttemptOutcome`，不写事实。

状态机如下。Boundary 是两次模型调用之间的那个检查点。

```mermaid
stateDiagram-v2
  [*] --> Folded
  Folded --> Reconcile
  Reconcile --> Boundary
  Boundary --> Resume: "有已结算调用"
  Resume --> Boundary
  Boundary --> Dispatching: "有未派发调用"
  Dispatching --> Boundary
  Boundary --> Parked: "剩余都是已派发停靠类"
  Boundary --> Claiming: "OpenCalls 为空"
  Claiming --> BudgetCheck
  BudgetCheck --> BudgetExhausted: "有界运行耗尽"
  BudgetCheck --> Planning
  Planning --> Compacting: "ShouldCompact"
  Compacting --> Planning
  Planning --> Calling
  Calling --> Committing
  Committing --> Boundary: "有完整工具调用"
  Committing --> Length: "stop=length 且无完整调用"
  Committing --> Done: "end_turn 且无新输入"
  Calling --> Failed: "不可恢复失败"
  Boundary --> Cancelling: "StopRequested"
  Cancelling --> Cancelled
  Parked --> [*]
  Done --> [*]
  Length --> [*]
  BudgetExhausted --> [*]
  Failed --> [*]
  Cancelled --> [*]
```

`StopRequested`（要求停止）在任何状态都可能触发，包括 Folded。图里只画了从 Boundary 出发的那一条。它为真有两种情况：

- attempt 开始时，run/app 读到根执行行已是 stopping（D-r4-2）；
- ctx 被取消，cause 为 `execution/domain.ErrStopped`（持有进程的 `StopWatch` 取消它，D-r4-16）。

所有终态都作为 `AttemptOutcome` 交给 run/app。

**Round（聚合）**

一次模型调用对应一个 Round。状态从 `Open` 变成 `Sealed` 或 `SealedPartial`，即 `Open → Sealed | SealedPartial`。封口（Seal）就是这一轮的内容定稿。

必须一直成立的规则：

- 流式分片的拼接由 eino 完成。拼完之后，app 在 `AfterModelRewriteState` 里把最终的 `schema.Message` 转成 `RoundShape`，交给 domain。
- Round 封口后就不能再改，只能整个经 `CommitRound` 提交。
- 封口时按 `CallShape.Ordinal`（调用在本轮里的序号）给每个调用生成 `CallKey{Node, Ordinal}`。这样从构造上就保证唯一。上游给的 id 只作为 WireID 留着。
- `NormalizeCallIDs` 规整调用 id：WireID 为空，或者和同一 round 里别的调用重复，就一律换成由 CallKey 算出的固定 id。同一个 CallKey 总是得到同一个 id。
- 回合屏障：没封口的 Round 里的工具调用不会执行。只有经 `CommitRound` 提交过的 CallKey 才能进 `toolrt.Exec`。
- 模型因长度上限停下（stop=length）时，丢掉不完整（`Complete=false`，没有工具名）的调用，只留文本和完整的调用。其他停止原因下遇到不完整调用，报 `ErrIncompleteToolCall`。参数原样提交，解析不了的参数由工具判成错误结果，run 继续（同旧系统）。
- 封口时必须带上三样：StopReason、上游报告的 prompt token 数、本次请求的 PlanBasis。
- Round 不产生 RoundReset（通知读流的人“这一轮没提交的输出作废”）。流中途失败不切换渠道。没提交的 round 只在新 gen 接管时作废。gen 是租约的代次，每次接管都换一代。

命令：

- `Open(node kernel.NodeID) Round`：node 由 app 生成。
- `NormalizeCallIDs(shape RoundShape) []string`
- `Seal(shape RoundShape, usage TokenUsage) (RoundFacts, error)`：产出 `RoundCommitted` 事件的内容。其中的 `Kept []int` 给 app 裁剪消息用。对已经封口的 Round 再调一次，报 `ErrRoundSealed`。
- `SealPartial() RoundFacts`：取消时用。只留已经收到的文本，丢掉全部工具调用，StopReason 记为 cancelled。

**ContextPlan（视图）**

ContextPlan 说明这次发给模型的消息由哪几部分组成。

必须一直成立的规则：

- 只包含已提交的节点，以及 RunConfig 里的系统指令。模型看到的东西都有记录（C066）。
- 历史格式必须完整：每个调用都要有结果，否则报 `ErrMalformedHistory`。
- 压缩段是一段历史的摘要。它只遮住自己覆盖的那段连续区间，不改写节点。只启用 prompt-version 和 RunConfig 一致的段。
- 段的两头都落在 round 边界上。
- `Basis` 是“上游 token 数对应的是哪段前缀”的标记。它由两部分组成：启用段的 id（没有段时为 none），和最后一个可见节点的 id。

命令：

- `Build(v AttemptView, segs []SegmentCandidate) (ContextPlan, error)`
- `Estimate(p ContextPlan, last TokenUsage) (Tokens, bool)`：估算当前 token 数。只有 `last.Basis` 引用的段和 p 启用的段一致时，才返回“上次上报值加上之后新增节点的估算”和 true。

**InternalLoop（聚合）**

InternalLoop 是内部 run 用的循环，全在内存里跑。状态为 `Calling → (Dispatching → Calling)* → Done | Failed | BudgetExhausted`。

必须一直成立的规则：

- 有 `spec.ID`，但没有分支。不写会话历史，也不写执行流。round 只在内存里。
- 所在 work 项的 Lease（租约）只用来记用量算在谁头上。
- 两种模式：
  - direct：不带工具，只调一次模型（`MaxIterations=1`）。
  - toolloop：和普通 run 共用回合屏障和预算规则。
- 调用的 `Exec` 和 `StartKey` 由 `DeriveExecID("work:"+ItemID+"/"+Gen, Pos)` 算出来，不建 execution 记录。
- 工具集里不能有停靠类工具，`toolrt.Exec` 也不许返回 Deferred。所以调用不用去重。
- 被接管时不接着跑，由 work 从头重试。gen 变了，算出来的键也跟着变。

命令：

- `Start`：工具里有停靠类时报 `ErrParkingToolInInternalRun`。
- `Absorb(RoundFacts)`
- `RecordResult(key, DispatchOutcome)`：带 Deferred 时报 `ErrDeferredInInternalRun`。
- `Output()`：没以 end_turn 结束时报 `ErrNotFinished`。

##### 4.1.2 值对象

值对象是只有值、没有身份的小数据结构。字段较长的几项在表下补充说明。

| 名称 | 结构与含义 |
|---|---|
| AttemptRef | `{RunID, Lease kernel.LeaseRef}`，本次 attempt 的身份，由 `OpenStream` 返回 |
| RoundIndex | 本 run 内的 round 序号，从 0 开始，只数已提交的 |
| RoundShape / CallShape | `{Calls, Stop}` / `{Ordinal, WireID, Name, Complete}`。domain 只看这个投影，不看 eino 类型 |
| StopReason | end_turn、tool_use、length、cancelled、budget_exhausted、context_overflow、failed |
| CallKey | `= tool.Pos{Node, Ordinal}`，调用的稳定身份 |
| WireID | 规整后的线格式 id，随 RoundCommitted 存下来 |
| ToolTraits | `{Idempotent, Defers(none\|question\|delegation)}`，由 `tool.Traits` 投影 |
| DispatchOutcome | `{IsError, Spill *tool.SpillRef, Deferred *tool.Deferred}`。结果正文留在 app 层 |
| ToolOutcome | result、yielded、interrupted、cancelled、answered、timed_out、denied |
| Settlement | `{Key, Kind(answer\|timeout\|cancelled\|asked\|delegation\|background), Intent(question\|approval), Payload}` |
| StepInput | `{PendingInputs, Dispatched set[CallKey], StopRequested}`，本 attempt 的非事实输入 |
| InputItem / ClaimPlan | 待认领条目 `{ID, Kind(message\|task_notice\|contribution), Seq}` / 按 Seq 排好的认领集合 |
| PlanBasis / TokenUsage | 前缀指纹 `{Segment, LastNode}` / `{Prompt, Completion, Basis}` |
| CompactionPolicy | `{Window, Threshold}`，准入时冻结 |
| SegmentCandidate | `{ID, From, To, Version, Summary}`，由 conversation 提供 |
| FailureAnchor / FailureKind | 失败挂在哪个节点上 / 失败种类 |
| AttemptOutcome | `{Kind(done\|parked\|cancelled\|failed\|budget_exhausted\|length), Stop, Failure, Anchor, Waiting, Delegations, HeadSeq}` |
| InternalRunSpec | `{ID, Mode(direct\|toolloop), Model, Instructions, Tools, Budget}` |

补充说明：

- AttemptRef：其中 `Lease.Key = WriterKey(branch)`，也就是这个分支的写者槽（每个分支同一时刻只许一个写者）。`(Key, Gen)` 全局唯一。
- CallKey：跨 gen、跨 run 都不变。结果、结算、停靠都靠它判断是不是同一个调用（幂等键）。执行编号也由它算出：`Call.Exec = DeriveExecID(run, CallKey)`。
- CompactionPolicy：attempt 运行中不再去查。
- FailureKind：本上下文给 agui.FailureKind 新增了 `output_truncated`。

##### 4.1.3 事件（loop 只写这四种）

- `InputsClaimed`（认领了输入）：AttemptRef、inbox 条目 id 列表、由这些条目生成的输入节点。
- `RoundCommitted`（提交了一轮）：AttemptRef、RoundIndex、assistant 节点、调用列表（每个带 CallKey 和 WireID）、StopReason、TokenUsage（含 Basis）。
- `ToolResultRecorded`（记下工具结果）：每个调用单独提交一条，内容是 CallKey 和 ToolOutcome。
- `SegmentCommitted`（提交了压缩段）：ID、From、To、PromptVersion、摘要。

`RoundReset` 不是 loop 的事件。新 gen 经 OpenStream 写入 GenStart 之后，旧 gen 没提交的流块就作废了。execution 把这件事渲染成 round-reset。它只进流，不进历史。

##### 4.1.4 领域服务（都是纯函数）

纯函数只根据输入算结果，不读写外部状态。

- `ExecsToStart(f, traits) []CallKey`：决定给哪些调用建执行记录。
  - 只给普通调用（`Defers=none`）建执行（Start），并拿下 ExecFenceKey（Acquire）。
  - question 调用不建执行。
  - delegation 的执行在子 run 准入时才 Start。
- `ClassifyDispatch(key, t, o) (DispatchAction, error)`：工具跑完后，判断它的返回该怎么处理。
  - 没有 Deferred：得到终态结果。
  - background：变成 yielded 回执。yielded 即转后台：先让模型继续，工具结果之后再补。
  - question：交给 RecordResults 的 Ask：建一个问题子执行，同事务写 inbox 的问题行（D-r4-6），并记进 Dispatched。
  - delegation：放进 Park.Delegations，并记进 Dispatched。
  - Deferred 的种类和 `t.Defers` 对不上时，报 `ErrDeferredMismatch`。例外是 approval Intent 的 question：任何调用都可以返回它。
- `PlanTakeover(v, traits, s) []Action`：接管时处理悬空的调用。
  - 已结算的：写下结算结果。
  - asked 状态的审批调用：说明工具还没执行，重新派发。
  - 没结算的停靠类：按 CallKey 重新派发。
  - Idempotent（可安全重跑）的：重新执行。
  - 其余：记为 interrupted。
- `PlanResume(v, s) (Action, error)`：把结算转成工具结果。
  - timeout 和 cancelled 的结果明确告诉模型“用户没有作答，请自行判断”。
  - 审批批准时返回 Redispatch；拒绝或超时时写 denied。
- `PlanClaim(v, pending, firstOfRun) ClaimPlan`：只在 OpenCalls 为空时、在回合边界认领输入，按 Seq 一次全部认领。第一条消息在准入时已写进历史，`firstOfRun` 只决定第一个边界的注入贡献（D-r4-5）。
- `ShouldCompact(est, ok, p) bool`：ok 为真，并且 est 达到 `Window × Threshold`，才返回真。
- `OnOverflow(alreadyCompacted, plan)`：上下文超长时调用。本 round 还没压缩过，就压缩并重试一次；否则报 `ErrContextOverflow`。
- `SegmentRange(v, keepTail)`：选出要压缩的区间。终点对齐 round 边界，留下最近 keepTail 个 round，而且必须越过当前已启用段的终点。
- `CloseOnCancel(v, partial)`：取消时提交部分文本，把所有没闭合的调用（包括停靠中的）记为 cancelled。
- 另有 `AfterCommit(f) Step`、`Finished(v, last, pendingInputs) bool`、`FailureAnchorOf(v, run)`、`OutcomeOf(...) AttemptOutcome`。

##### 4.1.5 错误

`ErrRoundSealed`、`ErrIncompleteToolCall`、`ErrDispatchBeforeCommit`、`ErrDuplicateToolResult`、`ErrUnknownToolCall`、`ErrDeferredMismatch`、`ErrMalformedHistory`、`ErrBudgetExhausted`、`ErrContextOverflow`、`ErrSegmentBoundary`、`ErrClaimWithOpenCalls`、`ErrParkWithUndispatched`、`ErrParkingToolInInternalRun`、`ErrDeferredInInternalRun`、`ErrUnknownEventVersion`、`ErrNotFinished`。

#### 4.2 驱动（run/app/loop）

`run/app/loop` 对外只有两个用例：Drive 跑普通运行的一次 attempt，RunInternal 跑内部 run。run/app 直接调它们（D-r4-17）。

**Drive（`Driver.Drive`）**

- 类型：job。
- 输入：`DriveInput{Spec AttemptSpec, Drain}`。取消经 ctx 传进来，cause 是 `execution/domain.ErrStopped` 或 `ErrYield`（D-r4-2）。
- 输出：`(DriveResult, error)`。`DriveResult.Kind` 是 Done、Parked、Ended、Stopped、Yielded、LeaseLost 之一，另外带 `Park`、`End AttemptOutcome`、`Head`、`StreamUpTo`。run/app 直接读它，不再翻译成 run 自己的结果类型。
- 用到的端口：HistoryReader、InputSource、Contributors、SettlementReader、ToolCatalog、WorldResolver、Exec、ToolExecs、ModelBinder、StreamSink、Attachments，加上本包自己的本轮写入。

**RunInternal**

- 类型：command。
- 输入：`InternalRunInput{Spec, Owner, Tree?, Branch?, Purpose, Input, World（仅 toolloop）, Usage, Lease, RunExec?}`。
- 输出：`(InternalResult, error)`。
- 用到的端口：ModelBinder、ToolCatalog、Exec。

**配置从哪来**

`AttemptSpec` 的字段：`{Run, Exec, Owner, Tree, Branch, RootRun, ParentRun, RootBranch, Lease, Config AttemptConfig}`。不带取消：取消在执行行上，attempt 开始时读一次（D-r4-2）。

`AttemptConfig` 的字段：`{Mode, Model, Thinking, Instructions, PromptVersion, Selection, AwayPolicy, Compaction}`。它由 run/app 从配置快照逐个字段映射过来。

**Drive 的步骤**

1. **读历史。** `HistoryReader.Path` 只读一次。之后本 attempt 自己的提交直接在内存里应用。读完用 `Fold` 得到 AttemptView。
2. **开流。** 调 `OpenStream(round=CommittedRounds+1)`，拿到 AttemptRef。在这之前不 Emit（不往流里写事件）。根执行行已是 stopping 时，直接跳到第 8 步。
3. **结算悬空调用。** 读出结算，交给 `PlanTakeover` 决定怎么办：
   - 要写 End 的普通调用：先经 `AdoptExecs` 接管 exec 键，再由 `RecordResults` 写入。
   - Idempotent 的调用、没结算的停靠调用：经 Exec 重新执行。
4. **重建消息。** 由 `ContextPlan` 决定发给模型的消息由哪些部分组成，压缩段换成摘要消息。
5. **建 agent。** 先 `ModelBinder.Bind`，再按视图是否设上限构造 `adk.ChatModelAgent{MaxIterations: maxIter, Handlers: [loop]}`（默认 `MaxRounds = 0` 经 `modelapp.ADKMaxIterations(0)` 映射为 `math.MaxInt`，防止 eino ADK 退化为默认 20 轮；显式指定 `MaxRounds > 0` 时传剩余轮数 `RemainingRounds`），用不设 CheckPointStore 的 Runner 运行。
6. **loop 钩子。** 钩子是 eino 在固定时机回调我们的函数。
   - `BeforeModelRewriteState`（Boundary，每次调模型前）：
     - parked 集合非空时，返回 ErrPark。
     - Drain 已关闭时，返回 ErrYield。
     - 否则依次做 Pending、Contribute、PlanClaim、ClaimInputs。遇到 ErrInputsChanged 就重算。
     - 需要时压缩，并 CommitSegment。
   - `WrapModel`：把模型的流分片翻译成 agui 事件，写进 StreamSink。模型报 ContextOverflow 且还没有任何输出时，压缩一次再重调。
   - `AfterModelRewriteState`（回合屏障，模型返回后）：
     - 转成 RoundShape，写回 NormalizeCallIDs 的结果，按 length 规则裁剪。
     - 然后 `CommitRound`。有图片时，先 `Attachments.Put` 再提交。
     - 本 round 有普通调用时，恰好调一次 `WorldResolver.Resolve`，然后 `AdoptExecs`。
     - Resolve 返回 `ErrAwaitingApproval` 时，这些调用标为 awaiting（等审批）。
   - `Wrap*ToolCall`（执行每个工具调用时）：
     - awaiting 的调用：直接写 Ask(Approval)。
     - 其他调用：构造 `toolrt.Scope`，调 Exec，再 `ClassifyDispatch`。之后由唯一的提交协程串行调 `RecordResults`。
     - 拿着 exec 钥匙期间不续租：钥匙跟着本进程的存活行走，在 Hold 返回的 ctx 上跑工具，本进程自停时工具随 ctx 停下（D-r2-1、D-r2-4）。原来每 TTL/3 一次的 `ToolExecs.Renew` 删掉。
7. **映射结果。** 各种结果对应的 DriveResult：
   - ErrPark → Parked。
   - end_turn 或 length → Ended。但如果已经有新的待认领输入，就用内存里的历史再建一次 agent 接着跑，不再 OpenStream。
   - MaxIterations 用完 → `Ended(budget_exhausted)`。
   - 模型最终失败 → `Ended(failed)`。
   - ErrFenced → LeaseLost，并立刻停止。
   - ErrYield → Yielded。
   - 基础设施错误 → 作为 error 返回。
8. **取消。** 用 `context.WithoutCancel` 加一个短超时，执行 `SealPartial`、`CloseOnCancel`、`CommitRound` 和 `RecordResults`，然后返回 Stopped。

**RunInternal 的步骤**

1. RunExec 是零值时，取 `DeriveExecID(Lease.Key+"/"+Gen, Pos{})`。
2. 依次做 `domain.Start`、`Bind`。agent 的构造和 Drive 共用，但不用本轮写入、StreamSink 和 Attachments。
3. 工具调用的 Scope 里，`Emitter` 是空操作，`YieldAfter=0`。Outcome 带 Deferred 时报错。

整个过程不写历史，不写流，不 Start，不 Acquire。

#### 4.3 用到的下层和本轮写入

下面的接口是 loop 用到的下层服务的窄形状。按 D-r3-8，只为 host 适配存在的端口在 r4-loop 搬家时删掉，直接持有下层服务；真有多个实现的（Exec、ModelBinder、Contributors）留着。

各自由谁满足：

- `HistoryReader`：conversation。读分支的已提交历史。
- `InputSource`：inbox。列出待认领的输入。
- Contributors：构造参数 `[]inject.Contributor`，往输入里补内容（如记忆注入、todo 提醒）。
- 结算：`run/app/loop` 的 `Settlements` 读 execution 的 `ReadResult`（子执行结果槽，含问题子执行）和 inbox 的问题行，映射成 loop 的 Settlement（D-alapp-36、D-r4-6）。原来的 `SettlementReader` 端口只因 porttest 的内存实现存在，porttest 删掉后它也删掉（D-r4-17）。
- `ToolCatalog`：tools。查工具清单。
- `WorldResolver`：environment。解析本轮的执行环境。
- Exec：即 `toolrt.Exec`，由 `tools/app.Execute` 实现。
- `ToolExecs`：execution。写工具的执行流、观察取消。
- `ModelBinder`：model。绑定模型。
- `StreamSink`：execution。往流里写事件。
- `Attachments`：files。存图片等附件。

接口定义和每条契约见下面的代码注释。

```go
package loop // run/app/loop

// conversation 满足。返回从根经 fork 到分支叶的已提交节点，是一次提交一致的快照。
// wire 到 msg 的转换和 upcaster 在 conversation 内完成。Head 用作后续追加的 expectedSeq。
type HistoryReader interface {
	Path(ctx context.Context, b kernel.BranchID) (History, error) // History{Nodes []msg.Node; Head kernel.Seq; Segments []domain.SegmentCandidate}
}

// inbox 满足。在事务外按 Seq 返回尚未认领的条目，能否认领由 ClaimInputs 在事务内校验。
type InputSource interface {
	Pending(ctx context.Context, runExec kernel.ExecID, b kernel.BranchID) ([]domain.InputItem, error)
}

// Contributors 作为构造参数传入：[]inject.Contributor。
// 不能阻塞认领。同一 run 的首次认领被重复调用时结果等价。单个贡献方出错时跳过它并记日志。

// tools 满足。对进程内注册表的纯查询，同一个 Selection 在所有进程上结果一致。
type ToolCatalog interface {
	Describe(ctx context.Context, sel tool.Selection) (Toolbox, error) // Toolbox{Tools []toolrt.Tool; Infos []*schema.ToolInfo; Traits map[string]tool.Traits}
}

// environment 满足。每个含工具调用的 round 在 CommitRound 之后恰好调用一次。
// 挂载待审批时返回 ErrAwaitingApproval{Subject}。分支没有焦点时返回 nil World 和 nil 错误。
type WorldResolver interface {
	Resolve(ctx context.Context, runExec kernel.ExecID, b kernel.BranchID) (execenv.World, error)
}

// Exec 即 toolrt.Exec，由 tools/app.Execute 满足。它不写 agent 执行状态，可以并发调用。
// YieldNow 触发或超时时返回 Deferred(background)。
// Taps（[]toolrt.Tap）随 M47 删除：Drive、RunInternal 和接管重跑直接调 Exec。

// execution 满足。Emitter 不阻塞。Watch 由 stopping（经 StopWatch，D-r4-16）和 Delivery 的变更触发。
// 没有 Renew：exec 钥匙不续租（D-r2-1）。
type ToolExecs interface {
	Emitter(lease kernel.LeaseRef, exec kernel.ExecID) toolrt.Emitter
	Watch(ctx context.Context, exec kernel.ExecID) ExecWatch // ExecWatch{Cancel, Yield <-chan struct{}}
}

// model 满足。每次上游请求都铸造 RequestID 并带 fence 记用量。流中失败不切换渠道。
// 错误满足 ModelFailure{FailureKind(); Retryable()}。RunExec 不发往上游。
type ModelBinder interface {
	Bind(ctx context.Context, s CallSpec) (Bound, error) // Bound{Model einomodel.ToolCallingChatModel; Failover *adk.ModelFailoverConfig[*schema.Message]}
}

// execution 满足。不阻塞，不返回错误。ref 必须来自 OpenStream，否则批量写者以 ErrNoGenStart 拒绝。
type StreamSink interface {
	Emit(ref domain.AttemptRef, ev agui.Event) kernel.Cursor
}

// files 满足。在 CommitRound 之前于事务外调用。同一 idemKey 返回同一个 key。
type Attachments interface {
	Put(ctx context.Context, owner kernel.OwnerID, idemKey, mime string, r io.Reader) (string, error)
}
```

**本轮写入**（D-r4-17）：原来 host 组合、经 `Committer` 端口调的跨上下文事务，现在是 `run/app/loop` 自己的函数（`OpenStream`、`ClaimInputs`、`CommitRound`、`AdoptExecs`、`RecordResults`、`FlushStream`）。每个函数自己 `InTx(..., store.Fenced(WriterKey 钥匙))`，钥匙核对之后第一条锁根（D-r4-7），原子校验期望序号：围栏失效报 ErrFenced，seq 不符报 ErrSeqConflict。它们都不写运行状态；提交结果不明时按 D-r2 的规则重做。

- `OpenStream`：写 GenStart，旧 gen 没提交的块随之作废。wake 准入移进历史的 Turn，在这里从历史推出 `inbox_delivered`（D-r4-14）。
- `ClaimInputs`：条目已被撤回或已被认领时报 `ErrInputsChanged`。
- `AdoptExecs`：幂等地补 Start，Acquire ExecFenceKey，并给每个 exec 调 `OpenAttemptIn(exec, lease, 0)`。遇到活跃钥匙时报 `ErrLeaseHeld`。
- `RecordResults`：按结果种类（Effect）分别处理：
  - `End`：经 `EndTree` 结束 exec（D-r4-3），同一个 Tx 里 Release。
  - `ClaimDelivery`：只用于 ToParent。
  - `Background`：先 Enqueue tools.await，再 SetDelivery，然后 Release。在本进程内存里跑的调用（Local Handle）入队 `tools.await_local`，并在同一个事务里由本进程认领（`work/app.ClaimLocal.In`，取执行钥匙的下一代），别的进程在本进程活着时认领不到；本进程认领不了（排空中）就让出这次尝试，调用在下一个进程重跑（D-mp34b-1）。
  - `Ask`：建问题子执行，同事务写 inbox 的问题行（D-r4-6）。原来的 `SettleCancelled` 删掉：问题子执行在运行结束时由 `EndTree` 就地中断。

`inject` 包归 run 所有（原来归 agentloop），在 L0。别的上下文实现它的 `Contributor`，由 host 登记给 loop：所有边都指向 L0 的 `inject`，loop 不 import 贡献方。今天唯一的贡献方是 tools（L5）的待办提醒；memory 和 run 同在 L7、互不 import，它的注入贡献同样是向下登记，不是“低层向 loop 贡献”，而且还没接。

```go
package inject

type Req struct{ Owner kernel.Owner; Branch kernel.BranchID; Run kernel.RunID; RunExec kernel.ExecID; FirstOfRun bool }

type Contributor interface {
	Contribute(ctx context.Context, r Req) ([]msg.Node, error)
}
```


### 5. 入口

入口是外界进入 run 的地方：HTTP 接口、后台工作项和委派工具。

- `run/httpapi`：REST 路由。
  - `POST /branches/{id}/messages` → Send；`POST /trees`、`POST /trees/{id}/fork` → AdmitRun；`POST /branches/{id}/continue` → ContinueRun；`POST /branches/{id}/regenerate` → Regenerate（D-olf-2）；`POST /branches/{id}/send-now` → SendNow；
  - `GET /runs/{id}`、`GET /runs/active` 对应两个查询；
  - `DELETE /branches/{id}` → DeleteBranch。已删或不存在的分支回 204，别人的分支回 404（不透露它存在），分叉一直抢在删除前面回 409（D-cln-1）；
  - 作答和问题视图从 inbox/httpapi 挪过来（D-r4-6）。
  - 没有停止路由。客户端拿根执行 id（就是 RunID）去调 execution 的取消入口。
- `run/worker`：导出 run 完整的工作项登记（D-r3-10）：run.attempt、run.wake、run.question_timeout、tools.await 的 kind 名、FenceKey 函数、规格和处理函数，host 只收集。
  - tools.await 的种类名、载荷编码和 FenceKey（`ExecFenceKey(exec)`）是 tools/app 的；规格照旧 agentRunPolicy（不限总时长、三次租约过期），不限并发。错误一律终态，只有租约过期花重试；`ErrYielded` 记 Yielded，执行环境离线（`ErrWorldOffline`）按 machine 的 `OfflineRetry` 改期、不花重试（D-rt1-2）。
  - tools.await_local 的处理函数和 FenceKey 同 tools.await，规格不重试（`MaxAttempts: 0`）：持有者失联时调用跟着丢了，第一次接管就放弃工作项，经同一个 `AwaitGivenUpTerminal` 写旧的中断提醒；排空不让出它的尝试（调用搬不走），宽限期内跑完照常交付，过了宽限期按崩溃处理（D-mp34b-1）。
  - run.attempt 的 `FenceKey=kernel.WriterKey(branch)`。没有取消映射：work 不存取消（D-r4-2）。
  - run.question_timeout 的去重键是问题 id，在场上报经 work/app 的 `RescheduleTx` 改期（D-r4-12）。
  - run.fg_deadline 不存在：截止从执行行算（D-r4-19）。
- `run/delegatetool`：委派工具，实现 `toolrt.Intent`，`Traits{Idempotent: true}`。Intent 方法只把 Agent 和 Task 编码成 `tool.Deferred(kind=delegation)`，不调用例，也不写入；InvokableRun 被调用时返回错误。
- 内部 run：`RunInternal` 由 memory 直接调（L7 同层不互相 import，memory 经它自己声明的端口，host 接线）。toolloop 模式下，每次 attempt 新建一个临时目录，调 `execenv/scratch.New(dir)`，结束后删掉。
- 读流走 execution.Follow。send-now 经 `ToolExecs.Watch` 的 Yield 让前台工具立刻转后台。

### 6. data 适配器

run 没有 data 包（D-r4-1）。运行附表、写者槽索引、谱系都在 execution 的 `execution/data`（03-context-10-execution）；loop 不持有持久状态，也不用 eino 检查点。`run/data/sqlstore` 和它的 `run_runs`、`run_delegations` 两张表由 r4-tree 删掉，迁移见 D-r4-23。

本轮写入用到的 store 原语：`store.DB.InTx`、`Logs.Append`、`Process.Hold`、`Leases.Acquire/Release`；PG 和 SQLite 的差异全部在 store 层。原 `agentloop/porttest` 覆盖的情况（fence 和 seq 冲突、`ErrInputsChanged`、OpenStream 之前 Emit 被拒、新 gen 作废旧块、AdoptExecs 的原子性和 `ErrLeaseHeld`、各 Effect 的原子性、Background 的入队顺序和重放不重复、Ask 幂等、崩溃后已提交 round 的流块完整）改写成 `run/app/loop` 在 `storetest/matrix` 上的测试，两种引擎各跑一遍，断言不变（D-r4-17）。

### 7. 包与允许的 import

| 包 | 内容 | 允许 import |
|---|---|---|
| run/domain | 准入、写者槽、续跑、唤醒、结局裁定的纯规则 | stdlib、kernel、execution/domain（结局类型） |
| run/domain/loop | AttemptView、Round、ContextPlan、InternalLoop、`CallID`、领域服务、错误 | stdlib、kernel、tool、agui、msg/wire。不得 import inject 和 eino |
| inject | Contributor、Req | stdlib、kernel、msg |
| run/app | 用例（含从 txcompose 搬来的跨上下文用例）、作答、“运行结束”登记点 | run/domain、run/app/loop、kernel、msg、tool、store（DB 和句柄，不含 `store/query`）；下层上下文的 app 和 domain：agent、tools、model、environment、conversation、execution、inbox、usage、activity、work（D-r3-1） |
| run/app/loop | Driver、RunInternal、loop 和 internal handler、本轮写入 | run/domain/loop、kernel、msg、tool、toolrt、agui、execenv（只透传 World）、inject、store（DB 和句柄）、下层上下文的 app 和 domain，eino 的 adk、components/model、components/tool、schema |
| run/httpapi | REST 入口 | run/app、run/domain、kernel、conversation/app 与 domain（删分支的错误） |
| run/worker | 工作项登记 | run/app、run/domain、kernel、work/app 与 domain、tools/app 与 domain（tools.await 的载荷和错误）、machine/domain（离线改期） |
| run/delegatetool | 委派工具 | run/app、kernel、tool、toolrt、msg、eino components/tool 与 schema |

archtest 按路径第二段判包的角色，所以 loop 放在 `run/domain/loop` 和 `run/app/loop`，不叫 `run/loop`（D-r4-17）。eino 名单里是 `run/app/loop`。host 把下层的服务传给 run/app 的构造函数，收集 run/worker 的登记，不实现 run 的任何端口（D-r3-11）。

```mermaid
flowchart TB
    httpapi["run/httpapi"] --> app["run/app<br/>用例与事务"]
    worker["run/worker"] --> app
    dtool["run/delegatetool"] --> app
    app --> domain["run/domain"]
    app --> lapp["run/app/loop<br/>Driver 与本轮写入"]
    lapp --> ldom["run/domain/loop<br/>Fold NextStep 视图"]
    lapp --> inj["inject"]
    lapp --> eino["eino adk"]
    app --> lower["下层的 app 与 domain<br/>agent tools model environment<br/>conversation execution inbox usage activity work"]
    lapp --> lower
    host["host 组合根"] -. "构造与收集登记" .-> worker
    memi["memory/inject 与 todo 提醒"] -.->|"实现"| inj
```

### 8. 决策点

M59 第 4 步（D-r4-1 到 D-r4-24）之后，下面各条里的 Run、Delegation 聚合，AdmissionTx、ReleaseTx、RunEndTx，ParkReason、ResumeCause，FgDeadline 和 run.fg_deadline 都不存在了；被取代或修订的条目在 06-decisions 里标了“被 M59 第 4 步取代/修订”，各条以那里为准：D-run-4、-6、-7、-8、-9、-10、-11、-14、-18，D-runapp-1、-4、-5、-9、-10、-12、-16、-19、-21、-24、-28、-29、-33。其余结论不变。

每条先写问题，再列可选项，最后写选了什么、为什么。

**D-run-1：写者槽做成独立聚合，还是从 Run 状态派生？**

- 可选：独立 WriterSlot 聚合；从 Run 状态派生并加部分唯一索引。
- 选择：从状态派生。槽的定义就是“该分支非终态 run 不超过一个”，另建一行就要维护两份必须一致的事实。两种引擎都支持部分唯一索引。

**D-run-2、D-runapp-20：围栏用什么做键？**

- 可选：按 run；自拼 "branch:" 字符串；`kernel.WriterKey(branch)`。
- 选择：`kernel.WriterKey(branch)`。分支日志是追加的单元，work 和流必须用同一个值。这个值由共享内核唯一计算。

**D-run-3：Run 是否保存 gen，接管是否改变状态？**

- 可选：保存 gen 并写 RunTakenOver；gen 只在 Lease 里，状态不变。
- 选择：状态不变。gen 是派生值，不另存。round-reset 归 execution。

**D-run-4：委派的交付模式存在哪里？**

- 可选：Delegation 也存 fg/bg；只由 execution 持有。
- 选择：只由 execution 持有。恰好一次交付只能有一个拥有者。

**D-run-5：ConfigSnapshot 用什么类型？**

- 可选：import agent.RunConfig；不透明快照。
- 选择：不透明快照，只取出 Mode 和 FgWindow。这样 run 不依赖 agent，解码由 host 调 agent/app 完成。

**D-run-6：后台结果到达时，run 是停靠等着，还是先结束、之后再唤醒？**

- 可选：Park 等待；结束后经 inbox 加 DecideWake。
- 选择：只为问题和前台委派 Park。后台工作可能持续任意时长，Park 会长期占住写者槽，挡住用户输入。

**D-run-7、D-runapp-7：停靠中或刚准入的 run 怎么停止？**

- 可选：EndNow，即用例 Take Lease 后直接结束；只写取消标记，由 attempt 结束。
- 选择：只写取消标记，由认领到工作项的 attempt 结束。Cancel 会唤醒工作项，所以所有生命周期写入都出自同一个带围栏的写者，不会抢走存活 attempt 的 fence。

**D-run-8：send-now 遇到正在等用户回答问题的 run 怎么办？**

- 可选：拒绝；Supersede 后 Resume。
- 选择：在同一事务里 Supersede，然后 Resume。用户主动发言，表示要立即接管对话。

**D-run-9、D-runapp-8：级联停止的范围由谁算？**

- 可选：run 沿前台委派边计算；只由 execution 计算。
- 选择：只由 execution 计算，删除 CascadeStop。两张图各自判定前台，会得出不同的集合。

**D-run-10：怎样保证委派子 run 的每条结束路径都会结算委派边？**

- 可选：靠调用方填 Delegation；EndRun 作为唯一入口。
- 选择：`Run.end` 不导出，EndRun 是唯一入口，缺少委派边时报错。这条规则由类型和错误强制执行。

**D-run-11：attempt 开头的判定和结局裁定放在哪里？**

- 可选：写在用例里；领域服务。
- 选择：放在领域服务 PlanAttempt 和 Finish。这些判断只需要聚合和值。

**D-run-12：取消和自然完成同时发生时，结局怎么定？**

- 可选：以实际结局为准；以已提交的取消为准。
- 选择：以已提交的取消为准，除 yielded 外一律裁定为 stopped。这样竞争只有一种确定结果，已提交的回合内容保留在历史里。

**D-run-13：send-now 时，前台还在跑的长工具怎么处理？**

- 可选：run 逐个列举前台工具；BackgroundForeground 交给 execution。
- 选择：交给 execution，按父 Exec 统一转后台。谱系和交付模式归 execution。

**D-run-14、D-runapp-24：停止请求存在哪里？**

- 可选：Run.StopRequested；只作为 execution 的事实。
- 选择：只作为 execution 的事实，以 Canceled 值传入，RunEndTx 在事务内再核对一次。原来有三份标记，必然有互相不一致的时间窗口；而且非持有者也写不进 run 行。

**D-run-15、D-runapp-25：停止入口保留几个？**

- 可选：run 和 execution 各一个；只留 execution 的。
- 选择：只留 execution 的入口。StopRun 剩下的只是转发，execution 自己就能做 owner 校验。

**D-run-16、D-runapp-23、D-runapp-2：分支忙时，普通消息怎么发？**

- 可选：返回 ErrSlotBusy；失败后单独 Enqueue；新增 Send，在同一事务里用 QueueIfBusy。
- 选择：新增 Send，用 QueueIfBusy 在同一事务里处理。分两步写的话，重发的消息可能先排了队、之后又被准入，同一条消息会出现两次。

**D-run-17、D-runapp-22：AdmitKey 在什么范围内唯一？**

- 可选：branch 内；owner 内加 RequestHash。
- 选择：owner 内加 RequestHash。Fork 和 NewTree 的分支是新生成的，按分支判重的话，重发会建出第二个分支。

**D-run-18、D-runapp-21：到期要不要再用应用时钟复核？**

- 可选：复核；不复核。
- 选择：不复核。实例之间的时钟偏差会吞掉到期项，而 FgDeadline 又不能延长，复核得不到新信息。

**D-runapp-1：准入时，用户消息写在哪里？**

- 可选：写进 run 记录；写成 inbox 条目。
- 选择：写成 inbox 条目，这样消息只有一条输入路径。

**D-runapp-3：run.attempt 的处理器归谁？**

- 可选：agentloop 直接写 run；run 包装 Drive。
- 选择：run 包装 Drive。agentloop 依赖 run 会成环。

**D-runapp-4：Park 和唤醒同时发生时怎么处理？**

- 可选：Park 与等待在同一事务；先 Save 再 Wait，Settle 直接 Wake。
- 选择：先 Save 再 Wait(waitGen)。等待代数（每次等待的编号）挡住了“先 Wake 后 Wait”的情形，所以不需要 ByQuestion。

**D-runapp-5：委派结果在哪个事务里结算？**

- 可选：尾随 RunEnded 的反应；子 run 的 RunEnd 事务。
- 选择：子 run 的 RunEnd 事务。恰好一次交付必须和子 run 的结局一起原子提交。

**D-runapp-6：委派边和子 run 怎么创建？**

- 可选：单独的委派事务；复用 AdmissionTx。
- 选择：复用 AdmissionTx，并校验父 Lease。焦点继承必须原子完成；父 Lease 能拒掉僵尸 attempt（已经失去租约却还在跑的旧 attempt）。

**D-runapp-9：截止到期、转后台走哪个事务？**

- 可选：分步执行；复用 ReleaseTx。
- 选择：复用 ReleaseTx。分步修改的话，Settle 可能插在中间，父 run 会永远停靠。

**D-runapp-10：截止转后台后，父 run 以什么原因恢复？**

- 可选：新增 delegation_backgrounded；沿用 delegation_settled。
- 选择：沿用 delegation_settled，含义是“前台等待已了结”。这和字面意思有偏差，在此说明。

**D-runapp-11：continue 和 wake 用哪份配置？**

- 可选：复用上一个快照；每次 Resolve。
- 选择：每次 Resolve。复用旧快照的话，技能更新后哈希校验会报错。

**D-runapp-13：跨上下文的事务端口由谁实现？**

- 可选：run/data 直接 import 其他上下文；host 组合。
- 选择：host 组合，run 不 import 白名单之外的上下文。

**D-runapp-14、29、30：怎样唤醒？**

- 可选：周期扫描；尾随事实。
- 选择：原选尾随事实，已被 M59 取代（D-r1-8）：run.wake 在放入收件箱、运行结束、问题结算的事务里直接入队（按分支或按 run 去重），然后无条件 Wake，准入在事务外完成。
- 这要求 work 保证：认领期间收到 Wake 的项，本次返回 Done 后会再到期一次。这是待 work 确认的跨上下文要求。

**D-runapp-15：work kind 怎样注册？**

- 可选：run/worker import work；host 适配。
- 选择：host 适配，run 不 import work。

**D-runapp-16：重试预算用尽的 run 怎么收尾？**

- 可选：保持 Running；FailAbandonedRun。
- 选择：FailAbandonedRun，用 work 重新获取的 Lease 收尾。不收尾的话，写者槽会被永久占住。

**D-runapp-17：run 要不要转发流？**

- 可选：转发；只返回 ExecID。
- 选择：只返回 ExecID，流和游标归 execution。

**D-runapp-18：存储适配器拆几个包？**

- 可选：按引擎拆；一个 sqlstore。
- 选择：一个 sqlstore，加方言钩子和分引擎的迁移。

**D-runapp-19：Start、Park、Resume 怎样加围栏？**

- 可选：只做 version CAS；组合进 round 提交事务；Save 带 LeaseRef。
- 选择：Save 带 LeaseRef。接管时状态不变，只靠 version 挡不住僵尸 attempt。

**D-runapp-26、35：委派由谁发起准入？委派工具实现哪个接口？**

- 可选：工具在 Invoke 里调 Delegate；RecordResults 调 Delegate；Drive 返回 Park 后由 RunAttempt 准入。
- 选择：由 RunAttempt 准入，工具实现 toolrt.Intent，只做编码。
- 理由：Invoke 发生在回合屏障之前，那时工具调用还没提交。准入按 (parent, toolCall) 幂等，接管后重做也无害。

**D-runapp-27：Dangling 从哪里来？**

- 可选：由 DriveResult 携带；BranchReader 读已提交历史。
- 选择：BranchReader 读已提交历史。三条结束路径里有两条不经过 Drive，已提交历史是它们共同的来源。

**D-runapp-28：DriveInput 里的谱系从哪里来？**

- 可选：agentloop 回查 run；拼父链；准入时冗余写进 Run 行。
- 选择：准入时冗余写进 Run 行。这些值不可变，agentloop 不必回查 run，分层得以保持。

**D-runapp-31：WorkItemID 由谁铸造？**

- 可选：work 入队后返回；run/app 随机铸造。
- 选择：run/app 随机铸造，事务内先 Enqueue 后 Start。事务回滚后，ID 可以原样重用。

**D-runapp-32：后台委派的 Delivered 由谁写？**

- 可选：父 attempt 的 RecordResults；RunEndTx。
- 选择：RunEndTx，和 TaskNotice 同一个事务。后台委派的父 attempt 不读子结果，交给它就永远写不上。

**D-runapp-33：Supersede 怎样进入组合事务？**

- 可选：inbox 自开事务；SupersedeIn(Bind(tx))。
- 选择：SupersedeIn(Bind(tx))。自开事务会遇到嵌套事务错误。

**D-runapp-34：工作项终态和租约释放由谁做？**

- 可选：RunEndTx；work.End。
- 选择：work.End。同一把租约只由一层管理，RunAttempt 读到 Ended 就返回 Done。

**D-r4b-1：新运行的第一个 attempt 在哪个实例上跑？**（M67，恢复成旧行为）

- 可选：任意实例的 ClaimLoop；别的实例延迟认领；feed 的结束帧压后发；接请求的进程自己认领。
- 选择：接请求的进程在准入事务里经 `work/app.ClaimLocal.In` 认领（D-ci-2 修订：原来是提交后认领，会被别的实例抢先），没有本地槽位退回 ClaimLoop；本进程的 ClaimLoop 凭进程内认领标记跳过正在本地认领的条目，每个新运行最坏一次 Candidates 加一次 Acquire，语句数不上升（见 work 的 ClaimLocal）；续跑、接管和委派的子运行照旧在任意实例上。旧系统的 startRun 就是这样（“首个 attempt 在这里跑”）。attempt 跑在别的实例上时，接请求实例上的流晚于 feed 的结束帧，旧前端在 multi 模式下切换分支约 1/6 失败；退回 ClaimLoop 时竞态仍在，那是前端的脆弱点，后端不特判。完整理由见 06-decisions。

#### 8.1 原 agentloop 的决策（D-al-*、D-alapp-*）

原来在 03-context-15-agentloop，随 agentloop 并进 run 搬到这里（D-r4-17）。条目里的 agentloop、agentloop/domain、agentloop/app 分别读作 loop、run/domain/loop、run/app/loop；Committer 读作 run/app/loop 的本轮写入；被 M59 第 4 步取代或修订的条目（D-alapp-25 等）以 06-decisions 为准。

每条决策列出问题、考虑过的选项、最终选择和理由。

**D-al-2　attempt 的进度要不要单独存**

- 选项：存一份 attempt 状态 / 只从已提交事实折叠。
- 选择：只折叠。
- 理由：接管时要求任何进程得到相同的状态。另存一份，就有了两个事实来源。

**D-al-3　输入什么时候认领**

- 选项：随时插入 / 只在 boundary 且 OpenCalls 为空时。
- 选择：后者，按 Seq 一次全部认领。
- 理由：线格式要求调用后面紧跟它的结果。在同一个 boundary 排队的消息，合进同一个 round。

**D-al-5　取消时，做了一半的 round 怎么办**

- 选项：整个丢掉 / 提交部分文本并闭合调用。
- 选择：后者。
- 理由：用户已经看到了部分文本。闭合后历史格式完整，Continue 时不用修补。

**D-al-6　接管时，没闭合的调用怎么办**

- 选项：一律重跑 / 一律 interrupted / 按 Traits 和结算决定。
- 选择：按 Traits 和结算决定。
- 理由：非幂等工具重跑，会把副作用再做一遍。停靠类幂等重派，补上了“round 已提交、Ask 还没执行”时崩溃的那段空档。

**D-al-7、D-alapp-6　并行的工具结果怎么提交**

- 选项：整批提交 / 每个完成就提交。
- 选择：并发派发，由单个协程串行逐条提交。
- 理由：整批提交时，接管会把已经完成的调用再跑一遍。单写者日志的 seq 不允许并发追加。

**D-al-9、D-al-17　什么时候压缩，token 基准失效怎么办**

- 选项：只被动压缩 / 主动加被动；用本地 tokenizer / 记录 Basis。
- 选择：主动按阈值压缩，加上被动重试一次；Basis 对不上时跳过主动检查。
- 理由：只靠被动压缩，每次都要白白浪费一个塞满窗口的请求。没有可信的数字时就不判断，最坏情况是溢出一次再重试，代价有上限。

**D-al-14　内部 run 要不要单独一套循环**

- 选项：单独一套 / 共用规则。
- 选择：共用；禁止停靠工具；接管时从头重跑。
- 理由：规则只写一次。内部 run 没有人能作答；禁止停靠工具后，也就不需要去重。

**D-al-15　怎样避免问题还没建出来就停靠**

- 选项：把“已派发”写进分支 / 用 StepInput.Dispatched。
- 选择：后者。
- 理由：写进分支就成了第二个事实来源。每个 attempt 先幂等地派发一次，代价只是一次空操作。

**D-al-16　调用的身份用什么**

- 选项：上游 callID 加 RunID / `CallKey{Node, Ordinal}`。
- 选择：CallKey。
- 理由：不依赖线格式给不给 id、id 会不会重复。去重状态放在 inbox 问题行和委派边的唯一键上。

**D-al-18　模型因长度上限停下（stop=length）怎么办**

- 选项：自动续调 / 丢掉不完整的调用后结束。
- 选择：后者，可以 Continue。
- 理由：不同线格式下，“续写”没有一致的含义，而且还要多花一次调用。

**D-al-20、D-alapp-22　run 的停靠和结局由谁写**

- 选项：agentloop 写 / 双方都写 / agentloop 只交 AttemptOutcome。
- 选择：只交 AttemptOutcome。
- 理由：委派的结算只在 RunEndTx 里可见。如果有第二个写者，子 run 结束后，父 run 会永远停着。

**D-al-21　没有副作用的 Dispatcher，结果怎么落库**

- 选项：Dispatcher 自己写 / domain 给出动作、Committer 来写。
- 选择：后者。
- 理由：写入都在回合屏障之后、带 fence 的 Tx 里完成。判断只依赖值，属于 domain。

**D-al-22　挂载审批怎么处理**

- 选项：做成独立的停靠工具 / 任何调用都可以返回 approval question。
- 选择：后者。
- 理由：审批发生在解析 World 的阶段，工具还没执行。所以非幂等工具重派也安全。

**D-alapp-1　用例怎么拆**

- 选项：Claim、Round 等拆成多个用例 / 只有 Drive 加 RunInternal。
- 选择：两个。
- 理由：这些步骤只在 attempt 内部按状态机发生。单独暴露出去，也没有外部调用方。

**D-alapp-2　`run.attempt` 由谁注册**

- 选项：host / agentloop/worker / run/worker。
- 选择：run/worker。
- 理由：其他方式会绕过 RunEndTx。

**D-alapp-3　跨上下文的写入怎么落地**

- 选项：agentloop/data 直接写别人的表 / host 组合出 Committer。
- 选择：host 组合。
- 理由：直接写别人的表，会侵入对方的边界。Tx 只在 data 层组合。

**D-alapp-5　一次 attempt 读几次历史**

- 选项：每个 boundary 重读 / 开始时读一次。
- 选择：一次。
- 理由：Lease 保证本 attempt 是唯一的写者。内存状态一旦和库里对不上，ExpectedSeq 会拦住。

**D-alapp-9　记忆注入和 todo 提醒怎么接进来**

- 选项：直接调用 memory / Contributor 列表。
- 选择：Contributor 列表。
- 理由：memory 依赖 agentloop，反过来调用会形成循环依赖。（agentloop 并进 run 后 memory 和 run 同在 L7，互不 import，结论不变。）

**D-alapp-12　错误怎么分流**

- 选项：一律算失败 / 分三路。
- 选择：分三路：
  - 基础设施错误：交给重试；
  - 模型最终失败：返回 Ended(failed)；
  - fence 失效：返回 LeaseLost。
- 理由：暂时性错误重试就能恢复。故障切换已经用尽，再重试只会花钱。fence 失效后还继续写，就是僵尸写（已经失去资格的旧进程还在写）。

**D-alapp-16　Park 和 Done 依据的是事务外的状态，怎样避免丢失唤醒**

- 选项：agentloop 在事务内复核 / run 在事务内复核。
- 选择：run 复核；条件不满足时，用同一个 Lease 再调一次 Drive。
- 理由：复核和写入必须在同一个事务里，而写入方只有 run。

**D-alapp-23　冻结的配置从哪里取**

- 选项：回头查 run / 只经 DriveInput 传进来。
- 选择：DriveInput。
- 理由：回头查可能读到另一份配置，就有了两个来源。

**D-alapp-24　CommitRound 要不要写 run 状态**

- 选项：写 / 只写节点和流。
- 选择：只写节点和流（偏离 D-int-21 的字面描述）。
- 理由：进度从已提交的 round 数推算。写了反而让 run 多一个写者。

**D-alapp-26　exec 流的写入、取消观察和续租由谁提供**

- 选项：Dispatcher 直接访问 execution / 通过 ToolExecs 端口。
- 选择：ToolExecs。续租那一半被 M59 第 2 步取代（D-r2-1）：ToolExecs 只剩 Emitter 和 Watch。
- 理由：exec 键由 attempt 取得，只有持有者才能写流。

**有待处理的不一致：** D-al-4 选的是“流中切换渠道时丢弃部分输出并发 RoundReset”。但 D-int-61 规定流中失败不切换渠道，Round 的规则里也写明 Round 不产生 RoundReset。以 D-int-61 为准，D-al-4 已被取代，应当从决策表里删除。

### 9. 自审发现的不一致

源设计里有几处互相矛盾，下面是处理方式：

- 已结束 run 的未结算问题由谁关闭？
  - D-runapp-12 选的是：inbox 尾随 RunEnded 后关闭。
  - 但 RunEndTx 契约（D-int-71）和战略条目都写成：在同一事务里调 `inbox.AbandonRunQuestionsIn`。
  - 本文以后者为准。D-runapp-12 已被推翻，应在决策表里标为修订。
- FailureKind 从哪里来？
  - D-run-19 选的是 `agui.FailureKind`。
  - 但 RunEndPlan 和 DriveResult 的签名写的是 `kernel.FailureKind`，run/domain 的 import 清单里也没有 agui。
  - 两者必须统一。我倾向于统一成 agui，并把 agui 加进 domain 的白名单，需要 owner 确认。
- wake 准入用什么 Key？
  - D-runapp-14 写的是 `"wake:"+factID`；WakeOnFacts 改成了 `"wake:"+ItemID`（run.wake 项的 ID，重试时不变）。
  - 以后者为准。
- 源 JSON 里 D-runapp-7、D-runapp-26、D-runapp-27 各出现两次，内容相同，本文各只保留一份。
- 还有一项跨上下文要求待 work 确认（D-runapp-30）：认领期间收到 Wake 的项，返回 Done 后要再到期一次。work 不接受的话，就退回到每个 DedupeKey 保留一个 Waiting 项。

### 子会话来源与执行父子关系

子代理的后续唤醒是独立执行根。`execution/app.SubagentOrigin` 从分支首次 delegated run 读取原父来源；run 用同一来源判断续派资格、嵌套深度、fork 限制和报告收件人。activity 的来源展示也沿这条分支关系计算。

结束事务对显式调用保留前台工具返回或后台通知；独立子会话 run 复用报告入队，不认领 execution 的 ToInbox。报告、结束与唤醒工作项一起提交。任务查询把独立续跑映射到原父树，任务 ID 保持本轮执行 ID。三种部署形态使用相同逻辑和存储契约，详见 [跨轮回报方案](../subagent-lifecycle.md)。
