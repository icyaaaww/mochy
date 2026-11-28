# 新系统实现计划

- 模块：`github.com/mochyai/mochy`，目录 `mochy`，Go 1.24

下面先列外部依赖，再按阶段 P0～P6 列出每一项要写的包和测试，最后是两个二进制的组成、验证命令和暂不实现的部分。

## 依赖

- `github.com/cloudwego/eino@v0.9.21`：M15 的 agent、模型和工具基础。
  - `agentloop/app` 用它 ADK 里的 `ChatModelAgent` 和 `Runner`。
  - `model` 用它的 `ChatModel` 和 `ModelFailoverConfig`。
  - `toolrt`、`tools`、`msg` 用它的工具接口和 schema。
  - domain 包（只放纯业务规则的那一层）不 import eino。
- `github.com/cloudwego/eino-ext/components/model/openai@<P0 锁定的精确版本：与 eino v0.9.21 兼容的最新一版>`：`model/data/protocol` 用它给 OpenAI 兼容渠道构造 `ChatModel`。
  - `HTTPClient.Transport` 注入 `egress.RoundTripper`（出网层）。
  - SDK 自带的重试设为 0（D-int-61）。
- `modernc.org/sqlite@v1.34.5`：给 `store/sqlite` 用。它是纯 Go 驱动，desktop 构建不需要 cgo。
- `github.com/jackc/pgx/v5@v5.7.2`：给 `store/pg` 用，分两种用法。
  - 可移植仓储（两种数据库共用的那份 SQL 代码）通过 `pgx/v5/stdlib` 走 `database/sql`。
  - Hint（进程之间“有新东西了”的唤醒通知）走 LISTEN/NOTIFY，用 pgx 原生长连接。
- `honnef.co/go/tools/cmd/staticcheck@2025.1.1`：只在验证时通过 `go run` 调用，不写进 go.mod。

## 阶段

每一项都写明：要建哪些包、依赖哪几项、做什么、怎么测。

### P0 骨架与共享内核

#### P0-skel：模块骨架、共享内核、分层检查

包：`mochy`、`mochy/kernel`、`mochy/kernel/clocktest`、`mochy/archtest`。依赖：无。

- go.mod 一次写全所有依赖，并执行 `go mod download`。此后只有这一项能改 go.mod/go.sum。
- kernel 是共享内核：所有上下文都能用的基础类型。它按 shared_kernel 的定义实现，包括：
  - ID 类型与解析；
  - `WriterKey`、`ExecFenceKey`、`DeriveExecID`；
  - `Pos`、`Principal`、`Secret`、`RequestID`；
  - `Seq`/`Cursor(gen, offset)`、`LeaseRef`、`ThinkingLevel`；
  - `Clock`，有 wall 与 logical 两个实现。
- archtest 是一个自动检查“谁能 import 谁”的测试。它从第一天起就写全规则表，覆盖：
  - L0–L10 分层（每个上下文有层号，只能依赖层号更低的）；
  - domain 闭包（domain 包能依赖到的范围）；
  - eino 白名单（哪些包允许 import eino）；
  - desktop 禁链（desktop 二进制不许链接的包）。

测试：

- kernel 表驱动测试：`DeriveExecID` 是确定的；`WriterKey` 与 `ExecFenceKey` 格式正确；`Cursor` 比较正确。
- clocktest 是契约套件，对 wall 和 logical 各跑一遍。契约套件指同一接口的每个实现都必须通过的同一套测试。
- `TestArchitecture` 在空树上通过。

### P1 语言包、定义包与契约套件

这一阶段写三类东西：语言包（多个上下文共用的公共类型），定义包（只放接缝的接口和类型），契约套件。接缝指有多种实现可换的边界，比如存储、文件存储、身份认证。

#### P1-lang：消息、事件、工具、录制的公共类型

包：`mochy/msg/wire`、`mochy/msg`、`mochy/agui`、`mochy/tool`、`mochy/rec`。依赖：P0-skel。

下面四个是纯语言包，均按 D-int-63/64：

- `msg/wire`：带版本的 `Entry`、upcaster（把旧版本数据升级到新版本的转换器）、`Extras` 注册表、读模型和事实载荷。
- `agui`：前后端流式事件协议的事件，以及 round-reset。
- `tool`：只含值类型。
- `rec`：`Event` 与 `RecordingMeta`。

另外 `msg` 是绑定 eino 的包：含 schema 别名、`Node` 与 `ToWire`/`FromWire`。

测试：

- wire 的 golden 往返测试（和存好的标准输出逐字比对）与 upcaster 测试。
- `msg` 的 `ToWire`/`FromWire` 往返测试；未注册的 Extra 键被丢弃并计数。
- `agui` 编码 golden 测试。

#### P1-store-def：存储接缝的定义、规则和契约套件

包：`mochy/store`、`mochy/store/domain`、`mochy/store/storetest`。依赖：P0-skel。

- `store` 定义包逐字采用 seams 节（接缝设计那一节）的定义：`DB`、`Q`、`Tx`、`Leases`、`Logs`、`Facts`、`Hints`、`ExpectOne`、`Pick`、`Migrations`、`IsolationID` 和错误。
- `store/domain` 实现 `Lease`、`Log`、`Facts`、`MigrationLedger` 的规则，以及 `SplitBatch`、`Visible`、`RebaseEpoch`、`PruneBound`、`CoalesceHints`。
- `storetest` 按 publishes 清单写全契约用例。

测试：

- `store/domain` 规则测试，覆盖下面几条：
  - gen 单调。gen 是租约（“这件事归我管到某时刻”的一行记录）每换一次主人就加一的代号。
  - fence 三项校验。fence 指写数据时附上自己的代号，代号过时的写入会被拒绝。
  - `expectedSeq` 冲突。
  - 水位与清理下界。水位是按顺序读事实时的安全线，线以下不会再有新提交插进来。
- `storetest` 在 P3 对两个引擎运行。

#### P1-blob-def：文件存储接缝的定义

包：`mochy/blob`、`mochy/blob/blobtest`。依赖：P0-skel。

- blob 定义包，含 `PutIfAbsent`、`GetRange`、`SignedURL`，以及 `PublicURLReachable` 能力位。
- blobtest 契约套件。

测试：套件在 P3 对 localfs 运行。

#### P1-identity-def：身份接缝的定义

包：`mochy/identity`、`mochy/identity/identitytest`。依赖：P0-skel。

- identity 定义包：`Provider`、`Authenticator`、`External`、`ErrRejected`/`ErrUndetermined`、`SessionVerifier`、`LoginService`、`BuiltinDeps`、`RequireAdmin`、`ErrNotAdmin`。
- 契约套件入口 `identitytest.Run(t, Fixture)`。

测试：`RequireAdmin` 单元测试；套件在 P3 对 `identity/local` 运行。

#### P1-execenv-def：执行环境接缝的定义

执行环境指能读写文件、能跑命令的地方，比如用户的电脑。

包：`mochy/execenv`、`mochy/execenv/execenvtest`、`mochy/execenv/fake`。依赖：P0-skel。

- execenv 定义包：`Provisioner`、`World`、`Ref`、`Spec`、`Terminal` 等，按 seams 节。
- 契约套件 execenvtest。
- 测试用提供方 fake（提供方指接缝的一个具体实现）。archtest 规定 fake 只能被测试导入。

测试：execenvtest 对 fake 运行并全部通过。

#### P1-egress-def：出网层的定义

出网层负责把模型的 HTTP 请求真正发出去。

包：`mochy/egress`、`mochy/egress/domain`、`mochy/egress/egresstest`。依赖：P0-skel。

- `egress/domain` 定义值类型：`Target`、`Request`、`Auth`、`Attempt`、`Readiness`、`Error`、`Kind`、`Location`、`Reason`。
- egress 定义包把这些类型用别名重新导出，并定义 `Sender`、`RoundTripper(s, t, tpl, obs)`、`RequestTemplate`、`AuthSlot`、`PlaceholderKey`、`Observation`（D-int-37/62）。
- egresstest 按提供方声明的 `Caps`（能力）选择要跑的用例。

测试：`egress/domain` 规则测试：`Readiness` 的原因分类正确；`Auth` 替换只作用于占位符。

#### P1-web-def：联网搜索与抓取的端口

端口指一个上下文自己写的接口，说明“我需要别人提供什么”。

包：`mochy/tools/web`、`mochy/tools/web/webtest`。依赖：P0-skel。

- `tools/web` 端口包：`Searcher`、`Fetcher`、请求与响应值、`DialFunc`、`Error{Kind}`。
- webtest 提供 `RunSearcher` 和 `RunFetcher`。

测试：套件在 P3 对 httpfetch 运行。

#### P1-rt：工具运行时的定义

包：`mochy/toolrt`、`mochy/toolrt/toolrttest`、`mochy/inject`。依赖：P1-lang、P1-execenv-def、P1-store-def。

- toolrt 按 D-int-66 定义下面这些，包文档写明每一项的保证：
  - `Tool`、`Intent`、`Resumable`；
  - `Scope`、`AwaitScope`、`WithScope`/`ScopeOf`；
  - `Outcome`、`Invocation`、`Exec`、`Tap`；
  - `AwaitFunc`、`AwaitTap`、`Emitter` 和错误。
- toolrttest 是契约套件。
- inject 定义 `Contributor` 和 `Req`。

测试：toolrttest 在 P2-tools 中对 `tools/app.Execute` 与 `AwaitCall` 运行。

#### P1-testkit：假的 OpenAI 兼容上游

包：`mochy/testkit/fakeoai`。依赖：P0-skel。

这是一个按脚本应答的 OpenAI 兼容假上游，用 `httptest.Server` 实现。

- `/chat/completions` 支持流式与非流式、`tool_calls`、usage 块。
- 可以注入故障：5xx、429+Retry-After、流中断，以及按信号停住的阻塞点。
- 记录收到的请求头。
- `/models` 供 `FetchRemoteModels` 使用。
- archtest 规定只有测试能导入它。

测试：自测，确认脚本回放的顺序正确，阻塞点可以释放。

### P2 全部上下文的 domain 与 app（只用手写 fake）

上下文指一块独立的业务，有自己的数据和规则，代码里是一个顶层目录。每个上下文内部分三层：domain 是纯业务规则，app 是用例（“发送一条消息”这种完整操作），data 是存储实现。这一阶段只写 domain 和 app，测试只用手写的假实现（fake）。

#### P2-store-app：存储的用例层

包：`mochy/store/app`。依赖：P1-store-def。

- 声明端口：`Engine`、`HintBus`、`MigrationLock`、`LeaseRepo`、`LogRepo`、`FactRepo`、`LedgerRepo`。
- 实现 `store.DB` 除 `Isolate` 以外的方法。
- 持有三样状态：ctx 里的事务标记、`Tx` 的 aborted 状态、`OnCommit` 回调。

测试，用内存 fake 端口：

- `OnCommit` 只在提交后执行，回滚时不执行。
- 出现 `ErrLeaseLost` 之后，`Tx` 仍可提交。
- 嵌套 `InTx` 被拒绝。

#### P2-work：工作项

工作项是存在数据库里的待办任务，多个进程可以抢着认领、续租、超时重试。

包：`mochy/work/domain`、`mochy/work/app`。依赖：P1-store-def。

- `work/domain` 实现 `Item`、`AttemptLog`、`TailCursor`、`ClaimableView`、`Classify`、`Backoff`。
- `work/app` 实现用例：`Enqueue`、`Claim`、`Renew`、`Cancel`、`Reschedule`、`End`、`Drain`、尾随推进等。尾随指按顺序读别的上下文记下的事实，做自己的反应。
- `work/app` 还实现 `Registry`、`KindSpec`（含 `FenceKey`）和 `AttemptEnd` 钩子。

测试：

- domain 测试覆盖状态转换全表：Scheduled、Running、Parked、终态；`Reschedule` 对终态返回 `ErrTerminal`。
- 用例用 fake 的 `Items`、`Tails`、`Hints` 测试：
  - 接管时 gen 加一；
  - `Drain` 后停止认领；
  - 取消原因的哨兵值正确。

#### P2-identity：身份

包：`mochy/identity/domain`、`mochy/identity/app`。依赖：P1-identity-def。

- `identity/domain` 实现 `Account`、`SessionClaims` 的规则。
- `identity/app` 实现 `Service` 的 `Resolve`、`IssueTicket`、`RedeemTicket`、`WatchRevocations`，以及账户快照用例。

测试，用 fake 端口：

- ticket 只能兑换一次，并且会过期。
- `Undetermined` 与 `Rejected` 区分开。
- admin 由 allowlist 判定。

#### P2-machine：配对上来的电脑

machine 指配对上来的用户电脑。

包：`mochy/machine/domain`、`mochy/machine/app`、`mochy/machine/proto`。依赖：P1-execenv-def。

- `machine/domain` 实现配对、Holder（持有者）的 epoch（代号）、Call 日志，以及 `DaemonSeq`/`LogSeq` 的换算。
- `machine/app` 实现：
  - `RegisterLocal`：desktop 把本机登记为 machine；
  - Holder 认领（`Steal`）；
  - Call 路由：本进程持有就直接调，跨进程就写 DB 行再发 Hint；
  - `Connections` 表。
- `machine/proto` 定义带版本的帧协议。

测试，用 fake：

- 旧 epoch 的调用被拒绝。
- 本进程持有时不落库。
- 跨进程时写 Call 行并发 Hint。
- 吊销后调用失败。

#### P2-egress：出网层的用例

包：`mochy/egress/app`。依赖：P1-egress-def。

- `ByLocation` 组合。
- `Readiness` 判定。
- 一条规则：一个绑定只允许一次 `RoundTrip`。
- 出网前把占位凭据替换为真实的 `Auth`。

测试，用 fake `Sender`：

- 第二次 `RoundTrip` 被拒绝。
- `NotSent` 与 `Sent` 的 `Observation` 正确。
- 明文凭据只出现在出站请求头里。

#### P2-model：模型与渠道

渠道是调某个模型的一条线路（某个服务商、某个 key）。

包：`mochy/model/domain`、`mochy/model/app`、`mochy/model/app/credtest`。依赖：P1-lang、P1-egress-def。

- `model/domain` 实现 `Channel`、`Catalog`、`Binding`、`Pin`、`Format`（含 `ErrUnsupportedFormat`）、`Switchable`、`AdvancePin`、`ClassifyHTTP`、`CheckThinking`。
- `model/app` 实现 `Bind(ctx, CallSpec) (Bound, error)`，以及渠道、目录的增删改查用例。
- `model/app` 声明端口：`CredentialSource`、`CredentialSealer`、`ChatModels`、`UsageRecorder`、`Repos`。
- credtest 是 `CredentialSource` 的契约套件。

测试：

- domain 测试：
  - midStream（流已经开始输出）一律不切换渠道；
  - 429/5xx 分类正确；
  - `Pin` 只在首块成功后推进。
- `Bind` 用 fake `ChatModels` 测试：
  - 候选按优先级排列；
  - 每次调用都有 `Begin`/`Finish` 配对；
  - 切换走 `GetFailoverModel`。

#### P2-usage：用量

包：`mochy/usage/domain`、`mochy/usage/app`。依赖：P1-store-def。

- `usage/domain` 实现 `AttemptIDOf`、`RollupKeys`、`RollupDelta`、`SameFinish`。
- `usage/app` 实现 `Begin`、`Finish`、`MarkInterrupted` 与查询用例。

测试，用 fake：

- 迟到的真实用量覆盖 Interrupted 记录。
- 同一次 `Finish` 重放是幂等的（重复提交只算一次）。
- lineage 与 subtree 聚合正确。

#### P2-files：文件

包：`mochy/files/domain`、`mochy/files/app`。依赖：P1-blob-def。

- `files/domain` 实现 `AccessPolicy`、`PlanUpload`。
- `files/app` 实现上传、签名和回收用例；`ReclaimPolicy` 在构造时校验。

测试，用 fake `Store` 与 `Blobs`：

- 越权读取返回 NotFound。
- `ReclaimPolicy` 非法时构造失败。
- 内容按 `ContentHash` 去重。

#### P2-conversation：会话历史

一个对话是一棵树，从某条消息分叉（Fork）就长出一个新分支。

包：`mochy/conversation/domain`、`mochy/conversation/app`。依赖：P1-lang、P1-store-def。

- `conversation/domain` 实现 `Tree`、`BranchLog`（genesis 为 `Root` 或 `Forked`）、`WriteView`、`PathState` 与压缩段。
- `conversation/app` 实现用例：建树、`Fork`、`Append(LeaseRef)`、`Fold`、读路径、导入。

测试，用 fake：

- `expectedSeq` 冲突。
- `Deleted` 之后拒绝写入。
- 同一棵树的两个分支追加互不影响（对应 S6）。
- `Fork` 的 `Inherited` 段正确。

#### P2-execution：执行记录与事件流

执行记录给每个 run、工具调用、命令和委派一个持久身份，并带一条可续读的事件流。

包：`mochy/execution/domain`、`mochy/execution/app`。依赖：P1-lang、P1-store-def。

- `execution/domain` 实现：
  - `Execution` 状态机；
  - 交付模式、谱系；
  - round 与 gen 规则：新的 `GenStart` 作废还没提交的 round。round 指一次模型调用加上它发起的工具调用。
- `execution/app` 实现：
  - `Start`、`SetDelivery`、`AcquireDriver`；
  - `Cancel`：唯一的停止入口，沿前台边级联；
  - `OpenAttemptIn`、`Emit`、`Follow`、`Settlement`；
  - 进程内的 `LiveHub`。

测试，用 fake：

- 缺少 `GenStart` 时写入返回 `ErrNoGenStart`。
- gen 不一致时，`Follow` 先发 `Reset` 再重放。
- 对已结束的执行 `Cancel` 是幂等的，返回它的终态。

#### P2-agent：助手配置

包：`mochy/agent/domain`、`mochy/agent/app`。依赖：P1-lang。

- `agent/domain` 实现 `Preset`、`Draft`、`ModelCaps`。
- `agent/app` 实现 `ResolveRunConfig`、`ListAgents`、`Preset` 与 `Draft` 用例、`RunConfig` 快照编解码和 `Selection` 映射。

测试，用 fake：

- 快照可以往返。
- `Draft` 晋升。
- 模型能力不足时拒绝。

#### P2-inbox：待处理的输入

inbox 存还没处理的输入：排队的消息、等用户回答的提问。

包：`mochy/inbox/domain`、`mochy/inbox/app`。依赖：P1-lang。

- `inbox/domain` 实现队列项、`Question`（含 `Kind=Approval`）、`Presence`。
- `inbox/app` 实现 `EnqueueIn`、`PromoteIn`、`ClaimIn`、`SupersedeIn`、`SettleIn`、`AbandonRunQuestionsIn`、`ReadAnswerIn`、`AnswerQuestion`，以及带版本的 `Fact`。

测试，用 fake：

- 重复作答返回同一结果。
- run 结束时放弃挂起的问题。
- `Presence` 租约 30 秒到期。

#### P2-tools：工具

包：`mochy/tools/domain`、`mochy/tools/app`。依赖：P1-rt、P1-web-def、P1-execenv-def。

- `tools/domain` 实现 `Registry`、`Assemble`、`Admit`、`ShapeResult`、`YieldDue`、`TodoList`。
- `tools/app` 实现：
  - `Execute`、`AwaitCall`、`AwaitBackground`；
  - `AssembleToolSet`（按 `Needs` 过滤）、`RegisterTools`、`NewWebTools`；
  - shell、文件读写、todo 等通用工具。

测试：

- toolrttest 对 `Execute` 与 `AwaitCall` 运行。
- shell 工具对 `execenv/fake` 测试。
- 没有 `World` 时，需要 `World` 的工具不进工具集。

#### P2-environment：分支的执行环境

包：`mochy/environment/domain`、`mochy/environment/app`。依赖：P1-execenv-def、P1-store-def。

- `environment/domain` 实现 `BranchEnv`、`Focus`、`Mount` 的审批状态。
- `environment/app` 实现：
  - `ResolveWorld`：等待审批时返回 `ErrAwaitingApproval`；
  - `MountMachine`、`ApplyMountApproval`、`SetFocus`、`InheritFocus`；
  - 与 execenv 之间的类型转换。

测试，用 fake：

- 未审批时返回 `ErrAwaitingApproval{Subject}`。
- 审批通过后返回 `World`。
- 拒绝后保持未挂载。
- 子分支继承焦点。

#### P2-agentloop：模型与工具的循环

包：`mochy/agentloop/domain`、`mochy/agentloop/app`、`mochy/agentloop/porttest`。依赖：P1-rt、P1-lang。

`agentloop/app.Driver.Drive` 按 D-int-65 实现，步骤是：

1. `OpenStream`；
2. 结算悬空的调用；
3. 从已提交的历史重建消息；
4. 新建 `ChatModelAgent`。

屏障、停靠与提交，由 loop 钩子在 `BeforeModelRewriteState`、`WrapModel`、`AfterModelRewriteState` 和 `Wrap*ToolCall` 里完成。

- domain 实现回合预算与 parked（停靠）判定。
- porttest 是 agentloop 所声明端口的契约套件。

测试，用手写的 fake `ChatModel`（实现 eino 接口）加 fake 端口：

- 模型输出先提交，再对外可见。
- parked 时返回 `ErrPark`。
- 租约丢失后不再提交。
- 崩溃后从历史恢复，不重复执行已提交的工具。

#### P2-run：一次运行

run 指用户发一条消息后，助手完整回答一次的过程。

包：`mochy/run/domain`、`mochy/run/app`。依赖：P1-lang。

- `run/domain` 实现 `Run`、`Delegation` 状态机。
- `run/app` 实现：
  - `Send`、`AdmitRun`、`ContinueRun`、`SendNow`；
  - `RunAttempt`：读到 Ended 直接返回 Done（D-int-73）；
  - `WakeOnFacts`、`WakeParkedOnSettle`、`FailAbandonedRun`；
  - `GetRun`、`ListActiveRuns`。

测试，用 fake：

- 同一分支只准入一个 run（准入指决定这次运行能不能开始）。
- 接管后 `RunAttempt` 续跑。
- 问题 Settled 后唤醒。
- 被放弃的 run 以失败收尾。

#### P2-activity：活动

包：`mochy/activity/domain`、`mochy/activity/app`。依赖：P1-lang。

- `activity/domain` 实现投影规则与 tombstone 窗口。投影是由事实算出来、专门给读用的数据；tombstone 是删除后留下的标记。
- `activity/app` 实现 `Subscribe`、`List`、`MarkRead`、`MarkUnread` 与投影的 `Apply`。

测试，用 fake：

- `since` 超出窗口时只回全量 `Snapshot`。
- `MarkRead` 幂等。

#### P2-memory：记忆

包：`mochy/memory/domain`、`mochy/memory/app`。依赖：P1-lang、P1-rt。

- `memory/domain` 实现记忆文档、冷却与退避规则。
- `memory/app` 实现入队、整合和注入贡献用例。

测试，用 fake：

- 冷却期内只排队，不执行。
- 退避时间递增。
- 关闭开关后不产生贡献。

#### P2-capture：录制

包：`mochy/capture/domain`、`mochy/capture/app`。依赖：P1-lang。

- `capture/domain` 实现录制分段与 `LossMarker` 规则。
- `capture/app` 实现录制、spool 与读取查询用例。

测试，用 fake：

- 有数据丢失时写 `LossMarker`。
- 删除录制后，读取返回 NotFound。

#### P2-lab：回放

包：`mochy/lab/domain`、`mochy/lab/app`。依赖：P1-lang。

- `lab/domain` 实现回放匹配（按 `kernel.Pos`）和分歧判定。
- `lab/app` 实现 `StackFactory`、`Answerer` 与回放用例的端口。

测试，用 fake：`Pos` 匹配正确；出现分歧时返回 `ErrDiverged`。

#### P2-host：进程与形态

host 负责把所有上下文组装起来。形态指同一份代码的部署方式，比如 desktop、single。

包：`mochy/host/domain`、`mochy/host/app`。依赖：P1-store-def、P1-blob-def、P1-identity-def、P1-execenv-def。

- `host/domain` 实现 `Plan`、`Process`、`Capabilities`。
- `host/app` 实现 `Boot`、`Drain`、`GetCapabilities`、`CheckReadiness`、`ProcessHolder`、`ProviderCatalog`。
- `host/app` 声明端口：`RootKeyStore`、`InstallIDSource`、`InstanceBeacon`。

测试，用 fake：

- form（形态）与 DSN 的组合是否合法。
- `Drain` 在已提交的边界让出。
- `Readiness` 汇总。

### P3 seam 提供方

这一阶段给接缝（seam）写具体实现，并用 P1 写好的契约套件测试。

#### P3-store：SQLite 与 PG 两个存储引擎

包：`mochy/store/data/sql`、`mochy/store/sqlite`、`mochy/store/pg`、`mochy/store/storetest/matrix`。依赖：P2-store-app。

- `store/data` 用可移植 SQL 写一份 `LeaseRepo`、`LogRepo`、`FactRepo`、`LedgerRepo`。方言差异只通过 `Pick` 处理。
- `store/sqlite` 提供：状态目录排他锁、rowid 水位、进程内 `HintBus`。
- `store/pg` 提供：xid8 加 `EpochBase`、`pg_snapshot_xmin` 水位、LISTEN/NOTIFY、迁移咨询锁。
- 两者都实现 `Open(ctx, dsn, migs)` 与 `Isolate`。
- `matrix.Run` 让同一套测试在两个引擎上各跑一遍；没设 DSN 时跳过 PG。

测试：

- storetest 在 SQLite 和 PG 上全部通过，覆盖：
  - 乱序提交；
  - `WriterKey` 围栏；
  - 过期列举；
  - `Forget`；
  - `Isolate` 重新附着。
- 第二个进程打开同一个 SQLite 状态目录时失败。

#### P3-blob：本地文件存储

包：`mochy/blob/localfs`。依赖：P1-blob-def。

- 原子写入：先写临时文件，再 rename。
- 签名 URL 由 host 的 `/blob/` 处理。
- `PublicURLReachable=false`。

测试：blobtest。

#### P3-identity：本地身份

包：`mochy/identity/local`。依赖：P1-identity-def。

- 提供 launch token 和 `InstanceBeacon`。
- 只认请求头里的 Bearer。

测试：identitytest。

#### P3-machine：本机执行

包：`mochy/machine/hostexec`、`mochy/machine/transport/inproc`、`mochy/machine/execenv`、`mochy/machine/data/sql`。依赖：P2-machine、P3-store。

- `hostexec` 在本机执行 `Op`：
  - 强制 timeout；
  - 收到取消时终止整个进程树；
  - 按 `CallID` 去重；
  - 按 `WorldKey` 维护带化身 id 的世界目录。
- `transport/inproc` 实现进程内传输。
- `machine/execenv` 逐字实现 `execenv.Provisioner`，负责 `Ref.Handle` 的编解码。
- `machine/data/sql` 存配对的电脑、holder 行和调用行。

测试：

- execenvtest 对 machine 提供方（inproc 加 hostexec）运行。
- `machine/data/sql` 通过 matrix 在两个引擎上测试。

#### P3-egress：直连出网

包：`mochy/egress/direct`、`mochy/egress/data/httpdirect`。依赖：P2-egress、P1-testkit。

- `egress/direct` 实现 `Sender`。它的拨号器有构造参数 `BlockPrivateNetworks`。
- `httpdirect` 是 `net/http` 客户端的适配。

测试：

- egresstest 对 direct 运行，对端是 fakeoai。
- `BlockPrivateNetworks=true` 时拒绝 loopback。

#### P3-model-chat：模型调用与凭据

包：`mochy/model/data/protocol`、`mochy/model/data/credsealed`、`mochy/model/data/credenv`。依赖：P2-model、P3-egress、P1-testkit。

- protocol 只注册 openai 格式。
  - `Candidate` 包装器每次调用依次做：铸一个 `RequestID`；`Begin`；新建 eino-ext 的 openai 客户端（`Transport` 为 `egress.RoundTripper`）；`Finish`。
  - 注册 Extra 编解码器与 origin。
  - 实现 `FetchRemoteModels` 的列表请求。
- credsealed 用 AES-GCM 密封 DB 列，也就是加密后再存进数据库。
- credenv 从运维设置的环境变量（env）读凭据。

测试：

- golden 测试经 fakeoai 覆盖：流式、`tool_calls`、usage、错误分类。
- 出站请求头里的 key 是真实值；eino-ext 只拿到 `PlaceholderKey`。
- credtest 对 credsealed 和 credenv 都运行。

#### P3-web：网页抓取与网络守卫

包：`mochy/tools/web/httpfetch`、`mochy/host/netguard`。依赖：P1-web-def。

- httpfetch 实现 `Fetcher`。
- netguard 是只用标准库的拨号守卫：拒绝私网地址和元数据地址，作为 `DialFunc` 注入。

测试：

- `webtest.RunFetcher` 用 httptest 运行。
- netguard 表驱动测试覆盖地址分类。

### P4 关键路径的数据适配器与入口

这一阶段给关键路径上的上下文写 data 层（存储实现）和入口（HTTP 接口、worker、尾随等）。下面说的“matrix 测试”，指通过 `matrix.Run` 在 SQLite 和 PG 上各跑一遍。

#### P4-work：工作项的存储与认领循环

包：`mochy/work/data/storesql`、`mochy/work/worker`。依赖：P2-work、P3-store。

- storesql 实现：
  - 端口；
  - `*Tx` 写入函数；
  - `TailSpec` 和 `AttemptEnd` 钩子调用；
  - 按引擎分目录的迁移。
- worker 是进程内的认领循环：
  - 靠 Hint 唤醒，另有兜底轮询；
  - 续租；
  - 取消 Hint；
  - `Drain`。

测试，matrix 测试：

- 两个 worker 并发认领时只有一方成功。
- 租约过期后被接管，gen 加一，旧持有者的 `End` 被拒绝。
- 尾随游标与尾随产生的效果在同一个事务里。

#### P4-identity：身份的存储与中间件

包：`mochy/identity/data/sql`、`mochy/identity/httpmw`。依赖：P2-identity、P3-store。

- `identity/data` 存账户快照与 ticket。
- httpmw 提供 `Middleware`、`StreamMiddleware` 和 `TicketHandler`（`POST /auth/ticket`）。

测试：

- matrix 测试。
- httptest 测试：没有凭据返回 401；ticket 只能用一次。

#### P4-model：模型的存储与管理接口

包：`mochy/model/data/sqlrepo`、`mochy/model/httpapi`。依赖：P2-model、P3-store。

- sqlrepo 实现渠道、目录、绑定、`Pin` 的仓储，以及 `Bind(tx)`、`ReleaseRunPinsIn` 和 `Seed`。
- httpapi 提供渠道与目录的 REST 接口，用 `RequireAdmin` 守卫。未注册的格式返回 `ErrUnsupportedFormat`。

测试：matrix 测试；httptest 测试覆盖错误映射。

#### P4-usage：用量的存储、接口与收尾

包：`mochy/usage/data/sql`、`mochy/usage/httpapi`、`mochy/usage/worker`。依赖：P2-usage、P3-store。

- `usage/data` 实现端口与 `Bind`。
- httpapi 提供 `/api/usage/stats`、trees、runs、requests。
- worker 导出 `OnAttemptEnd`，它调用 `MarkInterrupted`。

测试：matrix 测试；httptest 测试数据按 `Principal.Owner` 隔离。

#### P4-conversation：会话历史的存储与接口

包：`mochy/conversation/data/sqlstore`、`mochy/conversation/httpapi`。依赖：P2-conversation、P3-store。

- sqlstore 实现 `Bind`、`ReadBind`、`AppendMessages`/`ReadMessages`。msg 与 wire 之间的转换只在这里做。
- sqlstore 把 `BranchLog` 存成 `store.Log`，带 `FenceKey=WriterKey(branch)`。
- httpapi 提供树、分支、路径的读取。

测试，matrix 测试：

- 带围栏追加，旧 gen 被拒绝。
- 两个分支并发追加。
- wire 往返。

#### P4-execution：执行记录的存储、事件流与收尾

包：`mochy/execution/data/sql`、`mochy/execution/httpapi`、`mochy/execution/sse`、`mochy/execution/hook`、`mochy/execution/job`、`mochy/execution/tail`。依赖：P2-execution、P3-store。

- `data/sql` 实现 `Bind(tx) Unit` 和 `StreamBatcher`。
- sse 提供 `GET /v1/executions/{id}/events`。SSE 是服务端持续往浏览器推事件的长连接。
  - `Last-Event-ID` 的格式是 `"gen.offset"`；
  - 首帧声明协议版本；
  - `Reset` 渲染为 round-reset。
- httpapi 提供状态、谱系和 cancel。
- hook：`AttemptEnd` 时调用 `Abandon`。
- job 只实现 `Cascade`。
- tail：`ExecutionEnded` 时入队 cascade。

测试：

- matrix 测试。
- SSE 测试：
  - 断线后带 `Last-Event-ID` 续读，不重不漏；
  - gen 变化时收到 round-reset；
  - cancel 幂等。

#### P4-agent：助手配置的存储与接口

包：`mochy/agent/data/sql`、`mochy/agent/httpapi`、`mochy/agent/contracttest`。依赖：P2-agent、P3-store。

- `agent/data/sql` 实现 `Bind` 与默认 `Preset` 的种子数据。
- httpapi 提供 `/agents` 的增删改查。
- contracttest 覆盖 `Presets`、`Drafts`、`Promotions`。

测试：contracttest 通过 matrix 在两个引擎上运行。

#### P4-inbox：待处理输入的存储、接口、工具与后台任务

包：`mochy/inbox/data/sql`、`mochy/inbox/httpapi`、`mochy/inbox/tool`、`mochy/inbox/worker`。依赖：P2-inbox、P1-rt、P3-store。

- `data/sql` 提供 `Bind(tx, deadlines)`。
- httpapi 提供队列、问题、作答和 presence。
- tool 提供 `ask_user_question`（`Intent`）、`Ask(tx)` 和 `Result`。
- worker 实现 `TimeOutQuestion` 与 `OnBranchesDeleted`。

测试：

- matrix 测试。
- toolrttest 中与 `Intent` 相关的用例。
- deadline 到期后变为 Settled。

#### P4-tools：工具的后台任务与接口

包：`mochy/tools/worker`、`mochy/tools/httpapi`。依赖：P2-tools。

- worker 导出 `AwaitHandler`、`AwaitFenceKey`（返回 `ExecFenceKey`）和 `EncodeAwait`。
- httpapi 提供 `GET /tools`。

测试：`AwaitFenceKey` 与 `DeriveExecID` 一致；httptest。

#### P4-environment：执行环境的存储、接口与后台任务

包：`mochy/environment/data/sql`、`mochy/environment/httpapi`、`mochy/environment/worker`。依赖：P2-environment、P3-store。

- `data/sql` 实现 `Bind`、`Atomic` 和 `InheritFocus`。
- httpapi 提供分支环境、焦点，以及挂载的 POST/DELETE。
- worker 只实现 `env.mount`（`ApplyMountApproval`）与 `SettleMount` 尾随。

测试：matrix 测试；审批事实到达后，挂载生效。

#### P4-run：运行的存储、接口与后台任务

包：`mochy/run/data/sqlstore`、`mochy/run/httpapi`、`mochy/run/worker`、`mochy/run/tail`。依赖：P2-run、P3-store。

- sqlstore 实现 run 仓储与 `Bind`。
- httpapi 提供：
  - `POST /branches/{id}/messages`、`/trees`、`/trees/{id}/fork`、`/continue`、`/send-now`；
  - `GET /runs/{id}`、`/runs/active`。
- worker 实现 `AttemptHandler`、`WakeHandler`、`GiveUpHandler`。
- tail 实现 `WakeConsumer`。

测试：matrix 测试；httptest 测试并发 `Send` 只准入一个 run。

### P5 组合根与二进制

组合根就是 host 里把所有上下文组装起来、把端口接到实现上的那部分代码。

#### P5-host：组装与两个二进制

包：`mochy/host/txcompose`、`mochy/host/wire`、`mochy/host/httpapi`、`mochy/host/signal`、`mochy/host/data/statedir`、`mochy/cmd/server`、`mochy/cmd/desktop`。

依赖：P3-blob、P3-identity、P3-machine、P3-model-chat、P3-web、P4-work、P4-identity、P4-model、P4-usage、P4-conversation、P4-execution、P4-agent、P4-inbox、P4-tools、P4-environment、P4-run、P2-agentloop。

- txcompose 组合几个跨上下文的事务（要么一起成功、要么一起失败）：
  - `Send`；
  - 准入（含 `InheritFocus`）；
  - 输入认领；
  - round 提交；
  - `RunEndTx`、`ToolAwaitTx`；
  - `AttemptEnd` 钩子链（`execution/hook` 加 `usage/worker`）。
- `wire.New` 编写跨上下文适配器：`UsageRecorder`、`ModelBinder`、`AttemptDriver`、`ResolveWorld`、approval。
- `RegisterKinds` 注册这些工作项 kind：`run.attempt`（`FenceKey=WriterKey(branch)`）、`run.wake`、`tools.await`、`inbox.question-deadline`、`execution.cascade`、`env.mount`，以及各尾随 kind。
- httpapi 挂载 httpmw。
- signal 把 SIGTERM 接到 `work.Drain`。
- statedir 实现 `RootKeyStore`（环境变量 `MOCHY_ROOT_KEY` 优先）、InstallID 和 beacon。
- 两个 cmd 只在 catalog 里引用各自形态的提供方。

测试：

- wire 装配测试（`assert.go`：每个端口都已满足）。
- `agentloop/porttest` 对 host 适配器运行。
- archtest 检查 `cmd/desktop` 不链接 pgx 和 `store/pg`。

### P6 端到端

#### P6-e2e：两个二进制跑完整场景

包：`mochy/e2e`。依赖：P5-host、P1-testkit。

带 e2e 构建标签。测试先构建两个二进制，再对 fakeoai 跑 HTTP 加 SSE。场景：

- S1：发消息后流式收到回复；usage 只有一条；断线后带 `Last-Event-ID` 续读。
- S4（PG，两个 server 进程）：
  - attempt 进行中 SIGKILL 进程 A，B 接管，gen 加一，客户端收到 round-reset 后完成。attempt 是一次 run 的一次执行。
  - 再用 SIGSTOP 暂停 A，直到租约到期；SIGCONT 之后 A 的追加被拒绝。
- S6：同一棵树的两个分支并发完成，互不干扰。
- S10：desktop 挂载本机，作答审批后 shell 工具执行成功。
- S12：SIGTERM 时在已提交的边界让出，重启后续跑完成。
- S15：同一个 server 二进制只改 DSN，S1/S6/S12 的规范化转录在两个引擎上相同。

测试命令：`go test -race -tags e2e ./internal/e2e/...`。设置了 `TEST_DATABASE_DSN` 时，额外运行 S4 和 S15 的 PG 部分。

## 二进制

### cmd/server

启动参数 `--form=single`（新系统只接受 single）。组成：

- 存储：按 DSN 的 scheme 选。
  - `store/sqlite`：状态目录锁加进程内 `HintBus`；
  - `store/pg`：用 PG NOTIFY。
- 文件：`blob/localfs`。
- 身份：`identity/local`（launch token，只监听 loopback）。
- 出网：`egress/direct`。
- 凭据：`model/data/credsealed` 加 credenv。
- 网页：`tools/web/httpfetch` 加 `host/netguard`。
- 执行环境：没有 execenv 提供方。

### cmd/desktop

desktop 形态。组成：

- 存储：`store/sqlite`，加状态目录排他锁和进程内 `HintBus`。
- 文件：`blob/localfs`。
- 身份：`identity/local`。
- 执行环境：本机通过 `machine/app.RegisterLocal` 登记为 machine，用 `machine/transport/inproc` 加 `machine/hostexec` 作为 execenv 提供方。
- 出网：`egress/direct`。
- 凭据：credsealed。
- 网页：httpfetch。
- 不链接 pgx 和 `store/pg`。

## 验证

- `cd mochy && test -z "$(gofmt -l .)"`
- `cd mochy && GOWORK=off go mod tidy && git diff --exit-code go.mod go.sum`
- `cd mochy && GOWORK=off go vet ./...`
- `cd mochy && GOWORK=off go vet -tags e2e ./internal/e2e/...`
- `cd mochy && GOWORK=off go run honnef.co/go/tools/cmd/staticcheck@2025.1.1 ./...`
- `cd mochy && GOWORK=off go test -race ./...`
- `cd mochy && test -n "$TEST_DATABASE_DSN" && GOWORK=off go test -race -count=1 ./...`
- `cd mochy && GOWORK=off go test -count=1 -run TestArchitecture ./internal/archtest`
- `cd mochy && GOWORK=off go test -race -count=1 -tags e2e ./internal/e2e/...`
- `cd mochy && test -n "$TEST_DATABASE_DSN" && GOWORK=off go test -race -count=1 -tags e2e ./internal/e2e/...`

## 暂不实现

每一条先写不做什么，再写原因。

- `blob/s3`：需要云对象存储，本机无法验证。关键路径只走纯文本，不写 blob。（MP-43 已实现，契约跑在 docker 里的 MinIO 兼容实现上，见 06-decisions D-mp43-1 到 D-mp43-9。）
- `identity/oidc`：需要 IdP 和 JWKS，本机无法验证。
- `identity/builtin`、`identity/data/argon2id`、`identity/httpapi`（登录、资料、头像）：
  - argon2id 需要 `golang.org/x/crypto`，它不在约束给定的依赖清单里；
  - 头像还依赖 files 的数据层；
  - 新系统的 server 改用 `identity/local`（D-id-1）。
- 用户电脑的守护链路：`machine/ws`、`machine/httpapi`、`machine/worker`、`machine/relay`、`machine/data/sealbox`、`cmd/mochy`。约束已明确延期 user-machine daemon link。desktop 的本机走 inproc，不需要这些包。
- `egress/browser`、`egress/machine`、`egress/ws`、`egress/httpapi`、`egress/worker`、`egress/data/sql`、`egress/data/sealbox`：它们依赖浏览器执行器的 WS 或守护链路。关键路径只用 direct。
- `execenv/docker` 与 VM 提供方：约束已延期 cloud sandbox。它们需要 Docker daemon 和 mTLS，本机不一定有。selfhost 和 cloud 形态的执行环境随之延期。
- `execenv/scratch`：只供 memory 整合使用，而 memory 的数据层和入口已延期。
- eino-ext 的 deepseek、claude、gemini、ollama 格式：本机只有 OpenAI 兼容的假上游能验证。其他格式需要各自协议的假上游和 golden 测试，按需逐个加进格式表。
- 回放栈：`model/data/credzero`、`lab/replay`、`host/replaystack`、`capture/tap`。它们依赖 capture 与 lab 的数据层，不在关键路径上。
- activity、memory、capture、lab、files 的 data 层与入口（含 `activity/sse`、`memory/tool`、`memory/inject`）：约束只要求这些上下文实现 domain 和 app。它们只通过尾随事实和向下注册接入核心，缺席不改变核心行为。
- `tools/web/<搜索后端>`：需要第三方 API key，本机无法验证。
- `run/delegatetool`、`agent/skilltool`、`agent/data/skilldir`、`agent/tail`：委派、技能和草稿清理不在 S1/S4/S6/S10/S12/S15 这些场景上。
- 保留期清理与巡检 kind：`execution.purge`、`inbox.purge`、`env.sweep`、`env.reap` 与各 Purge 处理器。它们只影响长期存储的增长，不影响关键路径的正确性。
- `environment/wsterm`、`work/httpapi`：终端 WS 和管理员只读接口都不在关键路径上。
- `host/frontend`（`go:embed` 打包前端）：前端产物不在本模块构建，新系统的 host 只提供 API。
- `cmd/server --form=cloud`：依赖 s3、oidc、docker，三者都已延期。flag 解析不接受这个值，也不留一个返回“未实现”的分支。
- desktop 第二个实例唤起已在运行的实例（`LocateRunningInstance`）：新系统靠状态目录锁让第二个实例启动失败并给出提示，正确性不受影响。唤起只是体验改进。
- 跨引擎数据迁移工具：按 D-store-4，S15 限定为新装部署的配置切换。
