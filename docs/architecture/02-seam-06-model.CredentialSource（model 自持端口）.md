## 接缝 model.CredentialSource（model 自己声明的端口）

这条接缝解决一件事：model 每次调模型或拉模型列表时，怎样拿到某个渠道的明文 key。“接缝”指可以换实现的边界，每种实现都要通过同一套测试。“端口”指由使用方自己声明的接口，实现方照着它来实现。

这个接口由使用方 model 自己声明，放在 model 的 app 层，签名只归 model/app 管（D-int-34、D-int-47）。

相关代码的位置：

- `Binding` 和 `CredentialRef` 定义在 model/domain。
- 契约测试套件放在 model/app/credtest。所有实现都必须通过这套测试。
- 实现方是 model/data 下的几个兄弟包：`credsealed`（加密存库的 key）、`credenv`（从环境变量读的 key），以及回放专用的 `credzero`。credzero 已随 M47 删除（服务端不再回放），下文写到 credzero、回放栈、AssembleReplay 的段落都不再生效。
- 包装明文的类型 `Secret` 放在 kernel。原因是 model、llm.Call 和 egress.Auth 三方必须引用同一个具名类型（D-kernel-2）。

### 契约

明文 key 一律用 `Secret` 包着，只有调用 `Reveal` 才能取出明文。

```go
// package kernel
// 明文只能通过 Reveal 取出。零值的 Reveal 返回空串。
type Secret struct{ p *secret }

func NewSecret(v string) Secret
func (s Secret) Reveal() string
```

渠道行上不存明文，只存一个“凭据引用” `CredentialRef`：要么是一段密文（sealed），要么是一个环境变量名（env）。

`Binding` 记录这个 key 属于哪个渠道、归谁所有。加密时它作为 AEAD 的“附加数据”：这部分数据不加密，但参与完整性校验，解密时对不上就解不开。这样把一个渠道的密文挪到别的渠道上，是解不出来的。

```go
// package model/domain
type CredentialRef struct {
    Kind    RefKind // sealed | env
    KeyID   string  // sealed：根密钥指纹，单独成列。env：空
    Payload []byte  // sealed：密文。env：环境变量名
}

// Binding 作为 AEAD 附加数据。ChannelID 在 domain 创建渠道时就已分配。
type Binding struct {
    ChannelID ChannelID
    Owner     OwnerID
}
```

model/app 这一层声明了以下几样东西：

- 读取：`CredentialSource.Resolve`，每次操作把引用解析成明文一次。
- 写入：`CredentialSealer.Seal`，把用户填的 key 加密成引用。只有 sealed 实现它。
- 组合：`NewCredentials` 按引用的种类，把请求转给 sealed 或 env。
- 启动检查：`CheckKeyring`，确认库里用到的密钥 host 都有。
- 拉取服务商模型列表时的凭据来源：已保存的渠道，或还没保存的表单草稿。
- 四种错误。

```go
// package model/app

// CredentialSource 在每次操作时解析一次渠道 key。"一次操作"指一次模型调用尝试或一次 Probe（读渠道的模型列表、Key、余额，旧 main #161）。
// 提供方无状态，可并发调用，不缓存明文。
type CredentialSource interface {
    Resolve(ctx context.Context, b domain.Binding, ref domain.CredentialRef) (kernel.Secret, error)
}

// CredentialSealer 是写入侧，只有 sealed 提供方实现。返回的 ref（含 KeyID）与 KeyHint
// 随渠道聚合在同一次 Save(version) 中落库。
type CredentialSealer interface {
    Seal(ctx context.Context, b domain.Binding, plaintext kernel.Secret) (domain.CredentialRef, error)
}

// NewCredentials 显式持有两个来源，按 ref.Kind 分派：sealed 交给 sealed，env 交给 env，
// 未知 Kind 返回 ErrUnsupportedRef。sealer 供 SetChannelKey 使用。两个提供方互不知晓。
func NewCredentials(sealed, env CredentialSource, sealer CredentialSealer) *Credentials

// CheckKeyring 由 host.Assemble 在启动时调用。库里渠道行引用的 sealed KeyID 只要有一个不在 known 中，
// 就返回包装了 ErrKeyringMismatch 的错误，列出这些 id 和受影响的渠道数。
func (*ChannelUsecase) CheckKeyring(ctx context.Context, known []string) error

// Probe 的凭据来源二选一：已保存渠道，或尚未保存的表单草稿（实现为 app.ProbeTarget）。
type RemoteModelsSource struct {
    ChannelID ChannelID
    Draft     *ChannelDraft
}

type ChannelDraft struct {
    BaseURL  string
    Format   domain.Format
    Location egress.Location
    Key      kernel.Secret
}

var (
    ErrCredentialNotFound      error
    ErrCredentialUndecryptable error
    ErrUnsupportedRef          error
    ErrKeyringMismatch         error
)
```

model/data 下的两个构造函数：

- `credsealed.New` 接收 host 派生好的子密钥，自己不加载密钥。HKDF-SHA256 是一种从一把根密钥按用途标签派生出多把不同子密钥的算法。
- `credzero.New` 只给回放用，什么 ref 都返回零值 Secret。

```go
// package model/data/credsealed
// 只处理 Kind=sealed。keys 只接收 host 用 HKDF-SHA256 派生出的 channel-cred 子密钥，id 是根密钥指纹。
// current 不在 keys 中时返回错误。
func New(current string, keys map[string][]byte) (*Sealed, error)

// package model/data/credzero
// 只用于回放。对任意 ref 都返回零值 Secret 和 nil，ctx 已取消时返回 ctx.Err()。
func New() app.CredentialSource
```

`egress.Auth` 的结构不在这里定义，它属于 egress.Sender 接缝（D-int-13）。egress 是发出模型 HTTP 请求的那一层。model 拿 `Resolve` 的结果填进 `egress.Auth.Value`。

真正取出明文（调用 `Reveal`）只发生在三个真正出网的地方：egress/direct、browser、machine。

### 词汇

- **CredentialRef**：渠道行上存的凭据引用。`Kind` 取 sealed 或 env。`KeyID` 单独成一列，可以按它查询。
- **Binding**：这个凭据归谁，即 `{ChannelID, Owner}`，加密时作附加数据。`ChannelID` 由 domain 分配，所以渠道第一次 Save 之前就能 Seal。
- **kernel.Secret**：明文的包装。不管怎么打印、转 JSON、写日志，都只输出 `[REDACTED]`（`String`、`GoString`、`MarshalJSON`、`LogValue` 都这样）。它内部存的是指针。所以即使 Secret 藏在未导出字段里、fmt 用反射展开，也只能看到一个地址（D-cred-11）。
- **KeyID**：根密钥材料的指纹，取 HKDF-SHA256(root, "key-id") 的前 8 字节。它是算出来的，不由人来填。id 相同就说明材料相同。
- **根密钥表**：host 手里的 `{KeyID → 根密钥}`。分两类：current 用来加密新数据，decrypt-only 只用来解旧密文。host 从根密钥按用途标签派生三把子密钥，三把都用根密钥指纹作 KeyID：
  - `channel-cred` 交给 credsealed；
  - `egress-relay` 交给 egress 的 Sealer，附加数据是 RequestID；
  - `machine-relay` 交给 machine，附加数据是 CallID。
- **ErrCredentialNotFound**：值不存在，或者是空的。属于配置错误，不重试。
- **ErrCredentialUndecryptable**：KeyID 不认识，或附加数据对不上。属于配置错误或完整性错误，不重试。
- **ErrUnsupportedRef**：三种情况：Kind 不认识；交给了不处理这个 Kind 的实现；env 变量名不在白名单里。
- **ErrKeyringMismatch**：库里引用的 sealed KeyID 不在根密钥表里。CheckKeyring 和运维接口返回它；host.Assemble 只记日志、照常启动（D-r4b-8）。

### 每个提供方必须遵守的保证

1. **不缓存**。每次 Resolve 都用调用方传进来的 ref 和当前环境重新解析。ref 每次操作都随渠道行重新读出来。所以换了 key 之后，任何进程的下一次操作马上用上新值。
2. **纯函数**。同样的 `(Binding, ref)`，在哪个进程上算结果都一样。Seal 的 nonce 是随机的，但每次的输出都能解回同一个明文。
3. **并发安全**。密钥表构造好以后只读，不加锁。
4. **失败种类固定**。只会返回 `ErrCredentialNotFound`、`ErrCredentialUndecryptable`、`ErrUnsupportedRef` 或 `ctx.Err()`。没有“临时失败、可重试”这一类（D-cred-7）。
5. **按 Kind 分派**。Credentials 只看 `ref.Kind` 决定交给谁。每个实现收到不归自己管的 Kind，都返回 `ErrUnsupportedRef`。
6. **校验归属**。Binding 对不上时，sealed 必须返回 `ErrCredentialUndecryptable`。不能返回空值，也不能返回别人的 key。
7. **env 白名单**。credenv 只解析构造时给定的白名单（或前缀）里的变量名。其他变量名返回 `ErrUnsupportedRef`。
8. **不泄露**。错误信息、日志、panic 里既没有明文，也没有密文。Secret 不管是直接格式化，还是藏在导出或未导出字段里经 fmt、json、slog 输出，都看不到明文。
9. **密钥身份**。KeyID 是从材料算出来的。所以两个进程的密钥材料不一样，id 一定也不一样。不会出现“id 相同、材料不同、悄悄解不开”的情况。
10. **密钥用途隔离**。credsealed 只拿 channel-cred 子密钥。用 egress-relay 或 machine-relay 子密钥加密的数据，在这里解不开；反过来也一样。
11. **启动时就暴露问题**。库里引用了根密钥表里没有的 KeyID 时，host.Assemble 把 `ErrKeyringMismatch` 的报告（检查数、解不开的 KeyID）记进日志，照常启动；这些渠道在调用时单独失败（D-r4b-8）。这时即使是 auto 模式，也不会自动生成新密钥。

### 各部署形态的提供方

“形态”指同一份代码的几种部署方式：desktop（桌面客户端里跑）、single（单台服务器）、cloud（云端）。

| 提供方 | 包 | 形态 | 一句话 |
|---|---|---|---|
| sealed | model/data/credsealed | desktop / single / cloud | 加密存库的 key |
| env | model/data/credenv | desktop / single / cloud | 从环境变量读的运维渠道 key |
| credzero | model/data/credzero | 回放栈 | 什么都返回空 key |
| 内存夹具 | model/app/credtest | 测试 | 只给 model 用例测试用 |

**sealed**

- 只处理 Kind=sealed。
- 用 AES-256-GCM 加密，Binding 作附加数据。
- 自己不加载密钥，只接收 host 派生好的 channel-cred 子密钥。
- 根密钥从哪来由 host 决定：
  - desktop 和 selfhost：库里还没有任何 sealed 引用时，在状态目录生成一个权限 0600 的密钥文件，可以用 env 覆盖。
  - cloud：必须由 env 注入，没有就启动失败。

**env**

- 只处理 Kind=env，只服务运维渠道，变量名受白名单限制。
- 每次调用都读一次 `os.Getenv`。要换 key 就滚动重启进程（D-cred-10）。
- env 引用只能出现在 Location=server 的渠道上，这一点由 model domain 保证。

**credzero**

- 不管什么 ref，都返回零值 Secret。
- 由 host/wire.AssembleReplay 固定选用，直接交给 model，不经过 NewCredentials 组合。
- Seed 复制渠道行时已经把 key 列清空了。回放时 Sender 从录制数据里作答，从来不发出 Auth。
- 没有回放用的主密钥，也没有占位密文。

**内存夹具**

- 只给 model 用例测试用，同样必须通过契约套件。

三种部署形态的区别，只在于 host 怎样提供根密钥。credsealed 和 credenv 的代码在三种形态下完全一样。

```mermaid
flowchart LR
  Host["host.Assemble<br/>加载根密钥表"] -->|"HKDF channel-cred"| Sealed["credsealed"]
  Host -->|"HKDF egress-relay"| EgressSealer["egress Sealer"]
  Host -->|"HKDF machine-relay"| Machine["machine 中继"]
  Sealed --> Creds["NewCredentials"]
  Env["credenv<br/>白名单"] --> Creds
  Creds --> ModelApp["model/app<br/>Caller 与渠道用例"]
  Zero["credzero"] -->|"AssembleReplay"| ModelApp
  ModelApp -->|"egress.Auth 携带 Secret"| Egress["egress 提供方<br/>出网处 Reveal"]
```

### 消费方

- **model.Caller.Call**（调模型）：每次尝试、每个候选渠道各解析一次 key。einochat 按 `domain.Format` 和 Location 取到 `egress.AuthSlot`，再和 Resolve 得到的 Secret 拼成 `RequestTemplate.Auth`。这个 Auth 只发往该渠道配置的 Location。
- **model.Probe**（读服务商的模型列表、Key 和余额，旧 main #161）：已保存的渠道走 Resolve。还没保存的草稿渠道，直接用表单提交的 Secret，不落库，也不经过 Resolve。但它遵守同样的 Location 和 BlockPrivateNetworks（禁止访问内网地址）规则（D-cred-12）。
- **渠道用例 SetChannelKey**（用户设置 key）：调用 CredentialSealer 加密，把 ref、KeyHint 和 KeyID 放进同一次 `Save(version)` 里写入。KeyHint 是界面上显示的打码 key。
- **host.Assemble**（启动组装）：
  - 先调 CheckKeyring。失败只记日志，照常启动（D-r4b-8）。
  - 通过之后，才决定要不要自动生成密钥、开始服务。
  - 用 `NewCredentials(sealed, env, sealer)` 把实现组合起来。
  - 回放栈由 host/wire.AssembleReplay 选用 credzero。

### 契约测试用例

套件放在 model/app/credtest。每个提供方只跑适用于自己的用例。

| 用例 | 适用 | 断言 |
|---|---|---|
| RoundTrip | sealed、env、夹具 | 给某个 Binding 存入值，Resolve 拿回同一明文 |
| Missing | sealed、env、夹具 | 引用不存在时返回 ErrCredentialNotFound；值为空串也算不存在 |
| NoCache | sealed、env、夹具 | 底层值变了，下一次 Resolve 返回新值（env 用 t.Setenv，sealed 用重新 Seal 得到的新 ref） |
| Concurrent | 全部 | 64 个 goroutine 并发 Resolve，在 -race 下结果一致 |
| CtxCanceled | 全部 | ctx 已取消时返回 ctx.Err() |
| Redaction | 全部 | Secret 经 %v、%+v、%#v、json.Marshal、slog 输出都没有明文；错误字符串里也没有 |
| RedactionNested | 全部 | Secret 藏在导出和未导出字段里（含多层嵌套），经 %+v、%#v、slog.Any 输出都没有明文 |
| BindingMismatch | sealed | 换一个 Owner 或 ChannelID 去解密，返回 ErrCredentialUndecryptable |
| KeyRotation | sealed | 见表下说明 |
| KeyIDFingerprint | host 派生 | 同一份材料派生两次，KeyID 相同；材料不同，KeyID 不同 |
| DomainSeparation | host 派生加 sealed | 用 egress-relay 或 machine-relay 子密钥构造的 credsealed，解不开 channel-cred 子密钥加密的数据 |
| StartupKeyring | sealed | current 不在 keys 里时，构造失败 |
| Allowlist | env | 白名单外的变量名返回 ErrUnsupportedRef，即使这个变量已经设置了 |
| WrongKind | sealed、env | 收到不归自己管的 Kind，返回 ErrUnsupportedRef |
| ZeroForAnyRef | credzero | sealed ref、env ref、零值 ref 都返回零值 Secret 和 nil |
| Dispatch | Credentials | Kind=sealed 只调 sealed，Kind=env 只调 env，未知 Kind 返回 ErrUnsupportedRef |

KeyRotation（换密钥）断言三件事：

- 旧的 current 降为 decrypt-only 后，旧密文仍然能解；
- 新的 Seal 用新 id；
- 旧 id 完全移除后，返回 ErrCredentialUndecryptable。

credzero 只需要通过 Concurrent、CtxCanceled、Redaction 和 ZeroForAnyRef 这四个。

下面这些用例不在提供方套件里，但用来守住这条接缝的端到端保证：

- **KeyringReferencedMissing**（model 用例测试）：渠道行引用了不认识的 KeyID 时，CheckKeyring 返回 ErrKeyringMismatch，auto 模式也不生成新密钥。
- **AssembleKeyringMismatchStillStarts**（host 测试，`TestAssembleKeyringMismatchStillStarts`）：CheckKeyring 失败时，host.Assemble 照常返回，报告列出解不开的 KeyID。
- **EnvRefServerOnly**（model 用例测试）：Kind=env 且 Location≠server 时，Save 被拒。
- **DraftFetch**（model 用例测试）：草稿里的 Secret 经 egress 发出去，不产生任何渠道行。
- **AuthRedactedInCapture**（egress 与 capture 测试）：录制的事件和下载的 bundle 里没有 Auth：录制只读 egress.Request 的 Header、URL（脱敏）和 Body，凭据只在 Auth 里（`TestRecordingWrapsOnlyTheModelClientsSender`）。

### 不在契约内的部分

- `egress.Auth` 的结构，以及 Auth 发往哪个 Location。这些属于 egress 接缝。下面两样也不在本契约内：
  - egress 中继的 Sealer（用 egress-relay 子密钥，附加数据是 RequestID）；
  - machine 中继的请求头加密（用 machine-relay 子密钥，附加数据是 CallID）。
- 根密钥怎么加载、怎么用 HKDF-SHA256 派生，current 和 decrypt-only 怎么配置。这些由 host 统一做一次。
- 跳过候选渠道和故障切换。model 遇到 NotFound 和 Undecryptable，就把这个候选当作不可用，附上带类型的原因，不计入渠道健康度。
- 打码展示。KeyHint 由 model 在 Seal 时写进渠道行。
- 两件与旧密钥有关的事：
  - 退役旧密钥之前，把数据重新加密一遍（需要时做成 model 的一次性 work kind，即一种后台任务）；
  - 决定放弃无法恢复的密钥时，用运维命令清空受影响渠道的 ref。
- 外部 vault、KMS、系统钥匙串这类实现。等它们真的出现时，再加“临时失败”这一类错误。
- 在线探测 key 是否有效。
