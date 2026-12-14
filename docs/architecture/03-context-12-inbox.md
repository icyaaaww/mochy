## 上下文 inbox

> 事务内用例（11-08，D-itx-3）：别的上下文经 `inbox/app.Service` 用 inbox，不再直接拿 `inbox/data.Store`。Service 有 `Bind`，和事务外的读 `Claimable`、`Claimed`、`PendingWake`、`ClaimedMax`、`CallQuestions`；“哪些条目这次认领能拿走”“唤醒读最新 Seq 和最早一条带配置的 Turn”两条规则从 data 搬到 Service，data 只提供 `Snapshot` 端口的原始读（`Pending`、`Claimed`、`ClaimedMax`、`CallQuestions`）。没有调用方的 `WakeableIn`、`Store.Wakeable`、`domain.Wakes` 按 D-inbox-15 删掉。下文 `WakeableIn` 一行作废。

> QIN（11-08，D-qin-1 到 D-qin-5）：问题的整个生命周期归 inbox，下面 M59 第 4 步那段里“由 run 的作答用例和 `run.question_timeout` 调”“改走 run/app 的查询”“路由挪到 run/httpapi”“run 的作答用例直接往下调 environment”以这里为准。
>
> - inbox 在 L3（原 L2），在 execution 之上：`inbox/app.Questions` 自己开事务，作答（`Answer`）、在场上报（`ReportPresence`）、超时（`TimeOut`）、启动时重开离开计时（`RestartAwayClocks`），以及同时读问题行和结果槽的查询（`ByCall`、`PendingOnBranch`、`PendingUnder`、`LatestApproval`、`CallApproval`）。代码：`inbox/app/questions.go`、`questions_cmd.go`、`questions_read.go`、`standing.go`。
> - 问题和执行之间的编解码在 `inbox/app/question_exec.go`：`QuestionExec`、`QuestionOutcome`、`ConcludeIn`（锁根、`EndTree`、列表的“问题已结束”）、`KindQuestionTimeout`。唤醒提问的运行直接调 work 的 `WakeTx`。run 的运行结束、send-now、本轮写入在自己的事务里调 `ConcludeIn`、`PendingIn`；一条立即发送的 Turn 经 `LockBranchPendingIn`、`SupersededByIn` 顶掉问题。
> - 超时工作项由 inbox/worker 的 `Kinds` 登记，名字仍是 `run.question_timeout`（库里存着这个名字，D-qin-4）。
> - 三条问题路由（`GET /runs/{id}/questions`、`POST /questions/{id}/answer`、`POST /questions/{id}/presence`）回到 inbox/httpapi，状态码和响应体不变。
> - environment 的 `Approvals`、`CallApprovals` 直接由 `Questions` 实现，不经 host 适配。审批的作答不往下调 environment（D-qin-3）。

> M59 第 4 步（arch-round2 3.3，11-07 定，代码由 r4-ask、r4-input 落地，D-r4-24）对本节的改写，正文里旧写法以这里为准：
>
> - 问题行只记“问了什么”：提问内容、`wire_call`、owner、根运行、离开计时。问题和审批是 execution 里 kind 为 question 的子执行，结论（作答、超时、被顶替、运行结束时中断）写进它的结果槽，只交付一次（D-r4-6）。
> - 删结算状态机：Question 的 `Answer`、`TimeOut`、`Supersede`、`Abandon` 命令和 Outcome 存储，`SettleIn`、`SupersedeIn`、`AbandonRunQuestionsIn`、`TimeOutQuestion`，“问题已结算”登记点（`SettledReaction`、`QuestionSettledV1`）。inbox/domain 留下 `ValidateAnswer` 和按离开计时算截止的纯规则，由 run 的作答用例和 `run.question_timeout` 调（D-r4-6、D-r4-12）。超时工作项 `inbox.question-deadline` 改成 `run.question_timeout`，归 run/worker；在场上报仍按去重键调 work/app 的 `RescheduleTx` 改期。
> - 读问题状态的地方（本节的视图、`host/compat/questions`、activity 的 `QuestionSettled` 翻译）改走 run/app 的查询，它同时读问题行和结果槽；作答和问题视图的路由从 inbox/httpapi 挪到 run/httpapi。
> - 审批结果不经登记点通知 environment：run 的作答用例直接往下调 environment/app（D-r4-22）。
> - 认领只有回合边界一种时点：删 `RunStart` 时点和 `ClaimPlan.First` 认领收件箱的那一半（注入贡献仍在第一个边界做）。准入直接把第一条消息写进分支历史，收件箱只放“分支已经有写者时才到的输入”（D-r4-5）。wake 准入把最早的待处理 Turn 在准入事务里移进历史。
> - 迁移：inbox `0006` 删 `outcome_kind`、`outcome`、`ended_at` 和 `inbox_questions_pending` 索引（D-r4-23）。

inbox 是一个上下文，也就是一块有自己数据和规则的独立业务。它负责保存寄给某个分支的输入。这些输入存在数据库里，进程重启也不丢。输入有四种：

- 排队的回合：分支正忙时，用户发来的消息。
- 后台任务通知：一次后台执行结束后，发来的通知。
- 结构化问题：助手通过工具问用户的选择题。
- 挂载审批：助手要挂载用户电脑前，请用户批准。

另外它还保存在场租约，记录用户此刻是否还开着会话（靠心跳续期）。

inbox 不推动运行。用户答了问题或问题超时，inbox 的作答或超时用例把结论写进问题子执行的结果槽，并唤醒停靠的 attempt（D-r4-6、D-qin-1）。停靠指 attempt 停下来等结果。inbox 自己不写分支，不启动 run，也不查某个 run 归谁。

这样分工，是因为 run 停靠时手里没有 fence。fence 是写入时附带的租约代号，代号过时，数据库就拒绝写入。工具结果只能等 attempt 恢复后，在它自己的 fence 下写入（D-inbox-10）。

inbox 也不依赖 run。“这一行归谁”在入队（Enqueue）和提问（Ask）时就多抄一份写到行上。run 结束时，问题子执行在 execution 的 `EndTree` 里就地中断，不再调 inbox 收尾（D-r4-3、D-r4-6）。所以 inbox 不依赖 run。inbox 也不发布事实、不尾随别人（M59）：列表变化在自己的事务里直接交给 activity，“问题已结算”登记点随 M59 第 4 步删掉（D-r1-4、D-r4-6）。

位置：inbox 在 L2 层，属于 agent-execution 子域。

### 1. 领域模型

#### 1.1 聚合与视图

聚合是一组要一起修改、一起守规则的数据，每次整体读、整体存。视图是只读的查询结果。

**Item（聚合）**：一条排队的回合或任务通知。每个 Item 自成一个小聚合，不把整个分支的队列当成一个整体。

原因是手机发来的消息和后台通知会同时入队。如果整个队列共用一个 version，就会互相 CAS 冲突。version 是版本号，CAS 指保存时比对版本号，不一致就失败。条目之间唯一要守的规则是去重键不能重复，数据库一个唯一索引就够了（D-inbox-1）。

不变式（任何时候都必须成立的规则）：

- 每个 Item 只寄给一个 Branch（分支）。行上另外多存一份归属人 Owner。Owner 在 NewItem 时写入，之后不能改。
- 种类 Kind 只能是 `Turn`（回合）或 `TaskNotice`（任务通知）。Turn 的内容 Content 不能为空。
- 同一个 Owner 下，一个去重键 IdempotencyKey 只对应一个 Item。Turn 用客户端生成的键，TaskNotice 用 ExecID。所以每次后台执行结束，通知只投递一次（D-inbox-11）。
- `Claimed`（已被认领）和 `Withdrawn`（已撤回）是终态。一个 Item 最多被一个 run 认领一次。
- 如果一条 Turn 入队时替代了待答的问题，它存盘时 Mode 必须是 `SendNow`。这样它会在下一个回合屏障送到模型（D-inbox-13）。回合屏障是两轮模型调用之间、可以插入新输入的时间点。
- Seq 是分支内唯一的序号。它只决定认领的先后，不承诺和提交顺序一致（D-inbox-2）。

命令：

| 命令 | 前置条件 | 产出 |
|---|---|---|
| `NewItem(id, b, o, k, m, c, key, now)` | Kind、Content 合法，Owner 非空 | `Item`、`ItemQueued`（mode 取落盘前的最终值） |
| `(*Item) Promote()` | Kind=Turn 且处于 Pending | `ItemPromoted`。已经是 SendNow 时，不报错也不发事件 |
| `(*Item) Withdraw()` | 处于 Pending | `ItemWithdrawn`。已认领时返回 `ErrItemClaimed` |
| `(*Item) Claim(run, at Boundary)` | 处于 Pending 且 `Claimable(at)` 为真 | 记下 ClaimedBy=run，成为 `ItemsClaimed` 中的一项 |

Pending 是待处理状态。Promote 把排队的回合改成“立即发送”。

```mermaid
stateDiagram-v2
    [*] --> Pending: NewItem
    Pending --> Pending: "Promote（Queued 改为 SendNow）"
    Pending --> Claimed: Claim
    Pending --> Withdrawn: Withdraw
    Claimed --> [*]
    Withdrawn --> [*]
```

**Question（聚合）**：结构化问题和挂载审批共用这一个聚合，用 Kind 区分。两者的生命周期、在场计时、结算后唤醒、去重键都完全一样。不同的只有答案的形状和超时的默认值（D-inbox-4）。

不变式：

- `(RunID, ToolCallID)` 唯一，即一次工具调用只对应一个问题。接管后重跑 Ask，拿到的还是同一个 Question，用户已经给的答案不会丢（D-inbox-6）。
- Owner、RootBranch、RootRunID 在 Ask 时多抄一份写入行上，之后不能改。Root 指最顶层的那个分支和 run。作答、查询、结算都按行上的 Owner 鉴权，不回头查 run（D-inbox-19）。根 run 自己提问时，RootBranch 就等于 Branch（D-inbox-14）。
- Kind 只能是 `Question` 或 `Approval`。它在 Ask 时取自 AskIntent，之后不能改。
  - Kind=Question：有 1 到 4 个 Prompt（小问题），每个 Prompt 有 2 到 4 个选项，选项标签互不相同，Subject 为空。
  - Kind=Approval：只带一个 ApprovalSubject（审批对象）。Subject 等于它的 Target（MachineID 字符串），而且不能为空（D-inbox-26）。
- 进入 Settled（已结算）后，结局 Outcome 不再改变。重复提交同一个答案，算一次成功；提交不同的答案，返回 `ErrQuestionSettled`。
- 审批结论 Decision 不单独存。它只由 `DecisionOf(Kind, Outcome)` 算出来。Kind=Question 时，Decision 永远是 None（D-inbox-27）。
- 截止时间 Deadline 只能往后推。TimeOut 要求 `now >= Deadline`。
- 离开策略 AwayPolicy 在 Ask 时从 RunConfig 拍一份快照，之后固定不变。用户是否在场，按 `(Owner, RootRunID)` 计算。

命令：

| 命令 | 结局与 Decision（Approval） |
|---|---|
| `Ask(id, s AskSpec, p Presence, now)` | 先做三步校验，再算初始 Deadline，产出 `QuestionAsked`（见表下） |
| `(*Question) Answer(a, now)` | `Answered`。Approve 得到 Approved，Deny 得到 Denied |
| `(*Question) TimeOut(now)` | `TimedOut`。Approval 按 Deny 处理，Decision=TimedOut（D-inbox-5）。没到期返回 `ErrNotDue` |
| `(*Question) Supersede(by ItemID)` | `Superseded{by}`，Decision=None。by 为零值表示不是被用户回合替代，例如释放操作 |
| `(*Question) Abandon(r)` | `Abandoned`，Decision=None，不唤醒任何 attempt |
| `(*Question) Reschedule(d)` | 只接受更晚的 d，返回 changed。app 只在 changed=true 时改期 deadline 项 |

`Ask` 的步骤：先校验身份字段，再校验 Prompts 或 Subject，然后校验 p 的键等于 (s.Owner, s.RootRunID)。都通过后，用 `AwayDeadline` 算出初始 Deadline，产出 `QuestionAsked`。

```mermaid
stateDiagram-v2
    [*] --> Pending: Ask
    Pending --> Pending: "Reschedule（Deadline 后移）"
    Pending --> Answered: Answer
    Pending --> TimedOut: "TimeOut（已到期）"
    Pending --> Superseded: Supersede
    Pending --> Abandoned: Abandon
    Answered --> [*]
    TimedOut --> [*]
    Superseded --> [*]
    Abandoned --> [*]
```

审批超时一律当作拒绝。审批保护的是“挂载用户的电脑”这件事。用户不在场时放行，就等于越过了用户的授权（D-inbox-5）。

**Presence（聚合）**：记录用户是否在场。键是 `(Owner, RootRunID)`，只存一个过期时刻 ExpiresAt，不区分设备。

- `Extend(now)` 把 ExpiresAt 设为 `max(ExpiresAt, now+30s)`，所以 ExpiresAt 只增不减。多台设备的心跳不管按什么顺序到达，结果都一样。因此 data 层用 GREATEST upsert（插入或取较大值更新），不需要 version CAS（D-inbox-7）。
- `PresentAt(now)` 在 `now < ExpiresAt` 时为真。没有“主动离开”这个动作，过期就算离开。
- 键里带着 Owner。即使有人伪造 RootRunID，心跳也只会写到他自己的行，影响不到别人的问题（D-inbox-22）。

**视图**（只读，不是聚合）：

- `BranchQueue`：某个分支所有 Pending 的 Item，按 Seq 从小到大。输入认领、唤醒判断、客户端展示都读它。面向用户的查询按 (Owner, Branch) 过滤。
- `PendingQuestions`：有 `ByBranch(b)` 和 `ByRootRun(owner, root)` 两种查法。ByBranch 同时匹配 `q.Branch==b` 和 `q.RootBranch==b`。所以用户在根分支上发的回合，能替代子 agent 提的问题（D-inbox-14）。中间分支上的回合不替代孙分支的问题，因为用户在那里看不到这个问题。
- `ApprovalsBySubject`：只含 Kind=Approval 的行，按 (Owner, Branch, Subject) 查。“最新一条”按 AskedAt 降序取；AskedAt 相同时按 QuestionID 降序，保证结果确定（D-inbox-28）。

#### 1.2 值对象

值对象是只看内容、没有自己身份的小数据类型。

| 值对象 | 内容 |
|---|---|
| `ItemID` / `QuestionID` | 本上下文的 ID，解析方式与 kernel 一致 |
| `ItemKind` | `Turn` \| `TaskNotice` |
| `Mode` | `Queued`：当前 run 结束后作为新回合。`SendNow`：在下一个回合屏障并入当前 run |
| `Content` | 文本加 files 键列表，只存键不存字节。TaskNotice 的 Content 是 ExecID 加结局摘要 |
| `IdempotencyKey` / `Seq` | 在 Owner 范围内去重的键 / 分支内的认领顺序号，由 data 层分配 |
| `Boundary` | `RunStart` \| `RoundBoundary` |
| `QuestionKind` / `Subject` | `Question` \| `Approval` / MachineID 字符串 |
| `Prompt` / `Option` | header、问题文本、2 到 4 个 Option、MultiSelect、AllowOther / 标签（在 Prompt 内唯一）加说明 |
| `Answer` | 每个 Prompt 一个 Selection（所选标签的集合，或 Other 自由文本）。Approval 的 Answer 带 Verdict |
| `ApprovalSubject` | Kind（目前只有 MountMachine）、Target（MachineID）、可选的 Scope（Once \| Session） |
| `Verdict` | `Approve(scope)` \| `Deny` |
| `Outcome` | `Answered{Answer\|Verdict}` \| `TimedOut` \| `Superseded{ItemID}` \| `Abandoned{reason}` |
| `Decision` | `Approved` \| `Denied` \| `TimedOut` \| `None` |
| `ApprovalRef` | `{Question, Run, ToolCallID}`，environment 用它把审批和事实对上 |
| `ApprovalState` | `None` \| `Pending` \| `Approved{Scope}` \| `Denied` \| `TimedOut` \| `Void` |
| `AwayPolicy` | AwayTimeout |
| `AskIntent` | 工具编码进 `tool.Deferred` 的内容，只有 Kind 加 Prompts 或 Subject，不带身份 |
| `AskSpec` | Owner、Branch、RootBranch、RunID、RootRunID、ToolCallID、AwayPolicy 加 AskIntent |
| `PresenceKey` | `(Owner, RootRunID)` |

几个词的意思：`RunStart` 是一次 run 刚开始，`RoundBoundary` 是两轮之间的回合屏障。

#### 1.3 领域服务（纯函数）

这些规则写成不读写数据库的纯函数：

- `OwnedBy(rowOwner, caller) bool`：Item 和 Question 的鉴权只用这一条规则。不匹配时 app 返回 `ErrNotFound`，不区分“无权”和“不存在”。
- `Claimable(i, at)`：在 RunStart，所有 Pending 的 Item 都能认领。在 RoundBoundary，只有 SendNow 的 Turn 和 TaskNotice 能认领。Queued 的 Turn 留给本次 run 结束后的新 run（D-inbox-3）。
- `SelectClaimable(items, at)`：用 Claimable 过滤，再按 Seq 排序，得到一次认领的那一批。
- `AwayDeadline(p, askedAt, pol)`：返回 `max(askedAt, p.ExpiresAt) + pol.AwayTimeout`。也就是从“提问时刻”和“在场过期时刻”里较晚的那个开始，再等 AwayTimeout。
- `ValidateAnswer(q, a)`：检查四点。答案个数等于 Prompt 个数；所选标签存在；非 MultiSelect 只选一个；选 Other 时 AllowOther 为真。Approval 必须带 Verdict。
- `SupersededBy(i, pending)`：如果 i 是 Turn，找出同一 Owner 下、Branch 或 RootBranch 等于 i.Branch 的 Pending 问题。结果不为空时，同时返回一份 Mode 改成 SendNow 的 Item。TaskNotice 不替代任何问题，原样返回。
- `Wakes(items)`：分支空闲、又有 Pending 的 Item 时，需要唤醒。
- `DecisionOf(kind, o)` 和 `ApprovalStateOf(q)`：Decision 和 ApprovalState 只能从这两个函数得到。

#### 1.4 领域事件

领域事件是聚合状态变化时产出的记录。它们不再写成事实（M59）：在同一个事务里，要么交给 activity 更新列表，要么交给“问题已结算”登记点。

| 事件 | 载荷 | 在同一个事务里交给谁 |
|---|---|---|
| `ItemQueued` | item、owner、branch、kind、mode（最终值）、seq | activity（排队数）。run.wake 由放入收件箱的那个 run 事务自己入队（D-r1-8） |
| `ItemPromoted` | item、branch | 不交给谁。send-now 的结果已记在 execution 的交付模式里 |
| `ItemWithdrawn` | item、owner、branch | activity |
| `ItemsClaimed` | branch、run、按 Seq 排序的 []ItemID | activity，用它减少排队数（D-inbox-17） |
| `QuestionAsked` | question、owner、branch、rootBranch、run、rootRun、kind、subject、deadline | activity |
| `QuestionSettled` | question、owner、run、toolCallID、kind、subject、outcome、decision | activity，以及“问题已结算”登记点（见表下） |

“问题已结算”登记点目前有两个登记方，host 收集后交给 inbox。run 在 outcome 不是 Abandoned 时入队 run.wake 唤醒 attempt。environment 按 Decision 入队 env.mount 落地审批。这是这一步的过渡做法：3.3 把作答归到 run、3.7 删掉 env.mount 后，这个登记点一起删掉（D-r1-7）。Decision 由 inbox 按 domain 规则算好再交出去，登记方不从 Outcome 自己推（D-inbox-31）。

#### 1.5 领域错误

- `ErrEmptyContent`
- `ErrNoOwner`
- `ErrDuplicateItem`：app 当作幂等成功，即同一条重发只算一次。
- `ErrNotPromotable`
- `ErrItemClaimed`
- `ErrItemWithdrawn`
- `ErrNotClaimable`
- `ErrNoToolCall`
- `ErrInvalidPrompts`
- `ErrInvalidSubject`
- `ErrPresenceMismatch`
- `ErrInvalidAnswer`
- `ErrQuestionSettled`
- `ErrNotDue`：触发 Rearmed（重新排期）。
- `ErrDeadlineBackward`

### 2. 用例

用例是一个完整的操作，比如“把一条消息放进队列”。分三类：

- 事务片段：签名为 `(ctx, r Repos, ...)`。自己不开事务，由开事务的上层用例（run，含它的 loop；tools）经 inbox 的 Binder 绑到自己的事务上调用，一起提交（D-r3-1）。
- 独立命令和查询：服务用户的请求入口。持有 `store.DB`，自己 `InTx`，在事务里 Begin 列表收集、经 Binder 拿 Repos，最后一步 Flush（D-r3-3、D-r3-14）。遇到 ErrVersionConflict 时 fn 重跑一次，之后原样返回错误；这条规则写在原来经 Atomic 开事务的每个用例里（撤回、作答、心跳、超时、清理等），次数和原来一样。
- job：由 worker 处理器调用，是后台定时任务。

| 名称 | 类型 | 输入 | 输出 | 端口 |
|---|---|---|---|---|
| `EnqueueIn` | 事务片段 | ctx、r、now、NewItem{Owner, Branch, Kind, Content, Mode, Key} | `(Item, inserted bool, error)` | Items、Questions、Listing、Settled |
| `PromoteIn` | 事务片段 | ctx、r、ItemID | error | Items |
| `ClaimIn` | 事务片段 | ctx、r、branch、run、Boundary | `[]Item`（按 Seq 排序） | Items、Listing |
| `WakeableIn` | 事务片段（查询） | ctx、r、branch | bool | Items |
| `AskIn` | 事务片段 | ctx、r、now、AskSpec | Question | Presence、Questions、Deadlines、Listing |
| `ReadAnswerIn` | 事务片段（查询） | ctx、r、run、toolCall | `(Question, error)` | Questions |
| `SupersedeIn` | 事务片段 | ctx、r、QuestionID | error | Questions、Listing、Settled |
| `SettleIn` | 事务片段 | ctx、r、now、run、toolCall、Outcome | error | Questions、Listing、Settled |
| `AbandonRunQuestionsIn` | 事务片段 | ctx、r、run | error | Questions、Listing、Settled |
| `WithdrawItem` | 命令 | Principal、ItemID | error（404 / 409） | DB、Binder、Items、Listing |
| `AnswerQuestion` | 命令 | Principal、QuestionID、Answer | Outcome | DB、Binder、Questions、Listing、Settled、Clock |
| `Heartbeat` | 命令 | Principal、root RunID | error | DB、Binder、Presence、Questions、Deadlines、Clock |
| `TimeOutQuestion` | job（`inbox.question-deadline`） | QuestionID | Done \| Rearmed | DB、Binder、Questions、Deadlines、Listing、Settled、Clock |
| `Purge` | job（`inbox.purge`，周期运行） | 保留期 | error | DB、Binder、Items、Questions、Presence、Clock |
| `ForgetBranches` | 事务片段（删分支事务里调） | ctx、r、[]BranchID | error | Items、Questions |
| `ListQueue` | 查询 | Principal、branch | `[]Item` | Reader |
| `PendingQuestions` | 查询 | Principal、root | `[]Question` | Reader |
| `LatestApproval` | 查询 | ctx、owner、branch、subject | `(ApprovalRef, ApprovalState, error)` | Reader |

Principal 是发起请求的用户身份。

关键步骤：

- **EnqueueIn**：先 `InsertIfAbsent`（不存在才插入）。只有 inserted=true，也就是真插进了新行，才去替代问题。同一个键的重试不是新回合。如果重试也去替代，就会把之后新问出的问题错误地结算成 Superseded（D-inbox-20）。
  - 如果是 Turn：用 `SupersededBy` 找出要替代的问题，逐个 Supersede 并 Save。最后把 ItemQueued 和对应的 QuestionSettled 交给 activity，并对每个结算调“问题已结算”登记点。
  - EnqueueIn 是唯一往队列写入的函数。调它的有 run.Send、send-now、tools.await 的后台结果落地和运行结束（D-inbox-16、D-inbox-24）。
- **ClaimIn**：先取 `Pending(branch)`，再 `SelectClaimable`，然后对每条执行 `Claim` 加 `Save(version)`。版本号冲突会让整个事务失败，由调用方重试。
- **WakeableIn**：只靠它，关不掉一个竞态窗口：run 正在结束，同时又有新输入入队。唤醒的保证由 run 负责，run 持有一个按分支算出固定 ID 的 wake 项（D-inbox-15）。
- **AskIn**：先读 `Presence.Get(spec.Owner, spec.RootRunID)`，再执行 `domain.Ask` 和 `InsertIfAbsent`。
  - 行已存在：返回已有的问题，不改期，也不交给 activity。
  - 新插入：在同一事务里执行 `Deadlines.Schedule`，并把 QuestionAsked 交给列表收集。
  - 唯一调用方是 `inbox/tool.Ask`。后者只在 round 提交的 fence Tx 里被 RecordResults 调用（D-inbox-23）。
- **SettleIn**：按结局种类分派到 domain 的 Answer、TimeOut、Supersede 或 Abandon。app 不直接写 Outcome 列（D-inbox-29）。如果已经是相同结局，返回 nil，不写入，也不交列表条目、不调 OnSettled。
- **AnswerQuestion**：Get 之后先比对 Owner，再执行 Answer、Save，交给 activity，调“问题已结算”登记点。它不写分支，也不启动 run。run 登记的回调在同一个事务里入队 run.wake，由 WakeParkedOnSettle 唤醒停靠的 attempt。
- **Heartbeat**：不做存在性鉴权。`Presence.Extend` 之后值没变，就直接结束。值变了，只对 `PendingByRootRun(p.Owner, root)` 重算截止时间。只有 Reschedule 返回 changed=true 的问题，才执行 Save 和改期。
- **TimeOutQuestion**：问题不存在或已结算，返回 Done。遇到 `ErrNotDue`（还没到期），就在同一事务里改期到 q.Deadline，结果为 Rearmed。如果这里记成完成，之后就没人再给它排期，问题会永远停在 Pending（D-inbox-25）。
- **Purge**：每批一个短事务，删除两类数据：
  - 超过保留期（默认 7 天）的 Claimed/Withdrawn 条目和 Settled 问题；
  - 过期超过 1 小时的 presence 行。

  Pending 的条目和问题永远不清理。
- **LatestApproval**：跳过 Superseded 和 Abandoned 的行。这些行没有给出任何决定，不能抹掉此前有效的批准。没有符合条件的行时，返回 `(零值, ApprovalNone, nil)`。没有审批是正常状态，不是错误（D-inbox-30）。

### 3. 端口与契约

端口是 inbox 自己声明“我需要什么能力”的接口，由适配器提供实现。下面是全部端口，代码原样：

```go
package app

// 独立命令持有 store.DB，自己 InTx；遇到 ErrVersionConflict 时 fn 重跑一次，之后原样返回错误（原 Atomic 的规则，次数不变）。
// 事务片段不开事务（嵌套会返回 ErrNestedTx）。

// Binder 返回绑定 tx 的 Repos，只在 tx 存活期间有效；inbox/data 的 Bind 就是它，由 host 注入（D-r3-3）。
// l 是开事务的一方用 activity/app 的 Begin 拿到的这次事务的列表收集，由开事务的一方最后一步 Flush（D-r3-14）。
type Binder func(tx store.Tx, l *actapp.Listing) Repos

// Repos 的所有成员绑定同一个 Tx。
type Repos struct {
	Items     ItemRepo
	Questions QuestionRepo
	Presence  PresenceRepo
	Deadlines DeadlineScheduler
	Listing   *actapp.Listing
	Settled   []OnSettled
}

// ItemRepo 靠 (owner, idem_key) 唯一索引去重。Seq 用自增列分配。Save 按 version 做 CAS。
type ItemRepo interface {
	InsertIfAbsent(ctx context.Context, it domain.Item) (stored domain.Item, inserted bool, err error)
	Get(ctx context.Context, id domain.ItemID) (domain.Item, int64, error)
	Save(ctx context.Context, it domain.Item, version int64) error
	Pending(ctx context.Context, b kernel.BranchID) ([]domain.Item, error)
	ForgetBranches(ctx context.Context, bs []kernel.BranchID) error
	PurgeTerminal(ctx context.Context, before time.Time) (int, error)
}

// QuestionRepo 以 (run_id, tool_call_id) 唯一。Kind 和 Subject 写入后不可修改。
// PendingByBranch 匹配 Branch==b 或 RootBranch==b。并发结算靠 version CAS，只有一个成功。
type QuestionRepo interface {
	InsertIfAbsent(ctx context.Context, q domain.Question) (domain.Question, bool, error)
	Get(ctx context.Context, id domain.QuestionID) (domain.Question, int64, error)
	GetByCall(ctx context.Context, run kernel.RunID, toolCall string) (domain.Question, int64, error)
	Save(ctx context.Context, q domain.Question, version int64) error
	PendingByBranch(ctx context.Context, b kernel.BranchID) ([]domain.Question, error)
	PendingByRun(ctx context.Context, run kernel.RunID) ([]domain.Question, error)
	PendingByRootRun(ctx context.Context, o kernel.OwnerID, root kernel.RunID) ([]domain.Question, error)
	ForgetBranches(ctx context.Context, bs []kernel.BranchID) error
	PurgeSettled(ctx context.Context, before time.Time) (int, error)
}

// PresenceRepo 没有行时 Get 返回零值。Extend 做 GREATEST/MAX upsert，可交换，不需要 CAS。
type PresenceRepo interface {
	Get(ctx context.Context, o kernel.OwnerID, root kernel.RunID) (domain.Presence, error)
	Extend(ctx context.Context, o kernel.OwnerID, root kernel.RunID, until time.Time) (domain.Presence, bool, error)
	PurgeExpired(ctx context.Context, before time.Time) (int, error)
}

// DeadlineScheduler 与业务写入在同一 Tx 内执行，DedupeKey=QuestionID。inbox/worker 用 work/app 的事务内写入实现它
// （inbox.question-deadline 是 inbox 自己的 kind），host 只把它交给 Bind。
// Reschedule 对 Scheduled/Parked 的项设置 Due，对 Running 的项设置 RerunAt；
// 遇到 ErrNotFound 或 ErrTerminal 时以同一 DedupeKey 重新 Enqueue，终态项不复活。
type DeadlineScheduler interface {
	Schedule(ctx context.Context, q domain.QuestionID, at time.Time) error
	Reschedule(ctx context.Context, q domain.QuestionID, at time.Time) error
}

// 列表：ItemQueued、ItemWithdrawn、ItemsClaimed、QuestionAsked、QuestionSettled 由 inbox 自己翻成 activity/domain 的条目，
// 交给 Repos.Listing（原 run/commit 的 listing_translate.go 里 inbox 的部分）。Flush 返回错误时整个事务回滚。

// OnSettled 是 inbox 声明的“问题已结算”登记点（D-r1-7，原 run/commit 的 settled.go）。每条结算路径在同一个 Tx 里
// 按登记顺序调每个登记方一次，tx 是这次事务的句柄。登记方（run、environment）守 D-int-40：只写自己的表或入队带去重键的工作项，
// 不开事务，不做 I/O；出错时整个事务回滚。host 收集登记方，交给 Bind（D-r3-10）。
type OnSettled func(ctx context.Context, tx store.Tx, s Settled) error

type Settled struct {
	Question domain.QuestionID; Owner kernel.OwnerID; Run kernel.RunID; ToolCallID string
	Branch kernel.BranchID; Kind domain.QuestionKind; Subject string; Outcome domain.Outcome; Decision domain.Decision
}

// Reader 经 store.DB.Read 读一致快照，按行上的 Owner 过滤，只服务展示和查询，不用于唤醒判断。
type Reader interface {
	Queue(ctx context.Context, o kernel.OwnerID, b kernel.BranchID) ([]domain.Item, error)
	PendingQuestionsByRoot(ctx context.Context, o kernel.OwnerID, root kernel.RunID) ([]domain.Question, error)
	LatestApproval(ctx context.Context, o kernel.OwnerID, b kernel.BranchID, subject string) (domain.ApprovalRef, domain.ApprovalState, error)
}

// Clock 是 kernel.Clock 的方法子集。app 不持有 Clock，时间作为参数传给 domain，回放时换成逻辑时钟。
type Clock interface {
	Now() time.Time
}
```

谁来实现这些端口：

- `Binder`（`Repos` 里的 `ItemRepo`/`QuestionRepo`/`PresenceRepo`）和 `Reader`：由本上下文的 data 适配器实现，host 注入。
- 列表收集：`activity/app` 的类型，inbox 直接 import（activity 在 L1）。
- `OnSettled`：登记方是 run 和 environment，它们在更高层，host 收集后交给 Bind；inbox 不 import 它们。
- `DeadlineScheduler`：由 inbox/worker 实现。
  - `Schedule` 调 work/app 的 `EnqueueTx(tx, ...)`。
  - `Reschedule` 调 work/app 的 `RescheduleTx(tx, ItemRef{inbox.question-deadline, QuestionID}, at)`。
- `Clock`：由 seam 提供，wall（真实时钟）或 logical（逻辑时钟）二选一。

没有事实，也就没有事实的版本升级和 `app.DecodeFact`：变化在同一个事务里以 Go 类型交出去，字段改了直接编译失败。

inbox 条目在执行流里的编码（`inbox_delivered`、`inbox_withdrawn`、客户端 id、提醒的显示）也在 inbox/app（原 run/commit 的 inboxevents.go），开事务的上层用例写流时调它。

### 4. 入口

- **inbox/httpapi**（HTTP 接口）：

  | 路由 | 用例 |
  |---|---|
  | `DELETE /inbox/{item}` | WithdrawItem |
  | `GET /branches/{b}/inbox` | ListQueue |
  | `GET /runs/{root}/questions` | PendingQuestions |
  | `POST /questions/{q}/answer` | AnswerQuestion |
  | `POST /runs/{root}/presence` | Heartbeat（会话可见时约每 10 秒一次） |

  撤回成功或重复撤回都返回 204，条目已被认领时返回 409，条目不存在或不属于本人时返回 404。队列和提问路由遇到内部错误时都返回 500，具体原因只写进服务端日志。

  用户身份 Principal 来自 host 挂上的 identity 中间件。这里没有发消息的入口。发消息只有一条路：run 的 `POST /branches/{b}/messages`。分支忙不忙由数据库在事务里判断。空闲分支收到消息时，在同一个事务里完成准入（D-inbox-16）。准入是决定“这次运行能不能开始”的那一步。

- **inbox/tool**（给模型用的工具）：`ask_user_question` 实现了 `toolrt.Tool` 和 `toolrt.Intent`，`Traits.Idempotent=true`，只在这里注册。
  - `Intent()` 只校验提示，返回 `tool.Deferred`，不写任何东西。
  - `InvokableRun` 被调用时返回 `ErrIntentOnly`。
  - 导出 `Ask` 和 `Result`。Ask 解码 Intent 后调 `app.AskIn`。Result 把 Outcome 渲染成工具结果。
  - Intent 有两种来源：一是结构化提示；二是审批，由 run 的 loop 把 `ErrAwaitingApproval{Subject}` 转成 Intent。

- **inbox/worker**（后台处理器）：job 处理器 `TimeOutQuestion` 和 `Purge`。原来的尾随处理器 `OnBranchesDeleted` 删掉了，ForgetBranches 改在删分支的事务里直接调（D-r1-8）。

- **给上层直接调用**：这些不是入口，是更高层的用例在自己的事务里调的。包括全部事务片段、`inbox/tool.Ask`/`Result`、`app.LatestApproval`。上层经 inbox 的 Binder 拿到绑定自己事务的 Repos（D-r3-1）：

  | 谁开事务 | 调用的 inbox 片段 |
  |---|---|
  | run 的 run.Send | EnqueueIn |
  | run 的 send-now（B 组，R4 前在 run/commit） | PromoteIn |
  | run 的 loop 的输入认领 | ClaimIn |
  | run 的 loop 的 round 提交 | tool.Ask（RecordResults）、SettleIn |
  | run 的 ReleaseTx（B 组） | SupersedeIn |
  | tools/app 的后台结果落地 | EnqueueIn（TaskNotice） |
  | run 的运行结束（B 组） | EnqueueIn（委派通知）、AbandonRunQuestionsIn、WakeableIn |
  | run/app 的删分支 | ForgetBranches |
  | run 的 loop 的 SettlementReader | ReadAnswerIn |
  | environment 的 Approvals.Latest | LatestApproval |

```go
package tool

func Ask(ctx context.Context, r app.Repos, now time.Time, ref AskRef, d tool.Deferred) (domain.Question, error)
func Result(q domain.Question) (toolrt.Outcome, bool)
```

### 5. 数据适配器

`inbox/data` 的 SQL 只写一份，两种数据库通用。引擎之间的差异由 `store.Pick` 挑选，包括 `ON CONFLICT DO NOTHING RETURNING`、PG 的 `GREATEST` 与 SQLite 的 `MAX`、自增列。部署时 PG 和 SQLite 二选一。

| 表 | 键与索引 |
|---|---|
| `inbox_items` | 唯一键 (owner, idem_key)。含 owner、seq（自增）、version |
| `inbox_questions` | 唯一键 (run_id, tool_call_id)。列和索引见表下 |
| `inbox_presence` | 主键 (owner, root_run) |

`inbox_questions` 的列：owner、branch、root_branch、root_run、kind、subject、deadline、outcome、version。索引：root_branch、run_id、(owner, root_run)、(owner, branch, subject)。

迁移以 `store.Migrations` 导出，分别放在 `migrations/pg` 和 `migrations/sqlite`。kind、subject 两列和新索引按 expand 方式加入。

仓储契约测试用 `storetest/matrix.Run` 在两种引擎上都跑一遍。契约测试是所有实现都必须通过的同一套测试。覆盖这些场景：

- 重试同一个键，不替代问题。
- ErrNotDue 之后改期。
- 别人 Owner 的行，读不到也改不了。
- LatestApproval 跳过 Superseded 和 Abandoned，没有行时返回 ApprovalNone。
- SettleIn 和 AbandonRunQuestionsIn 重放时不写入，也不交列表条目、不调 OnSettled。
- 独立命令遇到一次版本冲突时重跑 fn，第二次冲突原样返回（原 InboxAtomic 的测试，搬来后断言不变）。
- 每条结算路径提交后，登记方入队的工作项可见；回滚后都不存在。

### 6. 包与允许的 import

| 包 | 允许 import |
|---|---|
| `inbox/domain` | stdlib、kernel、纯语言包 |
| `inbox/app` | stdlib、kernel、store（只用不透明的事务句柄和 DB）、activity/app 与 activity/domain（列表收集和条目）、inbox/domain |
| `inbox/data` | stdlib、kernel、store、inbox/app、inbox/domain |
| `inbox/httpapi` | net/http、kernel、inbox/app、inbox/domain（只用于错误映射） |
| `inbox/tool` | kernel、tool、toolrt、eino 的 schema 与 components/tool、inbox/app、inbox/domain |
| `inbox/worker` | kernel、store（只用事务句柄）、work/app、work/domain、inbox/app、inbox/domain |

语言包是好几个上下文都要用的公共类型。

inbox 只向下 import activity（L1）和 work（L1）的 app、domain，不 import 同层和更高层的上下文。host 在 main 里只做构造和收集：

- 构造 data/sql，把 Bind 和 inbox/worker 的 DeadlineScheduler 注入给 app；
- 收集 OnSettled 的登记方（run、environment）。

inbox 不尾随任何事实。依赖方向由 archtest 检查（05-layout 第 2 节）。

```mermaid
flowchart TB
    subgraph entries["入口"]
        http["inbox/httpapi"]
        tool["inbox/tool<br/>ask_user_question"]
        worker["inbox/worker<br/>job"]
    end
    app["inbox/app<br/>用例、事务片段、端口、登记点"]
    domain["inbox/domain<br/>Item、Question、Presence、规则"]
    data["inbox/data<br/>Bind、Reader"]
    store["store"]
    kernel["kernel"]
    host["host<br/>构造、注入 Bind<br/>收集 OnSettled"]
    upper["上层用例<br/>run（含 loop）、tools"]
    act["activity/app<br/>列表收集"]
    work["work/app"]
    http --> app
    tool --> app
    worker --> app
    app --> domain
    data --> app
    data --> domain
    data --> store
    domain --> kernel
    upper --> app
    app --> act
    worker --> work
    host -.-> data
    host -.-> tool
    host -.-> worker
```

### 7. 待确认的不一致

源数据里有两处不一致。本节已经按较新的决策统一：

- **LatestApproval 没有记录时返回什么。** ApprovalsBySubject 视图的说明写的是“没有审批时 app 返回 ErrNotFound”。`D-inbox-30` 规定返回 `(零值, ApprovalNone, nil)`。本节采用 D-inbox-30。
  - 由此带出一个问题：`ApprovalState.Void` 在 LatestApproval 里不会出现，因为被替代或放弃的行已经跳过了。它只在对单个 Question 调 `ApprovalStateOf` 时才有意义。如果 environment 只用 LatestApproval，可以考虑删掉 Void。
- **决策编号重复。** D-inbox-13/14/19/20/21/22/23/24/25/26/27/28 都有重复定义。本节引用的是每个编号的最终含义：
  - D-inbox-19 指鉴权；
  - D-inbox-20 指先去重、后替代；
  - D-inbox-25 指 ErrNotDue 后改期；
  - D-inbox-26 指 Subject 列；
  - D-inbox-27 指 Decision 取零值；
  - D-inbox-28 指 LatestApproval 的“最新”。

  汇总时需要按 D-int-22 重新编号。
