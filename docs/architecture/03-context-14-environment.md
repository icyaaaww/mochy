## 上下文 environment

> QIN（11-08，D-qin-1、D-qin-3）：environment 在 L4（原 L3），因为它读 inbox。审批的状态由 inbox 的 `Questions` 直接实现 `Approvals`（方法改名 `LatestApproval`）和 `CallApprovals`，host/wire 的适配删掉。作答事务不再往下调 environment：`SettleMount`、`MountQueue`、`env.mount` 工作项和 environment/worker 包删掉。批准的挂载只由续跑时 use_environment 的 `UseMachine` 和 `ResolveWorld` 的读修复落地，和旧系统一样（旧系统只在续跑的 use_environment 调用里挂载，任务被停就不挂）。下面“审批落地由 run 的作答用例往下调”“env.mount”“SettleMount”的写法以这里为准。

> M59 第 3 步（arch-round2 3.2，11-06 定，代码由 r3-handle 落地，r3-move 只落了一部分，未落的见 D-r3-16）对本节的统一改写，正文里旧写法以这里为准：本上下文的 `Atomic` 删掉，独立命令在用例里持有 `store.DB` 直接 `InTx`；data 层导出 `Bind(tx)` 和 `ReadBind(snapshot)`，经 `store/query` 跑 SQL，app 只持有和往下传不透明句柄（D-r3-2、D-r3-3）；追加不带围栏参数，围栏在开事务时用 `Fenced` 声明（D-r3-4）；对下层的读写直接 import 下层的 app 和 domain，用下层的类型，原来“由使用方声明、host 适配”的端口和翻译删掉，只留真有多个实现的和登记点（D-r3-1、D-r3-8）；worker 包导出完整的工作项登记，host 只收集（D-r3-10）；调参常数放在本上下文的 domain（D-r3-12）。 本上下文特有：`InheritFocus` 由 run/app 在准入事务里直接调；挂载结算直接入队 work，原 txcompose 的 mounts 适配删掉；“问题已结算”回调登记到 inbox/app 声明的登记点。

> M59 第 4 步（arch-round2 3.3 和 3.7 的前提，11-07 定，代码由 r4-ask 落地，D-r4-24）：审批落地由 run 的作答用例往下调。审批是 kind 为 question 的子执行，结论写进它的结果槽（D-r4-6）；`run/app.AnswerQuestion` 在作答事务里直接调 environment/app 写挂载意图（L7 调 L3，向下），“问题已结算”登记点和 environment 登记的 SettleMount 回调删掉（D-r4-22）。`Approvals.Latest` 读审批状态改走 run/app 的问题查询（问题行加结果槽）。`InheritFocus` 仍由准入事务直接调。

> 恢复旧行为（11-08）：一个分支同一时间只挂一台电脑，挂另一台就替换掉原来那台；用户卸载后焦点保留，下一次操作报“电脑已卸载，用 use_environment 换环境”，不退回 None（吊销仍退回 None）；agent 经 use_environment 获批的挂载总是替换并聚焦。每个工具调用的环境在它第一次操作时定下（`CallWorld`），调用中途切焦点不影响它后面的写入，下一次调用才看到新焦点；焦点为 None 时自动发起的默认电脑审批，和 use_environment 用同一张服务端卡片，电脑离线时不发审批；挂载落地前（env.mount、读修复、use_environment）再查一次在线，离线就不挂。agent 获批挂上电脑时，run 的流在该调用结果前发 machine_mount {machine_id}，用户自己挂载不发。正文里“每次操作重新解析”（D-envapp-16）、“卸载后焦点退回 None”（D-env-6 的卸载一半）、“可挂多台”以此为准。

environment 属于 agent-capabilities 子域，管的是“工具在哪儿跑”：给每个分支指定一个当前要用的执行环境。这个“当前用哪个”叫焦点。执行环境有两种：

- 云沙箱：服务端起的隔离环境，比如容器。
- 挂载的电脑：用户配对上来、并且接到这个分支上的电脑。把电脑接到分支上，叫挂载。

新分支开出来时，会继承父分支的焦点和挂载。这一步发生在准入事务里，也就是开出新分支的那个事务。

除了焦点和挂载，这个上下文还提供：浏览文件、终端、上传下载。

命令的持久句柄不归这里存（arch-round2 3.13）。持久句柄是进程崩溃后别的进程能凭它接着管这条命令的记录，代码里它就在命令自己的执行行上：execution 的 `execution_executions.handle` 列，转后台时由 `execution/app.SetDelivery` 写入，内容由 tools 编码（`tools/domain.AwaitHandle`：提供方、执行环境引用、启动键）。下面领域一节的 Command 聚合和 CommandRepo 是原设计，没有实现，以执行行为准。

不归这里管的：

- shell 怎么用，归 tools。
- 审批卡怎么写、问题怎么写入、作答和状态，归 inbox；审批的结论在问题子执行的结果槽里（D-r4-6、D-qin-1）。

环境的身份和生命周期，只能由一个地方说了算。新分支只能由准入开出来，所以准入事务是继承焦点唯一的原子点：继承要么跟着准入一起成功，要么一起失败。

### 领域

#### 聚合与视图

这里有两种数据形态：

- 聚合：一组必须一起保持一致、整体读写的数据。
- 视图：从别的数据算出来、只用来读的数据。

每个聚合下面列出它的规则（不变式，即任何时候都必须成立的规则）、能执行的命令和状态变化。

##### BranchEnv（分支环境）

形态：聚合，每个分支一条。它记录这个分支挂了哪些电脑、焦点在哪。

规则：

- 以 BranchID 为键。行带 version，读写都按 version CAS。CAS 指写入时比对版本号，版本对不上就写失败。
- Owner 和 TreeID 只在创建时写入，之后不能改。
- mounts 里只记已经批准的挂载，没有 Pending（待批）状态。同一个 MachineID 最多出现一次。
- 审批进行到哪一步，只存在 inbox 里。environment 只能用 `Approvals.Latest(owner, b, m)` 只读地查。
- 焦点 Focus 只能是三种之一：None（没有）、Sandbox(EnvID)（某个沙箱）、Machine(MachineID)（某台电脑）。
- 焦点是 Machine 时，mounts 里必须已经有这台电脑。
- 挂载的电脑必须和分支同一个 Owner，挂载时电脑不能已被吊销。
- desktop 的本机（kind=local）也当普通 machine 处理，同样要经过审批（C062）。
- 正在被聚焦的那台电脑被吊销或卸载时，焦点退回 None。不会自动切到别的环境。

命令：

| 命令 | 前提 | 产生的事件 |
|---|---|---|
| `NewBranchEnv(branch, owner, tree)` | 新树的根分支 | 无（Focus=None，没有挂载） |
| `Inherit(parent, child)` | 父分支的行存在 | FocusInherited：复制 Owner、TreeID、Focus 和全部 mounts |
| `AttachApproved(MachineInfo)` | owner 一致，电脑没被吊销 | MountAttached。已经挂过时直接返回 nil，不产生事件（幂等） |
| `Detach(machine)` | 这台电脑已挂载 | MountDetached，需要时焦点退回 |
| `RevokeMachine(machine)` | 无，幂等 | MountRevoked，需要时焦点退回 |
| `FocusMachine(machine)` | 这台电脑已挂载 | FocusChanged |
| `FocusSandbox(EnvSnapshot)` | 同 Owner、同 Tree，状态不是 Destroying 或 Destroyed | FocusChanged |
| `ClearFocus()` | 无 | FocusChanged(None) |

幂等指同一个操作做两次和做一次结果一样。

```mermaid
stateDiagram-v2
    direction LR
    state "挂载" as M {
        [*] --> Attached: AttachApproved
        Attached --> [*]: "Detach 或 RevokeMachine"
    }
    state "焦点" as F {
        None --> Sandbox: FocusSandbox
        None --> Machine: FocusMachine
        Sandbox --> Machine: FocusMachine
        Machine --> Sandbox: FocusSandbox
        Sandbox --> None: ClearFocus
        Machine --> None: "ClearFocus 或挂载被移除"
    }
```
##### Environment（沙箱环境）

形态：聚合。每棵树最多一个沙箱，同一棵树的各个分支共用它。

规则：

- 作用范围是 (Owner, Tree)。
- 环境引用 EnvRef 只存三样：(ProviderID, ProviderRef, Incarnation)。
  - ProviderID 是 Worlds 的键。Worlds 是“提供方编号 → 执行环境提供方”的对照表。提供方指一种具体实现，比如 docker、vm。
  - ProviderRef 是 execenv.Ref 原样复制的一份，不丢信息，domain 不去解析里面的内容。execenv 是执行环境接缝，即可以换不同实现的那条边界。
- Incarnation 是“这个环境第几次被创建”，只增不减。
  - 每次重建，都换一个新的 WorldKey 和新的 ProviderRef。“世界”指一个具体的执行环境实例。
  - 旧 incarnation 下的命令和句柄全部作废。
- WorldKey 由 (EnvID, Incarnation) 固定算出来，EnvLabel 由 EnvID 算出来。
- Ensure（“确保这个世界存在”）按 WorldKey 幂等。所以进程崩溃后，任何进程都能用同一个 key 把它认领回来。
- 同一时刻最多只有一次 Provisioning（正在创建）。
- MarkReady 只在两个条件都满足时生效：状态是 Provisioning，且 key 属于当前 incarnation。这样，环境被重置之后才返回的旧 Ensure 结果会被拒掉。
- 用户“删除环境”，实际执行的是 Reset：状态回到 Lost，下次解析时重建。
- 只有删除树才进入 Destroyed。Destroyed 不能复活。

命令：`NewEnvironment(owner, tree, provider)`、`BeginProvision(now) (WorldKey, error)`、`MarkReady(key, ref) error`、`MarkLost(inc) error`、`Reset() (*Released, error)`、`BeginDestroy() error`、`MarkDestroyed()`。

```mermaid
stateDiagram-v2
    direction LR
    [*] --> Requested: NewEnvironment
    Requested --> Provisioning: "BeginProvision<br/>incarnation 加一"
    Provisioning --> Ready: "MarkReady<br/>key 属于当前 incarnation"
    Provisioning --> Lost: "MarkLost 或 Reset"
    Ready --> Lost: "MarkLost 或 Reset"
    Lost --> Provisioning: "BeginProvision<br/>incarnation 加一"
    Requested --> Destroying: "BeginDestroy（删除树）"
    Provisioning --> Destroying: BeginDestroy
    Ready --> Destroying: BeginDestroy
    Lost --> Destroying: BeginDestroy
    Destroying --> Destroyed: MarkDestroyed
    Destroyed --> [*]
```

`Reset` 在不同状态下的行为：

- Requested 或 Lost：什么都不做（幂等 no-op）。
- Destroying 或 Destroyed：返回 ErrEnvDestroyed。
- 有东西要回收时：返回 Released，并产生 EnvironmentReset。

##### Command（命令）

形态：聚合，就是命令的持久句柄。

规则：

- CommandID 就是这次执行的 ExecID，一一对应。行上带 TreeID 和 BranchID。
- 命令在哪跑（Target），创建时就定死为 ExecTarget，之后焦点怎么变都不跟着变。
- 进程句柄 ProcessHandle 只在 Launching（启动中）转 Running（运行中）时设置，而且只设一次。
- LaunchLabel 由 CommandID 算出来。接管的进程凭它认领原来的进程，或者判定为 Lost，不会重复启动。
- Exited（已退出）和 Lost（丢失）是终态，不能再改。ExitCode 只在 Exited 时有意义。

命令：`NewCommand`（进入 Launching）、`MarkRunning(h)`、`MarkExited(code, killed, at)`、`MarkLost(reason)`、`CheckTarget(cur EnvSnapshot)`。

CheckTarget 检查命令所在的环境还在不在：incarnation 对不上，或环境不是 Ready，就返回 ErrIncarnationGone。

```mermaid
stateDiagram-v2
    direction LR
    [*] --> Launching: NewCommand
    Launching --> Running: MarkRunning
    Running --> Exited: MarkExited
    Launching --> Lost: MarkLost
    Running --> Lost: MarkLost
    Exited --> [*]
    Lost --> [*]
```

##### OwnerEnvironments（某用户的环境列表）

形态：视图。它是 Environment 行的内联投影，按 Owner 只读查询。对外的列表不含墓碑行。墓碑行指删除树之后不删、保留下来的 Environment 行。
#### 值对象

值对象是只看内容、没有自己身份的值。

| 值 | 意思 |
|---|---|
| EnvID | 沙箱环境的 ID，作用范围是 (Owner, Tree) |
| ProviderID | Worlds 的键。沙箱提供方（docker、vm）和电脑用同一套编号 |
| MachineProvider | 电脑在 Worlds 里固定用的那个 ProviderID 常量 |
| ProviderRef | execenv.Ref 的字节副本，内容不透明，domain 只拿来比相等 |
| Incarnation | 环境第几次创建，用作句柄是否还有效的 fence（代号过时就拒绝） |
| EnvRef | (ProviderID, ProviderRef, Incarnation)，环境引用唯一的持久形态 |
| WorldKey / EnvLabel | 分别由 (EnvID, Incarnation) 和 EnvID 算出，app 原样转成接缝的幂等键和 label |
| Released | Reset 返回的待回收内容：(Incarnation, WorldKey, 可能为空的 ProviderRef) |
| LaunchLabel | 由 CommandID 算出，用来幂等地认领进程 |
| Focus / Mount | 焦点 `None\|Sandbox(EnvID)\|Machine(MachineID)`；挂载 `(MachineID, AttachedAt)` |
| MachineInfo | 用例读出来再传进来的 (MachineID, Owner, Revoked) |
| ApprovalSubject | (Owner, BranchID, MachineID)，和 Approvals.Latest 的键一项项对应 |
| ExecTarget | `Sandbox(EnvRef)\|Machine(MachineID)`；`Provider()` 返回它在 Worlds 里的键 |
| ProcessHandle | 命令的持久句柄，内容不透明，接管后靠它重连 |
| CommandSpec / WorldPath | 命令的 argv、cwd、env 白名单；规范化后的路径（拒绝 NUL，拒绝用 `..` 跑出根目录） |
| Transfer | (Upload\|Download, files.Key, WorldPath, Size) |
| EnvSnapshot | Environment 的只读值，给跨聚合的规则用 |

#### 事件

FocusInherited、FocusChanged、MountAttached、MountDetached、MountRevoked、ProvisionStarted、EnvironmentReady、EnvironmentLost、EnvironmentReset、DestroyRequested、EnvironmentDestroyed、CommandLaunching、CommandStarted、CommandExited、CommandLost。

这些事件只在聚合内部用：用例看到它们，决定接下来往队列里放什么。例如 EnvironmentReset 会触发 sweep（清理旧环境）。它们不作为持久事实发给别的上下文。

#### 领域服务（无状态）

这几个函数不存状态，只做判断：

- `CheckMountRequest(b, m) error`：挂载前的纯校验。检查 owner 一致、电脑没被吊销、还没挂载。
- `ResolveTarget(b, env) (ExecTarget, error)`：把焦点换算成命令要跑的目标。
  - 焦点是 Machine：要求电脑已挂载。
  - 焦点是 Sandbox：要求环境 Ready；否则返回 ErrEnvNotReady，由用例去创建。
  - 焦点是 None：返回 ErrNoFocus。
- `DefaultFocus(b, sandboxAvailable) (Focus, error)`：焦点为 None 时，只允许默认落到本树的沙箱，绝不默认落到电脑（C062）。
- `AuthorizeTerminal(p, b, t) error`：只有分支的 Owner 能连终端，而且只能连当前焦点所在的目标。
- `ValidateTransfer(t, target, limit) error`：检查路径和大小上限。云空间那一侧的 owner 检查归 files。

#### 错误

ErrNoFocus、`ErrAwaitingApproval{Subject ApprovalSubject}`、ErrAlreadyMounted、ErrMountNotActive、ErrMachineRevoked、ErrForeignOwner、ErrEnvNotReady、ErrEnvDestroyed、ErrInvalidTransition、ErrStaleIncarnation、ErrIncarnationGone、ErrHandleAlreadySet、ErrCommandTerminal、ErrPathEscape、ErrTransferTooLarge、ErrTerminalForbidden。

ErrAwaitingApproval 的意思是：需要的挂载还没有审批结果。environment 自己不写问题，流程是：

1. run 的 loop 把这个错误转成 Deferred(question, approval Intent)。
2. RecordResults 以 (RunID, ToolCallID) 为键，把它写进 inbox。
### 用例

用例是一个完整的操作，比如“挂载一台电脑”。下表“类型”一列的几种说法：

- command：会改数据的操作。
- query：只读。
- stream：持续往外输出的流。
- job：存在数据库里的待办任务，后台认领执行，后面跟的是任务名。
- reaction（tail）：按顺序读别的上下文记下的事实（尾随），对其中某些事实做出反应。
- reaction（Hint）：收到一条“及时提醒”就做反应。Hint 只负责及时，正确性不靠它（见 D-envapp-5）。

| 用例 | 类型 | 输入 | 输出 | 端口 |
|---|---|---|---|---|
| InheritFocus | command（Tx 写入函数） | tx, owner, tree, parent（可为 nil）, child | error | BranchEnvRepo（Tx 内形态） |
| ResolveWorld | command | branch（来自 run 冻结配置） | 惰性 execenv.World | BranchEnvRepo, EnvironmentRepo, Worlds, Machines, Approvals, CommandRepo |
| EnsureSandbox | command | owner, tree | EnvSnapshot | EnvironmentRepo, Worlds, SweepQueue |
| StartCommand | command | StartKey, BranchEnv, Cmd, ExecTarget | error | CommandRepo, Worlds |
| FollowCommand | stream | ExecID, offset | `iter.Seq2[Chunk, error]` | CommandRepo, EnvironmentRepo, Worlds |
| KillCommand | command | ExecID | error | CommandRepo, Worlds |
| ReapWorld | job `env.reap` | ReapTarget{Ref, Key} | error | Worlds |
| OnExecutionEnded | reaction（tail） | tx, ExecutionEnded | error | Binder, ReapQueue |
| MountMachine | command | Principal, branch, MachineID | error | BranchEnvRepo, Machines |
| SettleMount | reaction（tail） | tx, QuestionSettledV1 | error | MountQueue |
| ApplyMountApproval | job `env.mount` | MountSettle | error | Machines, Atomic |
| DetachMount | command | Principal, branch, MachineID | error | BranchEnvRepo |
| SetFocus | command | Principal, branch, Focus | error | BranchEnvRepo, EnvironmentRepo |
| RevokeMachineMounts | reaction（Hint） | MachineID | error | Atomic |
| GetBranchEnv | query | Principal, branch | 焦点、挂载、环境快照 | BranchEnvRepo, EnvironmentRepo |
| ListEnvironments | query | Principal | []EnvSnapshot | EnvironmentRepo |
| ResetEnvironment | command | Principal, EnvID | error（HTTP 204） | EnvironmentRepo, SweepQueue |
| SweepEnvironment | job `env.sweep` | EnvID | error | EnvironmentRepo, Worlds |
| OnTreeDeleted | reaction（tail） | tx, TreeDeleted | error | Binder, ReapQueue |
| BrowseWorld | query | Principal, branch, WorldPath, list/stat/read | 目录项、元数据或字节 | BranchEnvRepo, EnvironmentRepo, Worlds |
| UploadToWorld | command | Principal, branch, WorldPath, Reader, size | error | BranchEnvRepo, EnvironmentRepo, Worlds |
| TransferCloud | command | Principal, branch, Transfer | error | CloudFiles, BranchEnvRepo, EnvironmentRepo, Worlds |
| OpenTerminal | stream | Principal, branch, TermSpec | execenv.Terminal | BranchEnvRepo, EnvironmentRepo, Worlds |

关键流程的要点：

**ResolveWorld（agent 模式）**：找出“这次工具操作该在哪个世界里跑”。

- 每次文件（FS）或进程（Process）操作开始时，都重新解析一次。
- 焦点为 None 时，先用 DefaultFocus 试着落到沙箱。
- 没有沙箱提供方、而 Owner 恰好只有一台已配对的电脑时，查 `Approvals.Latest`：
  - 已经批准、但还没应用：当场应用（读修复，即读的时候顺手把该做的写补上）。
  - 其他状态：返回 ErrAwaitingApproval。
- 其余情况返回 ErrNoFocus。
- 目标是电脑、Ensure 却返回 ErrNotFound：说明电脑已被吊销或 owner 不符。这时执行 RevokeMachine，并返回 ErrNoFocus。
- 返回的 World 是包了一层的：它的 Process.Start 一律走 StartCommand。tools 没有绕过持久句柄的路可走。

**ui 模式**（浏览、上传、终端）：不创建沙箱，也不发起挂载。焦点为 None 时直接返回 ErrNoFocus。

**EnsureSandbox**：不加锁，靠 CAS 让并发的创建收敛到一个结果。MarkReady 被拒的一方（拿的是旧 incarnation，或环境已经在销毁），对自己拿到的 Ref 调用 Destroy。所以迟到的 Ensure 不会留下没人管的世界。

**StartCommand**：分三步。

1. 先以 Launching 状态写进数据库。
2. 再启动进程。
3. 最后写入句柄。

重新进入时如果行还是 Launching，就再调一次 Start。由 shim（负责启动进程的那一层）保证进程最多启动一次。

**命令终态**：FollowCommand 和 KillCommand 谁先看到进程退出，谁按 CAS 写入终态。CAS 失败的一方忽略这次失败。

**tail reaction**（OnTreeDeleted、SettleMount、OnExecutionEnded）：M59 之后没有尾随（D-r1-1）。SettleMount 改为登记到 inbox 的“问题已结算”登记点，在结算事务里入队 env.mount（D-r1-7；M59 第 4 步删掉这个登记点，改由 run 的作答用例在作答事务里直接调 environment/app 写挂载意图，D-r4-22）；OnTreeDeleted 由 host 组合进删树的事务直接调用。OnExecutionEnded 在新系统里还没接上，接上时也走这两条路之一，不再尾随。限制不变：

- 只做两件事：经 Binder(tx) 写自己的表，或经 Enqueue(tx) 往队列里放任务。
- 不做任何外部 I/O。Destroy、Kill、Release 都由 ReapWorld 在事务之外执行。

**挂载**：有两条路。

- 用户自己执行 MountMachine，就算同意了，直接挂载。
- agent 要挂载，走 inbox 审批。审批有结果后，两种方式之一来应用：
  - SettleMount 把 ApplyMountApproval 放进队列；
  - 或者由 ResolveWorld 读修复时应用。
- 这两条应用路径靠 ApprovalRef 的唯一约束，保证同一张批准卡只生效一次。
### 端口

端口是本上下文定义、由别处实现的接口：“我需要什么”写在这里。下面的代码里：

- 事务边界：`Binder` 在别人给的事务里拿到三个仓储，`Atomic` 自己开一个事务。
- 三个仓储接口的注释写着各自的契约（每个实现都必须遵守的行为）。
- `Worlds` 直接用执行环境接缝的 `execenv.Provisioner`，不另写适配器。
- 其余是：machine 和 inbox 的跨上下文只读接口、files 适配，以及三种任务队列。

```go
package app

// 事务边界
type Repos struct {
	Branches BranchEnvRepo
	Envs     EnvironmentRepo
	Commands CommandRepo
}
type Binder func(tx store.Tx) Repos // 由 environment/data.Bind 满足
type Atomic interface {
	Do(ctx context.Context, fn func(ctx context.Context, r Repos) error) error
}

// 契约：行只由准入事务创建，owner 和 tree 不可变。Save 和 ApplyApproval 做 version CAS，
// 冲突返回 store.ErrVersionConflict，用例重读后重做，最多 3 次。
// ApprovalRef(RunID, ToolCallID) 有唯一约束，已登记时返回 ErrAlreadyApplied。DeleteTree 幂等。
type BranchEnvRepo interface {
	Get(ctx context.Context, b kernel.BranchID) (*domain.BranchEnv, int64, error)
	Save(ctx context.Context, e *domain.BranchEnv, expectedVersion int64) (int64, error)
	ApplyApproval(ctx context.Context, e *domain.BranchEnv, expectedVersion int64, ref domain.ApprovalRef) (int64, error)
	ListByMachine(ctx context.Context, m kernel.MachineID) ([]kernel.BranchID, error)
	DeleteTree(ctx context.Context, t kernel.TreeID) error
}

// 契约：(Owner, Tree) 唯一，并发 CreateIfAbsent 只有一次创建成功，其余调用方拿到已有行（含墓碑行）。
// Save 做 CAS。ListByOwner 排除 Destroying 和 Destroyed。不提供删除方法。
type EnvironmentRepo interface {
	GetByTree(ctx context.Context, o kernel.Owner, t kernel.TreeID) (*domain.Environment, int64, error)
	CreateIfAbsent(ctx context.Context, e *domain.Environment) (*domain.Environment, int64, error)
	Get(ctx context.Context, id domain.EnvID) (*domain.Environment, int64, error)
	Save(ctx context.Context, e *domain.Environment, expectedVersion int64) (int64, error)
	ListByOwner(ctx context.Context, o kernel.Owner) ([]domain.EnvSnapshot, error)
}

// 契约：ExecID 唯一，Create 幂等。终态行拒绝再写，行已删除时 Save 返回 ErrNotFound。
// Delete 和 DeleteTree 对不存在的行返回 nil。
type CommandRepo interface {
	Create(ctx context.Context, c *domain.Command) (*domain.Command, int64, error)
	Get(ctx context.Context, id kernel.ExecID) (*domain.Command, int64, error)
	Save(ctx context.Context, c *domain.Command, expectedVersion int64) (int64, error)
	Delete(ctx context.Context, id kernel.ExecID) error
	DeleteTree(ctx context.Context, t kernel.TreeID) error
	ListOpenByMachine(ctx context.Context, m kernel.MachineID) ([]kernel.ExecID, error)
	ListByTree(ctx context.Context, t kernel.TreeID) ([]domain.Command, error)
}

// seam 直用：值就是 catalog 产出的 execenv.Provisioner，不写适配器。
// 电脑：Ensure(WorldKey(MachineID), Spec{Owner})，owner 不符或已吊销时返回 ErrNotFound。
// 行里的 ProviderID 在 map 中找不到时启动即报错。
type Worlds map[domain.ProviderID]execenv.Provisioner
type WorldConfig struct {
	Sandbox     domain.ProviderID // 为空表示本形态没有沙箱
	SandboxSpec map[domain.ProviderID]execenv.Spec
	Machine     domain.ProviderID
}

// 跨上下文只读（machine）。不能在 tail 的 tx 内调用。
type Machines interface {
	Info(ctx context.Context, m kernel.MachineID) (domain.MachineInfo, error)
	Paired(ctx context.Context, o kernel.Owner) ([]domain.MachineInfo, error) // 只返回未吊销的
}

// 跨上下文只读（inbox.LatestApproval 经 host 适配）。返回 None|Open|Approved|Denied。
type Approvals interface {
	Latest(ctx context.Context, owner kernel.Owner, b kernel.BranchID, m kernel.MachineID) (domain.ApprovalRef, domain.ApprovalState, error)
}

// files 适配。owner 校验和受保护前缀归 files。
type CloudFiles interface {
	Open(ctx context.Context, o kernel.Owner, key string) (io.ReadCloser, int64, error)
	Put(ctx context.Context, o kernel.Owner, key string, r io.Reader, size int64) error
}

// work 适配。按 EnvID 去重。
type SweepQueue interface {
	Enqueue(ctx context.Context, id domain.EnvID) error
}

// work.Enqueue(tx) 适配，与 tail 游标同事务提交。
// DedupeKey 为 reap:<Provider>:<Handle>[:<Key>]。Key 为空只用于沙箱 Ref，电脑世界绝不 Destroy。
type ReapTarget struct {
	Ref execenv.Ref
	Key execenv.StartKey // 为空表示销毁沙箱世界，非空表示 Kill 加 Release 单个命令
}
type ReapQueue interface {
	Enqueue(tx store.Tx, t ReapTarget) error
}

// DedupeKey 为 mount:<RunID>:<ToolCallID>。真正生效只靠 ApplyApproval 的唯一约束。
type MountSettle struct {
	Ref     domain.ApprovalRef
	Owner   kernel.Owner
	Branch  kernel.BranchID
	Machine kernel.MachineID
}
type MountQueue interface {
	Enqueue(tx store.Tx, s MountSettle) error
}
```
### 入口

入口是外部调进来的地方。

**environment/httpapi**：REST 接口，包括：

- GET 分支环境、PUT 焦点；
- POST/DELETE 挂载；
- GET 环境列表、DELETE 环境（返回 204）；
- 浏览、上传下载、和云空间互传。

分支或环境不存在、或者属于别人，一律返回 404。这样外人没法试出某个 ID 是否存在。

**environment/wsterm**：终端的 WebSocket（WS）入口。

- 按第一帧里的 TermSpec 调用 OpenTerminal。
- 之后在 WS 帧和 Terminal 之间来回转发字节。
- 调整窗口大小的 resize 帧，转给 Terminal.Resize。

**environment/worker**：后台处理函数。

- 只导出普通函数，不 import work，由 host 负责注册。
- job 处理函数有三个：`env.sweep`、`env.reap`、`env.mount`。
- tail 处理函数的形状是 `func(ctx, tx store.Tx, ev)`。host 在 TailSpec.Apply 里解码事实后调用它。
- host 订阅 MachineRevoked 这条 Hint，收到后调用 RevokeMachineMounts。

**提供给 run 的 loop**：ResolveWorld 满足分支 World 端口。tools 不经过它，而是按 Ref 经 host 的注册表 Open。

**提供给 run**：`data/sql.InheritFocus(tx, owner, tree, parent, child)`。host 把它放进每一次准入事务里。

### 数据适配器

数据适配器是存储的具体实现，在 environment/data。

导出的东西：

- `Bind(tx) app.Repos`、`New(db) app.Repos`、`NewAtomic(db) app.Atomic`；
- InheritFocus 写入函数。

它实现三个仓储，外加一张表：记录已经应用过的 ApprovalRef，带唯一约束。

只用到这些通用能力：store.Tx、InTx、version CAS（ExpectOne）、唯一约束、store.Pick。没有用某个数据库引擎特有的锁，也没有部分索引。

仓储的 SQL 只写一份。迁移脚本按引擎分目录（`migrations/pg`、`migrations/sqlite`）。测试在两种引擎上都跑一遍（矩阵运行）。

ReapQueue 和 MountQueue 不在这里实现，由 host 用 work.Enqueue(tx) 适配。

### 包与允许的 import

| 包 | 内容 | 允许 import |
|---|---|---|
| environment/domain | 聚合、值对象、事件、无状态服务、错误 | stdlib, kernel |
| environment/app | 每个用例一个类型；上面的端口；导出 ErrAwaitingApproval；domain 与 execenv 之间的一一转换 | domain, kernel, execenv, store（只用 Tx 类型）, stdlib |
| environment/data | Bind、New、Atomic、仓储、InheritFocus | app, domain, kernel, store |
| environment/httpapi | REST 入口 | app, domain, kernel |
| environment/wsterm | 终端 WS 入口 | app, kernel, execenv |
| environment/worker | job、tail、hint 处理函数 | app, domain, kernel, store |

app 做的一一转换有三组：Ref↔ProviderRef、WorldKey↔Label、ExecID↔StartKey。

domain 不 import execenv。原因是：能力包只能由拥有它的那个上下文的 domain 使用。domain 对这些值只需要比相等、存下来，所以存一份内容不透明的副本就够了，由 app 负责无损转换。

```mermaid
flowchart TB
    subgraph entries["入口"]
        http["httpapi"]
        ws["wsterm"]
        wk["worker"]
    end
    app["app<br/>用例 + 端口"]
    dom["domain<br/>聚合 / 值 / 服务"]
    sql["data/sql<br/>Bind / New / Atomic"]
    exe["execenv 接缝<br/>Provisioner"]
    st["store"]
    other["host 适配<br/>machine / inbox / files / work"]
    http --> app
    ws --> app
    wk --> app
    app --> dom
    app --> exe
    sql --> app
    sql --> dom
    sql --> st
    other -. "满足端口" .-> app
```

### 决策点

每条写明：问的是什么、有哪些选项、选了哪个、为什么。

#### 焦点、挂载和沙箱的范围

**D-env-1　挂载按什么粒度存**
- 选项：每棵树一份；每个分支一份。
- 选择：每个分支一份。
- 理由：InheritFocus 按分支复制。mounts 里都是已批准的挂载，可以整体复制。

**D-env-2　沙箱的作用范围**
- 选项：每个分支；每棵树；每个 Owner。
- 选择：每棵树一个。
- 理由：fork（分叉）出来的分支要继承到同一个环境。按 Owner 共享，会让不相关的会话互相污染。

**D-env-3　焦点和环境放一个聚合还是两个**
- 选项：合并；拆开。
- 选择：拆开。
- 理由：多个分支共用一个环境。合在一起的话，并发的分支会在同一行上撞 version 冲突。

**D-env-6　挂载移除后焦点落到哪里**
- 选项：自动切到沙箱；退回 None。
- 选择：退回 None。
- 理由：用户不知情时换了执行世界，命令就会跑在错的文件系统上。

**D-env-7　焦点为 None 时默认落到哪里**
- 选项：沙箱或电脑；只能沙箱。
- 选择：只能沙箱。
- 理由：默认选中电脑，等于绕过了 C062 的审批。

**D-envapp-16　World 什么时候解析**
- 选项：Assemble 时；每个 attempt；每次操作。
- 选择：每次操作。
- 理由：用户中途切换焦点能马上生效，代价只是读一次小行。
#### 沙箱的创建、重建和回收

**D-env-4　多实例下怎样防止重复创建，崩溃后怎样认领**
- 选项：行锁；Incarnation 加固定算出的 WorldKey。
- 选择：WorldKey。
- 理由：store 只提供 CAS，而 WorldKey 正好就是 Ensure 的幂等键。

**D-env-5　重建后旧命令怎么处理**
- 选项：继续用旧句柄；用 incarnation 作 fence。
- 选择：用 fence。
- 理由：新世界里没有旧进程，继续用旧句柄会读错世界。

**D-env-14　用户删掉沙箱后，怎样再拿到沙箱**
- 选项：Destroyed 加部分唯一索引；改成 Reset。
- 选择：Reset。
- 理由：每棵树只有一行，用不着在不同数据库里写法不一样的部分索引。

**D-envapp-1、D-envapp-2　沙箱怎么创建，并发怎么处理**
- 选项：同步创建或排队；Lease（租约）或 CAS。
- 选择：惰性 World 第一次被操作时同步创建，靠 CAS 收敛。MarkReady 被拒的一方回收自己拿到的 Ref。

**D-envapp-9　怎样发现环境失效**
- 选项：定时健康检查；用的时候发现。
- 选择：用的时候发现。
- 理由：多实例下，定时探测还需要额外的认领机制。

**D-envapp-23、D-envapp-29　旧 incarnation 怎样回收**
- 选项：两种任务；一种 env.sweep 对账。
- 选择：一种 sweep，按 `List(Label(WorldKey(env, i)))` 精确列出要回收的世界。
- 理由：这样不会碰到正在创建的当前 incarnation。

**D-envapp-31　env.reap 任务带什么参数**
- 选项：一律 Destroy；ReapTarget{Ref, Key}。
- 选择：ReapTarget。
- 理由：电脑世界被多棵树共用，Destroy 会杀掉其他树的进程。

**D-envapp-32　删除树时 Environment 行删掉还是留下**
- 选项：删除；留墓碑行。
- 选择：留墓碑行。
- 理由：删掉的话，并发的 ResolveWorld 会经 CreateIfAbsent 给已删除的树重建环境。

#### 命令

**D-env-8　命令句柄怎样做到崩溃也安全**
- 选项：启动后再写库；先写库再启动。
- 选择：先写库再启动。
- 理由：反过来做，两步之间崩溃会留下没人管的孤儿进程。

**D-env-9　命令的目标是否跟着焦点走**
- 选项：跟着走；创建时定死。
- 选择：定死。
- 理由：进程只存在于启动它的那个世界里。

**D-envapp-7　怎样保证 tools 一定走持久命令**
- 选项：给 tools 另设端口；把 World 包一层。
- 选择：包一层 World。
- 理由：这样只有一条启动路径。
#### 审批和电脑

**D-env-10、D-env-13　审批状态归谁**
- 选项：environment 自己存；两边各存一份；只在 inbox。
- 选择：只在 inbox，domain 里没有 Pending。
- 理由：如果保留 Pending，结算先于 Pending 写入被处理掉时，挂载会永远卡住。

**D-env-11　电脑在不在线，要不要放进模型**
- 选项：冗余一个 Online 字段；不放。
- 选择：不放。
- 理由：在线状态随时在变，冗余一份必然过时。

**D-env-18、D-envapp-27　电脑怎样进 Worlds，Ref 要不要存库**
- 选项：电脑另设一种 Ref 类型；和沙箱共用 ProviderID 编号、每次都 Ensure。
- 选择：共用编号，每次按 MachineID Ensure。
- 理由：电脑的 Ref 存进库，就多了一份可能和吊销状态对不上的副本。

**D-envapp-5　吊销怎样传到挂载和命令**
- 选项：持久事实；Hint 加读取时兜底。
- 选择：Hint 加兜底。
- 理由：正确性来自读取时拿到的 ErrNotFound，Hint 只负责及时。

**D-envapp-15　BranchEnv 行从哪来**
- 选项：按请求方惰性创建；每次准入都写。
- 选择：每次准入都写。
- 理由：只有准入事务知道分支真正的 owner。按请求方创建，任何人都能给别人的分支挂上自己的电脑。

**D-envapp-20　desktop 没有沙箱，第一个工具调用怎么办**
- 选项：返回 ErrNoFocus；只有一台电脑时自动发起审批。
- 选择：恰好一台电脑时自动发起审批，run 停下来等。

**D-envapp-22　两条应用路径怎样保证一张卡只生效一次**
- 选项：只靠游标；放回 Pending；登记 ref 并加唯一约束。
- 选择：登记 ref 并加唯一约束。只改 data 和 app 层，domain 不变。

**D-envapp-26　用户在 UI 上发起挂载，怎么审批**
- 选项：删掉这个入口；经 agentloop；Owner 亲自操作就算同意。
- 选择：Owner 操作即同意。这偏离了原来的 D-envapp-3。
- 理由：UI 操作不在任何 run 里，没法写 Question。

**D-envapp-33　SettleMount 在 tail 里怎样拿到 MachineInfo**
- 选项：tail 里读 machine；伪造一个 Info；放进 job 队列。
- 选择：放进 env.mount 队列，由 job 在事务外去读。
- 理由：伪造 Info 会绕过吊销检查。

#### 接缝和代码组织

**D-env-15、D-env-16、D-envapp-17　领域里的引用怎样和接缝对齐**
- 选项：自定义端口加适配器；直接用 execenv.Provisioner，domain 存不透明副本。
- 选择：直接用 Provisioner。
- 理由：Go 按方法集匹配接口。签名不一致时，提供方就满足不了接口。那样新增一个提供方，就做不到“只加一个包、main 加一行”。

**D-env-17、D-envapp-28　ErrAwaitingApproval 放哪**
- 选项：execenv；environment。
- 选择：environment（domain 定义，app 导出）。原来由 host 翻译成 agentloop 要的形状；R3 删掉适配器、agentloop 并进 run 之后，由 run 的 loop 直接识别它（D-r3-8、D-r4-17）。
- 理由：审批不属于执行环境接缝的语义。

**D-envapp-10　worker 怎样注册**
- 选项：import work；导出普通函数。
- 选择：导出普通函数，由组合根负责注册。组合根即 host 里把各上下文组装起来的地方。

**D-envapp-13　仓储按引擎写几套**
- 选项：两套；一套加矩阵测试。
- 选择：一套，只用 CAS 和唯一约束。

**D-envapp-30　tail 和独立命令的事务边界**
- 选项：各自开事务；Binder 与 Atomic。
- 选择：tail 用 Binder(tx)，job 和 Hint 用 Atomic.Do。
- 理由：在 tail 里自己再开事务，会返回 ErrNestedTx。
#### 界面和接口

**D-env-12　终端要不要持久化**
- 选项：持久化；无状态。
- 选择：无状态（YAGNI，不为用不上的需求提前做）。
- 理由：断线后重连就行。

**D-envapp-8　ui 操作会不会创建沙箱或发起挂载**
- 选项：和 agent 一样；不会。
- 选择：不会。
- 理由：打开文件面板不该凭空起一个容器，也不该弹审批卡。

**D-envapp-21　越权访问返回什么**
- 选项：403；404。
- 选择：404，不暴露 ID 是否存在。

请你复核的三处：

1. **两条决策互相冲突**
   - D-envapp-14 选了流式拷贝。但 UploadToWorld 的步骤写的是：按 size 上限把内容读进内存，再一次 FS.Write。
   - 原因是接缝的 FS.Write 只接收整块数据。
   - 本节按“读进内存”来写。如果要流式，需要在 execenv 里加流式 Write。
2. **MarkDestroyed 现在没有调用方**（D-envapp-32 之后）
   - 墓碑行一直停在 Destroying，ListEnvironments 已经把它排除在外。
   - 是删掉 Destroyed 状态，还是由 OwnerEnvironments 的清理逻辑来推进，需要 domain 这一半定下来。
3. **终端 resize 依赖接缝**
   - wsterm 能转发 resize 帧，前提是 execenv.Terminal 带 Resize 方法。
   - D-envapp-24 原来定的是照接缝签名返回 io.ReadWriteCloser。这一点要由 execenv 的定义包统一补上。
