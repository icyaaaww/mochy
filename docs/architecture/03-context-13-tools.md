## 上下文 tools

tools 管和“工具”有关的四件事：

- 管理工具注册表，也就是“系统里有哪些工具”的那张表。
- 每个 round（一次模型调用加上它发起的工具调用）开始时，挑出这一轮模型能用的工具。挑选依据是 `Selection` 和显式传入的 `execenv.World`。World 就是执行环境：能读写文件、能跑命令的地方，比如用户的电脑或沙箱。
- 提供通用工具：文件、检索、shell、web、todo、读后台输出、停止后台任务。
- 发布运行时包 `toolrt`。它规定工具在运行时长什么样，和 eino（我们用的 Go 大模型框架）绑定。

run 的 loop（agent 循环，原 agentloop）执行工具时，最底层调的就是 `tools/app.Execute`，它是 loop 的基础 `toolrt.Exec`。每个工具的行为只在 execenv 之上写这一次。

注册表放在 tools 里，是为了打断依赖环。委派、记忆、技能、提问这几个上下文各自实现自己的工具，再向下注册到 tools。（上下文：一块独立的业务，有自己的数据和规则，代码里是一个顶层目录。）

下面这些不归 tools 管：

- 委派、记忆、技能、提问工具的实现，由各自上下文注册。
- 进程树管理，由 execenv 提供方负责。
- 挂载审批。
- 工具调用的编排，由 eino ToolsNode 负责。

tools 也不写 conversation、execution、inbox、run、work 的数据。例外是 `TaskStop` 经执行层的停止入口写取消标记（D-tools-42），和 `write_stdin` 经 `BeginRead` 标出读者（D-mp35-2）。

### 领域

#### 聚合与视图

**Registry[I any]**（聚合，只在进程内）

工具注册表。进程启动时把所有工具登记进去，然后锁住，之后只能查。

- 不变式（任何时候都必须成立的规则）
  - 工具名全局唯一，不加命名空间。重名在启动时就报错。
  - main 组装完成后调用 `Freeze`。冻结后只读，不落库。
  - 每个名字对应一项 `Entry[I]{Info I; Traits tool.Traits}`。
  - Info 在 domain 里用泛型保存，domain 不读它的内容，所以不用 import eino。app 用 `*schema.ToolInfo` 实例化这个泛型。
  - 注册时检查 Traits（工具自己声明的特性）有没有零值歧义：
    - `Idempotent` 和 `Yieldable` 是三态，值为 Unset 时拒绝注册。
    - `Group` 不能为空。
    - `Needs{World, Web, Files}` 按字面理解，零值就表示不需要。
  - 声明 `Yieldable=true` 的工具，必须 `ToolShape.Awaitable=true`，也就是实现了 `toolrt.Resumable`。
- 命令
  - `Register(name, info, traits, shape) error`：依次检查名字是否合法、是否重名、是否已冻结、Traits 有无歧义、形状是否满足要求。不产出事件。
  - `Freeze()`：冻结之后再调 `Register`，返回 `ErrRegistryFrozen`。
  - `Lookup(name) (Entry[I], ToolShape, bool)`：只读查询。
- 状态机：`Open -> Frozen`，只能往前走，不能回头。

**TodoList**（视图，从历史折叠得出，不另外存储）

模型的待办清单。三种部署形态统一向模型声明 `update_plan`。已有会话按原顺序读取旧名 `TodoWrite` 和新名，发给模型时把旧调用及结果映射到新名，原始记录保持不变。它不单独存，每次都从分支历史里按序折叠所有成功的 `update_plan` 调用（全量替换或增量推进）得出。

- 不变式
  - 值等于这个分支历史里所有成功的 `update_plan` 依次作用后的结果；全部完成时 `normalize` 清空开放列表。写入失败不改变清单。
  - 同一时刻最多一个条目处于 `in_progress`（硬校验拒绝多于一个）。
  - 条目 `content` 不能为空，`status` 只能是 `pending`、`in_progress`、`completed`。
  - 从某处分叉（fork）出的新分支，沿共享的前半段历史折叠，自然继承父分支在分叉点时的清单。
- 命令
  - `ApplyTodo(prev, args) (TodoTransition, error)` / `ApplyTodoJSON(prev, rawArgs)`：校验并执行全量写入（`todos`）、顺次推进（`advance: true`）或按 1-based 编号更新（`done` / `start`），产出 `TodoTransition`（含结算后的完整 `Items`、开放列表 `Open`、模型回执文本与 UI-only `TodoDisplay` 快照）。
  - `TodoFold` / `FoldTodoEntries` / `FoldTimelineTodos`：按 `callPos` 顺序折叠分支历史中 `Name=update_plan` 且成功的调用，乱序到达的结果按 `callPos` 重放以保持一致。
- 状态机：每个条目可在 `pending`、`in_progress`、`completed` 间按全量替换或增量推进转换。

```mermaid
stateDiagram-v2
  [*] --> Open
  Open --> Frozen: "Freeze()"
```
#### 值对象

- `tool.ToolName`：工具名必须匹配 `^[A-Za-z][A-Za-z0-9_]{0,63}$`。这条规则只在 `ValidName` 一处实现。
- `ToolShape{Awaitable bool}`：工具能不能“先启动、再等结果”。app 注册时对工具做类型断言，看它是不是 `toolrt.Resumable`，由此得出。
- `ToolSet[I]`：`Assemble` 挑出来的本轮工具集。内容是按旧系统给模型的顺序排好的 Entry 列表，加一个名字索引。同样的输入总得到同样的顺序，这样 prompt cache（模型服务商对重复前缀的缓存）才稳定（D-tord-1）。
- `WorldCaps{FS, Process, Web, Files bool}`：本轮具备哪些能力。只看配置，不看机器在不在线。
  - FS 和 Process：看 World 是否非 nil，以及它的 Capabilities。
  - Web：看 Searcher 是否已配置。
  - Files：恒为真。
- `AwaitHandle{Provider, RefHandle, StartKey string}`：工具转后台后，用来找回那个进程的凭据。background Deferred 的 Handle 里编码的就是它。Await 只凭它重新打开 World，接着读同一个进程。`Local` 的 Handle 指在本进程内存里跑的调用（WebFetch、WebSearch），不带 World，只有转走它的那个进程能等（D-mp34b-1）。
- `CallOutcome{Name, IsError, Args, Text}`：app 从一次调用结果里提取的摘要，只给 `Fold` 和 `ShapeText` 用。
- `Shaped{Text, Spill *tool.SpillRef, Truncated}`：`ShapeText` 的输出。
- `SpillPath`：结果太长时写出去的溢出文件，在 World 里的路径。只由 exec id 决定，重跑时覆盖同一个文件。（exec：给 run、工具调用、命令起的持久编号。）
- `Preview`：溢出时给模型看的前 N 字节，加一句截断说明。
- 资源引用：`space:/<路径>` 指云空间里的文件（只按空间路径访问；`Read`、`Write`、`Edit`、`Glob` 直接收，`Grep` 不收，见 `docs/decisions.md` 的资源 URI 登记表），其余没有 scheme 的路径都指 World 的文件系统（World FS），未登记的 scheme 报错。
- `tool.TodoItem{Content, Status}` 与 `tool.TodoStatus`（定义在 L0 `tool` 包；历史 JSON 里的 `activeForm` 反序列化时静默忽略）；`TodoTransition`、`TodoDisplay`（键 `"todo"` 的展示快照）在 `tools/domain`。
- tool 纯值包里的类型（`Pos`、`Deferred`、`DeferKind`、`Selection`、`Progress`、`SpillRef`、`Traits`、`ToolName`、`TodoItem`、`TodoStatus`）由 domain 直接使用，这里不重复定义。

#### 事件

- `TodoReplaced`：todo 清单被整份替换。载荷是分支、exec id 和完整条目列表。它就作为工具结果写进历史，没有单独的事实表。
- `ResultSpilled`：结果溢出到了文件。载荷是 exec id 和 `SpillRef`。它只作为 `Outcome` 的一部分出现，不单独发布。

#### 领域服务（全部是纯函数）

- `Assemble(reg, sel, caps) (ToolSet, error)`：挑出本轮工具集。
  - 先按 Traits 的 Modes 和 Group、Selection 的工具组和技能选出工具。技能的 `allowed-tools` 不参与（D-r31-1）。
  - 选了 web 组时，Read、Grep 跟着进来（只要它们注册了），没被别的组选中时排在 web 自己的工具后面（D-tord-2）。
  - 再剔除 `Needs` 不满足的。
  - 最后按旧系统的顺序排：先是 runner 组的 Shell、use_environment、query_environments、Read、Edit、Write、Glob、Grep、update_plan，再是 web 组的 WebSearch、WebFetch，然后 activate_skill，然后后台工具 TaskStop、BackgroundOutput，最后 AskUserQuestion。表里没有的工具排在最后，按名字排（`tools/domain/set.go` 的 `modelOrder`，D-tord-1）。
- `Admit(set, name, args)`：模型调用的工具必须在本 round 的 ToolSet 里，参数必须是 JSON 对象。参数是否符合 schema，由各工具自己判断。
- `RequireWorld(traits, hasWorld)`：工具需要 World 而本 round 没有时，返回 `ErrNeedsWorld`。
- `ShapeText(text, limit, worldFS, exec)`：处理超长结果。文本超过 30 KB 时：
  - 有 World，就溢出写到 `SpillPath(exec)`，给模型一段预览。
  - 没有 World，就截断并附说明（D-tools-5）。
- `YieldDue(traits, elapsed, yieldAfter, yieldNow)`：判断该不该转后台（工具跑太久时先让模型继续，结果之后再补）。
  - 工具不是 Yieldable 时，恒为假。
  - 否则 `yieldNow` 为真，或者 `yieldAfter>0` 且 `elapsed>=yieldAfter` 时，为真。
  - 时间由调用方用 `kernel.Clock` 算好再传进来。
- `BackgroundDeferred(exec, pos, h)`：构造 `Deferred{Kind: background}`，同时生成给模型的回执。回执里有 exec id，以及怎么取结果、怎么停止。
- `EncodeHandle` / `DecodeHandle`：Handle 唯一的编解码规则。
- `ValidName`：工具名规则的唯一实现。
- `ResolveRef(path) FileRef`：只看字符串判断路径指向哪里。
- `ApplyEdit(content, old, new, all)`：`all=false` 时，old 必须恰好出现一次。
- `TodoReminderDue(list, roundsSinceWrite)`：有未完成的条目，且距上次写入已有 10 个 round 时，为真，即该提醒模型了。
#### 错误

“IsError”指这次工具结果带着错误标记交还给模型。

| 错误 | 含义 | 性质 |
|---|---|---|
| `ErrDuplicateTool` / `ErrRegistryFrozen` / `ErrInvalidToolName` / `ErrTraitsUndeclared` / `ErrToolShape` | main 组装注册表时出错 | 启动失败 |
| `ErrToolNotInSet` / `ErrInvalidArgs` | 模型调了本轮集合外的工具，或参数不合法 | 作为 IsError 返回给模型 |
| `ErrNeedsWorld` | 工具需要执行环境，本 round 没有 World | 终态，不重试 |
| `ErrWorldOffline` | 有 World，但提供方暂时连不上（`execenv.ErrUnavailable`） | 后台（`AwaitCall`）返回错误由 work 重排；前台（`Execute`）转为 IsError 交给模型 |
| `ErrWorldGone` | 执行环境已销毁（`execenv.ErrNotFound`） | 终态 |
| `ErrBadHandle` | Handle 解不出来 | 终态 |
| `ErrWebUnavailable` | 没有配置搜索后端 | 终态 |
| `ErrEditNoMatch` / `ErrEditAmbiguous` / `ErrEditNoop` | 编辑规则不满足 | IsError |
| `ErrTodoInvalid` | 违反 todo 参数互斥、范围、空内容、非法状态或单一 `in_progress` 不变式 | IsError |

### 用例

类型一栏：command 会改东西，query 只读，job 是由 work（数据库里的待办任务）驱动的后台处理器，“工具”是给模型调用的工具。

| 名字 | 类型 | 输入 | 输出 | 端口 |
|---|---|---|---|---|
| RegisterTools | command（只在 main 里执行一次） | `[]toolrt.Tool`：通用工具、web 工具，以及 inbox、run、agent、memory 注册的工具 | 已冻结的 Registry 和 app 工具目录，或启动错误 | 无 |
| AssembleToolSet | query（纯函数） | `tool.Selection`、`execenv.World`（可为 nil） | 按旧系统顺序排好的 `[]toolrt.Tool` | 无 |
| ListTools | query | `kernel.Principal` | `[]ToolEntry{Name, Desc, Group, Modes, Needs}` | 无 |
| Execute | command | `toolrt.Invocation{Scope; Name; Args}` | `(toolrt.Outcome, error)` | Files、kernel.Clock |
| AwaitCall | command | `AwaitScope`、`tool.Deferred`、`Emitter` | `(toolrt.Outcome, error)` | Worlds |
| AwaitBackground.Await | command（run 的 `tools.await` 作业调用，D-rt1-2） | `AwaitPayload`、work 交来的 Lease、yield | `(Completion{Text, Outcome}, ok, error)`；ok 为 false 表示执行已结束、没什么可提交 | ExecStreams、Await、ExecStops |
| TodoReminder | query（实现 `inject.Contributor`） | `inject.Req` | `[]msg.Event`（提醒节点，或为空） | BranchHistory |
| update_plan | 工具 | `{todos}`、`{advance}` 或 `{done, start}`（互斥） | 简明状态回执文本，并在 `Outcome.Display["todo"]` 持久化 `TodoDisplay` 快照 | 无（读取 `Scope.Todos`） |
| ReadFile | 工具（多模态） | `{path, offset, limit}` | 文本，或图片部分 | Files |
| WriteFile / EditFile | 工具 | `{path, content}` / `{path, old, new, replace_all}` | 文本 | 无（经 World.FS 读写） |
| SearchFiles | 工具 | `{pattern, path, glob}` | 匹配列表 | 无（经 World.Process 执行） |
| exec_command | 工具（`toolrt.Resumable`，D-mp35-1） | `{cmd, workdir, shell, tty, yield_time_ms, max_output_tokens, description}` | 退出布局；到期还在跑时是运行中布局，作后台回执 | Reads（经 World.Process 执行） |
| write_stdin | 工具（D-mp35-1、D-mp35-2） | `{session_id, chars, yield_time_ms, max_output_tokens}` | 上次读到之后的输出，退出或运行中布局；读到哪随结果提交 | Sessions、Worlds |
| TaskStop | 工具（D-mp35-4） | `{task_id}` | 会话的退出布局，或任务视图 JSON | Sessions |
| NewWebTools | command（main 组装时调用） | `Searcher`（可为 nil）、`Fetcher`、当前时间（描述里的年月） | `[]toolrt.Tool` | Searcher、Fetcher |
| WebSearch / WebFetch | 工具 | `{query, allowed_domains, blocked_domains}` / `{url}` | 旧结果契约：查询行、`Links: <JSON>`（零命中为 `No links found.`）、REMINDER / markdown 正文（托管后端提取的，或从 HTML 转的）；两者结果都带外部来源 `web:<exec>`，WebFetch 另带展示用的标题、favicon、host | Searcher / Fetcher（配了托管后端时是它，否则是 httpfetch） |

关键用例的步骤：

- **Execute**：执行模型发起的一次工具调用。
  1. ctx 已经结束，就直接返回。
  2. 用 Scope 里的 Selection 和 World 重新挑一遍工具集，再调 `Admit` 检查。
  3. 检查 `RequireWorld`。
  4. 按工具的形状分三路处理：
     - Intent 工具：只接受 question（提问）或 delegation（委派），返回 `Deferred`（“结果稍后再给”）。
     - Resumable 工具（能先启动、再等结果）：先 `Start` 拿到 StartKey，再在派生出的 ctx 里 `Await`。计时到期、收到 `YieldNow` 或进程开始排空（`Drain`，D-prm-1）时转后台：把 `{Tool, Ref, StartKey}` 编码成 Handle，只脱离派生 ctx、不停进程，返回 background `Deferred`。
     - 普通工具：直接调 `InvokableRun(WithScope(sc))`。
  5. 统一调 `ShapeResult` 处理超长结果。
  6. 能转后台（`Yieldable`）、又不是 World 里进程的调用（WebFetch、WebSearch），在这一轮持有它的执行（Scope 带 `YieldNow`）时，第 4、5 步放到它自己的 ctx 里跑，和这一轮脱钩：满 2 分钟（`AutoBackgroundAfter`）或收到 `YieldNow` 就把还在跑的调用留在本进程的表里，返回 Local Handle 的 background `Deferred`，回执是旧的自动/立即发送两条；之前结束的照常返回结果，这一轮的 ctx 先结束就结束调用（D-mp34b-1）。

  Execute 的保证和 `toolrt` 包文档写的完全一致。
- **AwaitCall**：转后台之后，等那个后台进程的结果。只凭 Handle 工作，不读当前焦点。Local Handle 不开 World，从本进程的表里取出调用等它：停止（`execution/domain.ErrStopped`）结束调用并交回它的结局；别的结束（本进程停下）也结束调用，结果随进程丢掉（D-mp34b-1）。
  1. 按 Handle 里的 Ref 调 `Worlds.Open`。
     - 返回 `ErrNotFound`：给终态 IsError。
     - 返回 `ErrUnavailable`：返回 error，交给 work 退避重试。
  2. 调工具的 `Await(StartKey)`。
  3. ctx 结束时看原因：
     - cause 是 `ErrExecCancelled`：调 `Stop`，返回带部分输出的 IsError。
     - 其他原因：只脱离进程，不停它。

  同一个 Handle 调多少次，结果都一样。
- **AwaitBackground.Await**：续上一次后台调用，交回它怎么结束的，自己不写库。`tools.await` 这个作业归 run（D-rt1-2）：run 调它，再在自己的事务里提交。
  1. 先经 `ExecStops.Watch` 盯住停止，再读执行是否已在停止中（D-r4-2）。
  2. 调 `ExecStreams.OpenAttempt`，拿到绑定新 gen 的 Emitter（推送进度用）。gen 是租约的代数，每拿一次新租约就加一。执行已结束（`ErrAlreadyEnded`）就返回 ok=false：崩溃后的重做，或停止唤醒的那次重跑，没什么可提交。
  3. 调注入的 AwaitFunc。yield 先关闭就脱离调用、不杀进程，返回 `ErrYielded`。
  4. 把结果换成 `Completion`：正文是结果的文本部分，结局按 `CallOutcome`（IsError 为失败）。

  结局里“结果到达前已记下停止的，以停止为准”、提交和交付都在 run（03-context-16-run 的 tools.await 一节）。
  提醒的来源与状态 `TaskNotice` 和空正文的 `OrNoOutput` 仍在 tools/app，run 写提醒时从这里拿：后台调用和后台委派是同一种提醒。
- **调用结束不等 Release（旧 main #160）**：一次工具调用（包括被停止的 run）结束时，释放它保留的进程（`Process.Release`）放到后台做，限时 `domain.ReleaseTimeout`（30s，旧 dbWriteTimeout），失败只记日志；电脑连接静默时 Release 最多要 30s，不能挡住调用结束。`tools/app/grep.go` runOnce 已这样做，测试 `TestGrepEndDoesNotWaitForRelease`（Release 一直阻塞时 Grep 3s 内返回，Release 照样被调用，对应旧 `TestCallEndDoesNotWaitForRelease`）。`env.reap`（docs-3#84）对已终结 exec 的 Kill 加 Release 同样在后台做。machine 那一半（取消不等）已做，见 03-context-04 Invoke。

### 端口

端口是 tools 对外的接口约定。第一段是 `toolrt` 包对外发布的契约，第二段是 tools 需要别人提供的接口。对下层的读写直接 import 下层的 app，用下层的类型（D-r3-1）。

```go
// package toolrt：tools 发布的 eino 绑定包，是工具运行时契约的唯一来源（D-int-66）
type Tool interface {
	einotool.BaseTool
	Traits() tool.Traits
}
type Intent interface {
	Tool
	Intent(ctx context.Context, sc Scope, args string) (tool.Deferred, error)
}
type Resumable interface {
	Tool
	Start(ctx context.Context, sc Scope, args string) (execenv.StartKey, error)
	Await(ctx context.Context, sc Scope, key execenv.StartKey) (Outcome, error)
	Stop(ctx context.Context, sc Scope, key execenv.StartKey) error
}
// 运行范围（Run、RootRun、RunExec）由 run 开 attempt 时放进 AttemptSpec，run 的 loop 带着推到每次工具调用，
// tools 不回读 run（D-r3-9）。
type Scope struct {
	Owner      kernel.OwnerID
	Run        kernel.RunID
	RootRun    kernel.RunID
	RunExec    kernel.ExecID
	Branch     kernel.BranchID
	Exec       kernel.ExecID
	Pos        tool.Pos
	Lease      *kernel.LeaseRef
	Selection  tool.Selection
	World      execenv.World
	Emit       Emitter
	YieldAfter time.Duration
	YieldNow   <-chan struct{}
	Drain      <-chan struct{} // 进程开始排空时关闭；World 里进程的等待按转后台结束（D-prm-1）
	Todos      []tool.TodoItem // 本次调用前分支的开放待办列表（历史加同轮更早的 update_plan 折叠得出）
}
type AwaitScope struct {
	Owner   kernel.OwnerID
	Run     kernel.RunID
	RunExec kernel.ExecID
	Exec    kernel.ExecID
}
type Outcome struct {
	Result   *schema.ToolResult
	IsError  bool
	Failed   bool  // 对模型不是错误，但工作失败了（命令非零退出）：执行以 failed 结束
	Err      error // 结束这次调用的错误；决定执行以 cancelled、timed_out 还是 failed 结束（D-r4b-10）
	Spill    *tool.SpillRef
	Deferred *tool.Deferred
	File     *tool.FileState
	Notices  []tool.FileNotice
}
type Invocation struct {
	Scope
	Name string
	Args string
}
type Exec func(ctx context.Context, inv Invocation) (Outcome, error)
type AwaitFunc func(ctx context.Context, sc AwaitScope, d tool.Deferred, emit Emitter) (Outcome, error)
type Emitter interface {
	Progress(exec kernel.ExecID, p tool.Progress) error
}

func WithScope(sc Scope) einotool.Option
func ScopeOf(opts ...einotool.Option) (Scope, bool)

var ErrNotAwaitable error // ErrDiverged 随 M47 删除
```
`toolrt` 契约的保证写在包文档里，由 `toolrttest` 测试套件强制检查：

- Exec 可以并发调用，不写任何上下文的执行状态。
- Intent 工具没有副作用。
- 转后台之后，进程的生命周期只绑定后台 Exec。
- AwaitFunc 只凭 Handle 工作，跨进程调用也是幂等的。
- ~~回放 Tap 匹配不上时返回 `ErrDiverged`，绝不调用 next。~~ Tap、AwaitTap 和 ErrDiverged 随 M47 删除。
- 工具写自己的状态时，必须在同一个 Tx（数据库事务）内调 `Leases.Check(*Scope.Lease)`，确认租约还有效。Lease 为 nil 时返回 IsError。（租约：数据库里一行“这件事现在归我管”的记录，过期别人可以接手。）
- `ScopeOf` 返回 false 时，工具返回 IsError。
- 由某个错误转成的错误结果一律用 `toolrt.ErrorOutcome(err)` 生成，文字是旧系统的 JSON 信封 `{"error": msg}`（`toolrt.ErrorText`，规则见 D-ter-1）。旧前端只凭这个信封认出工具失败，模型读到的也是同一段文字。
- 错误结果由某个错误结束时，生产者把它放进 `Outcome.Err`：`tools/app.CallOutcome` 对 `context.Canceled` 给 cancelled、对 `context.DeadlineExceeded` 给 timed_out，其余 IsError 和 `Failed` 给 failed；不放 `Err` 的错误结果按 failed 结束。停止由调用方先按记录处理，不靠 `Err`（D-r4b-10）。

```go
// package tools/app：消费方端口
type Worlds interface { // 签名与 execenv.Provisioner.Open 逐字相同
	Open(ctx context.Context, ref execenv.Ref) (execenv.World, error)
}
// M47 删除了 Await{Await; AwaitTaps}：NewAwaitBackground 直接接收 toolrt.AwaitFunc。
type ExecStreams interface {
	OpenAttempt(ctx context.Context, id kernel.ExecID, lease kernel.LeaseRef) (toolrt.Emitter, error)
}
// 后台调用的结局由 run 提交（D-rt1-2），tools 不开事务。
type ExecStops interface {
	Watch(ctx context.Context, exec kernel.ExecID, owner kernel.OwnerID) (context.Context, func())
	Stopping(ctx context.Context, exec kernel.ExecID) (stop error, err error)
}
type Executions interface {
	Read(ctx context.Context, sc ExecScope, id kernel.ExecID, from kernel.Cursor) (ExecOutput, error)
}
type ExecCancel interface {
	Cancel(ctx context.Context, sc ExecScope, id kernel.ExecID) error
}
type Files interface {
	Open(ctx context.Context, owner kernel.OwnerID, key string) (io.ReadCloser, FileMeta, error)
	PutImage(ctx context.Context, owner kernel.OwnerID, mime string, r io.Reader) (string, error)
	PutSpill(ctx context.Context, owner kernel.OwnerID, exec kernel.ExecID, data []byte) (string, error)
}
type BranchHistory interface {
	Range(ctx context.Context, owner kernel.OwnerID, branch kernel.BranchID) iter.Seq2[msg.Node, error]
}

// package tools/web：seam 端口
type Searcher interface {
	Search(ctx context.Context, q SearchQuery) ([]SearchHit, error)
}
type Fetcher interface {
	Fetch(ctx context.Context, r FetchRequest) (FetchResponse, error)
}
```

各端口的契约：

- **Worlds**（按 ref 重新打开执行环境）
  - 返回的 `World.Ref()` 等于传入的 ref。
  - `ErrNotFound` 是终态，`ErrUnavailable` 可以重试。
  - 由 host 里按 `Ref.Provider` 路由的 Provisioner 注册表实现。scratch 环境（临时环境）没有地址可寻，不在其中。
- **ExecStreams**（为新的一次尝试打开输出流）
  - 传入的 lease 必须是 `ExecFenceKey(id)` 上 gen 已加一的租约，失效时返回 `ErrLeaseLost`。
  - 按 `(exec, gen)` 幂等。
  - 由 execution/app 的工具执行流服务直接满足（原 run/commit 的 toolexecs.go），没有适配器。
- **ExecStops**（后台调用看到的停止路径）：`Watch` 派生调用的 ctx，执行进入停止中时带停止原因取消；`Stopping` 读已有的停止原因。execution 的 Service 直接满足。
- **Executions / ExecCancel**（读后台输出、取消后台任务）
  - 只作用于本根 run 谱系内的工具 exec，其他 exec 一律返回 `ErrNotFound`。
  - Cancel 和 HTTP 停止入口走同一个 `execution.Cancel` 用例：用 version CAS（先比对版本号再写）设置取消标记，幂等。
- **Files**（云空间文件）
  - 按 owner 校验。
  - 两个 Put 都只新建、按内容寻址，重复调用返回同一个键。
  - 对象要等 Committer 提交了对它的引用才算事实，没被引用的对象由 files 回收。
  - tools 对用户云空间只读。
- **BranchHistory**：按 seq 升序读已提交的节点，包括 fork 继承来的共享前缀。
- **Searcher / Fetcher**（网页搜索和抓取）
  - 一次调用对应一次上游请求，不重试。
  - 抓取最多跟 5 次重定向，一次抓取的超时是 70 秒，两个常数在 tools/domain（D-r3-12）。
  - Fetcher 的每个连接（包括每一跳重定向）都经过 host 注入的 `DialFunc`：
    - loopback（本机回环）和元数据地址一律阻断。
    - 私网地址只在设置了 `WEB_FETCH_ALLOW_PRIVATE` 时放行。
    - 被阻断时报 `KindBlocked`。
- **kernel.Clock**：只用于 YieldAfter 计时，生产环境只装 wall（真实时钟）提供方。
### 入口

外部调用 tools 的入口：

- `tools/app.Execute`：即 `toolrt.Exec`。host 直接交给 run 的 loop，不再套 Tap（M47）。
- `tools/app.AwaitCall`：即 `toolrt.AwaitFunc`。host 直接注入 AwaitBackground（M47 删除了 AwaitTaps），AwaitBackground 再交给 run 的 `tools.await` 作业。
- `tools/app.AssembleToolSet`：run 的 loop 和 memory 整合时调用。memory 整合时传入的是只有 FS 的 scratch World。
- `tools/app.TodoReminder`：作为 `inject.Contributor`，由 host 注册到 run 的 loop。今天它是唯一的贡献方。
- `tools/app.RegisterTools` 和 `tools/app.NewWebTools`：只在 main 组装时调用一次。
- `tools/app` 的 `KindAwait`、`EncodeAwait`、`DecodeAwait`、`AwaitFenceKey`：`tools.await` 的种类名和载荷编码。work kind 由 run/worker 注册（D-rt1-2），tools 没有 worker 包。
- `tools/httpapi`：提供 `GET /tools`，调用 ListTools。

### 数据适配器

tools 自己不存数据，没有持久化适配器。注册表在进程内，todo 从历史折叠得出。其他相关数据各有归属：

- exec 记录、交付模式、结果槽和续作项：归 execution 和 work。
- 问题：归 inbox。
- 焦点：归 environment。
- 溢出文件和图片对象：归 files。

存储引擎换成 PostgreSQL 还是 SQLite，对 tools 没有影响。

剩下的两类适配器，都是 web 接缝的提供方（接缝：可以换不同实现的边界；提供方：其中一个具体实现）：

- `tools/web/httpfetch` 实现 Fetcher。只用 `net/http`，Proxy 固定为 nil，出网完全由注入的 Dial 控制。
- `tools/web/<backend>` 实现 Searcher。每个搜索后端一个包，一次部署最多选一个。

两类提供方都要跑 `webtest` 契约套件（所有提供方都必须通过的同一套测试）。

### 包与允许的 import

| 包 | 内容 | 允许 import |
|---|---|---|
| `tool` | 纯值类型 | stdlib、kernel |
| `toolrt` | 运行时契约（eino 绑定） | tool、execenv、kernel、msg、eino 的 `components/tool` 和 `schema`、stdlib |
| `toolrt/toolrttest` | Exec 和 AwaitFunc 的契约套件，对 `Execute` 加 `AwaitCall` 跑一遍（replay Tap 那一遍随 M47 删除） | toolrt、tool、kernel、storetest 的假 Leases、execenv 及 execenvtest、eino schema、testing |
| `tools/domain` | Registry、TodoList、领域服务 | stdlib、kernel、tool、msg/wire |
| `tools/web` 及 `webtest` | seam 端口和契约套件 | stdlib（含 net、net/http） |
| `tools/app` | 用例、工具目录、端口声明、后台调用的续等（`AwaitBackground.Await`）、`TaskNotice`、`assert.go` | tools/domain、tools/web、tool、toolrt、execenv、inject、msg、kernel、execution/app 与 domain、inbox/app 与 domain、eino、stdlib |
| `tools/httpapi` | 入口 | tools/app、tool、kernel、stdlib |
| `tools/web/httpfetch`、`tools/web/<backend>` | 提供方，只由 host 的 catalog 引用 | tools/web、stdlib；提供方之间互不 import，也不 import tools/app |

```mermaid
flowchart TB
  entries["入口<br/>httpapi"] --> app["tools/app<br/>用例 + 工具目录"]
  host["host / run 的 loop、run 的 tools.await 作业"] --> app
  app --> domain["tools/domain<br/>Registry, TodoList, 服务"]
  app --> toolrt["toolrt<br/>运行时契约"]
  app --> webport["tools/web<br/>Searcher, Fetcher"]
  app --> lower["execution/app、inbox/domain<br/>工具执行流、停止、TaskNotice"]
  domain --> tool["tool 纯值包"]
  toolrt --> tool
  toolrt --> execenv["execenv"]
  providers["tools/web/httpfetch<br/>tools/web/backend"] --> webport
  others["inbox/tool, run/delegatetool<br/>agent/skilltool, memory/tool"] --> toolrt
```
### 本节决策要点

- **D-tools-1**：注册表放在进程内，冻结后只读。滚动发布时，每个进程用自己的二进制注册工具，新旧进程就不会互相覆盖。
- **D-tools-2**：工具名不分层级，重名在启动时报错。模型只看名字，加前缀会改变工具文案。
- **D-tools-3**：todo 做成历史投影（从历史算出来、只供读的数据）。每次写入本身就是一条已提交的工具结果，所以分叉和接管（另一个进程接手没跑完的工作）时，清单自动正确。
- **D-tools-4**：ToolSet 的顺序不随注册顺序变，保证 prompt cache 稳定。被 D-tord-1 修订：顺序是旧系统给模型的顺序，不是名字顺序。
- **D-tools-5**：没有 World 时截断结果，不写进云空间。这种情况只出现在 web 结果这类工具上，截断已经够用。
- **D-tools-6**：`Idempotent` 和 `Yieldable` 分成两个标志。前者回答“接管时能不能重跑”，后者回答“超时后能不能转后台”。
- **D-tools-7**：tools 只判定 `YieldDue` 并给出回执，交付模式由 execution 持有。
- **D-tools-8**：用显式的前缀区分云空间文件和执行环境里的文件；前缀起初是 `files://`，现在是 `space:/`（`docs/decisions.md`“全站资源 URI”）。
- **D-tools-36**：焦点每个 round 只确定一次，同一 round 的挑工具和执行共用这一个。焦点变了，下一个 round 才生效。
- **D-tools-48**：Execute 用 Scope 里的 Selection 和 World 重新挑一遍工具集来做 `Admit`，不另外传 ToolSet。
- **D-tools-40**：exec_command 声明 `Idempotent=true`。依据是：按 StartKey 重新派发时，会重连已有的进程，而不是把命令重跑一遍。D-tools-6 的理由里写着"shell 不能重跑"，与这里冲突，请 owner 复核。write_stdin 重跑会把输入再打一遍，声明 `Idempotent=false`。
- **D-tools-42**：`TaskStop` 经执行层的停止入口写取消标记。这是“工具不写 agent 执行状态”的例外之一，另一个是 write_stdin 的读者标记（D-mp35-2）。
