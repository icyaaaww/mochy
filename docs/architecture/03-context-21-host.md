## 上下文 host

> 实现状态（11-06）：M59 第 2 步已在 `64eb25d` 落地。本节同时按第 3 步（arch-round2 3.2）写成：host 只做三件事，txcompose 删除，适配器和调参常数回到主人（D-r3-7、D-r3-8、D-r3-11、D-r3-12）。代码只落了调参常数和围栏；txcompose 改名为 run/commit 未拆、Tx 端口、kind 策略表和 wire 适配器仍在。负责人 11-07 把剩下的分成两组（D-r3-16）：A 组（列表收集、各上下文的 Atomic、后台结果落地、工具执行流、删分支、kind 登记、AttemptEndHook、除 AttemptDriver 外的适配器）在 R3b 搬完；B 组（Committer、RoundOpener、AdmissionTx、ReleaseTx、RunEndTx 和 AttemptDriver 适配器）留在 run/commit 和 host/wire，随 R4 的 3.3 一起做。

host 是组合根：整个代码库里，只有它知道所有具体实现。

host 做这几件事：

- 按部署形态（desktop、selfhost、cloud）给每个轴挑一个提供方。“轴”指一类可替换的实现，比如存储引擎、文件存储、身份认证。
- 构造和接线：把各上下文构造出来，收集它们导出的登记（工具、注入贡献方、工作项登记、钩子、登记点回调）交给下层；负责进程启动，以及停机前的排空（不再接新活，把手上的活收尾）。
- HTTP 入口：路由、认证挂载、托管前端页面、`/capabilities`。

就这三件事（M59 第 3 步，D-r3-11）。host 不保存业务状态，也不判断业务规则：跨上下文的事务归参与方里层号最高的用例（D-r3-7），端口适配不存在了，上层直接调下层（D-r3-8），调参常数归各自主人的 domain（D-r3-12）。form=cloud 却配了 SQLite 时，进程在启动时直接报错退出。

本节以 host.json 里最后生效的决策为准。前后矛盾的条目，以后来的为准：

- M47 删除了服务端回放和 lab 上下文（06-decisions 开头的 M47 一段）。原来写在这里的回放栈 `host/replaystack`、ReplaySeed、ReplayProfile、回放凭据 credzero 都删了，D-host-19、D-host-20、D-host-app-21、D-host-app-23 这类只为回放存在的决策不再生效。
- LocalGuard 已删除（D-host-15）。desktop 上本机发来的请求，统一经 identity/httpmw 认证。凭据是 identity/local 的 launch token（desktop 启动时生成；设置了 MOCHY_LAUNCH_TOKEN 时用给定值，D-id-38）。D-host-1、D-host-4、D-host-12 里提到 LocalGuard 的部分不再生效。
- `WrapDispatcher` 和 `denyExec` 都已删除（D-host-app-31）。
- `BuiltinDeps` 声明在 identity 的定义包里，所以 host/app 不需要 import identity/builtin。这条覆盖 D-host-app-27 里记下的那处包规则偏离。

### 领域

#### 聚合与视图

**Process（聚合，只在内存）**

Process 表示“这个进程现在处于启动、服务、排空还是已停止”。

必须一直成立的规则：

- 每个进程只有一个 Process，只在内存里，不存数据库。
- 状态只能往前走。Draining（排空中）不能回到 Serving（服务中）。
- 只有 Serving 时报告“就绪”（ready）。Booting、Draining、Stopped 一律报告未就绪（not-ready）。
- 进入 Draining 时，调用方按 Clock 算好截止时刻传进来，之后不再改。

命令：

| 命令 | 允许的前置状态 | 效果 |
|---|---|---|
| `Boot(plan DeploymentPlan) error` | Booting | 只确认 plan 是 `Plan()` 造出来的。打开 DB、拿锁、组装都由用例做 |
| `MarkServing() error` | Booting | 进入 Serving，ready=true |
| `BeginDrain(deadline time.Time) error` | Serving 或 Booting | 进入 Draining，ready=false。重复调用不改状态，返回 nil |
| `MarkStopped(reason StopReason) error` | Draining 或 Booting | 进入 Stopped。从 Booting 进来时原因是 boot-failed |

从 Booting 进入 Stopped 的 boot-failed，也包括状态目录锁或 blob 根目录锁被占用的情况。

```mermaid
stateDiagram-v2
    [*] --> Booting
    Booting --> Serving: "组装和迁移完成"
    Booting --> Stopped: "启动失败 boot-failed"
    Booting --> Draining: "启动途中收到 SIGTERM"
    Serving --> Draining: "SIGTERM"
    Draining --> Stopped: "已在提交边界让出 drained<br/>或到截止时刻 deadline"
    Stopped --> [*]
```

**Capabilities（视图）**

Capabilities 是一份“这个部署能做什么”的说明。

必须一直成立的规则：

- 只从三样东西算出来：`DeploymentPlan`、catalog 里实际登记的沙箱提供方 id、已配置的可选后端。启动时算一次，进程活着期间不变，不存数据库。
- 只报部署级的事实：form、身份方式（identity `Provider.ID()`）、可用的沙箱提供方 id 列表、是否配了 web 搜索、blob 是否能从公网访问、是否可以录制回放。
- 不含账户级开关。账户开关归被开关的那一方管（D-ctx-5）。
- 前端只靠这份说明区分形态，构建时不分形态。这份说明不需要登录就能读，所以里面没有 launch token，也没有任何凭据。

命令：`DeriveCapabilities(plan, sandboxes, opt) Capabilities` 是纯函数，没有副作用。

#### 值对象

| 名称 | 取值与规则 |
|---|---|
| `Form` | desktop、selfhost、cloud，由二进制和 `--form` 决定 |
| `Binary` | server、desktop。server 只接受 selfhost 和 cloud；desktop 固定为 desktop |
| `EngineKind` | sqlite、pg，只看 DSN 的 scheme |
| `BlobKind` | localfs、s3。localfs 意味着只能单进程 |
| `IdentityKind` | local、builtin、oidc，由 Form 唯一决定 |
| `SandboxProviderID` | catalog 里登记的 execenv 沙箱提供方 id，例如 docker、vm |
| `HintTransport` | inproc、pgnotify、redis。默认是引擎自己的（sqlite 为 inproc，pg 为 pgnotify）；`HintBusURL` 是 `redis://` 或 `rediss://` 时为 redis，形态表只在 single+pg 上放行（D-redis-1） |
| `ListenScope` | loopback、any。desktop 固定为 loopback |
| `EgressPolicy{BlockPrivateNetworks bool}` | 由 Form 推出，只有 cloud 为 true |
| `SingleProcess bool` | EngineKind=sqlite 或 BlobKind=localfs 时为 true |
| `StreamFlush` | periodic、cut，由“库能不能被第二个进程打开”推出，不能单独配：只有 sqlite 是 cut（run 流只在 cut 写库），pg 是 periodic（D-h1-1） |
| `DeploymentPlan` | Form 加上每个轴选好的提供方，只能由 `Plan()` 构造 |
| `RawConfig` | 启动参数和 env 的原始输入 |
| `Optional` | 可选后端（例如 web 搜索）有没有配，用来算 Capabilities |
| `StopReason` | drained、deadline、boot-failed |
| `Timings{LivenessTTL, DrainGrace, DrainProbeDelay, AskAway, AskEngaged}` | 部署方真会配的时长（D-test-4、D-r3-12），只有这五项。LivenessTTL 默认 45s，下限 1s（D-r2-12）；AskAway、AskEngaged 已有启动参数，默认值归 inbox/domain，host 只把参数传进去 |

几条补充：

- `Binary`：desktop 二进制不链接 PG、Redis、S3、OIDC、docker。server 链接 Redis 的客户端，只在配了 `--hint-bus-url` 时用。
- `BlobKind`：localfs 的单进程限制，由 blob/localfs 在根目录拿排他文件锁来保证。
- `IdentityKind`：local 用 launch token 放在请求头里当凭据（D-int-16）。
- `SandboxProviderID`：machine（配对上来的用户电脑）一直都在，不算沙箱。
- `HintTransport`：Hint 是“有新东西了，快来读”的提醒。inproc 在进程内传，pgnotify 走 PG 的通知，redis 走 Redis pub/sub（`store/hintbus/redisbus`）。不是引擎自己的传输由 `ProviderCatalog.Bus` 提供，Boot 把它造的每实例构造函数交给 store 的 `OpenWith`。SQLite 的库只有一个进程能打开，不需要跨进程的传输，所以配了 Redis 启动即报错。Redis 连不上时启动失败（D-redis-2）。
- `SingleProcess`：它只记录事实，真正的限制靠对应提供方的排他锁，不另设标志。
- `StreamFlush`：跟的是存储的进程拓扑，不是 SingleProcess。SingleProcess 因为 localfs 也为真，但 localfs 只锁 blob 根目录，不锁库：两个 `--form=single` 进程可以连同一个 PG（e2e 的 `TestStopOnHolderAndOnPeer` 和 e2e-frontend 的 `multi` 模式就这样跑），另一个进程的读者只看得到落库的块。只有 SQLite 的状态目录锁能保证库上只有一个进程，所以 desktop 和 single+sqlite 是 cut，single+pg 是 periodic。要让 PG 也拿到只在 cut 写库的收益，得先让形态表能表达“这个 PG 只有一个进程”（比如加一个多进程形态，single+pg 再加实例锁），这是形态表的改动，要负责人定。
- `DeploymentPlan` 包含的轴：Engine、Blob、Identity、HintTransport、ListenScope、EgressPolicy、SingleProcess、StreamFlush。它不含执行提供方，也不描述回放栈。
- `RawConfig` 包含：form、DSN、blob 配置、可选的唤醒传输 URL（`--hint-bus-url`、`MOCHY_HINT_BUS_URL`，默认空）、OIDC 配置、listen 地址、搜索后端、可选的根密钥、`WEB_FETCH_ALLOW_PRIVATE`。
- `Timings.LivenessTTL`：原来的 LeaseTTL 改名，是本进程存活行的 TTL，由 host 写进 DSN 的 `liveness_ttl` 交给 store。钥匙不再有自己的 TTL，exec 钥匙和工作项都跟着进程存活走。默认从 30s 改回旧系统工作项租约的 45s：崩溃后 PG 上的接管时间是一个 TTL，和旧系统 45s 加 1～2s 退避一样；自停门槛 30s 也和旧系统“续期失败超过租约 2/3”一样。e2e 用短 TTL。

#### 领域服务

`Plan(bin, cfg, sandboxes) (DeploymentPlan, error)` 是唯一一张“哪种形态配哪些提供方”的规则表：

| Form | Engine | Blob | Identity | 唤醒 | Listen | 其他要求 |
|---|---|---|---|---|---|---|
| desktop | sqlite | localfs | local | 进程内 | loopback | 无 |
| selfhost | sqlite 或 pg | localfs 或 s3 | builtin | 引擎自己的；pg 上可选 redis | any | 多进程必须用 pg 加 s3 |
| cloud | pg | s3 | oidc | pgnotify 或 redis | any | 至少登记一个沙箱提供方 |

今天代码里的表（`host/domain/plan.go` 的 `forms`）只有 desktop 和 single：single 允许 sqlite 或 pg、localfs 或 s3、local 或 oidc，唤醒在 pg 上可以是 redis；desktop 全取第一项。

selfhost 的“多进程必须用 pg 加 s3”靠锁来保证，Plan 不检查。

HintTransport、EgressPolicy、SingleProcess、StreamFlush 都从这张表推出来。任何一条不满足，`Plan()` 都返回带类型的错误。

`ParseEngine(dsn) (EngineKind, error)` 只看 scheme：`sqlite://` 或 `file:` 是 sqlite，`postgres://` 或 `postgresql://` 是 pg。

#### 事件

无。排空对外的影响全部通过 `work.Drain` 和就绪状态体现，没有哪个上下文订阅进程状态（D-host-10）。

#### 错误

| 错误 | 含义 |
|---|---|
| `ErrFormNotInBinary` | 这个二进制不支持所选 form，例如 server 收到 desktop |
| `ErrFormEngineMismatch` | cloud 配了 SQLite，或 desktop 配了 PG |
| `ErrUnknownDSNScheme` | 认不出 DSN 的 scheme |
| `ErrAxisProviderNotAllowed` | 某个轴选的提供方，该 form 不允许，例如 cloud 用 localfs |
| `ErrMissingConfig` | 缺了该 form 必需的配置，例如 cloud 缺 OIDC 或 S3 |
| `ErrNoSandboxProvider` | cloud 的 catalog 里一个沙箱提供方都没登记 |
| `ErrInvalidTransition` | Process 的状态变化不合法 |

app 层还有自己的错误：`ErrProviderNotLinked`、`ErrRootKeyRequired`、`ErrInstanceLocked`、`ErrHandedOff`、`ErrNotResponding`。另外会原样往上传 `store.ErrLocked` 和 blob 根目录锁的错误。

### 用例

| 名称 | 类型 | 输入 | 输出 | 端口 |
|---|---|---|---|---|
| Boot | command | `BootInput{Bin; Cfg; Opt; LaunchToken kernel.Secret}` | `*Running{Proc *ProcessHolder; Caps; RT Runtime; DB store.DB}`，或带类型的错误 | ProviderCatalog、Assembler、Runtime、kernel.Clock、store.DB |
| Drain | reaction | SIGTERM、SIGINT 或 desktop 退出 | `StopReason` | Runtime、kernel.Clock、store.DB |
| GetCapabilities | query | 无 | `Capabilities` | 无 |
| CheckReadiness | query | 无 | `Readiness{Ready bool; State string}` | 无 |
| ClaimInstance | command | `args []string` | `Instance`（拿到了），或 `ErrHandedOff`（老进程已确认开新窗口），或 `ErrNotResponding` | InstanceLock、ControlChannel |
| ServeControl | job | 控制通道上的请求 | `OpenWindow{Args}` 事件 | ControlChannel |

- Boot：LaunchToken 只在 desktop 上有值。构造时的依赖是 `NewBoot(cat, asm, clk)`。
- ClaimInstance 和 ServeControl 只在 desktop 用，见下面“desktop 单实例”（M61，D-r2-11）。

**Boot 的步骤**

Boot 一步一步按顺序执行，不会停在“启动了一半”的状态（D-host-app-2）。它打开的所有资源都归它自己管。它的 ctx 由 `ProcessHolder` 派生，进入 BeginDrain 时取消。

1. `NewProcess` 进入 Booting。调用 `plan := domain.Plan(bin, cfg, cat.SandboxIDs())`，再调用 `cat.Check(plan)`。
2. 调用 `db := cat.Store[plan.Engine](ctx, cfg.DSN, asm.Migrations())`。提供方在这一步拿状态目录锁，并在全局迁移锁下做完数据库迁移。
3. 调用 `rt := asm.Assemble(ctx, plan, db, holder.CheckReadiness)`。Assemble 先准备密钥，再构造认证提供方。
4. 调用 `DeriveCapabilities`。
5. 调用 `rt.Start`。desktop 在这一步按固定顺序登记本机。
6. 调用 `holder.MarkServing`。

第 3 步传进去的 readiness 有两处在读：`/readyz`，以及排空时拒绝或排队新消息的兼容路由。所以一进入 Draining（探测延迟还没开始），就已经是 not-ready。

每一步之后都检查状态。如果失败，或者已经进入 Draining，就倒着释放资源（RT.Drain、RT.Close、db.Close），然后以 boot-failed 或 drained 调用 MarkStopped，最后关闭 `Proc.Done`。资源谁打开谁关闭（D-host-app-17）。

**Drain 的步骤**

1. 算出 `deadline = Clock.Now() + DrainGrace`，调用 `holder.BeginDrain(deadline)`，从此 ready=false。如果之前还在 Booting，这一步只改状态，然后等 `Proc.Done` 关闭，返回 Boot 记下的原因。
2. 如果之前在 Serving，先等 `DrainProbeDelay`。这段时间照常服务，让负载均衡有时间发现本进程 not-ready。
3. 用截止时刻为 deadline 的 ctx 调用 `RT.Drain`：在跑的 attempt 到安全点、提交、放手；连接在事务里放手。
4. 调用 `db.Process().Retire`，把本进程的存活行标死，别的实例立刻可以接管还没放手的钥匙。数据库不可达、标不上时只记日志，别的实例按存活行到期接管。
5. 依次调用 `RT.Close` 和 `db.Close`。
6. 看有没有过截止时刻，以 drained 或 deadline 调用 MarkStopped。

顺序是定死的：先放手、后标死（D-r2-9）。反过来做，正在提交的最后一轮会被代号挡住、重来一轮，这正是旧系统 #108 优雅发布要避免的。没放手就 Close（崩溃、或 Boot 中途失败）不标死：别的进程按存活行到期接管，SQLite 下次启动时立刻接管。

重复收到的信号不改变状态。`DrainGrace` 默认 20s，其中开头的 `DrainProbeDelay=5s`。超过宽限期的代价只是读事件流的客户端要重连，以及 attempt 被接管，不会丢已提交的内容（D-host-app-3）。

**desktop 单实例（M61，D-r2-11）**

进程启动的第一件事，在开库、跑迁移、构造任何上下文之前，是 `ClaimInstance(args)`：

1. 尝试拿状态目录里 `instance.lock` 的排他锁，不等待。
2. 拿到了：在状态目录里起控制通道（unix socket `control.sock`；Windows 上是按状态目录命名的 named pipe），返回 Instance，照常走 Boot。Instance 在进程退出时释放锁、删掉 socket。
3. 拿不到：连控制通道，发 `OpenWindow{Args}`（带上本次的启动参数），等确认。
   - 收到确认：返回 `ErrHandedOff`，cmd/desktop 以 0 退出。整个过程不加载任何东西。
   - 连不上、或 `ControlTimeout`（3s）内没有确认：返回 `ErrNotResponding`，cmd/desktop 打印“Mochy 没有响应”，以非 0 退出。绝不抢锁，也不删别人的 socket。

正在跑的进程里，`ServeControl` 接受连接、读一个请求、回确认。`OpenWindow` 交给桌面外壳（`cmd/desktop/windows.go`）：有隐藏的窗口就显示它，没有就开一个新窗口；`--headless` 时只记日志。界面本来就支持开多个窗口。

几条约束：

- `instance.lock` 和 SQLite 自己的状态目录锁是两把锁。前者是 desktop 进程级的，要在开库之前拿；后者是 store 的契约（第 22 条），直接打开 SQLite 的测试和 single 形态也要它。desktop 上两把锁都由同一个进程拿着，SQLite 的那把在拿到 instance.lock 之后才拿，不会自己等自己。
- 状态目录默认放本机磁盘（macOS 的 Application Support 一类），不放同步盘或网络盘：网络盘上的 flock 不可靠。
- 控制通道只接受本机、本用户：socket 文件权限 0600，放在已加锁的状态目录里。请求只有 `OpenWindow` 一种，参数原样转给外壳，后端不解析。
- macOS 上点 Dock 图标只给运行中的应用发“重新激活”，不起第二个进程；只有命令行或 `open -n` 才会走到第 3 步。
- 原来的 InstanceBeacon（地址加 launch token 的文件）和 LocateRunningInstance 删掉：第二个进程不再需要知道老进程的地址和 token，只要能让它开一个窗口。

**CheckReadiness** 在 `ProcessHolder` 的锁里读 Process 的状态，Serving 之后再读 store 的 `Process().Alive()`。`/livez` 和 `/readyz` 分开：`/livez` 永远返回 200，`/readyz` 只在 Serving 且 store 身份活着时返回 200（D-host-app-12、D-mp40-1）。返回体是 `{ready, state, store_alive}`：state 只是进程状态，兼容路由判断排空只看它；store 自停时 state 仍是 serving，ready 为 false，store 重新登记后自动恢复。

就绪的含义（D-mp40-1，取代 07-self-review walk-3 的“Facts.Lag 超阈值报 not-ready”，事实已被 M59 删掉）：

- 迁移已完成：Serving 本身就保证了，Boot 在迁移成功之后才走到 MarkServing。
- 没在排空：Draining 和 Stopped 不是 Serving。
- store 可达、存活行新鲜：用 store 自己的判断。续期每 TTL/3 一次，连续失败满 TTL 的 2/3 或发现本行过期就自停，这时 Alive 为 false。单次续期失败不翻转，免得探针抖动。`/readyz` 不另发查询，所以探针的频率不给数据库加负载，也没有第二个阈值要配。

“负责发布”没有对应的 Go 用例，它就是 Boot 加 Drain（D-host-app-11）。

### 端口

端口是 host/app 声明的接口：“我需要这样一个东西”，具体实现由别处提供。

```go
package app // host/app

// 按形态选择的提供方只出现在这里。cmd 按本二进制允许链接的包填写，运行期间不再改动。
type ProviderCatalog struct {
	Store    map[domain.EngineKind]func(ctx context.Context, dsn string, migs []store.Migrations) (store.DB, error)
	Blob     map[domain.BlobKind]func(cfg domain.RawConfig) (BlobProvider, error)
	Identity map[domain.IdentityKind]func(cfg domain.RawConfig, d identity.BuiltinDeps) (IdentityProvider, error)
	Exec     map[domain.SandboxProviderID]func(cfg domain.RawConfig) (execenv.Provisioner, error)
}

type BlobProvider struct {
	Store   blob.Store
	Handler http.Handler // 只有 localfs 非 nil，即 localfs.Handler，自己校验 HMAC
}

type IdentityProvider struct {
	Provider identity.Provider
	Local    *identity.External // 只有 identity/local 非 nil，即 desktop 的固定 External
}

func (c ProviderCatalog) Check(plan domain.DeploymentPlan) error // 所需的 Store、Blob、Identity 键缺失时返回 ErrProviderNotLinked
func (c ProviderCatalog) SandboxIDs() []domain.SandboxProviderID

type Assembler interface {
	Migrations() []store.Migrations
	Assemble(ctx context.Context, plan domain.DeploymentPlan, db store.DB, ready func() Readiness) (Runtime, error)
}

type Runtime interface {
	Start(ctx context.Context) error
	Drain(ctx context.Context) error
	Close() error
	Handler() http.Handler
	Addr() string
}

// desktop 单实例。TryLock 不等待，锁被占时返回 ErrInstanceLocked。
type InstanceLock interface {
	TryLock() (release func(), err error)
}

// 控制通道：本机 unix socket 或 named pipe，只在状态目录里。
type ControlChannel interface {
	Listen(ctx context.Context, serve func(OpenWindow) error) error
	Ask(ctx context.Context, req OpenWindow) error // 超时或连不上返回 ErrNotResponding
}

type OpenWindow struct{ Args []string }

type InstallIDSource interface {
	InstallID() (string, error)
}

type RootKeyStore interface {
	Load() (kernel.Secret, error) // 不存在时返回 ErrNoRootKey
	Create(k kernel.Secret) error // 已存在时返回 ErrExists，原值不变
}
```

**ProviderCatalog 的约定**

catalog 是一张“每个轴有哪些实现可选”的表，由 cmd 在启动时填好。

- `Boot` 和 `wire.New` 用的是同一份 catalog。
- Store 的值直接写 `store/pg.Open` 或 `store/sqlite.Open`。函数签名对不上时编译不过。
- SQLite 的 Store 和 localfs 的 Blob 都会拿排他文件锁。拿不到就返回带类型的错误，不重试。
- Identity 的构造函数由 wire 在 Assemble 期间调用，传入 `identity.BuiltinDeps`，每个进程只调一次（D-int-70）。local 和 oidc 不用 `d`。
- desktop 的 Identity 构造函数返回的 Local 是 nil 时，Assemble 报 `ErrProviderNotLinked`。
- 以后加 VM，只需要在 Exec 里加一行（D-host-app-10）。

**Assembler 的约定**

Assembler 负责把所有上下文组装成一个能跑的整体。它由 `wire.New(cat, inst, keys)` 构造，只组装生产栈。

- `Migrations` 是一份写死的静态列表，`Isolate` 也用这一份。
- Assemble 不认领工作项（work，数据库里的待办任务）。
- 同样的输入，组装出来的结果是等价的。

组装按下面的顺序进行：

1. 准备密钥。这是 Assemble 唯一碰 I/O 的一步。
   - 根密钥先从 RawConfig 取；SingleProcess 时再去读 RootKeyStore。
   - 用 HKDF-SHA256 从根密钥派生三把子密钥：channel-cred、egress-relay、machine-relay。KeyID 是根密钥的指纹。
   - 然后调用 `model/app.CheckKeyring`，经 `ReportKeyring` 只记日志、不阻断启动（D-r4b-8）。
   - 既没有加密过的数据、也没有根密钥时：只有 SingleProcess 才自己生成根密钥并写进 RootKeyStore；否则返回 `ErrRootKeyRequired`。
2. 组装凭据：`model/app.NewCredentials(credsealed, credenv, credsealed)`。子密钥分别交给 credsealed、egress/data/sealbox 和 machine/data/sealbox。
3. 传入 `BuiltinDeps`，调用 `cat.Identity[plan.Identity](cfg, d)`。
4. 组装 protocol（基于 eino 的模型调用）。
5. 接好 run 的 loop（`run/app/loop`，助手的“调模型、调工具”循环，原来的 agentloop，D-r4-17）：
   - loop 直接调 `model/app.Bind` 和 `tools/app.Assemble`（D-r3-8），wire 只把构造好的服务传进去。
   - 基础的执行函数 Exec 是 `tools/app.Execute`。
   - WorldResolver 负责找到工具要用的执行环境，就是 environment 的 World 解析。toolrt 和 World 上的录制装饰器随 M47 删掉。
6. 登记注入贡献方，今天只有 tools 的待办提醒。
7. 调用 `RegisterKinds(reg, nil)`，登记各类工作项。

**Runtime 的约定**

Runtime 是组装好、可以启动的整体。

desktop 的 Start 顺序固定，每一步都可以重复执行而不出错：

1. 用 `IdentityProvider.Local` 调用 `identity/app.Resolve`，得到 Owner。
2. 调用 `RegisterLocalMachine(owner, installID)`，把本机登记成一台 machine。
3. 经 inproc 传输调用 Connect。先 Hold holder 键，再用带 `Steal()` 的 Acquire 直接抢占，epoch 加一。
4. 开始监听。
5. 启动工作项的认领。M59 之后没有尾随（D-r1-1）。

全部成功才返回。重启时按同样的顺序走，最后得到同一个状态。selfhost 和 cloud 只做第 4、5 步。

Drain 分三段，可以重复调用：

1. 先调 `work.Drain`。
2. 再调各个入口的 Drain 钩子：WS 以 1001 关闭，并在事务里释放 holder 和钥匙；SSE 在 round 边界（一次模型调用加它的工具调用结束处）结束。
3. 最后 `http.Server.Shutdown`，到截止时刻还没完就强制断开。

Close 只在 Drain 之后调用，不关 db。Retire 不在 Runtime 里，由 Boot 的 Drain 在 RT.Drain 之后调（见上）。Addr 在 Start 成功后才能用。

**InstanceLock、ControlChannel、InstallIDSource、RootKeyStore 的约定**

三者都存在已经加锁的状态目录里，同一时刻只有一个写者。写入都是原子的（先写临时文件再 rename），文件权限 0600。

- InstanceLock 和 ControlChannel 只在 desktop 用，见“desktop 单实例”。
- InstallIDSource 只在 desktop 用。第一次调用时生成 installID，之后一直返回同一个值。
- RootKeyStore 只在 SingleProcess 形态用。多进程部署必须从 RawConfig 提供根密钥。

**kernel.Clock**

```go
var _ interface{ Now() time.Time } = (kernel.Clock)(nil)
```

kernel.Clock 只用来算 Drain 的截止时刻。

### 入口

- **host/httpapi**
  - 不需要登录的路由：
    - `GET /capabilities`
    - `GET /readyz`（not-ready 时返回 503）
    - `GET /livez`
    - `/auth/`：挂 identity 的 `Provider.Routes()`，为 nil 时不挂
    - `/blob/`：只在 `BlobProvider.Handler` 非 nil 时挂 localfs.Handler，由它自己校验 HMAC
    - 内嵌的前端静态资源
  - 认证只走 identity/httpmw（D-int-75）：
    - `POST /auth/ticket` 挂 `httpmw.TicketHandler`，外面套 `httpmw.Middleware`。精确路由优先于 `/auth/` 前缀。
    - 其余 REST 一律经 `httpmw.Middleware`。
    - SSE 和 WS 经 `httpmw.StreamMiddleware`。
  - 错误怎么转成状态码：`errors.Is(err, identity.ErrRejected)` 返回 401；`identity.ErrUndetermined` 返回 503，可以重试。
  - host 不设 Guard，不读 cookie。各上下文的 httpapi、sse、ws Handler 按 prefix 挂上去。
  - 前端一直内嵌并由 host 托管，不按形态开关（D-host-app-9）。
- **host/compat**：旧前端的 HTTP 和 SSE 契约，是临时翻译层（D-r4b-2）。
  - 它只翻译形状：旧字段名、旧开关到新值的映射（例如 true→high、false→off），每种只写一处。
  - 它不持有任何上下文规则的副本：思考级别的词表和最近级别、图片 MIME 的规范化和白名单、多段文本的拼接分隔符，都调主人导出的函数；主人没导出的，在主人那里导出。
  - 各上下文的 httpapi 能服务旧前端的契约后，host/compat 整体删除。
- **host/signal**：第一个 SIGTERM 或 SIGINT 触发 Drain，之后再来的信号不改变状态。
- **cmd/server**：
  1. 解析 `--form` 和 env，得到 RawConfig。每项设置按一张表取值（D-mp40-4）：命令行参数，然后 `MOCHY_*` 环境变量，然后旧环境变量名，然后旧配置文件的字段，最后默认值。配置文件就是旧的 `config.yaml`，用 `--deploy-config` 或旧的 `-conf` 指定（也认 `MOCHY_DEPLOY_CONFIG`）；都没给时用旧的默认路径 `configs/config.yaml`，它不存在就用内置目录。文件里的 `env` 段补进程没设的变量。旧加载器忽略的值照旧忽略并打 Warn（未知日志级别回落 info，解析不了的 `LOG_MAX_*`）。旧文件的 `auth`、`storage`、`runner`、`web`、`client_executor`、`machines`、`executions` 段照旧做环境变量覆盖、默认值和校验，旧加载器拒绝的文件照样拒绝（退出 2）；新系统没链接的部分只打 Warn 并关掉，照常启动，和旧系统 Docker 不可达、blob 打不开时一样。
  2. 日志（D-mp40-5）：级别 debug/info/warn/error，格式 text 或 json，写 stderr；配了日志文件时同时写文件，按大小、份数、天数轮转（host/data/logfile，默认 100MB、3 份、28 天；负的份数、天数不限，负的大小取默认）。stdout 只留给启动公告那一行。启动成功后打一行 `server: serving`，列出形态、引擎、blob、身份、沙箱、web 搜索、记忆服务是否运行（`memory`）、是否允许配对其他电脑（`pairing`，与设备在线状态无关）、渠道数、技能目录、前端目录和日志文件；停止时打 `server: stopped: <原因>`。
  2. 在 catalog 里登记 sqlite、pg、localfs、s3、builtin、oidc 和 execenv/docker。
  3. 用 statedir 构造 InstallIDSource 和 RootKeyStore。
  4. 调用 `wire.New(cat, sd, sd)` 和 `NewBoot(cat, …)`，以 `Bin=server` 调用 Boot。
- **cmd/desktop**：
  1. 第一件事是 `ClaimInstance(os.Args)`：交给老进程了就退出 0，老进程没响应就打印并退出非 0，都不加载任何东西（D-r2-11）。拿到 Instance 之后起 ServeControl。
  2. catalog 只登记 sqlite、localfs 和 local。
  3. 先构造 identity/local，拿到 launch token 和 desktop 用的固定 External。catalog 的 Identity 项是一个闭包：不看 cfg 和 d，直接返回事先造好的 `IdentityProvider`。
  4. token 不出进程，也不写进 HTML；放进 `BootInput.LaunchToken`。外壳开窗口前从进程内拿一次性票据放进 `/api/launch` URL，服务端换成 HttpOnly cookie 并重定向到首页（`docs/decisions.md` 1.7、2.4）。
  5. 调用 Boot。Boot 仍可能返回 `store.ErrLocked`（别的程序直接开了这个库），这时照常以 boot-failed 退出。
- **cmd/mochy**：客户端守护进程。它只链接 machine 的 WS 帧协议包，不走 host 的 Boot。

### 数据适配器

**host/data** 实现 InstanceLock、ControlChannel、InstallIDSource 和 RootKeyStore。它只用 os 和 net（flock、原子 rename、0600、unix socket 或 named pipe），不用 store 的原语。

**host/data/logfile** 是 cmd/server 的日志文件：追加写，下一次写入会超过大小时先把文件改名为 `name-<UTC 时间>.ext`（旧 lumberjack 的命名），再开新文件，并删掉超出份数或超过天数的旧文件。文件和目录只给本用户（0600、0700）。只用 os，不引第三方库（D-mp40-5）。

**host/txcompose 要删除**（M59 第 3 步，D-r3-7；实现状态：目前整包改名为 run/commit；还在的是 AdmissionTx、ReleaseTx、RunEndTx、ToolAwaitTx 和 Committer、RoundOpener；ToolAwaitTx 在 R3b 删掉，其余属于 B 组，随 R4 删，见 D-r3-16）。它原来实现的跨上下文事务端口（AdmissionTx、ReleaseTx、RunEndTx、RoundCommitTx、ToolAwaitTx、CancelTx、AttemptEndTx）和 agentloop 的 Committer，都搬回参与方里层号最高的那个用例：它自己开事务，往下调各方收句柄的写入函数。逐文件的去向见 03-context-16-run 的“从 host/txcompose 搬来的用例”。原来写在这里的组合顺序（先 Enqueue 再 Start 或 SetDelivery、绑定工作项的钥匙只由 `work.End` 释放、ToInbox 的 ClaimDelivery 和写 TaskNotice 同一个事务、RunEnd 提交后 `work.End` 之前崩溃时 RunAttempt 读到 Ended 直接返回 Done）不变，跟着用例搬走，原来的测试也原样搬过去。

**host/netguard** 是 web 抓网页时的拨号守卫，只给 web 用：

```go
type Policy struct{ AllowPrivate bool }

func Dialer(p Policy, proxy *url.URL) func(ctx context.Context, network, addr string) (net.Conn, error)
```

- loopback 和 link-local（包括元数据地址）一律拒绝，没有开关。
- 私网地址只在 `AllowPrivate=true` 时放行。wire 用 `cfg.WEB_FETCH_ALLOW_PRIVATE` 构造 Policy。
- egress（发模型请求的那一层）不经过 netguard，仍按 D-net-1 的 BlockPrivateNetworks 执行。

**host/wire** 的子模块：

- **assert.go**：只留 seam 端口（有多种实现可换的接缝）的编译期断言 `var _ Port = (seam.Iface)(nil)`，以及凭据和 BuiltinDeps 的断言。非 seam 端口和适配器都没有了，它们的断言随之删掉（D-r3-8）。
- **adapt 已删除**（D-r3-8）。上层直接调下层导出的用例，不写在使用方端口和提供方用例之间搬字段的适配器。原来藏在适配器里的规则回到主人：配置沿用和默认前台窗口进 run 的准入；“这次用哪个 agent”进 agent/app 的一个函数；后台命令的可见性检查进 execution；`frozenRuns` 随谱系下推删掉（D-r3-9）。唯一一份注入贡献方名单 `[]struct{Name string; C inject.Contributor}` 仍在 wire，它是收集登记。
- **kinds**：只收集各上下文 worker 包导出的工作项登记，按列表顺序交给 work（D-r3-10）。原来的按种类策略表和 `OfflineRetry`、抓取跳转次数、压缩阈值这些常数回到主人（D-r3-12）。
- 检查：wire 里不许有实现某个上下文端口的导出类型（archtest，D-r3-11）。
- **protocol.go**：模型组装。
  - 格式表登记全部格式，openairesponses 自 2026-11-28 起登记（D-int-76 已修订）。
  - 唯一一份 msg/wire Extras 注册表，交给 conversation/data 和 run 的 loop（D-int-63）。
  - wire 不直接 import eino（D-int-64）。
- **execregistry**：一个 `map[string]execenv.Provisioner`，按 `Ref.Provider` 分派到具体执行环境。
  - 内容是 catalog.Exec 造出来的沙箱提供方，加上 machine 提供方，不含 scratch。
  - 同一个 map 同时满足 tools 的 Worlds 端口，也交给 environment 用。

### 包与允许的 import

| 包 | 职责 |
|---|---|
| host/domain | Plan、Process、Capabilities 规则 |
| host/app | 用例、`ProcessHolder`、ProviderCatalog 和端口声明 |
| host/wire | 组合根，实现 Assembler 和 Runtime，导出 `RegisterKinds` |
| host/netguard | 拨号守卫 |
| host/httpapi | HTTP 入口 |
| host/compat | 旧前端契约的临时翻译层（D-r4b-2），各上下文的 httpapi 能服务旧前端之后整体删除 |
| host/frontend | 用 go:embed 内嵌前端产物 |
| host/signal | 信号处理 |
| host/data | 状态目录里的文件 |
| cmd/server、cmd/desktop | 二进制入口 |

`ProcessHolder` 用 mutex 封装 Process，并派生 Boot 的 ctx。

各包允许 import 的范围：

- **host/domain**：stdlib、kernel。
- **host/app**：host/domain、kernel、store、blob、identity（定义包，含 BuiltinDeps）、execenv、net/http。不 import 任何按形态选择的提供方包。
- **host/wire**：所有上下文的 app、data、entry 包；所有定义包与语言包（多个上下文共用的类型包）；各形态都有的提供方；host 的其他子包。不直接 import eino。
- **host/netguard**：context、net、net/url。
- **host/httpapi**：host/app、host/domain、host/frontend、identity、identity/httpmw、kernel、net/http。
- **host/frontend**：embed。
- **host/signal**：host/app、os/signal。
- **host/data**：host/app、kernel、os。
- **cmd/server、cmd/desktop**：host/wire、host/app、host/data，以及本二进制允许链接的按形态提供方包。

desktop 不链接 pg、s3、oidc 和 execenv/docker。CI 对 cmd/desktop 跑 `go list -deps` 来检查。

### 上下文内分层

```mermaid
flowchart TB
    subgraph Entry["入口"]
        CmdServer["cmd/server"]
        CmdDesktop["cmd/desktop"]
        HttpApi["host/httpapi"]
        Signal["host/signal"]
    end
    subgraph Wiring["组合根"]
        Wire["host/wire<br/>kinds protocol execregistry"]
    end
    subgraph App["host/app"]
        UseCases["Boot Drain GetCapabilities<br/>CheckReadiness ClaimInstance ServeControl"]
        Ports["ProviderCatalog Assembler Runtime<br/>InstanceLock ControlChannel InstallIDSource RootKeyStore"]
    end
    subgraph Domain["host/domain"]
        Rules["Plan Process Capabilities"]
    end
    subgraph Data["数据适配器"]
        StateDir["host/data"]
        NetGuard["host/netguard"]
    end
    CmdServer --> Wire
    CmdDesktop --> Wire
    CmdServer --> StateDir
    CmdDesktop --> StateDir
    Wire --> HttpApi
    Wire --> NetGuard
    Wire --> UseCases
    HttpApi --> UseCases
    Signal --> UseCases
    UseCases --> Ports
    UseCases --> Rules
    StateDir -.->|"实现"| Ports
    Wire -.->|"实现 Assembler Runtime"| Ports
```
