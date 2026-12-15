## 上下文 conversation

> 事务内用例（11-08，D-itx-2）：别的上下文经 `conversation/app.Service` 用 conversation，不再直接拿 `conversation/data.Store`。Service 有 `Bind`、`View`，和事务外的读 `ReadMessages`、`Range`、`Status`、`Tail`、`Leaf`、`Dangling`、`LastActiveBranch`。最新分支的规则只在 `domain.TreeMap.Newest`，`ActivityRepo` 删掉。删分支拆成 `LockDeleteIn`（锁行、读树结构）和 `DeleteBranchIn(site, running)`，运行中集合由调用方在锁之后读、当值传，`RunningBranches` 删掉。本节下面写 data 提供 `ReadMessages` 的地方，以这里为准。

> MP-23（11-08）：导入改成一份内容一个事务、可以追加到已有分支，幂等键带 source，回执单独成表（D-mp23-1 到 D-mp23-8）；本节关于分批续导、Tree 上的 ImportKey 和 FindImport 的写法以下文为准。

> MP-28（11-08）：段只记 `{UpTo, Summary}`，分支最后一段生效，fork 不继承父分支的段（D-c28-3）；本节关于段区间、重叠检查和继承的写法作废。

conversation 管会话树。一个对话是一棵树，从某个点分叉就长出一条新分支。它负责这些内容：

- 每条分支的历史：只追加，不改写。
- fork：从某个点分叉出一条新分支。
- 压缩段：用一段摘要遮住一段旧历史。
- BranchMeta：分支的标题、置顶和删除标记。
- 幂等导入：同一份内容导入两次只算一次；导入可以建新树，也可以追加到自己的分支尾部。

写入以分支为单位。每条分支同一时刻只有一个写者。写日志时用的 FenceKey 固定为 `kernel.WriterKey(branch)`。fence（围栏）是写数据时附上的“我是第几代租约持有者”，代号过时的写入会被拒绝。只有持有当前 gen（当前租约的代号）的 attempt（run 的一次执行）才能追加。

元数据单独放在 BranchMeta 这个小聚合里，不写进分支日志。这样改标题、置顶时，不会和持有者的连续追加在 expected seq 上冲突。expected seq 是追加时声明的“我认为现在写到第几条”。

下面这些不归本上下文管：

- 列表投影和已读状态，归 activity。
- 焦点和挂载，归 environment。
- run 和写者槽，归 run。
- 上下文重建策略，归 run 的 loop。

### 领域

#### 聚合、日志与视图

聚合是一组要整体读写、整体保持正确的数据；日志是只追加的条目序列；视图是从别的数据算出来、专门给读用的数据。

| 名称 | 形态 | 状态机 |
|---|---|---|
| Tree | aggregate（聚合） | Active → Deleted（终态） |
| BranchLog | log（日志） | Empty(Head=0) → Open，见下 |
| BranchMeta | aggregate（聚合） | Live → Deleted（终态），见下 |
| TreeMap | view（内联投影） | 无 |

- BranchLog 一开始是 Empty(Head=0)。写入 genesis（分支的第一条条目）后进入 Open，之后可以一直追加。日志没有关闭态，删除只记在 BranchMeta 上。
- BranchMeta 在 Live 期间，置顶可以在 Unpinned 和 Pinned 之间切换。标题来源按 None → Auto → User 升级。User → Auto 的写入被忽略。

**Tree** 的不变量（任何时候都必须成立的规则）：

- Owner 创建后不再改变。跨 owner 访问一律返回 ErrTreeNotFound，不透露这棵树是否存在。
- RootBranch 在创建时确定，且唯一。
- ContentHash 由服务端计算。
- Deleted 是终态。之后不再接受 Fork、Append 或任何元数据修改。
- 分支追加不修改 Tree 行。所以同一棵树的多条分支并发写入时，不会争用同一行。

Tree 的命令：

- `NewTree(owner, root, at)`
- `Authorize(owner)`
- `Delete(at) (TreeDeleted, error)`

**BranchLog** 的不变量。先说两个词：

- 路径：从根到本分支的完整历史。它由各祖先分支的一段前缀，加上本分支日志拼成。
- 未结算的调用：已经发出、还没有结果的工具调用。

不变量如下：

- 条目以 (BranchID, Seq) 唯一，Seq 从 1 起连续。
- seq=1 必须是 genesis，取值为 `Root` 或 `Forked{Parent, At NodeRef, Kind, Inherited []Segment}`。
- 只有 expectedSeq == Head 时才能追加，也就是写者以为的位置必须和实际位置一致。
- expectedSeq=0 的 genesis 不需要 LeaseRef（租约凭据）。其余追加都必须带 LeaseRef，且 `lease.Key == kernel.WriterKey(branch)`。LeaseRef 是否仍然有效，由 store 在同一事务内校验。
- 工具配对：每个 ToolResult 必须对应路径上唯一一个未结算的 ToolCall。有未结算调用时，只能追加 ToolResult。Failure、ContextEpoch、ContextDelta 只能在全部调用结算后追加。
- 上下文条目（`context_epoch`、`context_delta`）是闭合的控制条目：不占消息编号 No、不进节点索引、不移动叶节点、不发 MessageCommitted，写入后推进 LastClosed。旧历史里同样的内容存在 `RoleInjection` 节点的 `context_epoch` / `context_delta` 字段上，永久可读。
- 跨 run 的残留调用：一个 run 写入第一个普通节点之前，路径上不能留着其他 run 的未结算调用。新 attempt 必须在自己的 fence 下用 CloseDangling 关掉这些残留调用。
- 条目永不改写，也不删除。压缩只追加 Segment，只遮蔽旧内容，不改写旧内容。
- Segment（压缩段）的端点是路径坐标：NodeRef，按 PathOrd 排序。段可以覆盖祖先前缀。要求：
  - From ≤ To；
  - To 严格早于路径 head；
  - To 是闭合点；
  - 路径上的全部段（继承的加上本分支的）两两之间只能嵌套或不相交。
- 段的继承：Forked.Inherited 是父分支在 fork 时满足 To ≤ At 的那部分段，在 genesis 里一次复制。父分支在 fork 之后新增的段不再继承。
- fork 点：delegate 分支（委派子 agent 用的分支）的 At 必须等于父分支的 LastClosed，而且晚于 genesis（LastClosed 为零或 seq 1 时报 ErrNoClosedForkPoint）；LastClosed 可以是上下文条目。user 分支的 At 只需在父分支路径上（允许落在未闭合节点上，子分支随之继承该节点的未结算调用）。BranchForked 事实里的 At / AtNo 命名“分叉点及之前最后一个消息节点”和它的编号；分叉点本身是上下文条目时，日志里的 Forked.At 比事实里的 At 晚。
- 图片和文件只存 blob key，不内联字节。
- 条目格式：日志条目一律用 msg/wire 的版本化格式 `wire.Entry`，带 (Kind, Version)。读取时经 wire.Upcast 升到当前版本，遇到更高的未知版本直接报错。domain 只接触 wire 类型，不接触 eino 的 `schema.Message`。

BranchLog 的命令：

- `NewRootLog(b) wire.Entry`：生成 Root genesis。
- `Fork(parent BranchState, at NodeRef, closed bool, kind, child, run) (wire.Entry, BranchForked, error)`：校验 at 在父分支路径上；kind=delegate 时还要求 at == LastClosed 且晚于 genesis。genesis 里带上过滤后的 Inherited。
- `(s BranchState) Append(expected, lease, entries, points []PathPoint) ([]Committed, []Event, error)`：依次校验 seq、LeaseRef 是否带了且 Key 是否匹配、条目是否合法、工具配对、跨 run 残留调用、Failure 前提和段规则。points 由调用方预先解析好，用来判断段端点是否在路径上、是否闭合。
- `(s BranchState) Apply(e) BranchState`：把一条已提交的条目折叠进状态。

**BranchMeta** 的不变量：

- 每条分支一个 BranchMeta，带 version。Save 时做 CAS（比较版本号，没被别人改过才写入）。
- user 标题优先于 auto 标题。auto 写入遇到 user 标题时直接忽略，不产生事件，也不报错。
- user 分支 fork 时，复制父分支的标题和标题来源。delegate 分支不复制标题。置顶一律不继承。
- 删除后拒绝置顶和改标题。

BranchMeta 的命令：

- `NewMeta(b, kind, inherited *Title)`
- `SetTitle(t) (*TitleSet, error)`
- `SetPinned(on, at) (*PinSet, error)`：状态没变时不产生事件。
- `Delete(at) error`

**TreeMap** 的不变量：

- 每条分支一行 `{parent, forkAt NodeRef, kind, head, leafNode, deleted}`。另有 NodeID → NodeRef 的定位索引，带闭合标记。两者都和 Append、Fork、Delete 在同一事务内更新。
- 父子关系无环，根唯一，根的 kind 为 user。子分支的 forkAt.Seq 不大于父分支的 head。
- 按分支分行，没有整棵树共用的行。

TreeMap 的查询：

- `Map(tree)`
- `Path(b) []PrefixRef`：返回值的下标就是 PathOrd 的第一分量。
- `Locate(n) (NodeRef, error)`
- `Leaves()`：只返回未删除的 user 分支，而且它没有未删除的 user 子分支。delegate 分支不会出现在结果里。

#### 值对象

- `BranchState`：一条路径折叠后的结果。包含 Branch、Path、Head、叶节点、LastClosed、未结算调用（每个带 RunID），以及路径上的全部段。
- `BranchKind`：user | delegate。delegate 是委派子 agent 的分支，不进列表，不继承标题。
- `NodeRef{Branch, Seq}`：节点在分支日志里的物理位置，是 wire.NodeRef 的别名。NodeID 全局唯一，用于跨分支引用。
- `PathOrd{Prefix int, Seq}`：节点在一条路径上的先后位置（全序），用来比较段端点。
- `PathPoint{Ref, Closed}`：调用方从节点索引预先查好的端点信息。
- `PrefixRef{Branch, UpTo}`：路径上的一段祖先前缀。
- `wire.Entry`：取值为 Root | Forked | Node | Segment | Failure | ContextEpochEntry | ContextDeltaEntry 之一，带 `EntryType{Kind, Version}`。`wire.RawEntry` 是还没升级的原始条目。模型循环直接写入 `ContextEpochEntry` / `ContextDeltaEntry`，旧历史里挂在 `RoleInjection` 节点上的同样载荷永久可读（见 [上下文构建](../context-construction.md) 4.1）。
- `wire.Node{ID, Role, Parts, Origin, Annotations, Extras}`：Role 取 user | assistant | tool | injection。Extras 是按 origin 登记的不透明扩展，domain 不解释。
- `wire.Part`：取值为以下之一：Text、`Reasoning{Text, Signature}`、`Image{Key, Mime}`、`File{Key, Name}`、`ToolCall{CallID, Name, Args}`、`ToolResult{CallID, Status, Content, SpillRef}`。
- `ToolStatus`：ok | error | interrupted | cancelled。cancelled 表示用户停止。interrupted 表示接管、崩溃或残留。
- `Origin{RunID}`：产生该节点的 run。导入的节点 Run 为空，Agent、Mode、Model 照旧消息列推出（D-mp23-5）。消费方按它去重。
- `Annotations{Sources []SourceID}`：外部来源 id 列表，memory 据此判定污染。
- `Segment{From, To, Summary, PromptVersion}`、`Failure{RunID, OnNode, Kind agui.FailureKind}`、`Title{Text, Source auto|user}`。
- `ImportKey{Source, Key, ContentHash}`：只能由 NewImportKey 在服务端构造。同一 Owner 的 (Source, Key) 是一次导入。
- `ImportReceipt{Key, Owner, Tree, Branch, Nos}`：一次导入完成的回执，重复导入原样返回。`Match(key)` 在 ContentHash 一致时返回 nil，不一致时返回 ErrImportKeyConflict。(Owner, Source, Key) 唯一，由存储的主键保证。
- `DeletePlan{Tombstone, Purgeable []BranchID, DeleteTree bool}`：一次删除的执行计划。
#### 事件（载荷类型定义在 msg/wire）

| 事件 | 什么时候发 | 载荷 |
|---|---|---|
| BranchForked | fork 的 genesis 提交时 | tree、branch、parent、at、kind、run |
| MessageCommitted | 一批 Node 条目提交时 | tree、branch、seq 区间、[]{nodeID, role, runID}、来源 id 列表 |
| SegmentCommitted | 段提交时 | tree、branch、seq、From/To、PromptVersion |
| TitleSet | 标题真的变了时 | branch、text、source |
| PinSet | 置顶状态变化时 | branch、pinned、at |
| BranchDeleted | 分支被标记删除时 | tree、branch、purgeable 分支列表（含随之失效的 delegate 后代） |
| TreeDeleted | 树被删除时，包括最后一个 user 分支被删 | tree、owner |

#### 领域服务

- `FoldPath(prefixes)`：按 Path 的顺序，把祖先前缀和本分支日志折叠成一个状态。段集合只取两部分：本分支 genesis 里的 Inherited，加上本分支自己的 Segment。不从祖先日志里收集段。
- `SegmentCandidates(s)`：返回路径上的段，附带 PromptVersion。用不用某个段由 run 的 loop 决定。
- `InheritSegments(parent, at)`：从父路径上筛出 To ≤ at 的段，写进 Fork 的 genesis。
- `CloseDangling(s, current)`：对每个 RunID ≠ current 的未结算调用，生成一条 interrupted 的 ToolResult。
- `CloseOpen(s, status)`：给全部未结算调用生成指定状态的结果。run 以失败或停止结束时，在 Failure 之前追加。
- `DelegateForkPoint(s)`：返回 `s.LastClosed`。
- `CheckWritable(t, m)`：树或分支已删除时，拒绝追加、fork 和元数据修改。
- `PlanBranchDelete(m, b)`：算出删除分支 b 时要做什么。
  - 把 b 标记为删除。
  - delegate 分支的最近 user 祖先已删除时，这个 delegate 分支也视为已删除。
  - 一棵子树全部已删除、而且不再被活分支的前缀引用时，列为可清理。
  - 所有 user 分支都删除时，计划里附带删除整棵树。
- `NewImportKey(source, key, content)`：先 Upcast，再对目标分支、标题、规范化编码的条目和客户端给的时间一起求哈希。不采信客户端传来的哈希。
- `RekeyImport(entries, branch, head, newID)`：把条目放到 branch 的 head 之后，给每个节点重新签发 NodeID，同时重映射 Failure.OnNode、段端点与 `ContextEpoch.SegmentID`。有原节点 ID 的分支按导入顺序重绑助手正文、图片引用、检查副本来源和生图回执里的自身图片，只认本节点和前面节点已有存储键的图片。不带上下文载荷的 injection 节点判为 ErrImportMalformed；原生 `context_epoch` / `context_delta` 条目与带 `context_epoch` / `context_delta` 的旧格式节点均原样保留并校验 `ToolRef`；清空 Origin.Run、Extras 和所有思考签名（D-mp23-4）。Annotations 保留。
- 导入先在写事务里查回执，命中就原样返回，没命中才校验内容（RekeyImport + ValidateImport）后写入：确保回滚后重试已成功导入仍拿到原回执。
- `ImportTimes(given, n, base)`：客户端给了时间的条目用它，没给的用 base 加下标微秒（旧规则）。
- `ValidateImport(entries)`：用同一套 BranchLog 不变量校验导入内容。只接受单分支、不含 Forked，并要求工具调用全部闭合。
- Upcast 定义在 msg/wire（`wire.Upcast(raw) (wire.Entry, error)`），domain 直接调用，不再自己留一份。

#### 错误

需要让外部区分的哨兵错误（调用方用来判断是哪种错的固定错误值）定义在 msg/wire，domain 用别名指向它们：

- ErrTreeNotFound
- ErrBranchDeleted
- ErrSeqConflict
- ErrForkPointInvalid
- ErrForkPointOpen

ErrUnknownEntryVersion 由 wire.Upcast 返回，domain 也用别名。store 校验租约失效时返回的 ErrLeaseLost 原样透传。

只在包内使用的错误：ErrTreeDeleted、ErrLeaseRequired、ErrLeaseMismatch、ErrToolResultOrphan、ErrToolCallOpen、ErrSegmentRange、ErrSegmentOverlap、ErrInlineBlob、ErrImportKeyConflict、ErrImportMalformed、ErrMetaVersionConflict。
### 用例

用例是一个完整的操作，比如“导入一棵树”“改标题”。command 会写数据，query 只读。

| 名称 | 类型 | 输入 | 输出 | 端口 |
|---|---|---|---|---|
| OpenRoot | command | owner, tree, root, at | error | Repos, TreeRepo, BranchRepo, MetaRepo |
| ForkBranch | command | owner, parent, at NodeID, child, run, ts | wire.BranchForked, replayed bool, error | Repos, BranchRepo, MetaRepo, Listing |
| AppendEntries | command | branch, expected, lease, entries | []wire.Committed, 新 Head, error | Repos, BranchRepo, Listing |
| Import | command | principal, source, 条数, 逐条构造函数 | 每条的 tree、branch、Nos、duplicate、error；整个请求超限为 ErrImportRateLimited | DB, Binder, TreeRepo, BranchRepo, MetaRepo, WriterLeases, ImportRepo, Listing, Clock |
| SetTitle | command | owner, branch, Title | error | DB, Binder, BranchRepo, MetaRepo, Listing |
| SetPinned | command | owner, branch, on | error | DB, Binder, BranchRepo, MetaRepo, Listing, Clock |
| DeleteBranchIn | command | Repos, running, owner, branch, at | Deletion, error（见下） | Repos, TreeRepo, BranchRepo, MetaRepo, Listing |
| GetTreeMap | query | owner, tree | domain.TreeMap | TreeRepo, BranchRepo |
| ReadHistory | query | owner, branch, before, limit | []wire.PathEntry, next | BranchRepo |
| ReadBranchRows | query | owner, branch | domain.History | BranchRepo |
| ReadTreeRows | query | owner, tree | []domain.Row | TreeRepo, BranchRepo |
| FoldBranch | query | branch | wire.PathView | BranchRepo |

表里放不下的说明：

- OpenRoot、ForkBranch 的 Repos 绑定在准入 Tx 上。准入是决定“这次运行能不能开始”的那一步。
- AppendEntries 的 Repos 绑定在调用方的 Tx 上：认领、round 提交、run 结束或导入批次。
- 独立命令（Import、SetTitle、SetPinned）持有 `store.DB`，自己 `InTx`，在事务里 `activity/app` 的 Begin 拿到这次事务的列表收集，经 Binder 拿到绑定这个事务和收集的 Repos，最后一步 Flush（D-r3-3、D-r3-14）。
- DeleteBranchIn 的 Repos 绑定在调用方的 Tx 上：删分支要在同一事务里停掉分支上的运行，由 run 的删分支开事务。本上下文没有自己开事务的删除命令。
- GetTreeMap 的结果只供本上下文的 httpapi 使用。
- FoldBranch 只供进程内受信的调用方使用，不做 owner 校验。

各用例的要点：

- **OpenRoot**：建一棵新树和它的根分支。
  - Trees.Insert 用 ON CONFLICT DO NOTHING，已存在就什么也不做。
  - Genesis 返回 existed=true，说明这是准入的幂等重放，直接返回 nil。
  - 本用例不交列表变化。列表条目由第一个 MessageCommitted 建立。
- **ForkBranch**：从父分支的某个节点分叉出子分支。
  - Genesis 返回 existed=true 时，返回 replayed=true，跳过后续写入。
  - 否则执行 BumpChildEpoch(parent)，让并发进行的删除能察觉到新子分支。父行已删除时返回 ErrBranchDeleted。
- **AppendEntries**：分三步，各管一件事。
  - WriteView 做 O(1) 读，取出当前写视图。
  - domain 的 `v.Append` 做全部校验。
  - `Branches.Append` 只负责持久化。
  - ErrSeqConflict、ErrBranchDeleted、ErrLeaseLost 原样透传。
- **Import**：一次请求先在一个 Tx 里给调用者计一次数（每分钟上限，D-mp23-6），超限整个请求返回 ErrImportRateLimited、什么都不写；之后逐条导入，一条失败不影响别的。每条：
  - 先 `Process.Hold(WriterKey(branch))`，再开一个 Tx：先按 (owner, source, key) 找回执，有就按 ContentHash 判重复或 ErrImportKeyConflict；没有就建新树（根分支、Meta、显式标题）或确认目标是自己的活分支（否则 ErrBranchNotFound / ErrForbidden），以进程身份取得写者钥匙（有活着的持有者时返回 ErrImportBusy），经 AppendEntries 同一条追加路径写入（节点索引带 role、列表、自动标题都照常），带上每条的时间，放手，写回执。
  - 回执插入冲突说明并发的同一导入先提交了，整个 Tx 重跑一次，读到它的回执。
  - 整条导入一个 Tx，不分批、不续导：成功前读路径看不到半棵树（D-mp23-1）。
- ~~**ExportPath / ImportPath**~~（M47 删除，只为回放 Seed 存在）：
  - 一批只含一个分支。ImportID 由 (branch, upTo) 派生。
  - 历史只追加、fork 点不变，所以各页可以在不同的读事务里分别读取，结果仍能拼成同一条路径。
  - held=nil 而批次里没有 Genesis 时，返回 ErrImportOrder。
  - Create 返回 ErrStreamExists 时原样返回。
- **SetTitle / SetPinned**：在一个 InTx 内依次读、Authorize、执行领域命令、Save(CAS)，最后 Flush。遇到 ErrMetaVersionConflict 时重读重试，最多 3 次。
- **DeleteBranchIn**：
  - 只打删除标记，日志、节点索引和元数据都保留。MarkDeleted 以读到的 child_epoch 为条件，不符时返回 ErrForkRace，由开事务的一方整体重跑。
  - 已删或不存在返回 ErrBranchNotFound，别人的分支返回 ErrForbidden；对外怎样映射由调用方决定。
- **ReadHistory**：返回完整的原始历史，包括 Segment 和 Failure 条目。被段遮蔽的节点也照常返回。
- **ReadBranchRows**：一个分支的整条可见路径，带每条消息的兄弟选项和 context start，旧前端的会话历史和准入找最后一条用户消息都用它。只读这条路径各段前缀的正文（每段读到路径离开它的地方），兄弟、父消息号和显示分支从节点索引算，不读兄弟的正文（D-hist-1）。语句数是 2 + 路径深度 + 1。
- **ReadTreeRows**：整棵树所有活分支的可见消息，会话地图和旧前端的树视图用它。它要显示的每条消息的正文，所以只读活路径覆盖到的部分（`LiveTree.Cover`）：每个被覆盖的分支读到活路径读到的最后一个 seq，已删分支和委派分支只读到活的用户分支从它分出去的地方，没有就不读；索引从读到的正文里建，和 ReadBranchRows 共用同一段建行代码。
- **FoldBranch**：run 的 loop 在 attempt 开始时调用一次，memory 在提取时调用。
### 端口

端口是本上下文写给自己的接口，说明“我需要存储帮我做什么”，由数据适配器实现。

```go
package app

// Repos：一组绑定在同一个 store.Tx 上的仓储，一起提交、一起回滚。
// app 只持有和往下传不透明的句柄，不能拿它跑 SQL；事务显式传入，不经 ctx 传递（D-r3-2）。
type Repos interface {
	Trees() TreeRepo
	Branches() BranchRepo
	Metas() MetaRepo
	Leases() WriterLeases
}

// Binder 返回绑定 tx 的 Repos，只在 tx 存活期间有效；conversation/data 的 Bind 就是它，由 host 注入（D-r3-3）。
// l 是开事务的一方用 activity/app 的 Begin 拿到的这次事务的列表收集：
// 写入把自己的变化翻成 activity/domain 的条目交给 l，由开事务的一方最后一步 Flush（D-r3-14）。
type Binder func(tx store.Tx, l *actapp.Listing) Repos

// 独立命令自己开事务：持有 store.DB，调 InTx。内部不重试，是否重跑由用例决定；
// 遇到死锁或序列化失败时整事务重做，由 InTx 统一处理（D-r2-6）。

// TreeRepo：Insert 执行可移植的 INSERT … ON CONFLICT DO NOTHING
// （冲突目标为主键），冲突不会让 Tx 失效。
// Remove 级联删除分支行、节点索引和 Meta。
type TreeRepo interface {
	Get(ctx context.Context, id kernel.TreeID) (domain.Tree, error)
	Insert(ctx context.Context, t domain.Tree) (inserted bool, err error)
	Remove(ctx context.Context, id kernel.TreeID) error
}

// BranchRepo：
// Genesis 先调 Logs.Create(FenceKey=WriterKey(branch))，ErrStreamExists 时返回 existed=true 且不写任何行。
// Append 先执行 UPDATE … WHERE head=expected AND deleted=false，影响 0 行时重读，
// 以区分 ErrBranchDeleted 和 ErrSeqConflict；然后带 fence 调 Logs.Append，最后写入 NodeID 索引。
// WriteView 是 O(1) 读，行不存在时返回 ErrBranchDeleted；在写事务里锁住该行（PG 上 FOR UPDATE），
// 事务据此做的决定（续导、从父分支 fork）到提交时仍成立。
// LockBranch 锁住分支行到 Tx 结束，按分支先读后写的写者在这一行上排队；行不存在时什么都不锁。
// 在动执行树的事务里排在根锁之后（D-r4-7 第③步，D-r4b-5）。SQLite 上两者都不加锁。
// MarkDeleted 和 Purge 以 child_epoch 为条件，不符时返回 errForkRace。
type BranchRepo interface {
	WriteView(ctx context.Context, b kernel.BranchID) (domain.WriteView, error)
	ForkPoint(ctx context.Context, n kernel.NodeID) (ref wire.NodeRef, closed bool, err error)
	Map(ctx context.Context, t kernel.TreeID) (domain.TreeMap, map[kernel.BranchID]int64, error)
	Genesis(ctx context.Context, row domain.BranchRow, e wire.Entry, v domain.WriteView) (existed bool, err error)
	BumpChildEpoch(ctx context.Context, parent kernel.BranchID) error
	Append(ctx context.Context, b kernel.BranchID, expected kernel.Seq, lease *kernel.LeaseRef, next domain.WriteView, c []wire.Committed) error
	ReadRange(ctx context.Context, b kernel.BranchID, from, to kernel.Seq) ([]wire.RawEntry, error)
	MarkDeleted(ctx context.Context, b kernel.BranchID, ifEpoch int64) error
	Purge(ctx context.Context, bs []kernel.BranchID, ifEpochs []int64) error
}

// WriterLeases：绑定在 Repos 的 tx 上，逐个转发 store.Leases 的同名方法，错误原样透传。
// key 只用 kernel.WriterKey(branch)。Forget 只在 purge 时调用。
type WriterLeases interface {
	Acquire(ctx context.Context, key string) (kernel.LeaseRef, error) // 调用前已 Hold
	Release(ctx context.Context, ref kernel.LeaseRef) error
	Forget(ctx context.Context, key string) error
}

// MetaRepo：Save 做 version CAS，不匹配时返回 ErrMetaVersionConflict。
type MetaRepo interface {
	Get(ctx context.Context, b kernel.BranchID) (domain.BranchMeta, error)
	Insert(ctx context.Context, m domain.BranchMeta) error
	Save(ctx context.Context, m domain.BranchMeta) error
}

// 列表：改标题、fork、导入、round 提交、删分支、置顶都把自己的变化翻成 activity 的条目
// （BranchForked、MessageCommitted、TitleSet、PinSet 等），交给 Repos 绑定的那份列表收集（原 run/commit 的 listing_translate.go 里
// conversation 的部分）。委派 fork 的谱系（Spawn）由 run 补上。Flush 返回错误时整个事务回滚。
// 删分支的跨上下文部分（收件箱行、memory 的游标）在 run/app 的删分支事务里（D-r1-8、D-r3-7）。

type PathCursor struct {
	Branch int // 路径下标
	After  kernel.Seq
}

type PathBatch struct {
	ImportID string
	Tree     domain.Tree
	Row      domain.BranchRow
	Genesis  *wire.RawEntry
	Raw      []wire.RawEntry
	Done     bool
	Next     *PathCursor
}
```

时间来源：`kernel.Clock`（`Now() time.Time`）由 shared kernel 提供，有墙钟和逻辑时钟两种实现，逻辑时钟只给测试用。只有独立执行的命令自己取时间；参与外层事务的用例，时间由调用方传入。
### 入口

- **conversation/httpapi**：对外的 REST 接口。
  - `GET /trees/{id}/map` 调 GetTreeMap。
  - `GET /branches/{id}/history` 调 ReadHistory。
  - `PATCH /branches/{id}` 按改的字段调 SetTitle 或 SetPinned。
  - `POST /branches/{id}/attachments/resolve` 调 ResolveAttachments：在分支路径上解析 1–64 个 `attachment:/` 引用，给出图片和新签名的 URL（`expires_in` 是 URL 实际剩余的秒数）；解析不到的引用（兄弟分支的、别人的、不存在的、文件、只存 inline 的图）直接省略，仍返回 200。消息读取（`GET /branches/{id}/messages`、`GET /trees/{id}/messages`）在助手节点的 `view.resolved_attachments` 里给出同样的结果，只在该节点自己和它的祖先里找，不另查库。
  - 图片直连失败时，网页可用登录态请求 `GET /branches/{id}/attachments/content?ref=attachment:/节点/序号`。`ResolveAttachment` 按当前用户和分支路径找展示图，确认分支可见后由 `Keys.Open` 核对文件归属，按实际图片类型流式返回。缩略图仍返回缩略图，不追溯原图。只接受附件引用，不接受存储键或外部网址。
  - 删分支的 `DELETE /branches/{id}` 不在这里：它要停掉分支上的运行，由 run/httpapi 调 run 的 DeleteBranch（D-cln-1）。

  错误映射：ErrTreeNotFound 和 ErrBranchDeleted 返回 404；ForkRace 重试耗尽返回 409。原生 `POST /conversation-imports` 和兼容路由 `POST /api/v1/conversation-imports` 都只接收消息，按下标生成的临时 ID 不用于重绑附件。这里没有 fork 接口，因为用户从某条消息 fork 走的是 run.Admit。
- **被上层直接调用（没有独立包）**：有些写入要和别的上下文放在同一个事务里，由上层开事务、往下调（D-r3-1）。
  - conversation 参与准入、输入认领、round 提交和 run 结束这几个事务，它们都由 run 开（准入等在 `run/app`，输入认领和 round 提交在 `run/app/loop`）。
  - 开事务的一方经 conversation 的 Binder 拿到绑定自己事务和列表收集的 Repos，调用 OpenRoot、ForkBranch、AppendEntries。
  - run 的 loop 写入的是它自己建好的 `wire.Node`（服务端造的节点直接建，模型的回复转一次），经 AppendEntries；读取经 `conversation/app.Service.ReadMessages`，拿到的是折叠好的 PathView，不转 eino 消息。转换只在 loop 交给模型和从模型拿回两处（D-a312-1、D-a312-2）。
  - Head、未结算调用和候选段直接取 FoldBranch 返回的 PathView。
  - 契约：run 结束事务遇到 ErrBranchDeleted 时视为终态，跳过 Failure，照常提交。输入认领或 round 提交遇到它时，attempt 以 cancelled 结束，不进入重试。
- ~~**回放 Seed（由 host 调用）**~~（M47 删除）：循环执行两步，直到 `Next == nil`。先在生产库的读快照上调 `ExportPath`，再在隔离实例上每批开一个 InTx 调 `ImportPath`。全程只搬运 wire 条目，不经过 msg 转换。

### 数据适配器

`conversation/data` 实现上面所有端口。用到的 store 原语有 DB.InTx/Read、Logs.Create/Append/Range、Leases、Hints.Publish、ExpectOne 和 Pick。

- 日志只存 msg/wire 的版本化 JSON。
- SQL 只写一份可移植版本，方言差异只经 `store.Pick` 处理。ON CONFLICT DO NOTHING 在 PG 和 SQLite 上写法相同。
- 分支行的列为 head、deleted、child_epoch 和写视图字段。
- 节点索引（`conv_nodes`）每个节点一行：id、所在分支和 seq、消息号、是否闭合、role。role 让读历史不读正文就能分兄弟组、跳过隐藏的注入节点（D-hist-2）；迁移 0004 从日志条目补齐已有的行（D-hist-3）。`NodeIndex(tree)` 只读这张表和分支行。
- 行锁只有分支行一处（`WriteView` 在写事务里、`LockBranch`），锁子句经 `query.Pick` 拿（D-r4b-5）。run 入队 Turn 前调 `LockBranch`，并发写者不会同时挤进最后一个空位，对应旧系统的会话锁。
- 迁移文件分别放在 `migrations/pg` 和 `migrations/sqlite`。
- 导出的函数有 `Bind(tx, l) app.Repos`（即 app 的 Binder）、`ReadBind(q)`、`AppendMessages`，它们本身不含规则（ExportPath、ImportPath 随 M47 删除）。
- `AppendMessages` 是 conversation 里唯一调用 `msg.ToWire` 的地方，生产代码不再调它（loop 自己建 `wire.Node`，D-a312-2），留着给本包的往返测试。转换失败时一条都不写。未注册的 Extra 键被丢弃并计数。conversation 不调 `msg.FromWire`：`ReadMessages` 只折叠，不转换（D-a312-1）。
- 测试用 `store/storetest/matrix.Run` 在 PG 和 SQLite 上各跑一遍，PG 没配 DSN 时跳过。覆盖以下场景：
  - 运行中被 fork 时，Append 不受影响。
  - fork 与删除并发。
  - 僵尸写者被 ErrLeaseLost 拒绝。
  - Genesis 重放后 Tx 仍可用。
  - 并发重复导入只有一棵树；追加导入和别的写者并发时仍是一条链；删树后同一导入可以重来；导入计数按窗口重置。
  - purge 后 WriterKey 行被 Forget。
  - AppendMessages 写入、ReadMessages 读出再逐节点 FromWire，与原值相等。
  - 旧版本条目经 upcaster 后能被读出。

### 包与允许的 import

| 包 | 内容 | 可 import |
|---|---|---|
| `msg/wire` | 版本化 Entry/Node/Part、upcaster、Extras 注册表、读模型（NodeRef、PathEntry、PathView、Committed）、事实载荷、五个哨兵错误 | stdlib, kernel。`go list -deps` 里不得出现 eino |
| `msg` | eino schema 别名、`Node{ID; Meta; Msg *schema.Message}`、ToWire/FromWire | stdlib, kernel, msg/wire, eino/schema |
| `conversation/domain` | 聚合、日志、WriteView、PathState、领域服务、错误 | stdlib, kernel, msg/wire, agui |
| `conversation/app` | 用例（每个一个类型，构造函数参数就是依赖列表）、端口、errForkRace、errImportRace、ErrImportBusy、ErrImportRateLimited | stdlib, kernel, msg/wire, store（只用不透明的事务句柄和 DB）, activity/app 与 activity/domain（列表收集和条目）, conversation/domain（不 import msg） |
| `conversation/data` | 出站实现，以及 Bind、ReadBind、AppendMessages | stdlib, kernel, msg/wire, msg（只用于 AppendMessages）, store, conversation/domain, conversation/app。测试另可 import storetest/matrix |
| `conversation/httpapi` | REST 入口 | stdlib, kernel, msg/wire, conversation/app, conversation/domain |

更高层的上下文按 05-layout 第 2 节的规则一直接 import `conversation/app` 和 `conversation/domain`，调用例和写入函数；`data/*` 和入口包只给本上下文和 host 用。另外按需 import `msg/wire` 或 `msg`：

- `msg/wire`：用于 domain、判断哨兵错误。
- `msg`：用于和 eino 绑定的 app 层。

host 可以 import 全部包，它构造 sqlstore，把 Bind 注入给 app。

```mermaid
flowchart TB
  http["conversation/httpapi"]
  upper["上层用例<br/>准入/认领/round/结束 Tx"]
  host["host<br/>构造并注入 Bind"]
  act["activity/app<br/>列表收集"]
  app["conversation/app<br/>用例 + 端口"]
  dom["conversation/domain<br/>Tree / BranchLog / BranchMeta / TreeMap"]
  sql["conversation/data<br/>Bind / AppendMessages"]
  wire["msg/wire<br/>版本化格式 + 变化类型 + 哨兵"]
  msgp["msg<br/>eino 绑定"]
  store["store<br/>Logs / Leases / Hints / InTx"]
  http --> app
  upper --> app
  host --> sql
  app --> act
  app --> dom
  sql --> app
  sql --> store
  sql --> msgp
  dom --> wire
  app --> wire
  msgp --> wire
```
