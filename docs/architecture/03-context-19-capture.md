## 上下文 capture（录制）

capture 负责体验录制：用户打开“体验改进计划”后，把模型调用的上游原始字节和浏览器上传的聊天过程存下来，给管理员查看、标注和下载。行为照旧系统 main 9fe5a2d（#158 收窄后的版本），结构照 arch-round2 3.8，决策是 D-mp48-1 到 D-mp48-12。

它管四件事：

1. **同意**：用户的开关和它的历史（同意账本）。
2. **服务端录制**：每次模型调用存一份，按上游原始字节。
3. **客户端录制**：浏览器每轮上传一份聊天过程。
4. **查看和保留**：管理员列表、下载、标注；超过保留期删除。

没有服务端回放（M47 删除），也没有为续写设计的流、序号、spool 段、段租约和孤儿收养（D-mp48-1、D-mp48-5，第一个提交 `capture drops the stream, tape and spool recording design` 整块删掉）。

### 1. 一份录制长什么样

一份录制是一个不可变的 bundle 加一行索引，按 id 整份写入或替换（D-mp48-1）。

- **bundle**：gzip 的 JSON `{schema_version: 1, events: [...]}`，前端按它回放。事件的字段和种类（kind）与前端的类型表逐字对应，种类表只有一份：`capture/domain/kind.go`。
- **索引行**：表 `capture_recordings`。只有标量：来源（client 或 server）、owner、树、run、开始时间、时长、标题、预览、模型、是否出错、事件数、字节数，加管理员写的 name、notes、regression。
- **完整性**：只有索引行上的 incomplete 原因集合：outside_consent（有事件在同意期外被丢掉）、rejected（有事件被拒）、truncated（超预算截断）、paused（客户端暂停过）。是否出错和这几个原因都从事件推出（`domain.Summarize`）。
- **id**：服务端是 `server:<调用 uuid>`；客户端是 `client:<owner>:<turn uuid>`，重传同一轮就替换它自己。
- **bundle 的 key**：`v2/<开始那天的 UTC 日期>/<id 和 bundle 哈希的前 16 字节>.json.gz`。blob 只能新建，所以内容变了 key 也变；替换时先写新 bundle、再在一个事务里改行，提交后删旧 bundle。

字节放在录制自己的 blob 存储里，不和应用文件共用（D-mp48-8）。

### 2. 同意

- **账本是唯一权威**。`ConsentLedger` 是时段列表，开关真正变化时才追加一段，边界取 max(现在, 上一个边界)，多实例时钟不一致也不会倒退（D-capdom-1、D-capdom-12）。旧 PUT /preferences 在一个事务里写所有开关：版本 CAS、时段和变更 Hint 一起提交，回滚不广播（`capture/data/consent.go`）。
- **按捕获时刻逐条判定**。每个事件按它被捕获的时刻对照账本，同意期外的丢掉并把录制标成 outside_consent。客户端的“标记”类事件（暂停、丢失通知）不带内容，只要用户在那之前同意过就收（`ConsentLedger.Admits`）。
- **同意缓存只用来省事**（D-mp48-6，`capture/app/consentcache.go`）。它让已知关闭的用户的调用直接放行、不录任何东西；缓存过期或读不到，最多是录了再被账本丢掉，不会存下同意期外的东西。规则照旧系统：一条共享订阅，先订阅再冷读；收到 Resync 全部重载；读失败按 100ms 到 10s 退避重试，期间保留上次确认的值；10 分钟没用的条目淘汰；读是临时 goroutine。每次调用先等这个用户的第一次读，最多 5 秒。

### 3. 服务端录制

`capture/app.Sender` 包住 router 用的 `egress.Sender`，不碰任何进程级 transport（D-mp48-4）。每次 Send 是一份录制，事件依次是：

1. `provider_config`：`{model: 目录模型 id, format, base_url}`。base_url 是渠道的 base URL，router 建请求模板时已脱敏，经 `egress.Request.BaseURL` 交给 Sender。
2. `llm_request`（方法、脱敏后的 URL、Content-Type），`llm_request_body`（整份请求体），`llm_request_body_end`。
3. `llm_response`（状态码、安全响应头），然后随调用方读取逐块写 `llm_response_body`，结束时 `llm_response_body_end`；或者 `llm_error`（取消标为 canceled，不算出错）。

**是谁的调用**只看请求：`Target.Owner` 和 `egress.Attempt` 上的树、分支、run、admit key（D-mp48-3）。录制里的 run_id 是 admit key（客户端对这个 run 的叫法），这样前端能把一轮客户端录制和它的服务端调用对上。接管到另一个进程的 attempt 照样录。没有 owner 或没有 run 的请求（渠道探测）原样放行。

**落盘**（D-mp48-5，`capture/app/recorder.go`）：调用在内存里攒，所有在录调用共用 128MB 的 body 预算。单次调用超了就停录 body、写一条 recording_error{truncated}；预算已满时新调用直接放行。调用在响应体结束、Send 出错或请求 ctx 结束时封口，封口后由独立 goroutine 写一次：读账本逐条判同意，写失败按 1s 起翻倍、最多 60s 退避，总共 10 分钟，之后丢弃并记日志。进程关闭时最多等 10 秒，之后取消。没有 spool：崩溃时在录的调用丢失。

脱敏：URL 的规则只有一份，在 `egress/domain/redact.go`（`egress.RedactURL`）：去掉 userinfo，名字里带 key、token、secret、password、credential、authorization、cookie、signature 的 query 参数值换成 `[redacted]`；响应头只留 Content-Type、Content-Encoding、Retry-After、X-Request-Id（`capture/domain/redact.go`）。凭据只在 `egress.Auth` 里，不进录制（D-mp48-11）。

### 4. 客户端录制

`PUT /v1/experience/turns/{turn_id}`，所有登录用户都能用，一轮一份（D-mp48-2，用例 `capture/app.UploadTurn`）。

- turn_id 必须是 UUID；body 上限 20MB。
- 400：整轮读不了（不是 JSON、schema_version 不是 1、没有事件、turn id 不对）。
- 503：同意账本、归属读取或存储不可用，客户端重传同一轮。
- 200：逐条判定，结果是 `{accepted, rejected: {原因: 条数}}`。单条被拒的原因：invalid_event（id 类字段有控制字符或超 200 字节、没有时间）、kind_not_allowed（不是客户端种类；API 请求只收本会话那一次 `GET /api/v1/sessions/{id}` 的历史读取）、outside_consent、thread_not_owned（树不存在、已删除或不是调用者的，D-mp48-9）。整轮开始时间早于保留期时全部记为 expired，不入库。
- 设备时钟用 sent_at 校正：只用来判同意和算行的开始时间（晚于收到时刻就取收到时刻），事件原样保存。

### 5. 查看和保留

管理员接口都在先执行 `identity.RequireAdmin` 的包装后面，非管理员 403 且不读数据（D-mp48-10）：

- `GET /v1/experience/recordings`：按 id、source、run、thread、user、model、regression、errors_only、from、to 筛选，按 (开始时间倒序, id) 排，游标翻页，默认 100 条，最多 500。
- `GET /v1/experience/recordings/{id}/bundle`：原样流出存好的 gzip（`Content-Encoding: gzip`），`download=1` 加文件名；头已发出后出错就中断连接。
- `PATCH /v1/experience/recordings/{id}`：写 name、notes、regression。

回放、附件、分页事件、导出和 client-batches 的旧路径都是 404。

**保留**（D-mp48-7）：只按开始时间过期，默认 30 天。`capture.sweep` 是一个固定去重键的工作项，每个进程启动时加入，跑完把自己排到一小时后（失败也是）：先删开始时间早于截止点的行，再删截止点那天之前每天前缀下的全部 bundle，顺带收掉写了 bundle、没写行的孤儿和被替换剩下的旧 bundle。删会话不删录制。

### 6. 包

| 包 | 内容 |
|---|---|
| `capture/domain` | 同意账本和判定规则、种类表、事件和 bundle、索引行和摘要、上传事件的拒绝原因、响应头白名单。只 import 标准库和 kernel |
| `capture/app` | Consent（开关）、ConsentCache、Recorder 和 Sender、UploadTurn、Recordings（管理员读）、Retention |
| `capture/data` | 同意账本、偏好 Hint、录制存储（`store.DB` 加 `blob.Store`），两种引擎各一份迁移 |
| `capture/worker` | `capture.sweep` 的登记和启动时加入 |
| `host/compat/experience` | 旧 `/v1/experience` 路由，只做协议翻译 |
| `host/wire/stack_capture.go` | 打开录制的 blob、组装用例、给 router 的 sender 套上 Sender |

capture 在第 8 层：它 import egress（包装 Sender）、identity（管理员门）、conversation/domain（树不存在的哨兵错误）、work（工作项）和 blob、store。读树的归属走 capture 自己的单方法端口 `capture/app.TreeOwner`，由 host 接到 `conversation/app.Service`；`capture/worker.Enqueuer` 只能由 work 的 data 实现，登记在 archtest 的 residue（`noWorkTx`）。

### 7. 三种形态

| | desktop | single | cloud |
|---|---|---|---|
| 录制字节 | `<state>/experience-blobs`（localfs） | 同左，或 `--experience-blob-url` 指的 `file://` 目录或 `s3://` | s3 |
| 同意缓存的 Hint | 进程内 | 进程内或 PG NOTIFY | PG NOTIFY |
| 保留期扫描 | 一个工作项 | 一个工作项 | 一个工作项，只有一个进程在扫 |

内存里攒、整份写，没有“只有单机能收养”的差别。录制的 blob 打不开时只告警，不让启动失败（D-mp48-8）。

### 8. 和旧系统不同的地方

- provider_config 不记 endpoint（D-mp48-11）。
- 保留期扫描是一个共享的工作项，不是每个进程各跑一个循环；已在队列里时重启不会立刻再扫一次（D-mp48-7）。
- 列表的 user_id 是新系统的 OwnerID，不是 OIDC sub（D-mp48-10、D-mp48-12）。
- 列表、bundle、标注出现内部错误时不把错误原文返回给客户端，只回 `internal error`。
- 记忆管线在新系统还没跑；它的调用带上 run 之后就会按同一规则录（D-mp48-4）。
