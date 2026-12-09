## 上下文 identity

> M59 第 3 步（arch-round2 3.2，11-06 定，代码由 r3-handle 落地，r3-move 只落了一部分，未落的见 D-r3-16）对本节的统一改写，正文里旧写法以这里为准：本上下文的 `Atomic` 删掉，独立命令在用例里持有 `store.DB` 直接 `InTx`；data 层导出 `Bind(tx)` 和 `ReadBind(snapshot)`，经 `store/query` 跑 SQL，app 只持有和往下传不透明句柄（D-r3-2、D-r3-3）；追加不带围栏参数，围栏在开事务时用 `Fenced` 声明（D-r3-4）；对下层的读写直接 import 下层的 app 和 domain，用下层的类型，原来“由使用方声明、host 适配”的端口和翻译删掉，只留真有多个实现的和登记点（D-r3-1、D-r3-8）；worker 包导出完整的工作项登记，host 只收集（D-r3-10）；调参常数放在本上下文的 domain（D-r3-12）。

identity 管“身份”，回答四个问题：

- 调用者是谁；
- 属于哪个 Owner 作用域（数据归哪个用户）；
- 是不是管理员；
- 资料和头像是什么。

认证方式随部署形态替换：

- desktop（桌面客户端）用 `local`；
- 单机自托管用 `builtin`；
- 多实例云用 `oidc`。

别的上下文只看到 `kernel.Principal`（“当前调用者”的身份摘要），也只 import `identity` 定义包。HTTP 中间件属于入口层。`identity/app` 不 import `net/http`。

本上下文自己存三类状态：

- 账户的身份快照；
- builtin 形态下唯一用户的凭据，以及它的登录会话；
- 长连接用的一次性票（ticket）。

以下不归这里管：

- 管理员名单（allowlist）由运维配置，作为构造参数传进来，不存库。
- 各上下文自己按 Owner 过滤自己的数据。
- 功能开关的值也不归这里。

### 领域（identity/domain）

domain 只 import 标准库和 `kernel`。`identity` 定义包带了 `net/http`，属于能力包，domain 不 import 它。

#### 聚合

聚合是一组必须一起保持一致的数据，整体读、整体写。下面每个聚合先列“不变式”（任何时候都必须成立的规则），再列命令。

**Account**（账户：每个认证主体对应一个）

不变式：

- 一个 `SubjectRef(issuer, subject)`（“哪个认证来源里的哪个用户”）只对应一个 Account。`OwnerID` 在注册时分配，之后不变。
- 资料由谁维护（`ProfileAuthority`）在注册时由认证来源的类型 `IssuerKind` 决定，之后不变：
  - `oidc` 对应 `IdP`（外部身份提供商维护）；
  - `local` 和 `builtin` 对应 `Local`（用户自己维护）。
- 由 `IdP` 维护时，资料只能经 `Sync` 从 claims（IdP 在令牌里给出的用户信息）更新。
- 由 `Local` 维护时，资料只能由用户自己改，`Sync` 什么也不做。
- 存下来的 `DisplayName` 一定是规范化过的：去掉首尾空白、非空、不超过 64 个 rune（字符）。
  - 外部 claims 不合规时，回退或截断，不报错。
  - 用户输入不合规时，直接拒绝。
- `AvatarRef` 为 `FileKey` 时，这个键必须在本 Owner 作用域下，并且以 `AvatarPrefix`（`.profile/`）开头。
- 是否管理员（admin）不存进 Account，每次 `Resolve` 时按 `AdminRule` 现算。

命令：

- `Register(ref, owner, claims) (Account, AccountRegistered, error)`：注册新账户。
  - 只校验 ref：Issuer 或 Subject 为空时返回 `ErrInvalidSubjectRef`。
  - 显示名取 `NormalizeDisplayName` 的结果。
  - `PictureURL` 非空时 AvatarRef 为 `IdPURL`，否则为 `None`。
  - 按 IssuerKind 设定 Authority，version 置为 1。
- `Sync(claims) (ProfileChanged, bool)`：用 IdP 的信息更新资料。
  - 只在 Authority 为 `IdP` 时生效。
  - 只合并带了值的字段，缺的字段保留原值，超长就截断。
  - 结果没有变化时返回 false，不产生事件。
  - 不返回错误。
- `SetDisplayName(name) (ProfileChanged, error)`：用户改显示名。
  - Authority 不是 `Local` 时返回 `ErrProfileManagedByIdP`。
  - 去掉首尾空白后为空或超过 64 个 rune，返回 `ErrInvalidDisplayName`，不截断。
- `SetAvatar(key) / ClearAvatar() (ProfileChanged, error)`：用户设置或清除头像。
  - 只在 Authority 为 `Local` 时可用。
  - `SetAvatar` 校验 Owner 和前缀，不满足时返回 `ErrAvatarNotOwned`。

Account 没有状态机，只有 version CAS（写入时比对版本号，版本变了就写不进去）。

**BuiltinCredential**（builtin 唯一用户的凭据，单例，只在 builtin 形态存在）

不变式：

- 每个部署最多一份凭据，用单例键存储。
- 处于 `Active`（已启用）状态时，必须有 Subject 和 PasswordHash。
- 改密码时，在同一个 Tx（数据库事务）里让全部 BuiltinSession 失效：删掉会话行，并发出 RevokedHint（“这个会话已被撤销”的通知）。不使用 Gen 计数（世代计数器）。

命令：

- `Initialize(subject, hash) (CredentialInitialized, error)`：首次设定凭据。只能从 `Uninitialized`（未设定）进入，否则返回 `ErrAlreadyInitialized`。
- `ChangePassword(oldOK bool, newHash) (CredentialRotated, error)`：改密码。
  - 要求处于 `Active`，否则返回 `ErrNotInitialized`。
  - `oldOK`（旧密码是否正确）为 false 时返回 `ErrWrongPassword`。
- `Issue(id SessionID, now, ttl) (BuiltinSession, error)`：签发登录会话。
  - 要求处于 `Active`。
  - 签发的会话绑定 Subject，`ExpiresAt = now + ttl`。
  - 随机 id 和 token 由 app 生成。

**BuiltinSession**（builtin 的登录会话）

不变式：

- 会话行只存 token 的 sha256，不存 token 本身。
- `SessionID` 是一个不含秘密的独立 id，用作 `External.SessionID` 和 RevokedHint 的 payload。
- `ExpiresAt` 在签发时就定死，不续期。
- 会话有效要同时满足三条：行还在；Subject 等于凭据的 Subject；按传入的 now 还没过期。

命令：`Revoke() SessionRevoked`（撤销会话）。app 在同一个 Tx 里删掉会话行，并以 SessionID 发出 `identity.RevokedHint`。

**Ticket**（一次性票，给 SSE 和 WS 长连接用）

不变式：

- 只能用一次。兑换就是 data 层的一次原子删除，删成功的那一方才算兑换成功。
- `ExpiresAt = min(now + 30s, 源凭据的 Expires)`。所以票不会比签发它的凭据活得更久。
- 行内存 Principal、SessionID、ExpiresAt 和票值的哈希。原始票值只返回给调用方一次。

命令：

- `IssueTicket(p, session, sourceExpires, now) Ticket`：签发票。
- `Redeem(now) (Principal, SessionID, sourceExpires, error)`：兑换票。已过期时返回 `ErrTicketExpired`。

```mermaid
stateDiagram-v2
  state "BuiltinCredential" as C {
    Uninitialized --> Active: Initialize
    Active --> Active: "ChangePassword（同 Tx 撤销全部会话）"
  }
  state "BuiltinSession" as S {
    SActive: Active
    SActive --> [*]: "Revoke 或过期（删行）"
  }
  state "Ticket" as T {
    Issued --> [*]: "Redeem（原子删除）"
    Issued --> Expired: "超过 ExpiresAt"
  }
```

本上下文没有日志（log），也没有视图（view）。原领域模型里的 ProfileDirectory 视图已删除：跨 Owner 读资料会破坏 Owner 隔离。唯一的例外是管理员的全站用量汇总要给每行标上 subject 和显示名，由 app 的 `Directory` 用例提供，调用者必须是管理员（D-mp42-6）。

#### 值对象

值对象是只看取值、没有独立身份的小类型。

| 值对象 | 含义 |
|---|---|
| `SubjectRef{Issuer IssuerID, Subject string}` | 认证主体的全局身份，两个字段都不能为空 |
| `LocalSubject` | 固定值 `{local, "local"}`，desktop 唯一的主体 |
| `IssuerKind` | `local`、`builtin` 或 `oidc`，由 IssuerID 推出 |
| `ProfileAuthority` | `IdP` 或 `Local`：资料由谁维护 |
| `ProfileClaims{DisplayName, PictureURL}` | domain 自己的资料快照 |
| `DisplayName` | 规范化后的显示名：非空，不超过 64 个 rune |
| `AvatarPrefix` | 常量 `".profile/"` |
| `FileKey` | files 中按 Owner 作用域划分的对象键 |
| `AvatarRef` | `None`、`IdPURL(string)` 或 `FileKey` |
| `AvatarPolicy` | 只允许 png、jpeg、webp，不超过 2 MiB |
| `AdminRule` | `Allowlist(set of SubjectRef)` 或 `SoleUser` |
| `PasswordHash` | 不透明的哈希串，带算法标识 |
| `PasswordPolicy` | 至少 12 个字符 |
| `SessionID` | 不含秘密的会话 id |

补充说明：

- `SubjectRef`：`IssuerID` 取值为 `local`、`builtin` 或 `oidc:<issuer URL>`。
- `LocalSubject`：显示名取操作系统的用户名。
- `IssuerKind`：决定 Authority 和默认的 AdminRule。
- `ProfileClaims`：由 app 从 `identity.ProfileClaims` 转换而来。去掉首尾空白后为空，表示“没给”；没给不等于清空。
- `AvatarPrefix`：头像前缀规则只在这里定义。
- `AdminRule`：local 和 builtin 用 `SoleUser`，唯一的用户就是管理员。
- `SessionID`：builtin 的来自会话行，oidc 的取自 `sid` claim，Ticket 也会带上它。

#### 事件

| 事件 | 什么时候发 |
|---|---|
| `AccountRegistered` | 首次 Resolve 创建 Account 时 |
| `ProfileChanged` | 显示名或头像真的变了时 |
| `CredentialInitialized` | builtin 凭据首次设定时 |
| `CredentialRotated` | builtin 改密码时 |
| `SessionRevoked` | 登出或改密码导致会话失效时 |

各事件的内容和去向：

- `AccountRegistered`：payload 为 OwnerID、SubjectRef、IssuerKind。目前没有消费方，不落成事实（不写进供别的上下文读的事实记录）。
- `ProfileChanged`：Save 时在同一个 Tx 里发出通用的 `account-pref-changed` Hint（进程间的轻量通知）。activity 转发这个 Hint，不需要依赖 identity。
- `CredentialInitialized`：不落成事实。
- `CredentialRotated`：app 据此在同一个 Tx 里撤销全部会话。
- `SessionRevoked`：在同一个 Tx 里作为 `identity.RevokedHint(SessionID)` 发布，用来关掉对应的长连接。

#### 领域服务

领域服务是不属于某一个聚合的纯规则函数。

| 函数 | 做什么 |
|---|---|
| `NormalizeDisplayName(raw, ref) DisplayName` | 去掉首尾空白；为空时回退为 `ref.Subject`；超长就截断；不报错 |
| `ResolvePrincipal(acc, rule) kernel.Principal` | 合成 subject、owner、显示名和 admin |
| `IsAdmin(rule, ref) bool` | `SoleUser` 总是 true；`Allowlist` 按 SubjectRef 精确匹配，不按 email 匹配 |
| `ValidateSession(s, cred, now) error` | 凭据不是 `Active` 时返回 `ErrNotInitialized`；Subject 不一致或已过期时返回 `ErrSessionExpired` |
| `CheckPassword(p, policy) error` | 只检查长度，不满足时返回 `ErrWeakPassword` |
| `CheckAvatar(contentType, size, policy) error` | 不满足时返回 `ErrAvatarRejected` |

`RequireAdmin` 和 `ErrNotAdmin` 只定义在 `identity` 定义包里，domain 不重复定义。

#### 领域错误

| 错误 | 什么时候出现 |
|---|---|
| `ErrInvalidSubjectRef` | Register 收到空的 Issuer 或 Subject |
| `ErrAlreadyInitialized` / `ErrNotInitialized` | builtin 凭据状态不对 |
| `ErrWeakPassword` / `ErrWrongPassword` | 密码不满足策略，或密码不对 |
| `ErrSessionExpired` | 会话过期，或 Subject 与凭据不符 |
| `ErrTicketExpired` | 兑换时票已过期 |
| `ErrProfileManagedByIdP` | 资料由 IdP 维护时，用户去改资料 |
| `ErrInvalidDisplayName` | 只由 SetDisplayName 产生，外部 claims 不会触发 |
| `ErrAvatarNotOwned` / `ErrAvatarRejected` | 头像键越界，或头像类型、大小不合规 |
| `ErrSubjectConflict` | 并发注册同一个 SubjectRef；app 重读一次即可收敛 |

对外的失败只分两类：

- `identity.ErrRejected`：凭据无效，返回 401。
- `identity.ErrUndetermined`：无法判断，比如 store（存储）不可达，返回 503 加 Retry-After。

domain 错误由 app 映射到这两类。domain 不知道 HTTP 状态码。

### 用例（identity/app）

认证的热路径（认证时高频调用的几个用例）放在 `Service` 上：Resolve、IssueTicket、RedeemTicket、WatchRevocations 和 WatchSession。其余用例各是一个独立的用例类型。

表里“端口”一列是用例需要的外部依赖接口，定义见下一节。

| 用例 | 类型 | 输入 | 输出 | 端口 |
|---|---|---|---|---|
| Resolve | command | `identity.External` | `kernel.Principal`；store 出错时返回 ErrUndetermined | Accounts |
| IssueTicket | command | Middleware 注入的 Principal 和 External | 原始票值（32 字节，base64url） | Tickets, Clock |
| RedeemTicket | command | 原始票值 | `Redeemed{Principal, SessionID, SessionExpires}` | Tickets, Clock |
| WatchRevocations | job | 进程 ctx | 无 | RevocationFeed |
| WatchSession | stream | sessionID, sessionExpires | done channel | Clock |
| VerifyBuiltinSession | query | Bearer token | `identity.External{Issuer:"builtin", ...}` | Sessions, Credentials, Clock |
| BootstrapBuiltin | job | 用户名（默认 admin）和 env 中的初始密码 | 无 | Credentials, PasswordHasher |
| ResetBuiltin | job | env `MOCHY_RESET_PASSWORD` | 无 | Credentials, PasswordHasher |
| Login | command | username, password | `(token, expiresAt)` | Credentials, Sessions, PasswordHasher, Clock |
| Logout | command | token | 无（幂等） | Sessions |
| ChangePassword | command | Principal, 当前 token, old, new | 新的 `(token, expiresAt)` | Credentials, PasswordHasher, Clock |
| SetupStatus | query | 无 | `{form, provider, initialized}` | Credentials, ProviderID |
| GetMe | query | Principal | 资料（含签名头像 URL 和 Editable） | Accounts, AvatarFiles |
| UpdateDisplayName | command | Principal, name | 更新后的资料 | Accounts |
| SetAvatar | command | Principal, contentType, size, io.Reader | 签名 AvatarURL | Accounts, AvatarFiles |
| ClearAvatar | command | Principal | 无 | Accounts, AvatarFiles |
| Directory.Names | query | 管理员 ctx，一组 OwnerID | `map[OwnerID]Entry{Subject, DisplayName}`；非管理员是 `identity.ErrNotAdmin` | Names |

关键流程：

- **Resolve**（把外部身份解析成 Principal）：
  - 先用 `GetBySubject` 读账户。
  - 读不到就调用 Register 和 Create 建一个；遇到 `ErrSubjectConflict`（别人同时建了）就重读一次。
  - 然后 Sync。有变化时按 version CAS 保存；版本冲突就放弃这次写入，直接用内存里的 Account 返回。
  - 每个请求都按主键读库，不加进程内缓存。多实例下不加缓存，就不用跨进程让缓存失效，代价只是一次主键读。
- **Login**：
  - 不管用户名对不对，都调用一次 `Verify`。用户名不对时拿 `DummyHash` 算。这样两种失败耗时一样，都返回 `ErrWrongPassword`。
  - 哈希器忙时返回 `ErrHasherBusy`，入口映射为 503。
  - 登录失败不锁定。因为锁定反而能让攻击者把唯一的用户锁在门外。
- **ChangePassword / ResetBuiltin**：
  - 都调用 `Credentials.Rotate`，在一个 Tx 里做完四件事：CAS 写凭据、删掉全部会话、逐个发出 RevokedHint、写入新会话。
  - ResetBuiltin 能读到启动时的 env，说明执行者有主机权限，所以 `oldOK` 传 true。
  - 新密码和当前哈希相同时只打一条警告日志。这样 env 没删就重启，也不会反复踢掉会话。
- **WatchSession**（盯住长连接背后的会话）：
  - 连接不再受 15 分钟固定握手上限（原 `StreamMaxAge`）硬掐，按会话本身到期时间 `sessionExpires` 定时（零值则不设定时上限），并在收到 `RevokedHint` 或 `Resync` 核对发现会话失效时关闭。
  - `StreamMiddleware` 同步注册完 watcher 后再复核一次凭据，堵住 `Authenticate` 与 `WatchSession` 之间的吊销空窗。
  - 收到 `Resync` 时，通过 `SessionStore.Live` 按主键前缀范围批量查库核对所有在看会话（PG 与 SQLite 共用，遇瞬态库错按退避重试）。
- **SetAvatar**：
  - 先 CheckAvatar，再检查 Authority。
  - 通过后在 `.profile/` 下写一个随机名的新键，保存 Account。
  - 提交之后再删旧键。删除失败只打日志。

### 端口

端口是 app 自己写的接口，说明“我需要外面提供什么”，由 data 层、提供方或别的上下文来实现。下面是 `identity/app` 声明的端口，注释里写了谁来实现、有什么约定。

```go
package app

// 由 identity.Provider 满足，只取 ID 一个方法，所以 app 不需要 net/http。
type ProviderID interface {
	ID() string
}

// 实现：identity/data。小聚合，Get/Save 带 version CAS。
// (issuer, subject) 唯一，并发 Create 只有一个成功。
// Save 在同一个 store.Tx 内发出 account-pref-changed Hint，提交后才投递。
type Accounts interface {
	GetBySubject(ctx context.Context, ref domain.SubjectRef) (domain.Account, uint64, error) // ErrNotFound
	GetByOwner(ctx context.Context, owner kernel.OwnerID) (domain.Account, uint64, error)
	Create(ctx context.Context, acc domain.Account, e domain.AccountRegistered) error // ErrSubjectConflict
	Save(ctx context.Context, acc domain.Account, expectedVersion uint64, e domain.ProfileChanged) error // ErrVersionConflict
}

// 实现：identity/data。单例键；expectedVersion=0 表示不存在时创建。
// Rotate 在一个 Tx 内：CAS 写凭据、删除全部会话、为每个 SessionID 发出 RevokedHint、写入 next（可为 nil）。
type Credentials interface {
	Get(ctx context.Context) (domain.BuiltinCredential, uint64, error) // 不存在时返回 Uninitialized 和 version 0
	Save(ctx context.Context, c domain.BuiltinCredential, expectedVersion uint64) error // 只用于 Initialize
	Rotate(ctx context.Context, c domain.BuiltinCredential, expectedVersion uint64, next *Session) error
}

type Session struct {
	ID        string
	TokenHash [32]byte
	Claims    domain.BuiltinSession
}

// 实现：identity/data。库里只存 token 哈希。Get 是主键读，不写。
// Revoke 在同一个 Tx 内删除会话行并发出 RevokedHint，任意进程的下一次 Get 都返回 ErrNotFound。
type Sessions interface {
	Create(ctx context.Context, s Session) error // 同一 Tx 内顺带清理过期行
	Get(ctx context.Context, tokenHash [32]byte) (Session, error) // ErrNotFound
	Revoke(ctx context.Context, tokenHash [32]byte) error // 幂等
}

type Ticket struct {
	Hash                      [32]byte
	Principal                 kernel.Principal
	SessionID                 string
	SessionExpires, ExpiresAt time.Time
}

// 实现：identity/data。Take 用一条 DELETE ... WHERE hash=? AND expires_at>? RETURNING，
// 并发兑换时恰好一方成功。签发进程和兑换进程可以不同。
type Tickets interface {
	Put(ctx context.Context, t Ticket) error // 同一 Tx 内顺带清理过期票
	Take(ctx context.Context, hash [32]byte, now time.Time) (Ticket, error) // ErrNotFound 表示不存在或已过期
}

// 逐字取 store.Hints 的方法子集，由 store.DB.Hints() 直接满足。
// 每个进程只订阅一次。Hint 可能丢失、合并或重复；收到 Resync 时经 SessionStore.Live 批量查库兜底。
type RevocationFeed interface {
	Subscribe(ctx context.Context, topics ...string) <-chan store.Hint
}

// 实现：identity/data/argon2id。比较用常量时间。
// 内部用容量为 2 的信号量限制并发计算，满时立即返回 ErrHasherBusy，不排队。
type PasswordHasher interface {
	Hash(p string) (domain.PasswordHash, error)
	Verify(p string, h domain.PasswordHash) (bool, error)
	DummyHash() domain.PasswordHash
}

// 由 files 上下文满足：main 调用 Grant(".profile/", identity)，host 写一个薄适配器。
// 每次 Put 都写随机名的新键，不覆盖；Delete 幂等。用户的云空间 API 对这个前缀只读。
type AvatarFiles interface {
	Put(ctx context.Context, owner kernel.OwnerID, contentType string, size int64, r io.Reader) (domain.FileKey, error)
	SignedURL(ctx context.Context, owner kernel.OwnerID, key domain.FileKey, ttl time.Duration) (url string, expiresAt time.Time, err error)
	Delete(ctx context.Context, owner kernel.OwnerID, key domain.FileKey) error
}
```

下面是 `identity` 定义包对外发布的接口。它们由 `identity/app` 的用例类型实现。host 把它们填进 `BuiltinDeps`，注入给 builtin 提供方。这样 builtin 不需要 import `identity/app`。

```go
package identity

type Provider interface {
	ID() string
	Authenticate(r *http.Request) (External, error) // 只读请求头；错误只有 ErrRejected 或 ErrUndetermined
	Routes() http.Handler                           // local 和 oidc 返回 nil
}

type SessionVerifier interface {
	VerifyBuiltinSession(ctx context.Context, token string) (External, error) // 只读不写，可并发调用
}

type LoginService interface {
	Login(ctx context.Context, username, password string) (token string, expiresAt time.Time, err error)
	Logout(ctx context.Context, token string) error // 幂等
}

type BuiltinDeps struct {
	Sessions SessionVerifier
	Login    LoginService
}

func RequireAdmin(ctx context.Context) error // 非 admin 时返回 ErrNotAdmin
```

时钟 `kernel.Clock` 原样使用 kernel 的接缝（可替换实现的边界）：`Now()`、`NewTimer(d)`。回放时换成逻辑时钟。

### 入口

**identity/httpmw**：host 唯一可以挂的认证入口。

- `Middleware(p, s)`：普通请求的认证。
  - 调用 `Provider.Authenticate`。被拒且提供方实现了 `identity.Renewer` 时调 `Renew`，成功就把它返回的请求（带新 cookie）交给 handler。
  - `ErrRejected` 返回 401，其他错误返回 503 加 Retry-After，响应体是旧系统的 JSON（D-mp42-8）。
  - 认证失败一律关闭（拒绝放行）。
  - 成功后调用 `s.Resolve`，用 `kernel.WithPrincipal` 把 Principal 放进 ctx，再用本包私有的 ctx 键存 External。
- `StreamMiddleware(p, s)`：长连接的认证，SSE 和 WS 路由组用它。
  - 请求头带了凭据，就按 Middleware 处理；否则取 `?ticket=` 调用 `RedeemTicket`。
  - 认证后用 `WatchSession` 拿到 done channel。channel 关闭时，取消这条连接的 ctx。
- `TicketHandler(s)`：处理 `POST /auth/ticket`（换票），挂在 Middleware 之后。

**公开路由**（不经过认证中间件）：

- `GET /capabilities`
- `GET /auth/status`
- `Provider.Routes()`，挂在 `/auth/` 下，也挂在 `/api/auth/`（去掉 `/api` 前缀，旧前端的路径）
- `/blob/`（自己校验 HMAC）
- machine 守护进程的 ws（用配对密钥认证）

公开路由清单由 host 显式维护。

**identity/httpapi**（受保护，要先认证）：

- `GET /me`
- `PATCH /me/profile`
- `PUT` 和 `DELETE /me/avatar`
- builtin 形态另外挂 `POST /auth/password`

**提供方**（三种认证方式的具体实现）：

- `identity/builtin.Routes`：`POST /auth/login` 用 JSON 返回 token，不写 Set-Cookie；另有 `POST /auth/logout`。
- `identity/local`：启动时生成 launch token（启动令牌），经原生桥交给桌面壳。设置了 MOCHY_LAUNCH_TOKEN 时改用这个给定值，同一部署的多个进程共用，重启不失效（D-id-38）。校验时用常量时间比较。
- `identity/oidc`（D-mp42-2 到 D-mp42-5）：
  - 照旧系统由服务端跑授权码加 PKCE S256 的登录，state 经 `identity.LoginStates`（identity/data 的 `identity_login_states` 表）存 10 分钟、只用一次；token 写进 `id_token`、`access_token`、`refresh_token` 三个 HttpOnly cookie。
  - 认证用 `id_token` cookie 或 Bearer ID token，本地校验签名、issuer、aud（= ClientID）、exp。JWKS 带缓存，kid 没命中时限速刷新（至少隔 10 秒）。
  - 实现 `Renewer`：ID token 过期时用 `refresh_token` cookie 续期，同一进程里同一个 refresh token 只换一次。
  - 实现 `AccountRoutes`：旧前端的 `GET /auth/userinfo`（sub、name、preferred_username、email、picture、is_admin）和头像代理 `POST/DELETE /v1/user/avatar`、`GET /v1/user/{id}/avatar`，host 挂在 `/api/` 下、Middleware 之后。
  - 只由 cmd/server 构造（archtest 规则 4），desktop 不链接它。

**job**（后台任务）：

- builtin 形态启动时，先跑 `ResetBuiltin`（只在设置了 env 时），再跑 `BootstrapBuiltin`。
- 每种形态下，host 在开始监听之前，都用进程 ctx 起一个 goroutine 跑 `WatchRevocations`。

### 数据适配器

**identity/data**：实现 Accounts（含给 Directory 的 Names）、Credentials（含 Rotate）、Sessions、Tickets，以及 `identity.LoginStates`。

- 用到的原语：`store.DB.InTx`、version CAS 加 `store.ExpectOne`、`ON CONFLICT DO NOTHING`、`DELETE … RETURNING`，以及事务内的 `store.Hints.Publish`。
- 可移植的 SQL 只写一份，迁移按引擎分目录。
- 仓储测试经 `storetest/matrix.Run` 在 PG 和 SQLite 上各跑一遍。

**identity/data/argon2id**：实现 PasswordHasher。持有一个容量为 2 的信号量，以及进程启动时预先算好的 DummyHash。

### 包与允许的 import

| 包 | 可以 import |
|---|---|
| `identity`（定义包） | stdlib（含 net/http）、kernel |
| `identity/identitytest` | identity、kernel、testing（三个提供方共用的契约测试套件） |
| `identity/local` | identity、kernel、stdlib |
| `identity/builtin` | identity、kernel、stdlib；不能 import identity/app |
| `identity/oidc` | identity、kernel、go-jose v4、golang.org/x/oauth2 |
| `identity/oidc/oidctest` | identity、go-jose v4（测试用的本地 IdP） |
| `identity/domain` | stdlib、kernel |
| `identity/app` | stdlib（不含 net/http，由 CI 白名单检查）、kernel、identity、identity/domain、store（只用 store.Hint 类型） |
| `identity/httpmw` | identity、identity/app、kernel、net/http、stdlib |
| `identity/httpapi` | identity、identity/app、identity/domain、kernel、net/http |
| `identity/data` | identity、identity/app、identity/domain、kernel、store |
| `identity/data/argon2id` | identity/app、identity/domain、golang.org/x/crypto/argon2 |

别的上下文只能 import `identity` 定义包。host 为了装配，另外还可以 import `identity/httpmw` 和 `identity/app`。

```mermaid
flowchart TB
  Host["host 装配"]
  MW["identity/httpmw<br/>Middleware StreamMiddleware TicketHandler"]
  API["identity/httpapi<br/>/me /me/avatar /auth/password"]
  Prov["提供方<br/>local builtin oidc"]
  Def["identity 定义包<br/>Provider External BuiltinDeps RequireAdmin"]
  App["identity/app<br/>Service 与用例 端口声明"]
  Dom["identity/domain<br/>Account BuiltinCredential BuiltinSession Ticket"]
  SQL["identity/data"]
  Argon["identity/data/argon2id"]
  Store["store 接缝<br/>pg 或 sqlite"]
  Files["files 上下文"]
  Host --> MW
  Host --> Prov
  Host --> API
  MW --> App
  MW --> Def
  API --> App
  Prov --> Def
  App --> Def
  App --> Dom
  SQL -->|"实现端口"| App
  Argon -->|"实现端口"| App
  SQL --> Store
  App -.->|"RevocationFeed"| Store
  App -.->|"AvatarFiles"| Files
  Host -.->|"BuiltinDeps 注入"| Prov
```

### 对上游 JSON 的修订说明

- 上游 JSON 的决策列表有重号：D-id-17 到 D-id-20 各出现多次，D-id-21 到 D-id-28 和 D-id-33 也各出现两次。本节按最新的结论写：
  - D-id-25 改用 store 里的会话行，推翻了 D-id-7 的“签名 cookie 加 Gen”方案。D-id-3 和 D-id-20 里提到的 Gen 也跟着失效。
  - D-id-29 的 `.profile/` 取代了 D-id-10 的 `avatars/` 前缀。
  - D-id-33 让 External 的 ctx 键成为 httpmw 私有，D-id-27 里的 `app.ExternalFrom` 不再存在。
  - D-id-30 的兄弟提供方包取代了 D-id-2 的 data/loopback 方案。

  建议定稿时统一重新编号。
- 上游的 Sessions 端口还写着 `domain.SessionClaims`，但 D-id-25 已经删了这个类型。本节改用 `domain.BuiltinSession`。
