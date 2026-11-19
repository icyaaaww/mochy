## 上下文 files

> M59 第 3 步（arch-round2 3.2，11-06 定，代码由 r3-handle 落地，r3-move 只落了一部分，未落的见 D-r3-16）对本节的统一改写，正文里旧写法以这里为准：本上下文的 `Atomic` 删掉，独立命令在用例里持有 `store.DB` 直接 `InTx`；data 层导出 `Bind(tx)` 和 `ReadBind(snapshot)`，经 `store/query` 跑 SQL，app 只持有和往下传不透明句柄（D-r3-2、D-r3-3）；追加不带围栏参数，围栏在开事务时用 `Fenced` 声明（D-r3-4）；对下层的读写直接 import 下层的 app 和 domain，用下层的类型，原来“由使用方声明、host 适配”的端口和翻译删掉，只留真有多个实现的和登记点（D-r3-1、D-r3-8）；worker 包导出完整的工作项登记，host 只收集（D-r3-10）；调参常数放在本上下文的 domain（D-r3-12）。 本上下文特有：files 直接 import work/app 入队，`Enqueuer` 端口删掉（D-files-20 被修订）；入队在 files/app：`app.Binder{Rows, Work}` 给用例的 Store 在写完 files 的行后，用同一个 ctx 和 tx 把 `Changes.Reclaim` 入队，files/data 的 `Bind` 只写 files 自己的行，kind 名 `KindReclaim` 和 `ReclaimPayload` 也在 files/app。

files 负责保存用户的文件内容。这些内容包括聊天附件、消息图片、云空间文件和头像。它们按用户分开存放，实际内容存在对象存储里（叫 blob）。files 给别的上下文提供读写接口。接口会检查“这是不是你的文件”，也会检查受保护目录的授权。

因为 files 是写这些数据的唯一入口，安全检查由它来做。它不需要了解调用方的内部约定，比如记忆文件长什么样、技能目录怎么组织。沙箱里的文件不归它管。

本节统一按 D-files-27 和 D-files-28 修订后的说法来写，要点有两个：

- 两次写入同时改同一个条目时，靠“比较后再写”（CAS）防止互相覆盖。比较用的令牌是 `EntryToken`，值就是条目当前指向的 ObjectID，不再用行的 version。
- 写条目的规则只写在 domain 服务 `PlaceEntry`/`RemoveEntry` 里。用例只负责安排 I/O。

### 领域

#### 聚合 Object

Object 是一份写入后不再改动的内容，一个 Object 对应一个 blob。它的 ID 随机生成，跟内容无关，而且永远不会被重复使用（D-files-3）。

必须一直成立的规则：

- 创建之后，Owner、ID、Use，以及上传方申报的 Size/Hash/MediaType 都不能再改。
- 只有 Committed（attachment 用）或 Bound（entry 用）状态的 Object 能被引用或读取。Pending（还在上传）状态的 Object，对任何读者来说都等于不存在。
- 提交（Commit）时实际量到的 size 和 hash 必须等于申报值，size 也不能超过这种 Use 的 `MaxSize`。
- Use=entry 的 Object 只能经 `PlaceEntry` 从 Pending 直接变成 Bound。它的 Committed 状态只在内存里出现，不写进数据库（D-files-13）。
- 一个 entry Object 一辈子最多绑定一个 SpaceEntry，而且只能绑定创建时指定的 target 路径。
- Use=attachment 的 Object 提交后就是最终状态，永远不回收（D-files-6、D-files-31）。

命令：

- `NewPending(owner, use, decl, target, now, lim)`：创建一个上传中的 Object。会检查 MaxSize。target 只在 Use=entry 时必填。ExpiresAt 设为 now+PendingTTL。
- `Commit(obs, now)`：只给 attachment 用。要求状态是 Pending、now 早于 ExpiresAt，并且实际量到的值和申报值一致。
- `NeedsObservation()`：状态是 Pending 时返回 true。app 据此调用 `Blobs.Stat`，拿到实际量到的值 Observed。
- `ReclaimStep(now) ReclaimAction`：判断回收下一步该做什么，判定表见 D-files-29。
- `bind(path)` 和 `release()` 不导出，只由 `PlaceEntry` 和 `RemoveEntry` 调用。

```mermaid
stateDiagram-v2
    [*] --> Pending: NewPending
    Pending --> Committed: "Commit（attachment）"
    Pending --> Bound: "PlaceEntry（entry，commit+bind）"
    Bound --> Released: "PlaceEntry 替换 / RemoveEntry"
    Pending --> Expired: "ReclaimStep 到期"
    Committed --> [*]
    Expired --> [*]: "回收：删 blob 再删行"
    Released --> [*]: "回收：删 blob 再删行"
```

#### 聚合 SpaceEntry

SpaceEntry 是云空间里的一个路径，指向一个 Bound 状态的 Object（D-files-2）。它是可变的：同一个路径可以改为指向别的 Object。

必须一直成立的规则：

- 同一个 Owner 下，Path 不能重复。Path 已经规范化，结尾不带 `/`。目录只是路径的公共前缀，没有单独的记录（D-files-8）。
- 每次写入都必须通过 `AccessPolicy.CanWrite`。
- ObjectID 指向的 Object 必须满足：同一个 Owner、Use=entry、状态是 Bound、target 等于这个 Path。Size/Hash/MediaType 是从这个 Object 抄过来的。
- 比较令牌就是当前的 ObjectID。条目不存在时令牌为空。条目删掉后再新建，会绑定一个新的随机 ObjectID，所以不会出现 ABA 问题（令牌先变走又变回原值，被误认为没人改过）。
- SpaceEntry 没有对外的写命令。创建、替换、删除只能经 `PlaceEntry`/`RemoveEntry` 完成。这样被替换掉的旧 Object 一定会在同一个结果里变成 Released。

只读命令：`Token() EntryToken` 返回当前令牌；`Readable(actor, grants) error` 检查 owner 和读权限。

状态变化：不存在（token 为空）→ 经 PlaceEntry 变成 Live(o1) → 再经 PlaceEntry 变成 Live(o2) → 经 RemoveEntry 回到不存在（行被删除）。

#### 视图 SpaceListing

SpaceListing 用来列目录。它按 (Owner, Path 前缀) 查出 SpaceEntry 的内联投影（直接带上条目字段的只读视图），只返回调用者能读的条目，每条都带 Token。直接子目录是从条目路径推出来的，所以不存在空目录。

#### 值对象

值对象是只看值、不带身份的小类型。

- `Path`：用户自己空间里的相对路径，已经规范化。
  - 使用 NFC，区分大小写。
  - 不允许空段、`.`、`..`、控制字符，也不能以 `/` 开头。
  - 总长不超过 1024 字节，每段不超过 255 字节。
- `Use`：文件的用途。`attachment` 是聊天附件、消息图片；`entry` 是云空间文件，包括受保护前缀下的内容。
- `Declared{Size, Hash, MediaType}`：上传方自己申报的值。
- `Observed{Size, Hash}`：实际量到的值，由 `blob.Info` 转换而来。blob.Info 里的 SHA256 由存储提供方在写入时校验过。
- `ContentHash`：sha256 的十六进制形式。它和 `blob.SHA256` 的互转只在 files/app 里做，domain 不 import blob。
- `ObjectKey`：blob 的存储键，格式是 `u/<owner>/o/<id>`。键里没有 Path，所以覆盖条目时不用搬动 blob。
- `EntryToken`：条目的比较令牌，值是当前 ObjectID。空值表示“期望这个条目还不存在”。
- `ConsumerID`：获得前缀授权的调用方，取值 `memory`、`agent`、`identity`。
- `Actor{Owner, Consumer}`：谁在操作。Consumer 为空表示用户本人经 API 访问。
- `Grant{Prefix, Consumer, UserAccess}`：一条授权。UserAccess 取 ReadOnly 或 ReadWrite。
- `GrantTable`：main 用 `NewGrantTable` 建好的授权表，建好后不再变。各前缀互不重叠，查询时按最长前缀匹配。
- `Limits{MaxSize map[Use]int64, PendingTTL}`：按部署形态配置的上限。
- `ManifestItem` / `PlanItem`：上传清单里的一项，以及对这一项的判定。判定是 Unchanged、Upload 或 Rejected 之一，每项都带当前 EntryToken。
- `Placement`：`PlaceEntry` 和 `RemoveEntry` 返回的结果，本身不做任何 I/O。内容包括：要写的 Objects、Entry 或 DeleteEntry、Expected、Released 列表、Noop。
- `ReclaimAction{Kind, At}`：回收动作。Kind 取 Keep、RetryAt、PersistExpired 或 DeleteBlobThenRow。

#### 事件

下面这些事件只在 files 内部用，不对其他上下文发布事实（D-files-11）。

- `ObjectCommitted{owner, objectID, use, size, hash}`
- `EntryWritten{owner, path, objectID}`：PlaceEntry 成功、而且不是 Noop 时发出。
- `EntryDeleted{owner, path, objectID}`
- `ObjectReleased{owner, objectID}`：放在 `Placement.Released` 里交给 app。app 在同一个事务里为它安排回收。

#### 领域服务

`PlaceEntry(actor, path, cur, curObj, newObj, obs, expected, g, now)` 是唯一的写条目规则，CommitUpload 和 WriteEntry 共用它。

如果 cur 已经指向 newObj，而且 newObj 已是 Bound，就返回 Noop。所以重试是安全的：同一次上传提交两遍，第二遍什么也不改。其他情况按顺序做：

  1. 检查 CanWrite。
  2. 检查 expected 等于 cur 的令牌。
  3. 对 newObj 做 commit 和 bind，同时检查 owner、Use 和 target。
  4. 新建或替换 SpaceEntry。
  5. 把 curObj 改为 Released。

其他领域服务：

- `RemoveEntry(actor, cur, curObj, expected, g)`：检查 CanWrite 和令牌，把条目标记为删除，并 Release curObj。
- `AccessPolicy.CanRead`：owner 不一致时返回 `ErrNotFound`。一个 consumer 不能读别的 consumer 的受保护前缀。
- `AccessPolicy.CanWrite`：受保护前缀下只有被授权的 consumer 能写。用户本人只在 UserAccess=ReadWrite 时能写。
- `PlanUpload(actor, items, current, g, lim)`：逐项判定上传清单。
  - 路径不合法、没有写权限、或超过大小上限的，判为 Rejected。
  - hash 和 size 都跟现有条目相同的，判为 Unchanged。
  - 其余判为 Upload。
- `NewGrantTable(grants...)`：把前缀规范化，前缀有重叠就拒绝。

#### 错误

| 错误 | 含义 |
|---|---|
| `ErrInvalidPath` | 路径无法规范化，或违反长度、字符规则 |
| `ErrNotFound` | 对象或条目不存在，或属于别的 owner。两种情况返回同一个错误，不暴露“它其实存在”（D-files-10） |
| `ErrProtectedPrefix` | 对受保护前缀没有写权限。读权限不够时返回的是 ErrNotFound |
| `ErrTooLarge` | 申报或实际量到的 size 超过 MaxSize |
| `ErrObjectNotReady` | 被引用的 Object 不是 Committed 或 Bound，或 blob 还没写进去 |
| `ErrObjectExpired` | Pending 已经过期 |
| `ErrContentMismatch` | 实际值和申报值不一致，或需要提交时没给 obs |
| `ErrObjectMisbound` | owner、Use 或 target 对不上，或这个 Object 已经绑定过别的条目 |
| `ErrVersionConflict` | EntryToken 不一致，或 Object 行的 version 比较后写入失败 |
| `ErrGrantOverlap` | 授权表里有前缀重叠 |

### 用例

所有用例都按同一个三步走：

1. 在 `Atomic.Do` 里读数据。
2. 在事务外做 blob 读写。
3. 再在 `Atomic.Do` 里调一次 `Store.Apply` 把改动写进数据库。

时间一律从 `kernel.Clock` 取（D-files-12）。

表里“类型”一列：command 会改数据，query 只读，job 是后台任务。“签名 URL”是带签名、有时效的直链，客户端拿它直接对存储上传或下载。“端口”是这个用例依赖的接口，见下一节。

| 名称 | 类型 | 输入 | 输出 | 端口 |
|---|---|---|---|---|
| BeginUpload | command | Actor, Use, Declared（Hash 必填）, target（仅 entry 必填） | ObjectID, 签名 PUT URL, Headers, ExpiresAt | Atomic, Blobs, Clock |
| PlanUpload | command | Actor, []ManifestItem | []PlanItem；判为 Upload 的项另带 ObjectID、URL、Headers、ExpiresAt | Atomic, Blobs, Clock |
| CommitUpload | command | Actor, ObjectID, expected EntryToken（仅 entry 需要） | ObjectMeta；entry 另返回 EntryView{token} | Atomic, Blobs, Clock |
| CreateAttachment | command | Actor, idemKey, data []byte, mediaType | 已 Committed 的 attachment ObjectID | Atomic, Blobs, Clock |
| WriteEntry | command | Actor（通常带 Consumer）, Path, data []byte, MediaType, expected EntryToken | EntryView{token} | Atomic, Blobs, Clock |
| DeleteEntry | command | Actor, Path, expected EntryToken | 无 | Atomic, Clock |
| AttachEntry | command | Actor, Path | 复制出的 attachment ObjectID（D-files-7） | Atomic, Blobs, Clock |
| CheckAttachments | query | owner, []ObjectID | []ObjectMeta；任一项缺失或未提交时返回 error | Atomic |
| OpenObject | query | Actor, ObjectID, offset, length | ObjectMeta, io.ReadCloser | Atomic, Blobs |
| ObjectURL | query | Actor, ObjectID | 签名 GET URL, ExpiresAt, ObjectMeta | Atomic, Blobs |
| ReadEntry | query | Actor, Path, offset, length | EntryView, io.ReadCloser | Atomic, Blobs |
| EntryURL | query | Actor, Path | 签名 GET URL（带下载文件名）, ExpiresAt, EntryView | Atomic, Blobs |
| ListSpace | query | Actor, dir, cursor, limit | []EntryView, 子目录, nextCursor | Atomic |
| ReclaimObject | job | `files.reclaim{owner, objectID, stage}` | 完成，或带 at 的重试 | Atomic, Blobs, Clock |

要点：

- **一创建就安排回收。**
  - 每次新建 Pending 行，都在同一个事务里排一个 stage=pending 的回收任务，时间是 ExpiresAt+UploadGrace。
  - 每次 Release，都排一个 stage=released 的回收任务，时间是 now+ReadGrace。
  - 两种任务的 key 都是 `<objectID>@<stage>`（D-files-16）。
- **服务端自己写文件时，先写 Pending 行，再写 blob**（D-files-19）。`Blobs.Put` 返回 `blob.ErrExists` 时当作成功，再用 `Stat` 核对内容。Commit 只核对 Stat 的结果，代价是 O(1)（D-files-14）。
- **CommitUpload 发现 Object 已经 Bound 到这个路径时，直接返回当前结果。** 这个判断由 `PlaceEntry` 的 Noop 分支完成。
- **所有接收用户消息的入口都要调 `CheckAttachments`。** 包括 run Admit、inbox Enqueue/SendNow，以及导入时引用已有 ObjectID 的情况（D-files-22）。
- **ReclaimObject 照 `ReclaimStep` 给出的动作执行。** 顺序是先用比较后写入把行改成 Expired，再删 blob，最后删行。每一步都可以重复执行（D-files-17）。
- **`ReclaimPolicy{SignTTL, SignGetTTL, ReadDeadline, UploadGrace, ReadGrace}` 是构造 app 时传入的参数。** 构造时会检查 SignTTL≤PendingTTL，以及 ReadGrace≥max(SignGetTTL, ReadDeadline)（D-files-29）。

### 端口

端口是 files/app 自己声明“我需要什么”的接口，具体实现由外面接进来。files 用到三个：`Atomic` 管事务，`Store` 读写数据库，`Blobs` 读写文件内容。另外数据适配器 files/data 还声明了一个 `Enqueuer`，用来在同一个事务里入队任务。

```go
package app

// Atomic 的 fn 内所有 Store 调用都在同一个 store.Tx 中，fn 返回错误时整体回滚。
// fn 内禁止 blob I/O 和其他外部 I/O。不能嵌套，嵌套调用返回 ErrNestedTx。
// ErrCommitUnknown 原样上抛，由调用方按幂等重试。
type Atomic interface {
	Do(ctx context.Context, fn func(s Store) error) error
}

// Store 绑定在一个 Tx 上，自身不开事务，方法不接收 ctx（D-files-33）。
// 跨 owner 访问一律返回 ErrNotFound。Apply 的每项写入都做 CAS：
// Object 按 version，Entry 按 EntryToken。唯一冲突报 ErrVersionConflict。
type Store interface {
	Object(owner kernel.OwnerID, id domain.ObjectID) (domain.Object, kernel.Version, error)
	ObjectByIdem(owner kernel.OwnerID, idemKey string) (domain.Object, kernel.Version, error)
	Objects(owner kernel.OwnerID, ids []domain.ObjectID) ([]domain.Object, error)
	Entry(owner kernel.OwnerID, p domain.Path) (domain.SpaceEntry, error)
	Entries(owner kernel.OwnerID, ps []domain.Path) (map[domain.Path]domain.EntryView, error)
	ListEntries(owner kernel.OwnerID, dir domain.Path, cursor string, limit int) ([]domain.EntryView, []domain.Path, string, error)
	Apply(ch Changes) error
}

type Changes struct {
	Objects     []ObjectWrite // {Obj, Expected kernel.Version, IdemKey}
	Entries     []EntryWrite  // {Entry, Expected domain.EntryToken, Delete}
	DropObjects []ObjectRef   // {ID, Expected kernel.Version}
	Reclaim     []ReclaimAt   // {Owner, ID, Stage, At}，按 (ID, Stage) 幂等
}

// Blobs 的方法逐字取自 blob.Store 的子集（D-files-32）。
// host 端写编译期断言：var _ app.Blobs = (blob.Store)(nil)。
// 契约：Put 和签名 PUT 只创建不覆盖，并签入 Size/ContentType/SHA256。
// Stat 返回写入时校验过的 SHA256。Delete 幂等。强一致。只在 Do 之外调用。
type Blobs interface {
	Put(ctx context.Context, key string, r io.Reader, o blob.PutOpts) error
	Get(ctx context.Context, key string, o blob.GetOpts) (io.ReadCloser, blob.Info, error)
	Stat(ctx context.Context, key string) (blob.Info, error)
	Delete(ctx context.Context, key string) error
	SignedURL(ctx context.Context, key string, o blob.SignOpts) (blob.Signed, error)
}
```

```go
package sql // files/data

// Enqueuer 用调用方的同一个 tx 入队，与调用方事务一起提交。
// 同一 (kind, key) 重复入队按幂等处理。由 main 用 work 上下文注入（D-files-20）。
type Enqueuer interface {
	Enqueue(tx store.Tx, kind string, key string, at time.Time, payload []byte) error
}
```

Blobs 的方法签名以 seams 节的 blob 为准，上面只是转述。`kernel.Clock` 用共享内核里的定义，可以是真实时钟（wall），测试里也可以是逻辑时钟。

### 入口

- **files/httpapi**：对外的 REST 接口。
  - 操作者 Actor 取自 `identity.Middleware` 注入的 `kernel.Principal`，Consumer 为空，也就是用户本人。
  - 签名 URL 指向 S3，或者指向 host 上不需要登录的 `/blob/`（由 localfs.Handler 自己校验 HMAC 签名）。下载流量不经过 files（D-files-23）。
  - 路由和用例的对应：

  | 方法与路径 | 用例 |
  |---|---|
  | `POST /files/uploads` | BeginUpload |
  | `POST /files/uploads/plan` | PlanUpload |
  | `POST /files/uploads/{id}/commit` | CommitUpload |
  | `GET /files/objects/{id}` | ObjectURL，返回 JSON `{url}` |
  | `GET /files/space` | ListSpace |
  | `GET /files/space/content` | EntryURL，返回 JSON `{url}` |
  | `DELETE /files/space` | DeleteEntry |
  | `POST /files/space/attach` | AttachEntry |

- **files/job**：回收处理器 `ReclaimHandler`。main 把它注册为后台任务类型（work kind）`files.reclaim`。
- **授权清单**：host 建好 GrantTable 后注入 files/app。

  | 前缀 | 授予 | 用户权限 |
  |---|---|---|
  | `.memory/` | memory | 只读 |
  | `skills/` | agent | 可写 |
  | `.profile/` | identity | 只读（D-files-5） |

- **其他上下文怎么调 files**：没有单独的包。每个调用方自己声明需要的端口，main 写一个很薄的适配函数，把它接到 files/app 的用例上，并固定好 Consumer（D-files-21）。各调用方的用法：

  | 调用方 | 用到的用例与约定 |
  |---|---|
  | run 的 loop | 经 `Attachments.Put` 调 CreateAttachment，时机见下 |
  | tools | CreateAttachment、ReadEntry、OpenObject、ListSpace |
  | conversation 导入 | CreateAttachment，idemKey 为来源节点 id 加序号 |
  | identity | WriteEntry、ReadEntry |
  | memory | WriteEntry、ReadEntry、ListSpace、DeleteEntry |
  | agent | ReadEntry、ListSpace |
  | model | OpenObject、ObjectURL |
  | environment | ReadEntry、OpenObject |
  | run、inbox | CheckAttachments |

  run 的 loop 的调用发生在一轮（round）封口之后、CommitRound 之前。idemKey（防重复用的键）由 WriterKey、Gen、Round、Index 拼成。

### 数据适配器

- **files/data**：PG 和 SQLite 共用这一个包（D-files-26），只写一份两边都能跑的 SQL。
  - 导出 `New(enq Enqueuer) *Data`、`Data.Bind(tx store.Tx) app.Store`，以及 `NewAtomic(db store.DB, d *Data) app.Atomic`。NewAtomic 的 Do 实现是 `db.InTx(ctx, func(ctx, tx){ return fn(d.Bind(tx)) })`。
  - 绑定到事务后的 Store 只通过 `store.Q` 和 `store.Pick` 访问数据库。`Apply` 在同一个 tx 里调 Enqueuer。
  - 比较后写入的做法：object 行写成 `UPDATE ... WHERE version=?`，entry 行写成 `WHERE object_id=?`。两者都用 `store.ExpectOne` 判断是否恰好改了一行，不加行锁。
  - object 行有一个可以为空的 `idem_key` 列，(owner, idem_key) 上有唯一索引。
  - 迁移脚本按引擎分目录，作为 `store.Migrations` 交给 Open。仓储测试用 `storetest/matrix.Run` 在两种引擎上各跑一遍。
- **Blobs 不需要适配器**：`blob/s3` 和 `blob/localfs` 直接满足 Blobs 端口。checksum 校验和“只在不存在时才创建”（create-if-absent）由 `blob/blobtest` 契约套件强制（D-files-27 第二条）。

### 包与允许的 import

每个包放什么、能 import 什么：

- **`files/domain`**
  - 内容：聚合、值对象、AccessPolicy、PlaceEntry/RemoveEntry/PlanUpload、错误。
  - 允许 import：stdlib、kernel。
- **`files/app`**
  - 内容：每个用例一个类型，构造参数就是它的依赖列表。声明 Atomic/Store/Blobs 端口。负责 ContentHash 与 blob.SHA256 的互转，以及错误映射。
  - 允许 import：stdlib、kernel、blob（只用类型和错误）、files/domain。
- **`files/data`**
  - 内容：Data.Bind、NewAtomic、Enqueuer 端口声明、迁移。
  - 允许 import：stdlib、kernel、store、files/domain、files/app（只用端口类型）。
- **`files/httpapi`**
  - 内容：REST 入口。
  - 允许 import：stdlib（net/http、encoding/json）、kernel、files/app、files/domain（错误和值解析）。
- **`files/job`**
  - 内容：回收处理器。
  - 允许 import：stdlib、kernel、files/app。

```mermaid
flowchart TB
    http["files/httpapi"] --> app["files/app<br/>用例 + 端口 Atomic/Store/Blobs"]
    job["files/job<br/>ReclaimHandler"] --> app
    app --> domain["files/domain<br/>Object / SpaceEntry / PlaceEntry / AccessPolicy"]
    data["files/data<br/>Bind / NewAtomic / Enqueuer"] -. "实现 Atomic/Store" .-> app
    data --> domain
    data --> storepkg["store（PG 或 SQLite）"]
    blobp["blob/s3 或 blob/localfs"] -. "直接满足 Blobs" .-> app
    work["work（main 注入）"] -. "满足 Enqueuer" .-> data
```

### 本节对上游数据的两处取舍

- **比较令牌统一用 `EntryToken`。** 战术 JSON（上游的设计数据）里，用例输入和 Store 签名还写着 `expected kernel.Version`，Store.Entry 也还返回 version。这些写法跟已接受的 D-files-27 冲突，本节按 D-files-27 改成了 EntryToken。Object 行自己的 version 保留，因为 ObjectID 永不复用，不会出现 ABA。
- **决策编号有重复。** 源数据里 D-files-27、D-files-28、D-files-29 各有两条不同的决策。本节引用时按内容区分，建议在汇总决策表时重新编号。
