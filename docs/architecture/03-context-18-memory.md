## 上下文 memory（记忆）

> **新一代设计见 [`memory-v2.md`](memory-v2.md)**：Mochy Memory v2 将记忆重构为「真实 Markdown 知识库（`global/` + `sections/`）+ 通用单文件工具直达云空间（`Grep` 留给执行环境）+ 极简标记隐藏图书管理员 `run` + 轻状态表」架构，并包含两版本平滑回滚方案与 PR 4 集成蓝图。本文件保留早期设计与现行流水线参考，不再删除。

> 负责人 12-04 改定（记忆 v2 一期）：Agent 预设可勾选常驻分区，只管开局载入它们的摘要；Chat 模式的请求不带记忆、不做预召回，Chat 对话照常被学习。详见 `memory-v2.md` §2、§3.2 的改定注和 `docs/decisions.md`。
>
> 后续改定（移除污染门控与图书管理员源上下文）：已移除外部内容污染门控（不再因访问网页/外部工具拉黑分支、禁写记忆根或撤回卡片，仅保留显式关闭记忆 `ModeDisabled` 的 `closed` 语义与回滚兼容 `tainted` 列）；后台图书管理员改为接收隔离的源对话系统提示、开局上下文（不含 `MemoryFragments`）、中途规则变更及工具外部来源标注，在提示词规则下自行辨别外部不可信数据。详见 `memory-v2.md` §5.3、§6.2 及 `docs/decisions.md`。

> MP-39（11-08）按负责人 11-07 的决定改为一比一复刻 Codex v2（旧系统 internal/memories），本节下文描述的新系统自有设计（观察日志、游标、Lane、文档头、Epoch 重置、注入戳）已整块删掉，只作历史参考；现行形状见 06-decisions 的 D-mp39-1 到 D-mp39-12，代码在 `internal/memory`：`domain` 是模板、取材、脱敏、摘要校验、记忆文件和工具、内存工作区和 diff；`app` 是开关、每个 run 的用法与作为 system 指令给模型的上下文（`inject.Instructor`）、四个工作项（generate、stage1、consolidate、reset）和它们在 work 上的调度、readiness、reset；`data` 是状态表和云空间、会话的适配；`data/llm` 是两次内部模型调用；`tool` 是 `memories_*` 工具；`worker` 是工作项登记。memory 在 L8。

> M59 第 3 步（arch-round2 3.2，11-06 定，代码由 r3-handle 落地，r3-move 只落了一部分，未落的见 D-r3-16）对本节的统一改写，正文里旧写法以这里为准：本上下文的 `Atomic` 删掉，独立命令在用例里持有 `store.DB` 直接 `InTx`；data 层导出 `Bind(tx)` 和 `ReadBind(snapshot)`，经 `store/query` 跑 SQL，app 只持有和往下传不透明句柄（D-r3-2、D-r3-3）；追加不带围栏参数，围栏在开事务时用 `Fenced` 声明（D-r3-4）；对下层的读写直接 import 下层的 app 和 domain，用下层的类型，原来“由使用方声明、host 适配”的端口和翻译删掉，只留真有多个实现的和登记点（D-r3-1、D-r3-8）；worker 包导出完整的工作项登记，host 只收集（D-r3-10）；调参常数放在本上下文的 domain（D-r3-12）。 本上下文特有：memory 登记 run/app 的“运行结束”登记点，经 memory/worker 导出完整的工作项登记。

memory 负责“记住用户”：按用户从对话里学习，把学到的整合成一份记忆文档，在下次对话时注入，也支持重置。下文的 Owner 指记忆的主人，也就是某个用户。

memory 和核心只有三处接口：

- 登记到 run 声明的“运行结束”登记点。登记点是下层声明的一个有类型的回调位置：run 在运行结束的事务里调它，memory 在同一个事务里入队这次运行的提取工作项（M59，D-r1-5）。原来尾随 conversation 和 run 的事实，这条路删掉了。
- 实现 `inject.Contributor`，由 host 登记给 run 的 loop。host 是把各上下文组装起来的地方；loop 是跑模型调用和工具调用的循环（原 agentloop，D-r4-17）。memory 和 run 同在 L7，互不 import：memory 只实现 L0 `inject` 包里的接口，是向下登记，不是向上调用。这条还没接，今天唯一的贡献方是 tools 的待办提醒。
- 实现 `toolrt.Tool`，注册成记忆工具，让模型自己读写记忆。

核心不反向依赖 memory，所以整个 memory 可以关掉，以后也可以换成通用检索。整合任务被接管时，从头重跑。

本节按任务说明直接读了 `memory.json`，没有读其他设计文件。战术 JSON（下文叫战术稿）里有几处前后不一致，本节已经统一成一种写法。改动列在末尾的“本节对战术稿的统一”里，供你逐条反驳。

### 1. 领域层 memory/domain（纯业务规则）

#### 1.1 聚合、日志和视图

聚合是一组要一起修改、一起守规则的数据。下面每一项都先说它是什么，再列字段、必须一直成立的规则（不变量）、命令和状态。

**MemorySettings**：记忆设置。每个 Owner 一份，是聚合。

- 字段：`Enabled`、`Epoch`、`ResetAt`、`ResetHead`。`Epoch` 是重置代数，每重置一次加一。
- 不变量：
  - `Epoch` 只增不减。代数比当前小的观察和 MemoryDocHead（记忆文档的当前版本指针，见下文），都当作空。
  - 已经写进对话历史的注入节点，不在这里判定。BuildInjection 会在下一次 run 开始时追加一个覆盖节点，让它失效。
  - 关闭（`Enabled=false`）时：不提取、不注入，记忆工具也不能用。已有内容保留，重新打开后可以恢复。
  - 重置只写一次数据库：`Epoch+1`，同时记下 `ResetHead`，也就是当时 ObservationLog（观察日志）的末尾位置。
  - 正确性不依赖存文档的文件（blob）删没删，所以没有“重置中”（Resetting）这个中间状态。
- 命令：
  - `Enable(now)` 和 `Disable(now)`：状态真的变了才产生 PrefChanged；没变就不写库。
  - `Reset(now, logHead)`：`Epoch+1`，记下 `ResetAt` 和 `ResetHead=logHead`，产生 MemoryReset 和 PrefChanged。
  - `Readiness(extractModelAvailable) Readiness`：纯函数，只算不写。
- 状态：只有关（Off）和开（On）两种，可以互相切换。两种状态下都能重置；重置只让 Epoch 加一，不改开关。

**ExtractionCursor**：提取游标，记录一个分支的对话已经学到哪了。每个 Owner 的每个 Branch 一个，是聚合。

- 字段：`Branch`、`UpTo`、`Closed`、`KeptThrough`。
- 不变量：
  - seq 是本分支自己日志里的编号。游标从本分支起点 0 开始。
  - 分叉（fork）时从父分支继承来的那段前缀不算在内，由父分支自己的游标负责。
  - `UpTo`（已处理到的位置）只增不减。每次处理的区间首尾相接、不重叠。Advance 要求 `sel.From==UpTo` 且 `sel.To>sel.From`。
  - 每次只处理 Selection 划定的一段，不超过提取预算。只要这段里有节点，To 至少前进一个节点，所以积压总能消化完。
  - 关闭期间或 Epoch 过期时，游标照样前进，只是不产出观察。之后再打开或重置，都不会回头学这段历史。
  - Close 时记下 `KeptThrough`。本分支 seq 不大于它的节点，还被存活的分叉引用着；大于它的节点已经删了。
- 命令：
  - `Open(branch, epoch)`：幂等（重复调用效果一样），`UpTo=0`。
  - `Advance(sel, s) (ObservationDraft, bool, error)`：开关为 On、Epoch 一致、`sel.Nodes` 非空时，给出观察草稿。否则产生 ExtractionSkipped，原因是 disabled、tainted-only 或 empty。两种情况下 UpTo 都推进到 `sel.To`。
  - `Close(keptThrough)`：分支删除时，传入删分支那次写给出的保留位置；整棵树删除时传 0。Close 之后再 Advance，返回 ErrBranchGone。删分支和删树的事务由 host 组合，在里面直接调 memory 的 CloseCursors（D-r1-1；memory 在新系统里还没接上，接上时照此做）。
- 状态：打开（Open），Advance 后仍是打开；分支或树被删除后，变成 Closed(KeptThrough)。

**ObservationLog**：观察日志。观察是一次提取从对话里得到的候选事实。每个 Owner 一条，只追加。

- 不变量：
  - 只追加。追加时要说明“期望写在第几条”（expectedSeq），以此当围栏，对不上就写不进；seq 连续。
  - 每条观察都带 `Epoch`、`Branch`、`Range(from,to]`、`RunID` 和 `Notes`。Notes 只来自 SelectExtractable 选中的节点。
  - 折叠（取出待整合观察）时，Range 只要和已删除的部分有重叠，就丢掉。“已删除”指 seq 大于来源分支的 KeptThrough。只落在存活节点上的观察保留。
- 命令：
  - `Append(expectedSeq, draft)`：和 Cursor.Advance 在同一个事务里执行，产生 ObservationsAppended。
  - `FoldPending(through, epoch, closed map[Branch]Seq) []Observation`：返回同时满足三条的观察：seq 大于水位（已经整合到的位置），Epoch 等于当前值，Range 不和已删除节点重叠。

**MemoryDocHead**：记忆文档的“当前版本指针”。每个 Owner 一个，是数据库里的小聚合，按行 version 做 CAS（比较并交换：只有版本号没变才写得进去）。

- 字段：`{CurrentKey, Epoch, ConsolidatedThrough}`。这是记忆文档唯一会变的状态，三个字段在同一次 CAS 里一起推进。
- 不变量：
  - 先落盘，再引用。CurrentKey 只指向已经完整 Put 的不可变 blob。
  - 内容变了，必须新铸造一个 DocKey，不能覆盖旧 key。只推进水位时 CurrentKey 不变。CurrentKey 为空表示空文档。
  - 只在带 fence 的事务（Tx）里推进。租约是数据库里“这件事归我管到某时刻”的记录；fence 是写入时附带的“我持有第几代租约”，过时就被拒。
  - 持有租约的写者，在同一个 Tx 里先 Check 自己的 LeaseRef。这类写者有两种：整合 attempt，以及工具调用所在的 exec。
  - 用户命令没有租约，只做 version CAS。
  - 同一个 Epoch 内，ConsolidatedThrough 只增不减。
  - `head.Epoch` 小于 `Settings.Epoch` 时当作空：不读 CurrentKey，ConsolidatedThrough 取 `s.ResetHead`。
  - 被换下来的旧 key 成了垃圾，交给回收作业。读者按旧 key 读到 ErrNotFound 时，重读 head。
- 命令：
  - `Advance(next, through, s) (replaced DocKey, error)`：Epoch 过期返回 ErrStaleEpoch；`through` 小于 ConsolidatedThrough 返回 ErrWatermarkRegression。
  - `Effective(s) MemoryDocHead`：纯函数。Epoch 过期时返回 `{"" , s.Epoch, s.ResetHead}`。

**MemoryDocument**：记忆文档的内容。不可变，每个版本一个 blob，是聚合。

- 不变量：
  - 内容写进某个 DocKey 后就不再改。所有命令都返回新值，由用例写到新 key 上，再推进 head。
  - 条目 ID 唯一，单条不超过 `MaxEntryBytes`。
  - 条目分两种。可编辑条目受 `MaxEntries` 和 `MaxDocBytes` 约束。冻结条目（带 Taint，即沾了外部来源的内容）受 `MaxFrozenEntries` 和 `MaxFrozenBytes` 约束，不占整合的空间。
  - 带 Taint 的条目只能由工具写入、PurgeSource 或配额淘汰删除。整合不能改、不能合并、不能丢弃它们。
  - 工具写入让冻结区超出配额时，按 UpdatedAt 从旧到新淘汰，直到不超。
- 命令：
  - `Add(e)`、`Update(id, text, taint)`、`Remove(id)`：产生 MemoryWritten。
    - Update 后的 Taint 是旧 Taint 和新 Taint 的并集。
    - 冻结区超额时，每淘汰一条产生一个 FrozenEvicted。
  - `ApplyConsolidation(out)`：校验三件事：冻结条目逐字保留、输出不带 Taint、可编辑区不超上限。
  - `PurgeSource(src) (MemoryDocument, int)`：产生 SourcePurged。
  - `Rebase(base, current, out) ConsolidationOutput`：用于整合和工具写入撞车的情况。
    - 基线之后被工具新增、修改或删除的条目，以 current 为准，并按冻结处理。
    - out 只作用于基线之后没变过的条目。

**ConsolidationLane**：整合排程。每个 Owner 一条，是聚合，管什么时候该跑下一次整合。

- 字段：`LastFinishedAt`、`Armed bool`。
  - `Armed=true` 表示 work（数据库里的待办任务队列）里已经有这个 Owner 的常驻整合项，并且它处于 Scheduled 或 Running。
  - 互斥、接管、失败退避都归 work。Lane 不记 Running、gen 或失败次数。
- 不变量：
  - 冷却截止时间由 `LastFinishedAt+Cooldown` 算出来，不另外存。
  - 两次成功整合之间，至少隔一个 Cooldown（冷却时间）。
  - 第一次整合前至少等一个 Debounce（防抖时间），让多个会话的观察攒成一批。
  - 防抖从第一条待整合观察开始计时。`Armed` 时不改 dueAt（到期时间），所以一直聊天也不会让整合一直往后拖。
- 命令：
  - `Schedule(now, lim) (dueAt, bool)`：只在 `!Armed` 时生效。置 `Armed=true`，返回 `max(now+Debounce, LastFinishedAt+Cooldown)`。
  - `Start(now, lim) error`：还没到冷却截止时间，就返回 ErrNotDue。
  - `Finish(now, morePending, lim) (dueAt, park bool)`：记下 `LastFinishedAt=now`。
    - morePending 为真：保持 Armed，返回下一次的 dueAt。
    - 否则：`Armed=false`、`park=true`。
    - 只在 head 推进成功，或确认没有待整合内容时调用。
- 状态：空闲（Idle）经 Schedule 变成 Armed。Armed 经 Finish 时，还有待整合内容就留在 Armed，没有就回到 Idle。

**PollutionIndex**：污染索引。它是视图，从 CurrentKey 指向的文档算出来，不单独存。

- 每个 SourceID（外部来源）的引用计数，等于引用它的条目数。计数为 0 的来源不出现，对应的污染标记也跟着失效。
- `RefCounts(doc) map[SourceID]int`。

#### 1.2 值对象

值对象是只看内容、没有身份的小数据。

| 名称 | 说明 |
|---|---|
| `Epoch` | 重置代数，uint64 |
| `Watermark{Epoch, Seq}` | 已经整合到 ObservationLog 的哪个位置 |
| `SeqRange{From, To}` | 本分支日志里的一段，左开右闭（不含 From，含 To） |
| `Annotations` / `Taint` | 外部来源 id 的集合，空集表示可信 |
| `SourceID` | 外部内容的来源 id，比如网页抓取、文件、工具结果 |
| `NodeView{Seq, Role, Text, Annotations}` | 一条用户或助手消息，Role 是 user 或 assistant |
| `Selection{From, To, Nodes, Skipped}` | 按预算划定的一段、其中能提取的节点、因受污染跳过的节点数 |
| `ObservationDraft` / `Observation{Seq, Epoch, Branch, Range, RunID, Notes}` | 一次提取的产出 |
| `Note{Text, Kind}` | 一条候选事实或偏好 |
| `Entry{ID, Text, Origin, Provenance []SourceRef, Taint, UpdatedAt}` | 记忆文档里的一条，Origin 是 consolidation 或 tool |
| `SourceRef{Branch, Range \| RunID}` | 条目的出处 |
| `DocKey` | `.memory/doc/<随机 id>`，每次写新内容时新铸造，从不复用 |
| `DocVersion` | MemoryDocHead 的行 version，CAS 时拿它当基线 |
| `ConsolidationInput{Editable, Frozen, Observations}` / `ConsolidationOutput{Entries}` | 整合模型的输入和输出，形状固定 |
| `InjectionStamp{Epoch, DocKey, Empty}` | 注入节点的身份。只推进水位不换 DocKey，所以不会重复注入 |
| `InjectionNode{Stamp, Trusted, Untrusted, Truncated}` | run 开始时追加的摘要节点。`Empty=true` 时是覆盖节点 |
| `Readiness{State, Ready, Reason}` | 开关和就绪状态。State 是 Off 或 On，Reason 目前只有 NoExtractionModel |
| `Limits{MaxEntryBytes, MaxEntries, MaxDocBytes, MaxFrozenEntries, MaxFrozenBytes, ExtractBudgetBytes, InjectBudgetBytes, Cooldown, Debounce}` | 由 main 注入的常量 |

#### 1.3 事件

Hint 是事务提交后发出的变更通知。

| 事件 | 载荷 | 去向 |
|---|---|---|
| PrefChanged | `{Owner, Enabled, Epoch}` | 同一事务发出 account-pref-changed Hint |
| MemoryReset | `{Owner, Epoch, ResetHead, At}` | 入队 CleanupReset |
| ObservationsAppended | `{Owner, Seq, Branch, Range, Epoch, RunID}` | 触发整合排程 |
| ExtractionSkipped | `{Owner, Branch, Range, Reason}` | 只用于观测 |
| ConsolidationApplied | `{Owner, Through, DocKey, DocVersion, Epoch}` | 只用于观测 |
| MemoryWritten | `{Owner, EntryID, Op, RunID, Tainted}` | 只用于观测 |
| SourcePurged | `{Owner, SourceID, Removed}` | 只用于观测 |
| FrozenEvicted | `{Owner, EntryID, Taint}` | 只用于观测 |

#### 1.4 领域服务

- `TaintOf(visible []Annotations) Taint`：把所有来源合成一个并集。它是唯一判定“看到过哪些外部来源”的函数，自动提取和工具写入都用它。
- `SelectExtractable(nodes, prefix Taint, from, budgetBytes) Selection`：挑出哪些消息可以拿来学习。它按顺序扫，把每个节点的 annotations 累加进前缀 Taint（到目前为止出现过的外部来源）。
  - 自己带 annotations 的节点，跳过。
  - 前缀 Taint 非空时，助手节点也跳过。
  - 自己干净的用户节点，保留。
  - 只有选中的节点计入预算。第一个选中的节点自己就超预算时，截断它的文本，仍然选中。
- `BuildConsolidationInput(doc, obs)`：把条目分成可编辑和冻结两组，附上待整合的观察。
- `ValidateConsolidation(in, out, lim)`：检查四件事：ID 唯一、可编辑区不超上限、输出不带 Taint、输出里没有冻结条目的 ID。
- `BuildInjection(s, head, doc, last *InjectionStamp, lim) (InjectionNode, bool)`：决定这次 run 要不要注入记忆。
  - 先算出期望的 Stamp：开关为 On、有效的 CurrentKey 非空、文档非空时，是非空 Stamp；否则是 Empty。
  - 期望值和 last（上次注入的）相同，不注入。
  - last 为 nil 且期望值是 Empty，也不注入。
  - 其他情况生成节点。非空节点按最近更新时间，在 InjectBudgetBytes 内截断；冻结条目放进单独的不可信数据块。
- `EffectiveDoc(s, head, body) (MemoryDocHead, MemoryDocument)`：所有读取都先过它。有效 CurrentKey 为空时，返回空文档。

#### 1.5 错误

| 错误 | 什么时候返回 |
|---|---|
| `ErrMemoryDisabled` | 关闭状态下调用记忆工具 |
| `ErrStaleEpoch` | 观察、整合结果或工具写入带的 Epoch，比设置里的小 |
| `ErrCursorGap` | `sel.From!=UpTo`，或者 `sel.To<=sel.From` |
| `ErrBranchGone` | 对已经 Close 的游标调用 Advance |
| `ErrWatermarkRegression` | 推进 head 时水位往回退 |
| `ErrFrozenEntryTouched` | 整合输出动了冻结条目，或者给条目加了 Taint |
| `ErrEntryTooLarge` / `ErrDocFull` | 单条超限，或者可编辑区超限 |
| `ErrEntryNotFound` | Update 或 Remove 的 ID 不存在 |
| `ErrNotDue` | 还没到冷却截止时间就调用 Lane.Start |
| `ErrDocConflict` | head 的 version CAS 失败 |

### 2. 用例 memory/app（一个个完整操作）

app 里有两个大家共用的函数：

- `loadDoc`：读当前文档。先 `Heads.Get`，再 `Bodies.Get(CurrentKey)`。遇到 ErrNotFound 时重读 head 一次。
- `commitDoc(doc, base, fence)`：写一个新版本的文档，分四步：
  1. 铸造新 key：`key=NewKey`。
  2. 在 Atomic（一个数据库事务）里入队 `EnqueueDocReclaim(key, now+ReclaimGrace)`。
  3. 执行 `Bodies.Put`，把内容写进 blob。
  4. 在 Atomic 里执行 `Heads.Save({key, Epoch, Through}, base, fence)`。旧 key 非空时，在同一个事务里入队 `EnqueueDocReclaim(旧 key, now)`。

类型说明：command 是会改数据的命令，query 是只读查询，callback 是登记点回调，job 是后台作业。

| 名称 | 类型 | 输入 | 输出 | 端口 |
|---|---|---|---|---|
| SetEnabled | command | Principal、enabled | Readiness | Atomic、SettingsRepo、ModelReadiness、Clock |
| Reset | command | Principal | 新 Epoch | Atomic、SettingsRepo、ObservationLog、Jobs、Clock |
| GetStatus | query | Principal | Readiness | SettingsRepo、ModelReadiness |
| GetMemory | query | Principal | 条目、DocVersion、每个来源的引用计数 | SettingsRepo、DocHeadRepo、DocBodies |
| ForgetSource | command | Principal、SourceID | 删除的条数 | Atomic、SettingsRepo、DocHeadRepo、DocBodies、Jobs、Clock |
| OnRunEnded | callback（run 的“运行结束”登记点） | `(ctx, Repos, RunEnded)` | 无 | CursorRepo、SettingsRepo、Jobs，全部通过 Bind(tx) 拿到 |
| CloseCursors | command（在删分支或删树的事务里） | `(ctx, Repos, 分支和保留位置，或整棵树)` | 无 | CursorRepo，通过 Bind(tx) 拿到 |
| ExtractBranch | job | owner、branch、run、in.Lease | 无 | SettingsRepo、CursorRepo、History、Extractor、Atomic、ObservationLog、LaneRepo、Jobs、Clock |
| Consolidate | job | owner、in.Lease | `ConsolidateResult{Park bool}` | Atomic、LaneRepo、SettingsRepo、DocHeadRepo、DocBodies、ObservationLog、CursorRepo、Consolidator、Jobs、Clock |
| CleanupReset | job | owner、epoch、in.Lease | 无 | Atomic、SettingsRepo、DocHeadRepo、Jobs、ObservationLog、Clock |
| ReclaimDocBody | job | owner、key | 无 | DocHeadRepo、DocBodies |
| BuildInjection | query | owner、run | `(InjectionNode, ok)` | SettingsRepo、DocHeadRepo、DocBodies |
| ToolRead | query | owner | 条目 | SettingsRepo、DocHeadRepo、DocBodies |
| ToolWrite | command | owner、branch、run、fence LeaseRef、op | EntryID | SettingsRepo、History、Atomic、DocHeadRepo、DocBodies、Jobs、Clock |

关键步骤：

**SetEnabled**（开关记忆）

- 在 Atomic 里读 Settings，调用 Enable 或 Disable。状态没变就直接返回。
- 状态变了就按 version Save，同一个事务发出 Hint。
- 提交后再算一次 Readiness 返回。

**Reset**（重置记忆）

- 在 Atomic 里读 ObservationLog 的末尾位置，调用 `Reset(now, head)`，然后 Save。
- 同一个事务发出 Hint，并入队 CleanupReset。
- 之后不等 head 改写，也不等 blob 回收。

**ForgetSource**（删掉某个来源带来的记忆）

- 用户命令没有租约，所以 `commitDoc(..., nil)` 只做 version CAS。
- 遇到 ErrDocConflict 时重读重算，最多 3 次。

**OnRunEnded**（运行结束时入队提取）

- 只用 `Bind(tx)` 拿到的 Repos，在 run 结束的事务里写。run 提交，入队就生效；run 回滚，什么都不留。
- 分支还没有游标就先 Open，再调用 `EnqueueExtract`，DedupeKey（去重用的 key）是 run id。
- 分叉时不单独 Open：游标从本分支起点 0 开始，第一次运行结束时再 Open，结果一样。
- 不开新事务，不做外部 I/O，守 D-int-40 的限制。出错时整个 run 结束事务回滚。

**CloseCursors**（分支或树删除时关游标）

- 在删分支或删树的事务里，用 `Bind(tx)` 拿到的 Repos 调 Close 或 CloseTree。
- 同样不开新事务、不做外部 I/O。

**ExtractBranch**（从一个分支的新对话里提取观察）

1. 读 Settings、Cursor 和 `History.Head`。游标已经 Close，或者 `(UpTo, head]` 为空时，直接结束。
2. 读这段里的节点，调用 SelectExtractable，再调用 Advance。
3. 有草稿时，在事务外调用 Extractor（提取模型），传入 `Internal{Lease, RunExec: internalExec(Lease)}`。
4. 在 Atomic 里：
   - 按 version 保存游标，在 tx 内读到的日志末尾处 Append。
   - 然后读 Lane。Schedule 生效时，调用 ScheduleConsolidation(dueAt)。
   - Lane 已经 Armed 时，只按 version 原样 Save。这次 Save 是它和整合收尾之间的串行点。

重试规则：

- 日志 seq 或 Lane version 冲突时，只重做第 4 步。
- 游标 version 冲突，说明这段已经被别的项处理了，回到第 1 步。

**Consolidate**（把观察整合进记忆文档）

1. 调用 `Lane.Start`。遇到 ErrNotDue 时，调用 ScheduleConsolidation(dueAt) 后结束。
2. 准备输入：
   - Settings 为 Off 时，直接跳到第 5 步。
   - 否则 loadDoc 拿到文档和基线，记下此刻的日志末尾 h，取 `(ConsolidatedThrough, h]` 调用 FoldPending。
   - 留下来的观察为空时，把可编辑条目原样当作 out，不调模型。
3. 调用 Consolidator（整合模型）。
4. 依次调用 Validate、Apply，然后 `commitDoc(doc, base, &Lease)`，through 取 h。
   - 遇到 ErrDocConflict 时重读。Epoch 变了，就放弃本轮输出，不截断日志，改期后结束。
   - Epoch 没变，就调用 Rebase 后重新提交，最多 3 次，不重跑模型。3 次仍冲突，把错误交给 work 重试。
   - 遇到 ErrLeaseLost，说明已经被接管，直接结束。
5. 收尾，在 Atomic 里：
   - 计算 `morePending=(日志头>h)`，调用 Lane.Finish，再调用 `TruncateThrough(h)`。
   - Finish 返回 dueAt 时改期；返回 park 时，让 worker 以 Parked（挂起）结束这一项。
   - Lane version 冲突时，只重做第 5 步。

**CleanupReset**（重置后的清理）

- head 的 Epoch 小于当前 Epoch 时：以 in.Lease 为 fence，把 head 存成 `{"", 当前 Epoch, ResetHead}`，同一个事务回收旧 key。
- 遇到 ErrDocConflict，说明已经有新 Epoch 的写入，直接结束。
- 最后把日志截断到 ResetHead。

**ReclaimDocBody**（回收不再用的 blob）

- key 等于 CurrentKey 时直接结束，否则 Delete。重复执行结果相同。

**BuildInjection**（生成注入节点）

- 只读，由 memory/inject 转成 `[]msg.Node`。run 的 loop 在自己的 fence 下追加并记录这个节点。

**ToolWrite**（模型通过工具写记忆）

1. Settings 为 Off 时，返回 ErrMemoryDisabled。
2. 调用 `History.Head(branch)` 和 `VisibleSources`，再用 TaintOf 求出 Taint。调用所在的 round（一次模型调用加它发起的工具调用）已经 CommitRound，所以 head 已经包含调用节点。
3. loadDoc 后执行 Add、Update 或 Remove，然后 `commitDoc(doc, base, &fence)`。

- ErrDocConflict 时重读重算，最多 3 次。ErrLeaseLost 时直接返回错误。

### 3. 端口

端口是 memory 需要别人帮忙的地方。memory 用接口写清楚“我需要什么”，由 host 接上具体实现。

```go
package app

type Repos struct {
	Settings SettingsRepo
	Cursors  CursorRepo
	Obs      ObservationLog
	Lanes    LaneRepo
	Heads    DocHeadRepo
	Jobs     Jobs
}

// fn 内的写入在同一个 store.Tx 里原子提交，Hint 在提交后投递。fn 内不做 blob I/O。
// 登记点回调和别人事务里的写入不用 Atomic，改用 data/sql 导出的 Bind(tx)。
type Atomic interface {
	Do(ctx context.Context, fn func(r Repos) error) error
}

// 行不存在时按 Off、Epoch 0 处理。Save 在同一事务发出 account-pref-changed Hint。
type SettingsRepo interface {
	Get(ctx context.Context, o kernel.Owner) (domain.MemorySettings, uint64, error)
	Save(ctx context.Context, s domain.MemorySettings, base uint64) error
}

// version CAS 是提取幂等的唯一依据。CloseTree 幂等。
type CursorRepo interface {
	Get(ctx context.Context, o kernel.Owner, b kernel.Branch) (domain.ExtractionCursor, uint64, bool, error)
	Save(ctx context.Context, c domain.ExtractionCursor, base uint64) error
	CloseTree(ctx context.Context, o kernel.Owner, t kernel.Tree) error
	Closed(ctx context.Context, o kernel.Owner, bs []kernel.Branch) (domain.BranchSet, error)
}

// 每个 Owner 一条只追加日志。expected 不符时返回 ErrSeqConflict。
// Range 只读 (after, upTo] 内已提交的数据，截断幂等。
type ObservationLog interface {
	Head(ctx context.Context, o kernel.Owner) (kernel.Seq, error)
	Append(ctx context.Context, o kernel.Owner, expected kernel.Seq, d domain.ObservationDraft) (kernel.Seq, error)
	Range(ctx context.Context, o kernel.Owner, after, upTo kernel.Seq) iter.Seq2[domain.Observation, error]
	TruncateThrough(ctx context.Context, o kernel.Owner, s kernel.Seq) error
}

// version CAS。提取和整合收尾都对同一行做 CAS，新观察和整合结束不会互相丢失。
type LaneRepo interface {
	Get(ctx context.Context, o kernel.Owner) (domain.ConsolidationLane, uint64, error)
	Save(ctx context.Context, l domain.ConsolidationLane, base uint64) error
}

// 都和调用方在同一事务，内部只调 work.EnqueueTx 和 work.RescheduleTx。
// 每个 Owner 只有一个常驻整合项，DedupeKey=owner。
// 对 Running 项改期时设 RerunAt。挂起不经过这个端口。
type Jobs interface {
	EnqueueExtract(ctx context.Context, o kernel.Owner, b kernel.Branch, run kernel.Run) error
	ScheduleConsolidation(ctx context.Context, o kernel.Owner, at time.Time) error
	EnqueueResetCleanup(ctx context.Context, o kernel.Owner, e domain.Epoch) error
	EnqueueDocReclaim(ctx context.Context, o kernel.Owner, key domain.DocKey, at time.Time) error
}

// 行不存在时 version 为 0，base=0 的 Save 等于不存在才创建。
// fence 非 nil 时在同一 Tx 内先 Leases.Check，失效返回 store.ErrLeaseLost。
// version 不符返回 ErrDocConflict。
type DocHeadRepo interface {
	Get(ctx context.Context, o kernel.Owner) (domain.MemoryDocHead, domain.DocVersion, error)
	Save(ctx context.Context, h domain.MemoryDocHead, base domain.DocVersion, fence *kernel.LeaseRef) error
}

// 写入后不可变，不参与 store.Tx。Put 只创建，结果未知时可以用同一 key 重试，
// 遇到 ErrExists 就视为已经写入。Get("") 返回空文档，已删除的 key 返回 ErrNotFound。
// Delete 幂等。
type DocBodies interface {
	NewKey(o kernel.Owner) domain.DocKey
	Put(ctx context.Context, o kernel.Owner, key domain.DocKey, d domain.MemoryDocument) error
	Get(ctx context.Context, o kernel.Owner, key domain.DocKey) (domain.MemoryDocument, error)
	Delete(ctx context.Context, o kernel.Owner, key domain.DocKey) error
}

// 只返回用户和助手的消息节点，并带上 annotations。
// VisibleSources 返回 seq<=upTo 的 annotations 并集，宁可多算。只读已提交数据。
type History interface {
	Head(ctx context.Context, b kernel.Branch) (kernel.Seq, error)
	Messages(ctx context.Context, b kernel.Branch, r domain.SeqRange) ([]domain.NodeView, error)
	VisibleSources(ctx context.Context, b kernel.Branch, upTo kernel.Seq) ([]domain.Annotations, error)
}

type Internal struct {
	Lease   kernel.LeaseRef
	RunExec kernel.ExecID
}

func internalExec(l kernel.LeaseRef) kernel.ExecID

// 一次固定形状的调用，没有副作用，可以重试。
type Extractor interface {
	Extract(ctx context.Context, l Internal, req ExtractRequest) ([]domain.Note, error)
}

// 在只有 FS 的临时 World 里跑工具循环，工具集只有文件读写，没有 shell。
// 不写 head 和 bodies。可以从头重跑，输出不可信。
type Consolidator interface {
	Consolidate(ctx context.Context, o kernel.Owner, l Internal, in domain.ConsolidationInput) (domain.ConsolidationOutput, error)
}

// 只读，由 host 用 model.RoutePreview 适配。
type ModelReadiness interface {
	ExtractionModelAvailable(ctx context.Context, o kernel.Owner) (bool, error)
}
```

`kernel.Clock` 由 seam（接缝，可替换实现的边界）提供：生产环境用真实时钟（wall clock），回放用逻辑时钟。

### 4. 入口

外部从四个地方调到 memory。

**memory/httpapi**（给前端的 HTTP 接口）：认证由 host 通过 identity/httpmw 挂上。

- `GET /memory/status` 对应 GetStatus。
- `PUT /memory/enabled` 对应 SetEnabled。
- `POST /memory/reset` 对应 Reset。
- `GET /memory` 对应 GetMemory。
- `DELETE /memory/sources/{id}` 对应 ForgetSource。

**memory/worker**（后台作业）：

- `memory.extract` 对应 ExtractBranch。
- `memory.consolidate` 对应 Consolidate。结果为 `Park=true` 时返回 Parked，否则返回 Done。
- `memory.reset-cleanup` 对应 CleanupReset。
- `memory.doc-reclaim` 对应 ReclaimDocBody。
- 没有尾随的 kind。OnRunEnded 由 host 登记到 run 的“运行结束”登记点，CloseCursors 由 host 组合进删分支和删树的事务，都通过 host 注入的 `bind func(store.Tx) app.Repos` 调用。

**memory/tool**（给模型用的记忆工具）：

- `memory_read` 和 `memory_write` 实现 `toolrt.Tool`，Traits 为 `Idempotent:false`。
- 身份取自 `toolrt.ScopeOf(opts)`。`Scope.Lease` 为 nil 时，memory_write 直接返回 IsError 结果。
- 由 main 注册到 tools。

**memory/inject**（run 开始时注入记忆）：

- 实现 `inject.Contributor`。只在 `Req.FirstOfRun` 时调用 BuildInjection，忽略 `Req.RunExec`。

### 5. 数据适配器

适配器是端口的具体实现，分四个包。

**memory/data**：实现 Atomic、SettingsRepo、CursorRepo、ObservationLog、LaneRepo、DocHeadRepo 和 Jobs，另外导出 `Bind(tx store.Tx) app.Repos`。

- 所有 version CAS 都用 `store.ExpectOne`。
- 观察日志用 `store.Logs`，是不带围栏的流。
- 带 fence 的 head 写入，调用 `Leases().Check(tx, ref)`。
- 迁移按引擎分目录（PG 和 SQLite）。仓储测试用 `storetest/matrix`，在两种引擎上都跑一遍。
- Jobs 只依赖构造参数 `WorkTx{EnqueueTx, RescheduleTx}`。参数类型只有 store.Tx 和 stdlib，由 host 适配到 work。

**memory/data/docfile**：实现 DocBodies。

- 适配器里声明 `Objects{Put, Get, Delete}`，由 host 用 files 授予的 `.memory/` 前缀句柄满足。
- 编解码、Size 和 SHA256 的计算、key 铸造都在这里做。
- 它不做 CAS，也不碰 store。

**memory/data/history**：实现 History。

- 适配器里声明一个窄接口，由 conversation 的 ReadRange/Fold 满足。
- 它按 `NodeMeta.Kind` 过滤节点，并把 msg 类型转成 domain 类型。

**memory/data/llmrun**：实现 Extractor 和 Consolidator。

- prompt、文件布局和解析都在这里。
- 适配器里声明 `Runner{Direct, ToolLoop}`，由 host 用 run 的 loop 提供的内部运行满足（原 `agentloop.InternalRun`）。

### 6. 包和允许的 import

| 包 | 允许 import |
|---|---|
| memory/domain | stdlib、kernel。不 import msg、inject、toolrt 或 eino |
| memory/app | stdlib、kernel、memory/domain |
| memory/data | memory/app、memory/domain、kernel、store |
| memory/data/docfile | memory/app、memory/domain、kernel、stdlib |
| memory/data/history | memory/app、memory/domain、kernel、msg |
| memory/data/llmrun | memory/app、memory/domain、kernel、msg |
| memory/httpapi | memory/app、kernel、net/http |
| memory/worker | memory/app、kernel、store |
| memory/tool | memory/app、memory/domain、kernel、tool、toolrt、msg、eino 的 components/tool 和 schema（在白名单内） |
| memory/inject | memory/app、memory/domain、kernel、msg、inject |

下图是这些包之间的关系：入口都调用 app，app 调用 domain，数据适配器实现 app 定义的端口。

```mermaid
flowchart TB
  subgraph Entries["入口"]
    H["memory/httpapi"]
    W["memory/worker"]
    T["memory/tool"]
    I["memory/inject"]
  end
  APP["memory/app<br/>用例与端口"]
  DOM["memory/domain<br/>聚合 日志 视图 服务"]
  subgraph Data["数据适配器"]
    SQL["data/sql<br/>store"]
    DOC["data/docfile<br/>files .memory/"]
    HIS["data/history<br/>conversation"]
    LLM["data/llmrun<br/>run 的 loop 内部运行"]
  end
  H --> APP
  W --> APP
  T --> APP
  I --> APP
  APP --> DOM
  SQL -->|"实现端口"| APP
  DOC -->|"实现端口"| APP
  HIS -->|"实现端口"| APP
  LLM -->|"实现端口"| APP
```

### 7. 决策点

每条写成：问题、可选项、选了什么及说明。

**D-mem-2 整合水位放在哪里**

- 选项：放在 Lane 行里；随内容一起 CAS。
- 选择：放进 MemoryDocHead，和 CurrentKey 在同一次 CAS 里推进。
- 原因：blob 和数据库不能共用一个事务。水位单独存的话，CAS 成功后进程崩溃，会导致重复整合。

**D-mem-3 重置怎样做到崩溃也安全**

- 选项：Resetting 状态机；只做 Epoch+1。
- 选择：只做 Epoch+1，并记下 ResetHead。
- 说明：重置因此只是一次数据库写入，所有读取都经过 EffectiveDoc。

**D-mem-4 关闭期间的对话，以后要不要补学**

- 选项：回溯提取；不回溯。
- 选择：不回溯。
- 原因：补学违背用户关闭时的意图，开启时还会集中产生大量模型调用。

**D-mem-5/13 外部内容造成的污染怎么处理**

- 选项：不处理；一律拒绝；按前缀可见来源排除。
- 选择：按前缀排除。
  - 自身干净的用户节点保留；前缀被污染后，助手节点排除。
  - 工具写入保留 Taint，条目进冻结区。
  - 注入时隔离展示。
  - 两条路径（自动提取、工具写入）共用 TaintOf。

**D-mem-6 污染引用计数要不要单独存**

- 选项：单独一张表；从文档算出来。
- 选择：从文档算出来。
- 原因：单独存会变成跨两种存储的双写；文档本身有大小上限，算一遍的代价有界。

**D-mem-7 提取进度按什么粒度记**

- 选项：按 run；按树；按分支。
- 选择：按分支记游标，从 0 开始。
- 原因：把父分支的分叉点当作 UpTo，会漏掉子分支开头的消息。

**D-mem-8 删除会话后，学到的记忆怎么办**

- 选项：按出处级联删除；按分支整体丢弃；只丢弃重叠部分。
- 选择：只丢弃和已删除节点有重叠的未整合观察，已整合的内容保留。
- 需要：conversation 删分支时给出 KeptThrough，由删分支事务交给 CloseCursors（原来写在 BranchDeleted 事实里，M59 后不再有事实）。

**D-mem-9 观察用什么形状持久化**

- 选项：可变行；只追加日志。
- 选择：每个 Owner 一条只追加日志，用 expectedSeq 做围栏。

**D-mem-10 互斥、重试、节流放在哪一层**

- 选项：Lane 自己管；交给 work。
- 选择：交给 work。Lane 只保留冷却、防抖和 Armed。

**D-mem-11 注入节点怎样失效**

- 选项：每次 run 都注入；按 Stamp 覆盖。
- 选择：按 Stamp 覆盖。Stamp 没变就不注入；关闭、重置或文档变空时，追加覆盖节点。
- 代价：这些变化从下一次 run 开始才生效。

**D-mem-12 记忆内容存在哪里**

- 选项：数据库行；files 的 `.memory/`。
- 选择：存在 `.memory/` 下的不可变 blob 里，由数据库里的 head 引用。
- 原因：整合要在 World（给模型跑工具的临时文件环境）里操作文件，用户也要能浏览。

**D-mem-13b 回放栈里的 memory 怎么处理**

- 选项：隔离重建；当作 Off；不接入。
- 选择：不接入。服务端回放后来整个删了（M47），这条不再有对象。

**D-mem-14 提取区间和整合水位怎样定界**

- 选项：在用例里分批；由 domain 按预算划定。
- 选择：SelectExtractable 按预算划定区间，保证每次至少前进一个节点。
- 整合的 through 取当时快照的日志末尾 h，没有内容时也推进。

**D-mem-15 冻结条目挤满文档怎么办**

- 选项：交给用户处理；单独配额加淘汰。
- 选择：冻结区单独设配额，超额时淘汰最旧的。整合的空间不受冻结条目影响。

**D-mem-15b 防抖会不会无限推迟整合**

- 选项：加 MaxWait；只在 Idle 时 Schedule。
- 选择：只在 Idle 时 Schedule，由收尾时的 morePending 接着排下一次。

**D-mem-16 提取项用什么 key 入队**

- 选项：owner:branch；run id。
- 选择：用 run id，幂等由游标 CAS 保证。

**D-mem-17 整合和工具写入冲突时怎么办**

- 选项：重跑模型；Rebase。
- 选择：用 Rebase，最多 3 次，不重跑模型。

**D-mem-18 追加观察和整合收尾之间的竞态**

- 选项：行锁；双方都对 Lane 做 CAS。
- 选择：双方都对 Lane 做 CAS。store 的规则只允许 CAS。

**D-mem-19 写文档时用什么 fence**

- 选项：只用 version CAS；所有写者都带 fence；有租约的写者才带。
- 选择：有租约的写者在同一 Tx 里 Check 之后再做 CAS。用户命令只做 CAS。

**D-mem-20 不再引用的 blob 怎么回收**

- 选项：就地删除；List 扫描；回收作业。
- 选择：用 memory.doc-reclaim 作业。Put 之前入队新 key，CAS 时入队旧 key。
- 要求：ReclaimGrace 要大于最长的租约 TTL。

**D-mem-21 整合冲突期间发生了重置怎么办**

- 选项：照常 Rebase；放弃本轮。
- 选择：放弃本轮输出，不截断日志。

**D-mem-22 TrackFacts 怎样写入**（已被 M59 取代）

- 选项：用 Atomic.Do 自己开事务；用 Bind(tx)。
- 选择：用 Bind(tx)。TrackFacts 已删，同样的写法用在 OnRunEnded 和 CloseCursors 上（D-r1-5）。
- 原因：在别人的事务里再开事务，会返回 ErrNestedTx。

**D-mem-23 RunExec 在哪里派生**

- 选项：适配器从 ctx 取；app 用 in.Lease 显式派生。
- 选择：由 app 显式派生，通过 Internal 传入。

**D-mem-24 整合项怎样挂起**

- 选项：用 ParkConsolidation 改期；返回 Park。
- 选择：返回 Park，由 worker 以 Parked 结束这一项。

**D-mem-25 ToolWrite 的身份和可见来源上界从哪里取**

- 选项：另外传调用节点的 seq；用 Scope 加 History.Head。
- 选择：用 Scope 加 History.Head。
- 原因：CommitRound 之后，head 已经包含调用节点。

### 8. 本节对战术稿的统一

战术稿里有些写法互相矛盾，本节按下面的方式统一：

- **决策表**：
  - 战术稿里 D-mem-19、D-mem-20、D-mem-21 有重复的稿本。
  - D-mem-13、D-mem-14、D-mem-15 各有两个不同的决策共用一个编号。
  - 本节每组只保留最后一版；编号相撞的第二个决策加 b 后缀区分。
- **ConsolidationLane**：
  - 矛盾：D-mem-10 说 Lane 只存 LastFinishedAt，但 ExtractBranch 和 Consolidate 的步骤又要读 Idle、Scheduled、Running。
  - 本节加了一个 `Armed` 字段，表示“常驻整合项是否存在”。
  - Running 状态归 work，所以删掉了 `Lane.Fail`、`ErrStaleAttempt` 和 gen。
  - Rebase 冲突 3 次后，错误交给 work 重试。
- **MemoryDocument.Rebase**：战术稿把它写成 domain 需要补上的跨半边依赖，本节直接放进了 domain。
- **blob 回收**：D-mem-20 只采用回收作业那一版。
