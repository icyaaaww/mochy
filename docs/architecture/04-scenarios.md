# 场景走查

本节用时序图，把十个场景从头到尾走一遍：S1、S2、S4、S6、S10、S12、S16、S17、S18、S15。M59 第 4 步（arch-round2 3.3）改写了停止（S12），新增删分支（S16）、委派（S17）、提问（S18）；图里原来的 agentloop/app 都读作 run/app/loop（D-r4-17）。

图里的参与者只有三类：

- 上下文的包：`ctx/app`、`ctx/data/x` 和入口包。上下文是一块独立的业务，有自己的数据和规则，代码里是一个顶层目录。
- seam 提供方：比如 `store/pg`、`execenv` 的 machine 提供方。seam（接缝）是可以换实现的边界，比如存储、执行环境；提供方是其中一个具体实现。
- host：唯一认识所有上下文的地方，负责把它们组装起来。

箭头上的消息名，就是用例名或端口方法名。端口是一个上下文为“我需要别人帮我做什么”写的接口，由 host 接上实现。

图里没画身份验证这一步。每个外部请求都先经过 `identity/httpmw`，拿到调用者身份 `kernel.Principal`，再进各上下文的入口。

## S1 手机发消息、流式回复、断网后续读

手机发一条消息，服务端边生成边通过 SSE（服务端持续推事件的长连接）推回来。中途断网，重连后接着读。

```mermaid
sequenceDiagram
  participant Phone as "手机客户端"
  participant RunH as "run/httpapi"
  participant RunApp as "run/app"
  participant Host as "run/app 准入事务（自己 InTx，D-r3-7）"
  participant Work as "work/worker"
  participant RunW as "run/worker"
  participant LoopP as "run/app/loop"
  participant Model as "model/app"
  participant Egress as "egress/direct"
  participant Exec as "execution/app"
  participant Conv as "conversation/data"
  participant SSE as "execution/sse"
  participant Store as "store（pg 或 sqlite）"

  Phone->>RunH: "POST /branches/{id}/messages"
  RunH->>RunApp: Send
  RunApp->>Host: "InTx（一个事务）"
  Host->>Conv: "Acquire(WriterKey) 下 AppendEntries（用户消息直接进历史，D-r4-5），Release"
  Host->>Exec: "AdmitRun(tx)：根执行行加附表，RunID 就是根 ExecID（D-r4-1）"
  Host->>Work: "Enqueue(tx, run.attempt)"
  Host->>Store: "提交，OnCommit 发 work.ready Hint"
  RunH-->>Phone: "202 + execID"
  Phone->>SSE: "GET /v1/executions/{id}/events"
  SSE->>Exec: "Follow(execID, cursor 零值)"
  Work->>Work: "ClaimLoop，Leases.Acquire(WriterKey(branch))"
  Work->>RunW: "AttemptHandler(lease)"
  RunW->>LoopP: "Driver.Drive(AttemptSpec)"
  LoopP->>Exec: "OpenAttempt(tx, exec, lease, round=0)，新 gen"
  LoopP->>Model: "ModelBinder.Bind(CallSpec)"
  Model->>Egress: "经 egress.RoundTripper 发出 Send"
  Egress-->>LoopP: "流式 body 块"
  LoopP->>Exec: "Emit（内存编号，批量落盘）"
  Exec-->>SSE: "Chunk(gen, offset)"
  SSE-->>Phone: "SSE 事件，id=gen.offset"
  Note over Phone,SSE: "网络中断"
  Phone->>SSE: "重连，Last-Event-ID=gen.offset"
  SSE->>Exec: "Follow(execID, cursor)"
  Exec->>Store: "读 offset 之后的已落盘块，再跟读新块"
  Exec-->>Phone: "从 offset+1 续发，不丢块也不重复"
  LoopP->>Conv: "CommitRound：run/app/loop 自己 InTx(Fenced WriterKey)，AppendEntries(tx, branch, expectedSeq)"
```

断网重连后既不丢块、也不重复，靠的是游标 `(gen, offset)`。offset 是块在流里的位置。gen 是钥匙的代号：钥匙是数据库里一行“这件事归谁、第几代”的记录，每换一次主人，gen 加一。

- 块从哪来：持有这次运行的进程在内存里给块编号，攒一批再写进数据库。
- 怎么读：`Follow` 先读已经落盘的块，再跟读（按顺序跟着读）后面的新块。execution 落盘时在同一个事务里发 Hint，叫醒跟读的人。
- 断网不影响运行：run 的生死归工作项管，和 SSE 连接没有关系。工作项是存在数据库里的待办任务。
- 重连时 gen 没变：从 offset 处精确接着读。
- 重连时 gen 变了：说明中途发生过接管，即另一个进程接过了这次运行（见 S4）。这时从最后一个已持久化 round 的起点重放，并发出 `round-reset`。客户端按 round 丢掉旧内容，再接收新的。round（轮）指一次模型调用加上它发起的工具调用。

流事件和对话历史各有自己的生命周期。历史只有一个写入者：持有 `WriterKey(branch)` 当前 gen 的那个 attempt，在 `CommitRound` 里写入。`WriterKey(branch)` 是分支的写者槽，同一时刻只有一个持有者；attempt 是 run 的一次执行。

## S2 工具在用户电脑上跑命令，转后台，结束后唤醒对话

工具要在用户电脑上跑一条命令。命令跑得太久，就先转到后台，不再干等。命令结束后，结果送回对话，把对话唤醒接着跑。

```mermaid
sequenceDiagram
  participant LoopP as "run/app/loop"
  participant Tools as "tools/app"
  participant Env as "environment/app"
  participant MExec as "machine/execenv（Provisioner）"
  participant MApp as "machine/app"
  participant Store as "store"
  participant MWs as "machine/ws（holder 进程）"
  participant Mochy as "cmd/mochy 守护进程"
  participant Exec as "execution/app"
  participant Work as "work/worker"
  participant Inbox as "inbox/app"
  participant RunW as "run/worker"

  LoopP->>Env: "WorldResolver：ResolveWorld(branch)"
  Env->>MExec: "Ensure(WorldKey=MachineID/scope, Spec.Owner)"
  MExec->>MApp: GetStatus（校验归属）
  MExec-->>Env: Ref
  Env-->>LoopP: "惰性 World"
  LoopP->>Tools: "Exec：Execute(Shell)"
  Tools->>Exec: "Start（命令执行，foreground）"
  Tools->>MExec: "World.Exec(cmd)"
  MExec->>MApp: "Invoke(Op exec)"
  alt "本进程持有连接"
    MApp->>MWs: "Conn 直接调用"
  else "其他进程持有"
    MApp->>Store: "写调用行 + Hint machine/<id>"
    Store-->>MWs: "持有者的 OnMachineHint"
  end
  MWs->>Mochy: "WS 帧 exec"
  Mochy-->>MWs: "输出块"
  MWs-->>Tools: "流式输出"
  Note over Tools: "超过 yield 时限"
  Tools->>Exec: "SetDelivery(background，单向 CAS)"
  Tools->>Work: "Enqueue(tools.await，FenceKey=ExecFenceKey)"
  Tools-->>LoopP: "回执（后台 exec id）"
  LoopP-->>RunW: "DriveResult：round 提交，run 结束或停靠"
  Mochy-->>MWs: "命令结束，退出码"
  MWs->>Exec: "End(tx, exec, result)，写结果槽"
  Work->>Tools: "AwaitBackground（Await 结束）"
  Tools->>Exec: "ClaimDelivery（只交付一次）"
  Tools->>Inbox: "tools/app 的结果落地事务：Enqueue(tx, 任务通知)"
  Tools->>Work: "同一个事务：Enqueue + Wake(run.wake)"
  Work->>RunW: "WakeHandler：WakeOnFacts"
  RunW->>RunW: "AdmitRun 或 ContinueRun（准入事务）"
  Note over RunW,LoopP: "新 run.attempt 认领收件箱条目，模型看到命令结果后继续"
```

machine 只负责把调用送到对的地方。用户电脑的连接只活在一个进程里，这个进程叫 holder。别的进程要调用它，就在数据库里写一行调用记录，再发一个 Hint（只用来叫醒对方的提示信号）。调用带着 epoch，标明是哪一任 holder，用来防止旧的 holder 交付结果。

转后台没有新增机制。它就是把 `SetDelivery` 从 foreground（前台）改成 background（后台），用一次单向 CAS 完成。单向指只能从前台改到后台；CAS 指“值没被别人改过才写入”。

命令跑完以后：

1. 结果写进结果槽。
2. `ClaimDelivery` 保证结果只交付一次。
3. 结果以任务通知的形式进入 inbox（存放待处理输入的地方）。

唤醒走的是通用路径：把任务通知放进 inbox 的同一个事务里，直接入队 `run.wake`，再由它准入一个新 run（M59，D-r1-8）。准入是决定“这次运行能不能开始”的那一步。原来 inbox 记下事实 `ItemQueued`、由 `run/tail` 尾随后入队，那几跳删掉了。

等命令的这段时间，不占任何 run 的 fence，也没有哪个进程常驻等它。fence（围栏）指写入时带上的租约代号，代号过时的写入会被拒绝。

## S4 发版或崩溃中途杀进程，新进程从历史续跑

> 实现状态（11-05）：本节按 M59 第 2 步写成，已在 `64eb25d` 落地（R2：钥匙与存活分开、进程自停、InTx 重做、去掉兜底轮询、SQLite 启动即接管、桌面单实例）。

运行到一半，进程因为发版被停掉或者直接崩溃。新进程接过来，从已提交的历史接着跑。钥匙只记“归谁、第几代”，持有者活没活着看它的存活行（M59 第 2 步，D-r2-1）。

```mermaid
sequenceDiagram
  participant P1 as "旧进程 P1"
  participant Store as "store（钥匙、存活行）"
  participant P2 as "新进程 P2 work/worker"
  participant RunW as "run/worker"
  participant LoopP as "run/app/loop"
  participant Conv as "conversation/data"
  participant Exec as "execution/app"
  participant Usage as "usage（AttemptEnd 钩子）"
  participant Client as "客户端 execution/sse"

  P1->>Store: "持有 WriterKey(branch) gen=7；每 TTL/3 只续自己那一行存活记录"
  alt "发版：SIGTERM"
    P1->>P1: "Drain：attempt 到安全点、提交、End(Yielded) 放手"
    P1->>Store: "Retire：标死存活行，发 store.liveness Hint"
    Store-->>P2: "work.ready 和存活 Hint，立刻重读"
  else "崩溃"
    Note over Store: "P1 的存活行按 DB 时钟过期（一个 TTL）"
    P2->>P2: "store 的计时器对准最早到期的存活行，看到过期，本进程发 Resync"
  end
  P2->>Store: "Candidates：Running 且 holder 不在活着的持有者里"
  P2->>Store: "Hold，再 Leases.Acquire，得到 gen=8，同一事务写 holder=P2"
  P2->>Usage: "AttemptEnd 钩子：仍打开的用量行标记 Interrupted"
  P2->>Exec: "AttemptEnd 钩子：Abandon（丢弃旧 gen 未落盘块）"
  P2->>RunW: "AttemptHandler(lease gen=8)"
  RunW->>LoopP: "Driver.Drive"
  LoopP->>Conv: "HistoryReader：FoldBranch（只读已提交历史）"
  LoopP->>Exec: "OpenAttempt(tx, exec, lease, round=0)，打开 gen=8"
  LoopP->>LoopP: "从最后一个已提交 round 之后继续"
  opt "旧进程未死透仍尝试写入"
    P1->>Conv: "Append(LeaseRef gen=7)"
    Conv-->>P1: "FOR SHARE 读到 gen=8，ErrLeaseLost"
  end
  Client->>Exec: "Follow(cursor gen=7.offset)"
  Exec-->>Client: "gen 不一致：round-reset，从 round 起点重放"
```

新进程能续跑，靠的是“历史即检查点”：进程内存里没有必须恢复的状态。新 attempt 把已提交的历史折叠一遍，就得到了起点。

正确性只靠一道围栏。每次往历史里追加，都在同一个事务里核 `(key, gen)` 是否还是当前的，并对钥匙行加 FOR SHARE，让接管排在在途写入之后。不核到期：P1 的存活行过期了、但还没人接管时，P1 仍是唯一的写者，它的写是对的（D-r2-2）。

接管要多久：

- 发版：P1 先放手、后标死（D-r2-9）。work.ready 和存活 Hint 一到，P2 立刻认领，不用等 TTL，也不会把正在提交的最后一轮挡掉重来。数据库不可达、标不上时，退回等存活行到期。
- 崩溃，PG：等于存活行的 TTL，默认 45s，和旧系统 45s 租约加 1～2s 退避一样。P2 不靠兜底轮询发现：store 的计时器本来就对准最早到期的存活行。
- 崩溃，SQLite：见下面“崩溃后重启”，立刻接管。

跑到一半的模型请求，由 usage 的 AttemptEnd 钩子标成 interrupted（中断）。真实用量迟到时，再把这条记录升级（Late Finish）。

发版和崩溃走的是同一条路径。Drain 只是让交接发生在已提交的边界上，减少要重放的内容。

**提交结果未知**：P1 的 round 提交或 attempt 结束遇到一次 PG 抖动、`ErrCommitUnknown` 时，事务声明了围栏，InTx 重跑：代号没变、期望序号已被占，就是上次已经写进去了，按成功返回，不整轮重来、工具不重跑；代号变了才放弃 attempt（D-r2-6）。死锁和序列化失败整个事务重跑，运行不进 Dead。

**实例连不上库**：P1 续期累计失败超过 TTL 的 2/3（默认 30s），自停：所有 attempt 的 ctx 以 `ErrProcessStopped` 取消，起的工具进程一并杀掉，不再写、不调 End。等它们都返回，P1 换新身份重新登记。这比 P1 的存活行到期早 TTL/3，所以接管它的 P2 不会和 P1 的旧协程同时跑同一个工具（D-r2-4）。

**合盖超过 TTL（桌面或单机）**：

1. 合盖期间进程不跑，存活行过期。SQLite 上没有别的进程，没人接管；PG 上别的实例按上面的崩溃路径接管。
2. 醒来后计时器触发续期，读到自己的存活行已过期：自停。在跑的 attempt 停下，工具进程被杀。醒来到续期最多 TTL/3，这段时间旧协程的写仍被代号把关：没人接管时它是唯一的写者，有人接管时它的写返回 `ErrLeaseLost`。
3. 还没续期时，本进程的 Acquire 也被拒（同一条语句里核本进程自己的存活行），接不走自己的钥匙。
4. 登记清空后换新身份。SQLite 上它的钥匙都挂在已死的旧身份下，新身份按普通接管把它们领回来，gen 加一，从已提交历史续跑。安全性不变（M57 的更正：代号核对留在库里）。

**崩溃后重启（SQLite，M61）**：

1. desktop 进程被杀，没 Retire。状态目录锁随进程退出释放。
2. 重启后，cmd/desktop 先拿 instance.lock，再 Boot。sqlite.Open 拿到状态目录排他锁，在登记本进程的同一个事务里作废所有旧存活行：有锁就不可能有别的进程活着（D-r2-10）。
3. 认领循环第一次扫描就看到上一次启动的运行中项“持有者不活着”，立刻接管，从已提交历史续跑。不用等 30～40 秒。

PG 不提供这一条：别的实例可能还活着，上一次启动的持有者只能按存活行到期。

## S6 从消息 fork 分支，与原分支在同一棵树上并发

一个对话是一棵树。用户从某条消息 fork（分叉）出新分支 B，原分支 A 还在运行，两边同时跑。

```mermaid
sequenceDiagram
  participant UI as 客户端
  participant RunH as "run/httpapi"
  participant RunApp as "run/app"
  participant Host as "run/app 准入事务（自己 InTx，D-r3-7）"
  participant Conv as "conversation/data"
  participant Env as "environment/data"
  participant Exec as "execution/app"
  participant Work as "work/worker"
  participant Store as "store（Leases）"

  Note over Work,Store: "原分支 A 的 attempt 持有 WriterKey(A)，正在运行"
  UI->>RunH: "POST /trees/{id}/fork（父消息、新输入）"
  RunH->>RunApp: AdmitRun
  RunApp->>Host: "InTx（一个事务）"
  Host->>Conv: "ForkBranch（新分支 B，Logs.Create，FenceKey=WriterKey(B)）"
  Host->>Env: "InheritFocus(tx, owner, tree, A, B)"
  Host->>Exec: "Start(tx, spec，Branch=B)"
  Host->>Work: "Enqueue(tx, run.attempt for B)"
  Host->>Store: "最后一步：activity 写 B 的列表行，树版本号加一"
  Host->>Store: 提交
  Work->>Store: "Acquire(WriterKey(B))，与 WriterKey(A) 互不相干"
  Note over Work: "A 和 B 两个 attempt 并发，各自追加各自的分支日志"
```

能并发的单位是分支，不是整棵树。

fork 时在 B 上新建一条流，它的 FenceKey 是 `WriterKey(B)`。父消息之前的祖先节点，B 与 A 共用；从 fork 点开始，B 独立往后追加。

A 和 B 拿的是不同的键，所以互不阻塞。写入时也不会在 expected seq（追加时预期的序号）上冲突。

环境焦点在准入事务里继承。两个分支开始时看到同一个世界，之后各自变化。

会话列表在准入事务的最后一步就更新了：activity 写 B 那一行，再给这棵树的版本号加一（D-r1-4）。A 和 B 的后续提交都会在这棵树的版本号行上排一下队，锁只持有到提交。树地图（`GetTreeMap`）从分支数据读出来，不需要额外协调。

## S10 同一份代码跑三种部署形态

同一份代码有三种部署形态：desktop（在桌面客户端里跑）、single（单台服务器自托管）、cloud（多实例）。区别只在启动时装上哪些提供方。

```mermaid
sequenceDiagram
  participant Main as "cmd/desktop 或 cmd/server --form"
  participant Cat as "host ProviderCatalog"
  participant Boot as "host Boot"
  participant StoreP as "store/sqlite 或 store/pg"
  participant BlobP as "blob/localfs 或 blob/s3"
  participant IdP as "identity/local、builtin 或 oidc"
  participant ExecP as "execenv 提供方 machine 或 docker"
  participant Rt as "host Runtime"
  participant Ctx as "各上下文 app 和 data"

  Main->>Cat: "注册该形态链接的提供方构造函数"
  Main->>Boot: "Boot(RawConfig: form, DSN, blob, auth)"
  Boot->>Cat: "按 DSN scheme 选 store"
  Cat->>StoreP: "Open(ctx, dsn, migs)"
  Boot->>Cat: "选 blob 和 identity"
  Cat->>BlobP: 构造
  Cat->>IdP: "构造（builtin 收到 BuiltinDeps）"
  Boot->>Cat: "选 execenv 提供方集合"
  Cat->>ExecP: 构造
  Boot->>Ctx: "Assembler：同一套 app 和 data，只注入上面的提供方"
  Boot->>Rt: Start
  alt desktop
    Rt->>Ctx: "machine RegisterLocalMachine，再经 transport/inproc Connect"
  else "single 或 cloud"
    Rt->>Ctx: "work/worker、HTTP 入口；cloud 起多个实例"
  end
```

三种形态在四个方面不同：

| 方面 | desktop | single（自托管） | cloud（多实例） |
|---|---|---|---|
| 身份（identity） | `identity/local`：launch token 加固定 External | `identity/builtin` 单用户登录（可选 oidc） | `identity/oidc` |
| 存储（storage） | `store/sqlite` + `blob/localfs` | sqlite 或 pg，localfs 或 s3，看配置 | `store/pg` + `blob/s3` |
| 进程拓扑（process topology） | 单进程；SQLite 状态目录加排他锁；Hint 走进程内总线 | 单进程 | N 个进程；Hint 走 PG NOTIFY；按租约认领 |
| 执行环境（execution environment） | 本机登记为一台 machine，走 inproc transport | docker、配对电脑 | docker、配对电脑、vm 等 |

每个方面的差异落在哪里：

- 身份：差异在 identity 的几个并列提供方包里。核心代码只看到 `kernel.Principal`。
- 存储：差异在 store、blob 的提供方里，由 host 按 DSN 选择。
- 进程拓扑：差异在 store 对 Hint 和 Lease 的实现里。work、execution、machine 的跨进程逻辑，在三种形态下是同一条路径。
- 执行环境：差异在 execenv 提供方集合里，由 host 注册。

切换形态只在入口一处：`cmd/desktop` 和 `cmd/server --form` 决定链接并注册哪些提供方。任何上下文的代码都不读形态。

desktop 被当成退化情形处理。它只有一个进程，但同样走租约、Hint 和 holder 这些路径，只是每次都在本进程命中。因此多实例下的正确性，不需要按形态分别验证。

## S12 多实例：A 持有 run，B 收到读流和停止请求

有多个实例时，运行在实例 A 上，而客户端的读流请求和停止请求打到了实例 B。停止只有一条路，落在哪台实例都一样（M59 第 4 步，D-r4-2）。

```mermaid
sequenceDiagram
  participant UI as 客户端
  participant B_SSE as "实例 B execution/sse"
  participant B_Http as "实例 B execution/httpapi"
  participant B_Exec as "实例 B execution/app"
  participant Store as "store/pg（日志、钥匙、存活行、NOTIFY）"
  participant A_Watch as "实例 A execution StopWatch"
  participant A_Loop as "实例 A run/app/loop"
  participant A_Run as "实例 A run/app"

  Note over A_Loop,A_Run: "A 持有 run.attempt 的钥匙，正在 Drive；attempt 开始时在 StopWatch 登记了根执行 id"
  A_Loop->>Store: "批量落盘 Chunk，提交后发 Hint"
  UI->>B_SSE: "GET /v1/executions/{id}/events"
  B_SSE->>B_Exec: "Follow(execID, cursor)"
  B_Exec->>Store: "读 StreamLog，再订阅 execution 发的 Hint"
  Store-->>B_Exec: "Hint，再读新块"
  B_Exec-->>UI: "SSE 块"
  UI->>B_Http: "POST /v1/executions/{id}/cancel"
  B_Http->>B_Exec: "Cancel(Principal.Owner)"
  B_Exec->>Store: "同一 Tx：执行行写 stopping；工作项没启动过就 VoidTx，否则 WakeTx"
  Store-->>A_Watch: "提交后 exec/<id> 唤醒"
  A_Watch->>Store: "SELECT id ... WHERE id IN (本进程登记的) AND state='stopping'"
  A_Watch->>A_Loop: "取消 attempt 的 ctx，cause=execution/domain.ErrStopped(user)"
  A_Loop->>A_Run: "在已提交边界收尾，返回 AttemptOutcome"
  A_Run->>Store: "运行结束事务：锁根，EndTree(根, stopped)，整棵前台子树一起结束"
  Store-->>B_Exec: "Hint，再读到结束"
  B_Exec-->>UI: "最后的事件 RUN_FINISHED(stopped)，流关闭"
```

B 不需要知道 A 是谁，也不转发任何请求。

- 读流：B 读的是数据库里的流日志。Hint 由 execution 在落盘的事务里显式发，只用来唤醒，内容总是从日志里读（D-r1-2）。
- 停止：取消只存在执行行上（stopping），work 不存取消，进程内没有停止表（D-r4-2）。停止请求落在 A 时，A 持根锁、写 stopping 之前先通知自己的 `StopWatch`，写库失败也已停（D-r4b-7）；落在 B 时，A 经唤醒读到。两边走同一条路。
- 收尾：A 的运行结束事务调 `EndTree`，一次收掉根下面所有前台后代，委派的子运行、前台工具、问题都在这一个事务里结束，没有逐层延迟（D-r4-3）。事务先锁根（D-r4-7）。

如果唤醒丢了，或者 A 恰好崩溃，stopping 仍在执行行上。读者不轮询，丢掉的唤醒由 Resync 补上（D-r2-8）：

- A 的监听连接断了，或 A 的订阅缓冲溢出：A 收到 Resync，`StopWatch` 一条查询重读本进程所有登记的执行。B 的发送连接出错时，B 重连后把没发出的 Hint 重发一遍。
- B 提交后、发出 Hint 前就死了：A 看到 B 的存活行过期，在本进程发 Resync，同样重读。停止因此最晚一个存活行 TTL 送到。这是换掉每个 attempt 心跳和所有兜底轮询的代价，只在发送方崩溃时出现。
- A 崩溃：下一个认领者在 attempt 开始时读一次根执行行，读到 stopping 就以 stopped 结束，不停靠（D-r4-2）。停靠中的运行同样：叫醒后读到 stopping 就结束。

读流的一侧同理：B 的 Follow 没有兜底轮询，靠 execution 落盘时发的 Hint、本进程内的实时推送，以及 Resync 后按游标重读。

`execution.Cancel` 是唯一的停止入口。所以不管哪种形态、有几个实例，停止的含义都一样。

## S16 删分支：另一个实例上的 `sleep 600` 被杀掉

实例 A 上的运行正在跑一个前台命令 `sleep 600`，用户在实例 B 删掉这条分支。删分支就是原因为 deleted 的停止，走 S12 的同一条路（D-r4-2）。

```mermaid
sequenceDiagram
  participant UI as 客户端
  participant B_Run as "实例 B run/app DeleteBranch"
  participant Store as "store/pg"
  participant A_Watch as "实例 A execution StopWatch"
  participant A_Tool as "实例 A tools（sleep 600）"
  participant A_Run as "实例 A run/app"

  UI->>B_Run: "DELETE /branches/{id}"
  B_Run->>Store: "一个 Tx：读出要停的根，按 id 排序锁住（LockRoots），再锁分支行"
  B_Run->>Store: "重读活跃运行，没变多；每个根写 stopping(deleted)；conversation 标删、inbox 删行"
  Store-->>A_Watch: "提交后唤醒"
  A_Watch->>A_Tool: "取消 ctx，cause=execution/domain.ErrStopped(deleted)，进程被杀"
  A_Watch->>A_Run: "attempt 的 ctx 一并取消"
  A_Run->>Store: "运行结束事务：EndTree(根, stopped)，前台命令执行一起结束"
  UI->>B_Run: "之后对这条分支的追加"
  B_Run-->>UI: "ErrBranchDeleted"
```

- 锁完重读一次活跃运行，变多了就整事务重来（`deleteTries`）。“删的同时准入”由写者槽的部分唯一索引挡住，不另加锁（D-r4-8）。
- 原来删分支单独的叫停路径（本进程的 `halt`、`HaltWait`）删掉，`CancelDeletedIn` 的后代遍历只留后台边上的后代：后台命令、工具和转后台的子运行不在分支的活跃运行下，只停根停不到它们（D-r4-2、D-r4-3、D-r4-25）。本机和别的实例行为一样。

## S17 委派：父运行停靠，子运行前台跑，超时转后台

父运行在一轮里发起三个委派调用。子运行就是父运行根执行下面、kind 为 run 的子执行（D-r4-1）。

```mermaid
sequenceDiagram
  participant Work as "work/worker"
  participant PRun as "run/app（父 attempt）"
  participant Loop as "run/app/loop"
  participant Exec as "execution/app"
  participant Store as "store"
  participant CRun as "run/app（子 attempt）"

  Work->>PRun: "run.attempt(父)"
  PRun->>Loop: "Driver.Drive"
  Loop-->>PRun: "AttemptOutcome：3 个委派调用已派发，等结论"
  PRun->>Store: "一个 Fenced(父钥匙) Tx：锁根；3 个子运行一起准入（根执行 id = 调用的 Deferred.Exec，附表，Enqueue run.attempt）"
  PRun-->>Work: "Wait(waitGen, Next = 最早的 started_at + fg_window)"
  Work->>CRun: "run.attempt(子)，各自跑"
  Note over Work,PRun: "到 Next 时父被叫醒"
  Work->>PRun: "run.attempt(父)"
  PRun->>Store: "第一个 Tx：锁根；已过截止的前台子执行 backgroundForeground"
  PRun->>Loop: "Drive：这些调用拿到自动转后台回执，接着跑"
  CRun->>Store: "子运行结束 Tx：锁根，EndTree(子, completed, 结果)；后台模式写 TaskNotice 并 ClaimDelivery(ToInbox)，入队父分支 run.wake"
```

- 停靠只认 work 的 Parked 加 WaitGen，不存原因；恢复只有一条：等的调用都有了结论，子执行已结束或已转后台（D-r4-4）。
- 一次停靠的子运行在一个事务里准入，不是 N+1 个（D-r4-4）。
- 截止不存：子执行 `started_at` 加父运行的 `fg_window`。2 分钟自动转后台是恢复旧系统的行为，新系统原来只存了截止、没有到期动作（D-r4-19）。
- send-now 也转后台：它在自己的事务里先锁根，调同一个 `backgroundForeground`，这是对 arch-round2 3.3 的一处偏离（D-r4-15）。
- 子运行结束交付父结果时先锁根，再写子、再唤醒父，和父被停止时的顺序一样，所以父停和子结束并发时不死锁（D-r4-7）。
- 父被停止时，前台子运行在父的结束事务里由 `EndTree` 一起结束；后台子运行不受影响（D-r4-3）。

## S18 提问：作答、超时、被顶替、运行结束，只交付一次

运行调用 `ask_user_question`。问题是 kind 为 question 的子执行，没有工作项、没有流（D-r4-6）。

```mermaid
sequenceDiagram
  participant Loop as "run/app/loop"
  participant Store as "store"
  participant UI as 客户端
  participant Run as "run/app"
  participant Env as "environment/app"
  participant Work as "work/worker"

  Loop->>Store: "RecordResults 的 Ask：建问题子执行（父 = 根执行，前台），同 Tx 写 inbox 问题行"
  Loop-->>Work: "Wait（等这个调用的结论）"
  UI->>Run: "AnswerQuestion"
  Run->>Store: "一个 Tx：锁根；ValidateAnswer；EndTree(问题, answered, 答案)；审批时调 environment 写挂载意图；唤醒父的工作项"
  Run->>Env: "（审批）写挂载意图，在同一个 Tx 里"
  Work->>Loop: "父 attempt 醒来，Settlements 从结果槽读到答案"
  UI->>Run: "再答一次"
  Run-->>UI: "ErrAlreadySettled"
```

另外三种收尾走同一个结果槽：

- 超时：`run.question_timeout` 工作项到期，处理函数调 `EndTree(问题, timed_out)` 并唤醒父。截止仍由 inbox 按离开计时算，在场上报经 `RescheduleTx` 改期（D-r4-12）。
- 被顶替：send-now 在自己的事务里以 superseded 为原因 `EndTree` 问题子执行（D-r4-15）。
- 运行结束：问题子执行在运行结束的 `EndTree` 递归里就地中断，模型看到旧文案 “run ended”（D-r4-3）。

问题执行没有钥匙，结束靠根锁下的 version CAS，谁先提交谁赢（D-r4-9）。inbox 的结算状态机、“问题已结算”登记点和 run 的 `wake:run:` 唤醒都删掉了（D-r4-6、D-r4-22）。

## S15 single 形态把存储从 SQLite 换成 PostgreSQL

运维把 single 形态的存储从 SQLite 换成 PostgreSQL。

```mermaid
sequenceDiagram
  participant Ops as 运维
  participant Main as "cmd/server --form=single"
  participant Cat as "host ProviderCatalog"
  participant Sqlite as "store/sqlite"
  participant Pg as "store/pg"
  participant Ctx as "各上下文 data 层"
  participant Test as "store/storetest/matrix"

  Ops->>Main: "改 DSN：sqlite:// 换成 postgres://"
  Main->>Cat: "按 DSN scheme 选择"
  Cat->>Pg: "Open(ctx, dsn, migs)：全局迁移锁，执行 pg 目录迁移"
  Note over Sqlite: "不再打开，同一部署只用一个引擎"
  Pg-->>Ctx: "store.DB（InTx、Leases、Logs、Hints、Pick）"
  Ctx->>Pg: "同样的仓储代码，方言差异经 Pick 选 SQL"
  Note over Test: "CI 中同一组契约测试两引擎各跑一遍"
  Test->>Sqlite: "storetest 加各上下文仓储测试"
  Test->>Pg: "storetest 加各上下文仓储测试"
```

换引擎只改一个配置值。

各上下文的 data 层只依赖 `store` 这个定义包。两个引擎的差异全部收在 `store/pg` 和 `store/sqlite` 里，包括：锁、认领、通知、围栏、迁移锁，以及少量方言写法。原来还有提交安全水位，M59 删掉事实之后不再需要（D-r1-1）。

每个上下文按引擎分目录提供迁移，`Open` 执行对应引擎的那个目录。

正确性由矩阵测试保证，两个引擎各跑一遍：

- `storetest` 覆盖乱序提交、WriterKey 围栏、过期列举、租约语义；
- 各上下文的仓储测试，也在两个引擎上各跑一遍。

本设计不提供在线迁移数据的工具。换引擎时，数据由运维单独搬，或者通过 conversation 的导出导入来搬。同一个部署里，两个引擎不会同时打开。
