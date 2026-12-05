## 接缝 kernel.Clock

Clock 只管两件事：业务时间戳填什么值，业务上的到期时刻什么时候到。租约到期、机制节奏、I/O 超时都不走它。

（“接缝”指可以换实现的边界；每个具体实现叫“提供方”。所有提供方共用同一套“契约套件”测试。）

代码：定义在 `kernel/clock.go`，契约套件在 `kernel/clocktest`。

### 契约

```go
// Clock 是应用时钟：业务时间戳和业务到期时刻都从这里取。
// 租约到期和机制节奏不经过它。只通过构造参数注入。
type Clock interface {
	// Now 返回当前应用时间。同一实例上，按 happens-before 先后发生的两次调用，后一次不早于前一次。
	Now() time.Time
	// NewTimer 在 Now() 推进至少 d 后向 C() 送出一次触发时刻；d<=0 时立即可触发。
	// wall 提供方的 d 按进程清醒时间计算，系统挂起期间不计时。
	// 等待已持久化的 wall 截止时，消费方必须给单次等待设上限，醒来后用 Now() 重新判定。
	NewTimer(d time.Duration) Timer
}

// Timer 是一次性计时器，不支持 Reset；需要重新计时就新建一个。
type Timer interface {
	// C 最多送出一个值，这个值不早于创建时的 Now()+d。
	C() <-chan time.Time
	// 值尚未被接收（包括已到期但没人读）时，Stop 返回 true，之后 C 不会再产出值；
	// 值已被接收或已经停止过时返回 false。可并发调用，也可重复调用。
	Stop() bool
}
```

契约套件的入口如下。参数 `advance` 的作用是让时钟至少往前走 d：

- wall 提供方（真实时钟）：真的 sleep 一段时间。
- logical 提供方（测试用的逻辑时钟）：调用 `AdvanceTo(Now().Add(d))`。

```go
// package clocktest
func Run(t *testing.T, newClock func(t *testing.T) (c kernel.Clock, advance func(d time.Duration)))
```

logical 提供方另外有几个自己的方法。它们不属于契约，由测试直接调用。

```go
// package logicalclock
func New(start time.Time) *Clock
// AdvanceTo 把时间推进到 t，返回前按 deadline 升序、deadline 相同时按创建顺序送出全部已到期的触发；
// 每次触发时 Now() 等于该计时器的 deadline。t<=Now() 时不做任何事。返回时不等待消费方处理完。
func (c *Clock) AdvanceTo(t time.Time)
// NextDeadline 返回最早的待触发 deadline。
func (c *Clock) NextDeadline() (time.Time, bool)
```

接口只有两个方法：Now，和一次性的 NewTimer（D-clock-2）。

- 只有 Now 不够。work（数据库里的待办任务）必须等到 due 时刻才执行，而且测试里这段等待也要能被手动推进。
- Ticker、AfterFunc、Sleep、Reset 都不提供。原因是目前没有业务代码要用它们，机制节奏也不走 Clock。

### 词汇

- **Clock**：应用时钟。业务时间戳和业务到期时刻只从它这里取。它只通过构造参数传进去（D-clock-5）：
  - 不放进 ctx：漏传时会悄悄退回真实墙钟，发现不了。
  - 不用包级变量：那样同一进程里并行跑的测试没法各用各的时钟。
  - 原来还有一条理由：回放栈和生产栈要在同一进程里并存。回放已被 M47 删除。
- **Timer**：一次性计时器。Clock 走到 deadline（到期时刻）后触发一次。wall 提供方的 d 按进程清醒时的单调时间计算。（单调时间只往前走，不受系统改时间影响。）
- **App time（应用时间）**：`Clock.Now()` 返回的值，用于业务时间戳和业务到期。它作为参数写进 DB，或作为参数和 DB 里存的值比较。
- **DB time（数据库时间）**：store 在 SQL 里读取的数据库时钟，只用于 Lease（租约）到期。DB 时钟函数只允许出现在 store 的 lease 实现里。
- **Mechanism rhythm（机制节奏）**：跟 DB 时钟或真实资源配套的周期动作，包括续租、批量刷盘、心跳、keepalive。它们一律用真实时间，不经过 Clock。
- **Logical clock（逻辑时钟）**：只有被显式推进才往前走的提供方。各上下文（独立的业务模块）里跟时间有关的测试都用它。
- **Same-clock rule（同钟规则）**：两个时刻只有来自同一种时钟（App 或 DB）才允许比较。Go 代码和 SQL 两边都由 CI 检查。

Clock 不同时负责数据库时钟（D-clock-1）。

Lease 到期必须在追加事务里，和围栏（写入时附带的租约代号校验）一起原子地检查，所以只能在 SQL 里判定（D-fence-1）。Go 代码拿不到 DBNow，也就不可能把两种时刻混在一起比。

### 每个提供方必须遵守的保证

1. **单调**：同一个实例上，先后发生的两次 Now() 调用，后一次不会比前一次早。（“先后”按 Go 内存模型的 happens-before 关系算。）
   - wall 提供方保留 Go 的单调读数，所以进程内用 Sub/Since 算时长不受 NTP 回拨影响。
   - 因此契约不要求 Now 返回 UTC：`t.UTC()` 会把单调读数去掉。
   - 时区和精度由 store dialect（各数据库的适配层）统一处理（D-clock-9）。
2. **挂起与跳变**：系统挂起或 NTP 跳变之后，Now 的墙钟部分仍然是真实时间。
   - Timer 只按清醒时间计时，所以契约不承诺挂起期间按墙钟准时触发。
   - 这个缺口由使用方补：每次等待设上限，醒来后用 Now() 重新判断（D-clock-10）。
3. **不早触发**：送出的值、以及触发时读到的 Now()，都不早于 deadline。允许晚触发，晚多少不在契约内。
4. **恰好一次**：C 最多送出一个值。Stop 返回 true 之后，C 不会再有值。
   - 两个提供方都按 Go>=1.23 的同步 timer 语义：已到期但没被读走的值，会被 Stop 丢掉（D-clock-13）。
   - 如果两个提供方在这点上表现不同，按 wall 写的、不排空 channel 的代码，换成 logical 后会读到过期的旧值。
5. **并发安全**：Now、NewTimer、Stop 可以在任意 goroutine 里同时调用，-race 下没有数据竞争。没人读 C 时，触发也不会卡住提供方。
6. **没有失败路径**：Clock 不返回 error，也不 panic。
7. **logical 提供方额外保证**：
   - 只有调用 AdvanceTo 时时间才往前走。
   - 同一次推进里，触发按 deadline 升序；deadline 相同时按创建顺序。
   - 每次触发时 Now() 等于该计时器的 deadline。
   - 全部触发都在 AdvanceTo 返回前送出。
8. **跨进程**：契约不保证各进程的 App time 一致。正确性靠 seq、Lease(gen) 和行 version 保证；业务到期能容忍秒级以内的偏差。

### 各部署形态的提供方

| 提供方 | 包 | 部署形态 | 要点 |
|---|---|---|---|
| wall | `kernel/wallclock` | desktop、single、cloud | 包装标准库，保留单调读数 |
| logical | `kernel/logicalclock` | 只用于所有上下文的测试 | 何时推进由测试决定 |

wall 的要点：

- 包装 `time.Now` 和 `time.NewTimer`，返回值保留单调读数。
- go.mod 写 go>=1.23，CI 禁止 go.mod 里出现 `godebug asynctimerchan`。
- 契约用例 `stop_after_due_unreceived` 也对 wall 跑，用来守住同步 timer 语义。

logical 的要点：

- 何时推进由测试自己决定。
- NextDeadline 保留，work 和 identity 的测试还在用。

三种部署形态在这条接缝上没有区别，生产环境一律用 wall。

logical 放在 `kernel` 下（D-clock-4）：各上下文的测试都需要一个能手动推进的时钟，推进策略由各个测试自己管。

```mermaid
flowchart LR
  Host["host（组装入口）"] -->|"通过构造参数注入"| Ctx["各上下文 domain/app"]
  Wall["kernel/wallclock"] -->|"生产环境用"| Host
  Logical["kernel/logicalclock"] -->|"只给测试用"| Tests["各上下文测试"]
  Ctx -->|"App time 作为 SQL 参数"| Store["store 仓储"]
  Store -->|"DB time 只用于 Lease 到期"| DB[("PG 或 SQLite")]
```

### 消费方

凡是会产生业务时间戳或业务到期的上下文，都要注入 Clock（D-clock-6）。各上下文用它做什么：

- **work**（待办任务）：
  - Enqueue 和 Reschedule 的执行时刻 at 用 App time 算。
  - 认领查询把 `Clock.Now()` 当参数传进去，比较 `due_at <= $now`（D-clock-3）。这样 due_at 的写入和比较用的是同一种时钟，换成逻辑时钟后到期照样能触发。
  - 调度循环等到最近的 due 时刻，醒来后重新读 min(due_at)。也被 Hint 和 Resync 提前叫醒（D-r2-8）。单次等待最多 1 分钟：due_at 是持久化的墙钟时刻，而墙钟的计时器只算醒着的时间，机器睡过 due 时不设上限就会晚整个睡眠时长（D-monitor-1）。
  - 没有续租。进程存活行的续期是 store 的机制节奏，用真实时间，判断用 DB 时钟，不用 Clock（D-r2-3）。
- **inbox**：问题的离开截止、30s 在场租约是否过期、结算时刻。
- **run**：委派任务的前台等待截止、自动转后台的截止，以及 run 的开始和结束时间戳。
- **execution**：流块时间戳、结束时间、结束后 1 分钟清理的到期时刻。批量刷盘的节奏用真实时间，放在 data 层。
- **conversation**：节点和 BranchMeta 的提交时间戳。
- **usage**：Begin/Finish 时间戳，以及按时间窗聚合时的窗口边界。
- **memory**：整合冷却和退避的到期时刻。
- **activity**：已读回执和快照的时间戳。
- **capture**：判断是否在同意时段内、给段文件打时间戳时用的捕获时刻。
- **run 的 loop**：每轮思考时长（旧 main #163 的 `_reasoning_ms`）。`Options.Clock` 传入，不传时用 wallclock。

目前只有 work 会等待已经存进数据库的截止时刻。其他上下文的到期都通过 work 间接触发。所以“每次等待设上限，醒来重读”这条义务，实际只落在 work 身上。

lint 规则按层划分（D-clock-6）。上下文内部分 domain（纯业务规则）、app（用例）、data（存储实现）三层：

- domain 和 app 层：禁止 `time.Now/Since/Until/After/AfterFunc/NewTimer/NewTicker/Tick/Sleep` 和 `context.WithDeadline`。
- data 层：只放开按真实时长计时的函数（`NewTimer/NewTicker/Sleep`），`time.Now` 照样禁止。
- wallclock 和 store：整体豁免。

漏禁 Sleep、Tick，或者用 App time 去构造 WithDeadline，都会让逻辑时钟下的测试出现很难定位的差异。机制节奏只出现在 data 层，所以按层豁免就够了，不用新加包。

### 契约测试用例

除标明“仅 logical”的以外，都由 `clocktest.Run` 对两个提供方各跑一遍。

Now 的单调性：

- `now_monotonic_sequential`：连续调 1000 次 Now()，每次都不早于上一次。
- `now_monotonic_concurrent`：多个 goroutine 同时调 Now()，每个 goroutine 自己拿到的序列不倒退，-race 下无竞争。

计时器触发：

- `timer_not_early`：NewTimer(d) 后 advance(d)。收到的值不早于创建时的 Now()+d，收到时的 Now() 也不早于 deadline。
- `timer_not_before_advance`：advance(d/2) 后 C 里还没有值。logical 精确断言，wall 用较宽的 d 断言。
- `timer_zero_or_negative`：d<=0 的计时器不用 advance 就能收到值。
- `timer_fires_once`：触发并读走之后再 advance 几次，C 上不会出现第二个值。

Stop：

- `stop_before_fire`：Stop() 返回 true，之后 advance 超过 d，C 收不到值。
- `stop_after_due_unreceived`：advance 越过 d 但不读，Stop() 返回 true，之后 C 为空。
- `stop_after_received`：读走触发值后 Stop() 返回 false，重复调 Stop 也安全。

顺序与并发：

- `timers_deadline_order`：用乱序的 d 建多个计时器，一次 advance 越过全部 deadline，触发值按 deadline 非降序排列。
- `concurrent_timer_ops`：多个 goroutine 同时 NewTimer、Stop、Now，-race 下无竞争、无死锁，被 Stop 的计时器不触发。

只针对逻辑时钟和存储：

- `logical_now_at_fire`（仅 logical）：AdvanceTo 越过多个 deadline 时，每次触发时读到的 Now() 等于该计时器的 deadline。t<=Now() 时 AdvanceTo 什么也不做。
- `repo_due_under_logical`（属于 store 仓储测试矩阵，两种数据库引擎都跑）：在逻辑时钟下写入 due_at。AdvanceTo 越过它之前，这一项不能被认领；越过之后可以认领。SQL 里写了 `now()`，光靠 Go lint 发现不了，这个用例专门兜住这一点（D-clock-12）。

### 不在契约内的内容

- **DB 时钟和 Lease 到期**：只在 store lease 实现的 SQL 里算。
  - 业务表的 DDL 不带时间默认值。
  - CI 扫描仓储 SQL：`now()`、`CURRENT_TIMESTAMP`、`datetime('now')` 只允许出现在 store 的 lease 实现里（D-clock-12）。
- **机制节奏**：续租、批量刷盘、holder 心跳、SSE keepalive 都用真实时间（D-clock-11）。
  - 续租由 store 的 `Lease.Keep(ctx)` 负责，租约丢了就取消 ctx，work 只要响应 `ErrLeaseLost` 即可。
  - 其余节奏写在 data 层。
  - 如果续租走逻辑时钟，推进逻辑时钟时会出现假接管（不该发生的接管），刷盘计时器也会混进 NextDeadline。
- **I/O 超时**：只用 `context.WithTimeout` 加真实时长（D-clock-7）。如果超时走逻辑时钟，时钟不推进时，真实资源会被一直占着。
- **因果和排序**：一律用 seq、(gen, offset) 和 Lease(gen)，不用时间戳。
- **跨进程时间一致**：契约不提供，部署时要求开 NTP。
- **时区和存储精度**：由 store dialect 统一处理，PG 用 timestamptz，SQLite 用整数微秒。
- **Ticker、AfterFunc、Reset、Sleep**：目前没有业务代码需要（YAGNI，用不到就不做）。
- **ID 生成里的时间成分和随机性，以及给用户看的时间格式化**：都不在契约内。
