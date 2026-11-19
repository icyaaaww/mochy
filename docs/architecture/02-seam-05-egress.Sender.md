## 接缝 egress.Sender

所有模型 HTTP 请求都只从 `egress.Sender` 这一个口子发出去。接缝的意思是：一个可以换不同实现的边界，每种实现都要通过同一套测试。

请求可能从三个地方发出：服务端进程（server）、用户浏览器标签页（browser）、配对上来的用户电脑（machine）。三处的实现方式不同，但对 model 的承诺相同：

- 一次 Send 最多向上游发一次请求；
- 失败时如实说明请求是否可能已经送到上游；
- 凭据不落盘。

各个类型放在哪里：

- 接口定义在 `egress` 定义包里。这个包在 D-dep-1 的白名单内。
- 值类型只在 `egress/domain` 定义一次：Target、Request、Auth、Attempt、Readiness、Error、Kind、Location、Reason。这个包只 import 标准库（stdlib）和 kernel。
- `egress` 定义包用类型别名把这些值类型重新导出（D-int-37）。
- RoundTripper、RequestTemplate、AuthSlot、PlaceholderKey、Observation 直接定义在 `egress` 定义包里（D-int-62）。
- 契约套件在 `egress/egresstest`。契约套件就是这条接缝的所有实现都必须通过的那套测试。

本节是 Sender 和上面这些签名的唯一出处（D-int-1）。egress 上下文、model 端口、capture 都只引用这里的类型，不另写一份变体。

### 契约（接口与类型）

下面是完整的接口和类型签名。

```go
package egress

// Sender 从 Target.Location 发出一个已构建的模型 HTTP 请求。
// 一次 Send 至多产生一次上游尝试，内部不重试，也不跟随重定向。可以并发使用。
// model 的端口直接使用 egress.Sender，或逐字取它的方法子集。
type Sender interface {
	// Ready 只读已提交的持久状态。同一提交状态下，任何进程得到的结果都相同。
	// 结果只供参考，Send 会再判一次。不使用 Target.Caller。
	Ready(ctx context.Context, t Target) Readiness
	// Send 拿到响应头后返回。非 2xx 作为 Response 返回，不算 error。
	// 失败时返回 *Error。只有能证明请求未到达上游时，才设 MaybeSent=false。
	// 调用方必须遍历完 Body、break 或取消 ctx，三种方式都会释放上游连接。
	Send(ctx context.Context, t Target, r Request) (*Response, error)
}

type Target struct {
	Location Location
	Owner    kernel.Owner
	Machine  kernel.MachineID
	Caller   *kernel.LeaseRef
}

type Request struct {
	ID      kernel.RequestID
	Method  string
	URL     string
	Header  http.Header // 不含凭据
	Body    []byte
	Auth    Auth
	Attempt Attempt
}

// Auth 是唯一的明文凭据载体。零值表示无凭据。Header 中已有同名头时报 Blocked。
type Auth struct {
	Header string
	Prefix string
	Value  kernel.Secret
}

// Attempt 不发往上游，不含凭据。RunExec 取 AttemptSpec.Exec（D-int-58）。
type Attempt struct {
	Run, Parent, Root kernel.RunID
	RunExec           kernel.ExecID
	CatalogModelID    string
	ChannelID         string
	Format            string
}

type Response struct {
	Status int
	Header http.Header
	Body   iter.Seq2[[]byte, error] // 只能消费一次
}

type Readiness struct {
	OK     bool
	Reason Reason
	Detail string
}

// Error 实现 error 和 Unwrap。
type Error struct {
	Kind      Kind // NotReady | Blocked | Unreachable | Redirected | Interrupted | Canceled
	MaybeSent bool
	Reason    Reason // NoExecutor | MachineOffline | MachineRevoked | RelayUnsupported | ForbiddenHeader | PrivateNetwork | CallerLost
	Err       error
}

// NotSent 判断 err 能否证明请求未到达上游，即 errors.As 取出 *Error 且 MaybeSent=false。
// 它是传输错误能否安全重发的唯一依据。
func NotSent(err error) bool

// ByLocation 按 Target.Location 分派到各位置的提供方，由 host 组装。
// Location 未注册时返回 NotReady，不做静默回退。
func ByLocation(m map[Location]Sender) Sender

// RoundTripper 把 Sender 包装成注入 eino-ext 客户端 HTTPClient.Transport 的 http.RoundTripper。
// 一个返回值就是一次绑定，只允许一次 RoundTrip。
func RoundTripper(s Sender, t Target, tpl RequestTemplate, obs *Observation) http.RoundTripper

type RequestTemplate struct {
	ID      kernel.RequestID
	Attempt Attempt
	Auth    Auth
	Slot    AuthSlot
	Header  http.Header // 位置特有的头，不含凭据
}

// AuthSlot 是占位值所在的位置。Query 非空时占位值在该查询参数里。
type AuthSlot struct {
	Header string
	Prefix string
	Query  string
}

const PlaceholderKey = "..." // 常量占位 key，交给 eino-ext 配置，不是凭据

type Observation struct {
	Sent       bool
	Status     int
	RetryAfter string
	ErrBody    []byte // 最多 64KB
	Err        error
}
```

### 词汇

- **Location**：请求从哪里发出，取值 `server | browser | machine`。由渠道配置决定。渠道是调某个模型的一条线路（某个服务商、某个 key）。
- **Target**：Location 加上作用域。
  - Owner 用来算浏览器执行器租约。
  - Machine 只在 machine 位置用。
  - Caller 是请求方的存活令牌。
- **Caller**：可选的 `*kernel.LeaseRef`，即请求方 attempt 当前持有的租约。
  - 租约是数据库里的一行“这件事归我管，到某时刻为止”，要定期续。attempt 是一次运行（run）的一次执行。
  - run attempt 的租约是 `Lease(WriterKey(branch), gen)`。gen 是租约每换一次主人就加一的数字。
  - 中继 holder（实际替请求方转发请求的那一端）发现这份租约不再被持有时，会中止上游请求。
  - Caller 只用来判断请求方还活着没有，不做写入围栏（不拿它来拒绝过时的写入）。
- **Request**：已经构建好的 HTTP 请求。Header 里不含任何凭据，可以原样存下来。
- **RequestID**：一次尝试的 id。由调用方保证唯一，里面含 Caller 的 gen。usage.Begin、capture 和中继调用行都用这同一个 id。
- **Auth**：唯一装明文凭据的地方，只在 egress 里定义（D-int-13）。
  - 提供方在发出前的最后一步，把 `Header: Prefix+Value` 写进请求头。
  - 头名和前缀与 RequestTemplate.Slot 一致，由 model 组装。
- **AuthSlot / PlaceholderKey**：eino-ext 客户端只拿到一个常量占位 key，不是真 key。
  - 占位 key 放在 AuthSlot 指定的头或查询参数里。
  - RoundTripper 在 Send 之前删掉占位值。真 key 只经 Auth 出网。
- **RequestTemplate**：一次绑定用的模板。RoundTripper 用它把 SDK 发来的 `*http.Request` 组装成 Request。
- **Observation**：RoundTripper 写给 model 的传输观察结果，交给 `model/domain.ClassifyHTTP` 分类。
- **Attempt**：只在本端用、不发往上游的元数据。
  - 谱系字段（Run、Parent、Root）让 capture 按 run 归档。
  - RunExec 是录制和回放时的 lane 身份。
  - 渠道、目录、格式 ID 让回放能还原渠道行和目录行。
  - 不属于某次 run 的调用（如 Probe），谱系字段为零值。
- **Readiness**：OK 加上带类型的 Reason。只根据已提交的持久状态判定。
- **Error**：唯一的失败类型，由 Kind 和 MaybeSent 组成。
  - MaybeSent=false 表示能证明请求没有到达上游。
  - 证明不了的，一律为 true。
- **Caps**：提供方在 egresstest 里声明自己有哪些能力。
  - 包括 PreciseFailure、RawRedirect、Relay、ForbiddenHeaders、PrivateBlock。
  - Caps 只决定跑哪些测试用例，不进 Sender 接口。
- **relay**：durable-infra 提供的 holder 路由原语，browser 和 machine 共用这一份实现。它包括：
  - holder 行与 epoch；
  - 调用行；
  - 流式 body 块；
  - 取消；
  - Caller 存活校验；
  - 按 RequestID 去重。
- **Executor lease**：浏览器标签页持有的发送租约。由 egress/browser 建在 relay 的 holder 行之上。

下图是一次请求走过的路径：model 发出，经 RoundTripper 和 capture，再按位置分派到三个提供方。

```mermaid
flowchart LR
  M["model einochat"] --> RT["RoundTripper<br/>占位校验 + 组装 Request"]
  RT --> C["capture 装饰器"]
  C --> BL["ByLocation"]
  BL --> D["egress/direct"]
  BL --> B["egress/browser"]
  BL --> MA["egress/machine"]
  B --> R["relay 原语"]
  MA --> R
```

### 每个提供方必须守住的保证

提供方指这条接缝的某一个具体实现。每个提供方都要守住下面这些保证。

1. **至多一次**：一次 Send 最多向上游发一次请求，失败了也不在内部重试。
   - 中继类提供方按 RequestID 去重：先用 CAS 把调用行从 pending 改成 `dispatched(epoch)`，再转发。
   - holder 看到调用行已经是 dispatched，就不再重发，直接报 Interrupted，MaybeSent=true。
2. **MaybeSent 可信**：MaybeSent=false 必须意味着上游确实没收到请求。
   - 有 PreciseFailure 能力的提供方，要在字节离开本端之前就报 NotReady、Blocked 或 Unreachable。
   - 判断不准的提供方，一律报 Interrupted，MaybeSent=true。
3. **请求忠实**：不能偷偷改写或丢掉 Header。以下两种情况返回 Blocked、Reason=ForbiddenHeader、MaybeSent=false：
   - 所在位置发不了某个头，比如浏览器禁止设置的头；
   - Header 里已经有一个和 Auth.Header 同名的头。
4. **凭据隔离**：Auth.Value 只在发出前的最后一步写进请求，不能明文存下来，也不能写进日志。
   - 中继调用行只存加密后的 Value，读出来就删。
   - Header、URL 和 Attempt 可以原样存。
   - capture 不记录 Auth 的任何字段：头名、Prefix、Value 都不记。
5. **Body 按顺序、不拼接**：body 块按上游的顺序交付，不丢不重。
   - holder 换代或连接断开时报 Interrupted。已经收到的字节是原响应的开头一段。
   - 两条连接的字节绝不接在一起。
6. **取消能传下去**：ctx 被取消或消费方 break 后，提供方要在有界时间内断开上游连接，Body 以 `ctx.Err()` 结束。跨进程时，通过调用行加 Hint 通知 holder。
7. **请求方没了就中止**：请求方已经不在了、还在跑的请求叫孤儿请求，要中止。
   - 中继 holder 每次存一批 body 时，在同一个事务里检查 Caller 是否仍被持有。
   - 租约被别人接管（Acquire 让 gen 加一）或过期时，中止上游，调用行标为 Interrupted，Reason=CallerLost。
   - Caller 为 nil 时，Send 先拿一份私有钥匙 `"egress:req:"+RequestID`（先 Hold 再 Acquire），读 Body 期间不续租，结束后释放（D-r2-1）。
   - 判断存活只有这一种机制，在 SQL 里按数据库时钟算。
8. **machine 断线就中止**：电脑上的守护进程断线时，立刻中止所有正在中继的请求。重新连上后，不续传旧请求。
9. **Ready 在各进程一致**：Ready 只看已提交的持久状态，和本进程手里有没有连接无关。Send 必须再判一次。
10. **并发互不影响**：任何 goroutine、任何进程都可以同时调 Sender。每次 Send 各自独立，不保证同一个 Target 的请求按顺序执行。
11. **不跟随重定向**：遇到 3xx，二选一：
    - 作为 Response 原样返回（RawRedirect）；
    - 报 `*Error{Kind: Redirected, MaybeSent: true}`。

    两种情况下，重定向指向的那台主机都收不到请求和 Auth。
12. **非 2xx 当数据处理**：状态码和 body 原样交给调用方。由 `model/domain.ClassifyHTTP` 读 Observation 来分类。
13. **Attempt 不出本端**：Attempt 的任何字段都不能发往上游。
14. **RoundTripper 的附加保证**：
    - tpl.Slot 处不是 PlaceholderKey 时，返回 Blocked、MaybeSent=false，不调 Send。
    - 占位值在 Send 之前删掉，capture 和上游都看不到它。
    - 同一个绑定第二次 RoundTrip 时返回错误，不调 Send。
    - 3xx 原样交给 SDK。
    - 非 2xx 时，把 body 前 64KB 复制一份写进 Observation.ErrBody，交给 SDK 的 body 仍然完整。

### 各部署形态的提供方

部署形态有三种：desktop（桌面客户端里跑）、single（单台服务器）、cloud（多实例云端）。

| 提供方 | 包 | 形态 | Caps |
|---|---|---|---|
| direct | `egress/direct` | desktop / single / cloud | PreciseFailure、RawRedirect，开启私网阻断时加 PrivateBlock |
| browser | `egress/browser` | desktop / single / cloud | Relay、ForbiddenHeaders |
| machine | `egress/machine` | desktop / single / cloud | Relay、PreciseFailure、RawRedirect |
| capture 装饰器 | `capture` | 三种形态 | 透传被包装者的 |

各提供方的要点：

**direct**：从当前进程直接拨号。

- `BlockPrivateNetworks` 只在 cloud 开启。开启后，解析出 IP 再在拨号时拒绝私网、loopback 和元数据地址，这样也能防 DNS rebinding。
- 请求方和连接在同一个进程里，进程退出时连接也跟着断。所以 direct 不用 Caller，也不做持久去重。

**browser**：经持有 Executor lease 的浏览器标签页，通过 WS 发出。

- 跨进程路由、Caller 校验和去重都交给 relay。本包只管租约和 WS 帧的适配。
- 浏览器禁止设置的头，在转发前就报 Blocked。
- 3xx 报 Redirected。
- fetch 抛 TypeError 时报 Interrupted，MaybeSent=true。

**machine**：经 `machine.HttpRelay` 从配对电脑发出，内部用的是同一个 relay 原语。

- desktop 形态用进程内传输。
- 契约套件直接跑真实的 `cmd/mochy` 中继代码，不用假 daemon。

**replay**：整体替换 ByLocation，绝不访问网络，不用 Caller。

- 匹配键是（请求指纹，同一个指纹第几次出现）。
- 指纹取 Method、URL、规范化后的 Body 和 Header。RequestID、Auth、Attempt 不参与匹配。
- Ready 返回值、Send 的错误、Body 在哪里结束，都按录制原样返回。
- 匹配不上时报差异。

**capture 装饰器**：包在 ByLocation 的结果外面，录制时不阻塞请求。

- 录下的内容：Request 的 Method、URL、Header、Body；Attempt；响应；Ready 返回值；Send 的 `*Error`（Kind、MaybeSent、Reason）；Body 在第几块、以什么错误结束。
- 不记录 Auth 的任何字段。
- 零值时直接透传。
- capture 不是一个位置。`capture(direct)` 必须通过完整的 egresstest。

部署形态之间的差别只在 host 怎么组装。host 是把各个模块组装到一起的那一层。

- cloud 给 direct 开启私网阻断；
- desktop 给 machine 用进程内传输；
- 回放栈把 ByLocation 换成 replay。

Sender 接口本身不随形态变。

### 消费方

**model**：einochat 候选的每次 Generate/Stream，以及 Probe，都按渠道配置的执行位置发出。端口类型直接用 `egress.Sender`。

- Caller：attempt 调用时填它持有的 LeaseRef；Probe 填 nil。
- einochat 用 RequestTemplate 构造 eino-ext 客户端的 Transport。
- Auth 由 `model.CredentialSource` 解析出的 `kernel.Secret` 组装。
- Attempt 填 RunExec（取 CallSpec.RunExec）、CatalogModelID、ChannelID 和 Format。
- 和位置有关的头（如 `anthropic-dangerous-direct-browser-access`），由 einochat 按 Location 放进 RequestTemplate.Header。
- 故障切换由 `model/domain.Switchable` 判定（D-int-41、D-int-62）：
  - 传输错误能不能安全重发，只看 `egress.NotSent(err)`；
  - 已经收到响应的失败，由 `ClassifyHTTP` 读 Observation 分类，再按 FailoverPolicy 决定。

**capture**：作为装饰器包住 Sender，所以它既是消费方，也是提供方。

**host**：组装 ByLocation 和 capture 装饰器。

### 契约测试用例（egresstest）

括号里写的是用例需要的 Caps。没写的，对所有提供方都跑。“上游计数”指假上游实际收到的请求数。

| 用例 | 断言 |
|---|---|
| StreamsInOrder | 假上游分块写入，Body 收到的字节和发出的逐字节相同、顺序相同 |
| NonSuccessIsResponse | 上游回 429 或 500：返回 Response，Status 和 body 原样，error 为 nil |
| NoInternalRetry | 上游读完请求后断开：上游计数恰为 1，报 Interrupted、MaybeSent=true |
| MaybeSentSound | 注入各种失败：凡是 NotSent(err) 为 true 的，上游计数都为 0 |
| NotReadyNotSent | 没有执行器、电脑离线或已吊销：返回 NotReady 和对应 Reason，MaybeSent=false，上游计数为 0 |
| UnreachableNotSent（PreciseFailure） | 拨号被拒：返回 Unreachable，MaybeSent=false |
| AuthApplied | 上游看到的 Auth.Header 恰为 Prefix+Value；Auth 为零值时上游收不到任何凭据头 |
| AuthConflictBlocked | Header 里已有和 Auth.Header 同名的头：返回 Blocked、ForbiddenHeader、MaybeSent=false，上游计数为 0 |
| CancelMidBody | 读到一半取消 ctx：上游 2 秒内看到断开，Body 以 ctx.Err() 结束 |
| BreakReleases | 消费方 break：上游在有界时间内看到断开，没有 goroutine 泄漏 |
| ConcurrentIndependent | 并行发 50 个请求：每个的 body 都对，没有串流 |
| ReadyConsistentAcrossProcesses | 两个提供方实例共用同一个隔离 store：Ready 结果相同；holder 失效后两边同时变成不可用 |
| NoRedirectFollow | 上游回 302 指向另一台主机：那台主机收不到请求和 Auth；RawRedirect 提供方原样返回 302，其他提供方报 Redirected、MaybeSent=true |
| ForbiddenHeaderRejected（ForbiddenHeaders） | Request 带 Cookie 或 Host：返回 Blocked、ForbiddenHeader、MaybeSent=false，上游计数为 0 |
| DuplicateDeliveryOnce（Relay） | 同一个调用行投递两次：上游只收到一次请求 |
| HolderSwitchAfterDispatchNoResend（Relay） | 调用行已是 dispatched 后 holder 换代：新 holder 不重发，报 Interrupted、MaybeSent=true，上游计数为 1 |
| HolderSwitchNoSplice（Relay） | 流进行中 epoch 变了：报 Interrupted，收到的字节是原响应的开头一段 |
| CallerTakenOverAborts（Relay） | 流进行中 Caller 的键过期，被另一持有者 Acquire（gen 加一）：holder 在有界时间内中止上游，调用行变为 Interrupted，Reason=CallerLost |
| CallerExpiredAborts（Relay） | 请求方进程的存活行过期（模拟进程死亡，Caller 非 nil 和为 nil 两种都测）：holder 看到请求方不活着后中止上游 |
| DaemonDisconnectAborts（machine） | 用真实 mochy 中继代码加进程内传输：WS 断开后上游看到断开，重连后不续传旧请求 |
| SecretNotPersisted | Send 完成后扫描 store、中继行、录制和日志钩子：找不到 Auth.Value 的明文 |
| CaptureNeverRecordsAuth | `capture(direct)` 发一个带 Auth 的请求：录制里不出现 Auth 的头名、Prefix 或 Value |
| AttemptNotSentUpstream | 上游收到的请求里不含任何 Attempt 字段 |
| BlockPrivateNetworks（PrivateBlock） | 127.0.0.1、10.0.0.0/8、169.254.169.254，以及解析到私网的域名：都返回 Blocked、MaybeSent=false，且没建立任何连接 |
| CaptureTransparent | `capture(direct)` 跑完整套件并全部通过；录下的 Ready、错误、结束点和 Attempt 与实际一致 |

RoundTripper 的附加保证也要在 egresstest 里各有一个用例：占位校验、占位不外泄、一次绑定只发一次请求、3xx 原样返回、错误体镜像。它们不依赖 Caps，用 `RoundTripper(direct, ...)` 跑就行。

### 不在契约内

下面这些不归 Sender 管：

- 渠道选择、候选排序、故障切换和重试策略：归 model。
- 线格式编码（eino-ext，经 `model/data/einochat`）、AuthSlot 的具体取值、按 Location 生成的头、响应和错误分类（`model/domain.ClassifyHTTP`）。
- 用量记录：usage.Begin/Finish 由 model 调用，MaybeSent 只是它的输入。
- 密钥解密和密钥从哪来：归 `model.CredentialSource`。
- 总超时和首字节超时（调用方通过 ctx 控制），以及限流和连接池参数。
- relay 原语的内部实现、浏览器执行器钥匙的获取与放手、电脑配对：分别归 relay、egress/browser 和 machine。
- 录制格式：归 capture。回放比对和复制渠道行随 M47 删除。
- 写入围栏：Caller 只用来判断存活，Sender 不会因为 Caller 失效就拒绝发送。孤儿 attempt 的输出，在 CommitRound 时被 fence 拒收（D-fence-1）。fence 是写数据时附上的“我是第几代租约持有者”，代号过时就写不进去。

### 待对齐

seam 数据里有两处说法不一致，定稿前要统一：

- 存活校验的接口名：保证 7 写的是 `store.Leases.Check`，D-egress-22 写的是新增 `Leases.Held(tx, ref) bool`。本文按 D-egress-22 处理，store seam 需要同步加上 `Held`。
- 私有租约的键：保证 7 写的是 `"egress:req:"+RequestID`，D-egress-14 写的是 `"egress:"+RequestID`。本文取 `"egress:req:"`，因为前缀更具体，不容易和其他 egress 键冲突。
