## 接缝 identity：验证请求是谁发的

这条接缝只做一件事：看一个 HTTP 请求带的凭据，确认它来自哪个“外部身份”。接缝指的是一处可以换实现的边界，这里换的是登录认证方式。

它不管两件事：这个人对应哪个 Owner（Owner 就是一份用户数据的归属范围），以及他是不是管理员。这两件事由 identity 上下文的 app 层来做，而且只实现一次。上下文指按业务领域划分的一块代码，identity 上下文管身份。

包怎么分：

- 定义包 `identity`：认证相关的接口签名只在这里定义。builtin 需要的依赖端口也定义在这里：`SessionVerifier`、`LoginService` 和 `BuiltinDeps`。端口指 builtin 声明出来、由别人提供实现的依赖。
- 三个提供方，互为兄弟包：`identity/local`、`identity/builtin`、`identity/oidc`。提供方就是这条接缝的一种具体实现。
- 认证中间件：放在入口包 `identity/httpmw`。
- 契约测试（所有提供方都要通过的同一套测试）：放在 `identity/identitytest`。

没有 `identity/data/loopback` 这个包，host 里也没有 `LocalGuard`。desktop 形态需要的防护全部放在 `identity/local` 里。

一个请求的认证过程：中间件把请求交给提供方验证。验证通过得到外部身份，app 层把它换成“调用者”，放进 ctx，其他上下文从 ctx 里读。验证失败分两种：确定不是任何人，返回 401；暂时判断不了，返回 503。两种的响应体都是旧系统的 JSON：`{"error":"unauthorized","message":…}`，503 是 `{"error":"unavailable",…}` 加 Retry-After（D-mp42-8）。

```mermaid
flowchart LR
  Req["HTTP 请求<br/>凭据在 Authorization 请求头"] --> MW["认证中间件 identity/httpmw<br/>Middleware 或 StreamMiddleware"]
  MW --> P["提供方验证<br/>Provider.Authenticate"]
  P -->|"得到外部身份 External"| Svc["identity app 层<br/>Service.Resolve"]
  Svc -->|"换成调用者 kernel.Principal"| Ctx["放进 ctx<br/>kernel.WithPrincipal(ctx)"]
  Ctx --> Other["其他上下文从 ctx 读<br/>kernel.PrincipalFrom"]
  P -.->|"确定拒绝 ErrRejected，返回 401"| MW
  P -.->|"暂时判断不了 ErrUndetermined，返回 503"| MW
```

### 契约

要点先说清楚：

- 提供方验证完给出的只是一个外部身份 `External`。它只说明“认证通过”，不决定 Owner，也不决定是否管理员。
- 失败只有两类：确定拒绝（`ErrRejected`），和暂时判断不了（`ErrUndetermined`）。提供方返回的任何错误，用 `errors.Is` 都必须能匹配到其中一类。
- 认证只有一个签名 `Authenticate`。它只从请求头读凭据，不读 URL 里的 query 参数；cookie 只读两种：local 的 BrowserGrant 写的启动 cookie，oidc 登录写的 `id_token` cookie（保证 6 的例外）。它可以被并发调用，常走的这条路径上不写任何状态。
- `Provider` 代表一种部署形态用的认证方式。它报告自己的 `ID()`，并给出挂在 `/auth/` 下的登录路由。
- builtin 在登出或改密码时，会在同一个事务里发出一个 Hint（一种跨进程的提醒消息），主题是 `RevokedHint`，内容是被吊销的 SessionID。
- builtin 依赖两样东西：校验会话 token 的 `SessionVerifier`，和处理登录的 `LoginService`。两者都由 identity/app 的用例提供。oidc 依赖存登录 state 的 `LoginStates`，由 identity/data 提供。三者合起来就是 `BuiltinDeps`，local 什么都不用。
- 两个可选接口，只有 oidc 实现：`Renewer`（ID token 被拒时，中间件用它拿 refresh token 续期，写新 cookie，再把带新 cookie 的请求交给 handler）和 `AccountRoutes`（提供方自己服务的已登录路由：旧前端的 `/auth/userinfo` 和头像代理，host 挂在 `/api/` 下、认证中间件之后）。

```go
package identity

// External 是提供方验证过的外部身份。提供方只负责认证，不决定 Owner 和 Admin。
type External struct {
	Issuer, Subject, SessionID string
	Profile                    ProfileClaims
	Expires                    time.Time
}

// 失败只分两类。提供方返回的任何错误都必须能用 errors.Is 匹配到其中之一。
var ErrRejected, ErrUndetermined = errors.New("identity: rejected"), errors.New("identity: undetermined")

// Authenticator 是唯一的认证签名。它只从请求头读取凭据，不读 cookie 和 query。
// 可以并发调用，热路径上不写状态。
type Authenticator interface {
	Authenticate(ctx context.Context, r *http.Request) (External, error)
}

// Provider 是一个部署形态采用的认证方式。
type Provider interface {
	Authenticator
	ID() string           // "local"|"builtin"|"oidc"，由 host 写入 /capabilities
	Routes() http.Handler // 挂在 /auth/ 下；没有交互式登录时返回 nil
}

// RevokedHint 是 builtin 在登出或改密码的同一事务里发出的 Hint 主题，内容是 SessionID。
const RevokedHint = "identity.session-revoked"

// SessionVerifier 是 builtin 校验会话 token 的依赖端口，由 identity/app 的 VerifyBuiltinSession 用例满足。
type SessionVerifier interface {
	VerifyBuiltinSession(ctx context.Context, token string) (External, error) // 错误只匹配 ErrRejected 或 ErrUndetermined
}

// LoginService 是 builtin 登录路由的依赖端口，由 identity/app 的 Login 用例满足。
type LoginService interface {
	Login(ctx context.Context, username, password string) (token string, expiresAt time.Time, err error) // ErrNotInitialized、ErrWrongPassword、ErrHasherBusy
	Logout(ctx context.Context, token string) error                                                       // 幂等
}

// LoginStates 存交互式登录的一次性 state（只存哈希，Take 原子删除），回调可以落到任何进程。
type LoginStates interface {
	Put(ctx context.Context, state string, st LoginState, now time.Time) error
	Take(ctx context.Context, state string, now time.Time) (LoginState, error) // 不存在或过期是 ErrRejected
}

// BuiltinDeps 是 host 在存储打开后交给提供方的依赖。
// ProviderCatalog.Identity 的签名是 func(cfg RawConfig, d identity.BuiltinDeps)；builtin 用 Sessions 和 Login，oidc 用 LoginStates，local 忽略 d。
type BuiltinDeps struct {
	Sessions    SessionVerifier
	Login       LoginService
	LoginStates LoginStates
}

// Renewer 可选：Authenticate 拒绝后中间件调它，换新凭据、写新 cookie，返回验过的 External 和带新 cookie 的请求副本。
type Renewer interface {
	Renew(w http.ResponseWriter, r *http.Request) (External, *http.Request, error)
}

// AccountRoutes 可选：提供方自己服务的已登录路由，host 挂在 /api/ 下、Middleware 之后。
type AccountRoutes interface {
	AccountRoutes() (patterns []string, h http.Handler)
}
```

下面几个签名不属于接缝本身。但要用这条接缝，只能通过它们，所以一并列出。

- `Resolve`：把外部身份换成调用者。同一个 (Issuer, Subject) 第一次出现时建账，之后再来得到同一个 Owner，重复调用不会建出第二个。它还会对照管理员名单。资料的哈希变了、而且新资料不为空时，用 version CAS（带版本号的比较后写入）更新资料快照。
- `IssueTicket`：给 `POST /auth/ticket` 用。把调用者、SessionID 和过期时间存成一张只能用一次的短票，返回票的原始值。
- 头像存在 owner 名下一个受保护的前缀里，这个前缀由 main 授权给 identity。

```go
// identity 上下文 app 层
// Resolve 按 (Issuer, Subject) 幂等建账得到 Owner，并套用 Allowlist；资料哈希变化且资料非空时，用 version CAS 更新快照。
func (s *Service) Resolve(ctx context.Context, ext External) (kernel.Principal, error)

// IssueTicket 给 POST /auth/ticket 用，把 Principal、SessionID 和 Expires 存成单次使用的短票，返回原始票值。
func (s *Service) IssueTicket(ctx context.Context, p kernel.Principal, ext External) (string, error)

// 头像存在 owner 作用域的受保护前缀下，由 main 授予 identity。
const AvatarPrefix = ".profile/"
```

认证中间件只有两个，host 只能挂这两个：

- `Middleware`：给普通 REST 请求用，只接受请求头里的凭据。
- `StreamMiddleware`：给 SSE 和 WS 长连接用。凭据可以在请求头里，也可以是 URL 上的 `?ticket=`。用票时，先从存储里原子地删掉这张票，再还原出身份。连接建立后，到了连接存活上限（Conn deadline），或者收到匹配本会话的 `RevokedHint`，它就取消 ctx。

```go
package httpmw

// Middleware 只给 REST 用，只接受请求头凭据。
// StreamMiddleware 给 SSE/WS 用，接受请求头凭据或 ?ticket=（原子删除后还原身份）。
// 它还会在 Conn deadline 到达或收到匹配的 RevokedHint 时取消 ctx。
// 这两个是 host 唯一可挂的认证中间件。
func Middleware(p identity.Provider, s *identity.Service) func(http.Handler) http.Handler
func StreamMiddleware(p identity.Provider, s *identity.Service) func(http.Handler) http.Handler
```

每个提供方都要跑同一套契约测试 `Run`。测试夹具 `Fixture` 负责准备材料：合法请求、各种非法请求、模拟后端连不上、登录往返、登出、密钥轮换。某个提供方用不上的用例，由 Fixture 声明跳过。

```go
package identitytest

// Run 是每个提供方都要跑的共享契约套件。Fixture 提供合法请求、各类非法请求、后端不可达注入、
// 登录往返、登出和密钥轮换辅助；不适用的用例由 Fixture 声明跳过。
func Run(t *testing.T, f Fixture)
```

### 词汇

先看身份本身：

- **External**：提供方验证过的外部身份，由 (Issuer, Subject, SessionID, Profile, Expires) 组成。它不带数据范围，也不带权限判断。
- **Issuer**：主体所在的命名空间。两个单用户提供方共用 `"single"`。OIDC 用 IdP 的 issuer URL。（IdP 是外部登录服务。）
- **Subject**：在一个 Issuer 里稳定的主体 id，永远不会分给别人。
- **SessionID**：提供方内部会话的编号，外面看不出含义。吊销会话时，用它找到要关的长连接。只有 builtin 会填，oidc 和 local 留空。
- **ProfileClaims**：仅供参考的资料，包括显示名、邮箱、头像 URL。可以为空。空值不会覆盖已有的资料快照。

两种失败：

- **Rejected（拒绝）**：凭据缺失、无效、过期或已吊销。能确定这个请求不属于任何人。返回 401。
- **Undetermined（判断不了）**：暂时没法判断。比如 IdP、JWKS（IdP 公布的签名公钥列表）或数据库连不上，或者刷新 JWKS 被限速了。返回 503 和 Retry-After，客户端继续用缓存的身份。

凭据怎么带：

- **Bearer**：`Authorization` 请求头。builtin 和 local 只用这一种方式带凭据（local 另有启动 cookie）；builtin 的会话 token 放在登录响应的正文里返回，不通过 Set-Cookie。oidc 也认 Bearer ID token，浏览器则用登录写的 `id_token` cookie。
- **Launch token（启动令牌）**：desktop 每次启动时在内存里生成的随机值，不写盘。桌面壳把它交给 webview，webview 每次请求都放在请求头里发。运维设置了 MOCHY_LAUNCH_TOKEN 时，同一部署的每个进程都用这个给定值，重启后不失效，轮换由运维负责（D-id-38）。
- **Ticket（票）**：一个已经通过认证的 REST 请求换来的一次性短票，有效期约 30 秒。存储里只存它的哈希。只在 SSE/WS 建连握手时用。
- **Conn deadline（连接存活上限）**：长连接最多能活到 `min(Expires, 握手时刻 + 15 分钟)`。到点服务端主动关闭，客户端重新取票再连。

身份换成什么：

- **kernel.Principal（调用者）**：由 (Owner, Subject, DisplayName, Admin) 组成，由 identity 服务换算出来。其他上下文只看得到它。
- **Owner**：数据隔离的范围，由 (Issuer, Subject) 唯一对应。对应关系一旦建立，就不再改变。
- **Allowlist（管理员名单）**：运维配置的管理员 (Issuer, Subject) 列表。
- **BuiltinDeps**：builtin 提供方需要的全部依赖。host 在存储打开之后，用 identity/app 的用例把它填好。

### 所有提供方都必须遵守的保证

1. **只有一条认证路径。** 认证规则只在这条接缝里定义。identity 上下文、host、各个入口都不许另写 Guard、Verifier、LocalGuard，也不许另走 cookie。所有请求都经 `identity/httpmw` 的 `Middleware` 或 `StreamMiddleware` 认证。
2. **出错就关门。** 没归类的内部错误、从 panic 恢复、ctx 超时，这些情况都不许返回 External。拿不准就一律报 Undetermined。
3. **拒绝和判断不了要分清。** 举例：OIDC 碰到一个不认识的 kid（签名密钥编号），就去刷新公钥列表。刷新被限速或失败，报 Undetermined。只有刷新成功了还是找不到这个 kid，才报 Rejected。
4. **结果确定。** 同一个还有效的凭据，不管在哪个进程上验、验多少次，得到的 (Issuer, Subject) 都一样。Subject 永远不会分给别人，也不会因为资料改了而变。
5. **不依赖某个特定进程。** 凭据要么不靠任何存下来的状态就能验证（oidc），要么状态存在存储里（builtin 的会话、Ticket）。desktop 只有一个进程，所以 local 的启动令牌放在内存里，也符合这一条。一个部署跑多个进程时，运维用 MOCHY_LAUNCH_TOKEN 给每个进程同一个令牌，任何进程都能验证（D-id-38）。
6. **不认浏览器自动带上的凭据。** 提供方只认请求头里明确带的凭据。cookie 一律不看，任何提供方的响应都不带 Set-Cookie。这样 CSRF（跨站伪造请求）和跨站劫持 WS 就没有东西可利用。
   - 例外（M40）：identity/local 可以实现一个可选接口 BrowserGrant。在 host 自己托管前端时，它把启动令牌写进一个 HttpOnly、SameSite=Strict 的 cookie。
   - 写 cookie 的前提：请求来自 loopback（本机回环地址），并且 Host 在允许列表里。
   - cookie 只在两种情况下被接受：请求没带 Origin，或者 Origin 和请求自己的 scheme+Host 相同。如果请求带了 Sec-Fetch-Site，它必须是 same-origin。
   - 例外（D-mp42-2）：identity/oidc 照旧系统，登录路由写 `id_token`、`access_token`、`refresh_token` 三个 cookie（HttpOnly、SameSite=Lax、Path=/、30 天），Authenticate 只读其中的 `id_token`，也认 Bearer ID token。CSRF 和旧系统一样靠 SameSite=Lax。契约套件里由 Fixture 的 `SessionCookies`、`CredentialCookie` 声明，no_set_cookie 改为检查只写了声明的 cookie、属性如上。
   - 其他提供方仍然遵守本条。
7. **可以并发，常走的路径不写。** `Authenticate` 不加锁也能并发调用。写入只有两处：`Resolve` 第一次见到某个主体或资料变了时写；兑换 Ticket 时原子删除。这些写入要么重复执行结果一样，要么只发生一次。
8. **吊销多快生效。** builtin 登出后，任何进程上的下一个请求都会被拒。用着这个会话的长连接收到 RevokedHint 后立刻关闭。万一 Hint 丢了，长连接最晚在 Conn deadline 关闭。oidc 的 access token 有效期不超过 15 分钟。
9. **不泄露凭据。** 错误信息、日志和 External 里都不出现原始 token、密码、启动令牌或 Ticket。Ticket 会出现在 URL 里，但它只能用一次、30 秒过期、兑换后马上作废。
10. **时间可以从外部注入。** 判断是否过期，用注入进来的 `kernel.Clock`（wall，墙上时钟）。Ticket 和会话行的到期时间，也按传进来的时间算。

### 各部署形态用哪个提供方

三种部署形态：desktop 是桌面客户端里跑，single 是单台服务器自托管，cloud 是多实例云端。

| 提供方 | 包 | 形态 | 凭据 | 登录路由 Routes |
|---|---|---|---|---|
| local | `identity/local` | desktop | 来源是 loopback，校验 Host，带启动令牌 | nil |
| builtin | `identity/builtin` | single | 会话行（存哈希），用 bearer 带 | `/auth/login`、setup、logout |
| oidc | `identity/oidc` | cloud；single 可选（旧 `auth.enabled`） | ID token：`id_token` cookie 或 bearer | `/auth/login`、callback、logout；已登录路由 `/auth/userinfo`、头像 |

main 按 `--form` 选提供方，single 再看部署文件的 `auth.enabled`：开着就是 oidc（D-mp42-7）。`form=cloud` 时如果配的不是 oidc，启动直接报错。原因是单用户提供方会把所有人都对应到同一个 Owner。

```mermaid
flowchart TB
  F1["--form=desktop"] --> L["identity/local<br/>身份 single/owner"]
  F2["--form=single"] --> B["identity/builtin<br/>身份 single/owner"]
  F2 -.->|可选| O["identity/oidc<br/>Issuer 是 issuer URL"]
  F3["--form=cloud"] --> O
```

**local（desktop）。** desktop 的防护全在这一个包里，三条都要满足：

- 请求来源必须是 loopback。
- Host 必须是 `localhost` 或 `127.0.0.1`。
- 请求头必须带本次启动的启动令牌，比较时用常量时间比较（比较耗时不随内容变化）。

不另外校验 Origin 或 Sec-Fetch-Site。因为随便哪个网页都拿不到启动令牌，光这一条就挡住了跨站请求和 DNS rebinding（恶意域名改解析到本机地址）。WS 握手走 Ticket。local 给出的身份是 `single/owner`。host 不保存启动令牌，只负责把它从 local 提供方转交给桌面壳。

**builtin（单机自托管）。** 单用户、用密码登录。host 在存储打开后用 `builtin.New(cfg, d identity.BuiltinDeps)` 构造它。

- `POST /auth/login` 在响应正文里返回一个会话 token，外面看不出含义，不设 cookie。前端把 token 放进 `Authorization` 请求头。
- 存储里只存 token 的 SHA-256 和过期时间。
- 第一次设置密码有两种办法：用 env 设置；或在 setup 页提交一次性的 setup token。setup token 写在状态目录下一个权限为 0600 的文件里，也会打印到启动日志。
- 这里不给 loopback 开绿灯。因为用 Docker 端口映射时，宿主机本地发出的访问，到了容器里就不是 loopback 来源了。
- 密码用 argon2id 做哈希，登录失败有限速。
- 登出或改密码时，在同一个事务里删掉会话行，并发出 RevokedHint。

builtin 和 local 共用 `single/owner`。从免登录切换到 builtin 时，Owner 不变，原来的数据照样能看到。

**oidc（多实例云端）。** 照旧系统，服务端跑登录，凭据是 ID token，本地验签名、iss、aud（= ClientID）和 exp（D-mp42-2 到 D-mp42-5）。

- 登录：授权码加 PKCE S256，state 和 verifier 各 32 字节随机数；state 经 `LoginStates` 存库 10 分钟、只能用一次。回调的返回码照旧：state 无效 400，缺 code 400，兑换失败 500，没有 id_token 500，验不过 401（IdP 不可达 503）。
- 不是 JWT 的 token、HS 或 none 签名的 token 报 Rejected。
- discovery 和 JWKS 有缓存，启动不访问 IdP。碰到不认识的 kid 去刷新，至少隔 10 秒，按保证 3 来分类。
- ID token 过期而带着 `refresh_token` cookie 时由 `Renewer` 续期；同一个 refresh token 在一个进程里只换一次，成功结果 30 秒内交给晚到的请求。跨进程不合并（D-mp42-3 的已知缺口）。
- 显示名依次取 name、preferred_username、email，都没有就留空，由 identity app 回退为 Subject。Authenticate 不调 userinfo；旧前端的 `/auth/userinfo` 每次按需调（D-mp42-5）。

### 谁在用这条接缝

- **identity 上下文的 app 层。** 只有 `Service.Resolve` 直接调用这条接缝。Ticket 和头像也在这一层处理。这一层没有自己的 Credential、Outcome 或 Guard 类型。
- **host。** host 只 import `identity/httpmw`。REST 挂 `Middleware`，SSE/WS 挂 `StreamMiddleware`，另外挂 `POST /auth/ticket`。它用 `ProviderCatalog.Identity(cfg, identity.BuiltinDeps)` 构造提供方，把 `Provider.Routes()` 挂在 `/auth/` 和 `/api/auth/`（公开），把 `AccountRoutes` 挂在 `/api/` 下的 Middleware 之后，并在 `/capabilities` 里报告 `ID()`。
- **经 `StreamMiddleware` 认证的长连接入口。** 有 `execution.Follow` 和 activity 的 SSE、egress 浏览器执行器的 WS、environment 终端的 WS。它们只要在 ctx 被取消时退出就行，不用知道吊销是怎么做的。
- **其他所有上下文。** 只通过 `kernel.PrincipalFrom(ctx)` 读调用者，不 import 任何提供方。

### 契约测试

`identitytest.Run` 对每个提供方都跑下面这些用例。某个提供方用不上的用例，由 Fixture 声明跳过。

所有提供方都跑：

- **valid_round_trip**：登录或签发凭据后，Authenticate 成功。重复调 10 次，得到的 (Issuer, Subject) 都一样。
- **missing_credential_rejected**：不带凭据的请求，返回 `ErrRejected`。
- **ambient_credential_ignored**：只在 cookie 或 query 里带凭据的请求，返回 `ErrRejected`。
- **no_set_cookie**：`Routes()` 的所有响应都没有 Set-Cookie，包括 builtin 登录成功的响应。builtin 的 token 只出现在响应正文里。
- **tampered_or_expired_rejected**：三种情况都返回 `ErrRejected`：签名被篡改、audience 不对、把 Clock 往后拨过了过期时间。
- **error_classification_closed**：所有失败用 `errors.Is` 都能匹配到两个哨兵错误之一。
- **ctx_cancel_prompt**：ctx 取消后 100ms 内返回，而且结果不会是成功。
- **concurrent_safe**：在 `-race` 下开 100 个 goroutine，混着发合法和非法请求，结果和一个个串行执行一样。
- **no_secret_leak**：失败时，错误文本和日志里找不到原始 token、密码或启动令牌。

只有 builtin 和 oidc 跑：

- **backend_unavailable_undetermined**：JWKS 或存储出故障时，返回 `ErrUndetermined`，绝不返回 External。
- **cross_instance**：实例 A 签发的凭据，在实例 B 上一样有效。oidc：两个提供方实例共用一个 IdP 和 state 存储。
- **logout_revokes**：在 A 上登出后，B 上的下一个请求返回 `ErrRejected`。oidc 改成验证 token 过期：登出只清 cookie，不吊销 IdP 的 token，和旧系统一样。

只有 oidc 跑：

- **unknown_kid_rotation**：刷新被限速或失败时，返回 `ErrUndetermined`。刷新后拿到的新 kid，验证成功。刷新后还是不认识的 kid，返回 `ErrRejected`。

oidc 能填的钩子都填了：Other、Expire、Break、Stall、Logout（过期）、Rotation、RouteRequests（含一次完整登录）、SessionCookies 和 CredentialCookie、Logs。本地假 IdP 是 `identity/oidc/oidctest`。

只有 local 跑：

- **local_only**：来源不是 loopback、Host 不合法、启动令牌缺失或不对，都返回 `ErrRejected`。令牌每次启动生成时，重启后旧的启动令牌失效；给定 MOCHY_LAUNCH_TOKEN 时令牌在重启后照样有效，这一项不跑，改为验证另一个令牌被拒（D-id-38）。

builtin 还有一个专属测试：

- **setup_requires_token**：不带 setup token 或 token 不对时，setup 被拒。设置成功后，这个 token 作废。

app 层 Service 的测试，PG 和 SQLite 两种存储上都要跑：

- **ticket_single_use_cross_instance**：A 签发的票，能在 B 上兑换一次。第二次兑换、过期后兑换，都返回 401。存储出故障时返回 503。
- **long_lived_closed_on_revoke**：builtin 登出后，另一个实例上同一会话的 SSE/WS，ctx 被取消。Hint 被丢掉时，ctx 最晚在 Conn deadline 被取消。
- **resolve_converge**：两个实例同时第一次 Resolve 同一个主体，最后对应到同一个 Owner。命中管理员名单时 Admin=true。`single/owner` 永远是 Admin。空 Profile 不覆盖已有的快照。
- **avatar_prefix_protected**：头像只能通过 Profile API 写到 `.profile/` 下。用户云空间 API 对这个前缀只能读。

### 不在契约里的事

- **登录页长什么样、怎么交互。** 各提供方的 `Routes` 自己定，但必须遵守 no_set_cookie。
- **Owner 对应、管理员判断、资料快照、头像、Ticket 和长连接截止。** 这些归 identity 上下文的 app 层，只实现一次，不随认证方式变。
- **数据授权。** 各上下文按 Owner 过滤数据，以及管理员之外的授权规则，都不归这条接缝管。
- **客户端守护进程（machine）的认证。** 它用配对密钥认证，Owner 来自配对记录。
- **IdP 的用户管理。** 账号、密码、头像存储都在 IdP；oidc 只代理头像的上传、删除和读取。
- **管理员名单的热更新。** 改了之后，重连时生效，最晚一个 Conn deadline。
- **多租户、组织层级、功能开关的取值，以及在不同提供方之间迁移账号。** 唯一的例外是 local 和 builtin 共用 `single/owner`。
