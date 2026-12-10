# 产品级约束与关键取舍

这篇记录会长期约束代码的产品级决定。每条固定四项：

- **选了什么**、**没选什么**、**为什么**、**何时重新考虑**。

数字标明性质：**目标**是设计要达到的值，**实测**是量出来的值，**设定**是代码里的默认值或常量（以代码为准）。设计原则本身见 [principles.md](principles.md)。路径相对模块根目录。

新加一条时照同样的格式写；改掉一条时直接改正文，不留“曾经是什么”的过程叙述。

## 1. 形态与存储

### 1.1 两个二进制，形态靠参数选

- **选了什么**：`cmd/desktop` 和 `cmd/server` 两个二进制。desktop 的形态和数据库固定；server 再看 `--form` 和 DSN 开头（`sqlite:` 或 `postgres:`）。形态和允许的引擎只写在 `host/domain/plan.go` 的 `forms` 表里，表外的组合启动即报错。
- **没选什么**：一个二进制带全部提供方；用 build tag 编出不同形态。
- **为什么**：Go 二进制链接什么只由 `main` 的 import 闭包决定，分两个 `main` 才能让桌面版不带 PG、S3、OIDC、docker 的客户端。build tag 编出的两种结果没法在一次测试里同时测。
- **何时重新考虑**：出现第三种进程形态（比如独立的后台执行进程），或桌面版需要服务端专属的提供方时。

### 1.2 一个部署一个存储引擎，换引擎只支持新装

- **选了什么**：桌面整体用 SQLite；selfhost 默认 SQLite，可换 PG；cloud 只能 PG。换引擎只支持新装部署。
- **没选什么**：桌面内嵌 PG；同一部署里 PG 和 SQLite 并存；跨引擎的数据迁移工具。
- **为什么**：两个库并存会有两套钥匙、跨库写不原子；唤醒通知默认走引擎自己的传输，SQLite 只有进程内，撑不了多实例。迁移工具要单独维护一套跨方言的数据搬运，用户少时不值得。
- **何时重新考虑**：有真实用户需要把单机数据搬到 PG 时，再做一次性导出导入。

### 1.3 单机防多开：锁加本地控制通道

- **选了什么**：进程启动的第一件事（开库、跑迁移之前）是拿状态目录的排他锁。拿到就正常启动；拿不到就经本地控制通道（状态目录里的 unix socket，Windows 上用 named pipe）把启动参数交给老进程，请它开新窗口，收到确认后自己退出。老进程超时不应答（设定 3 秒，`host/app/instance.go` 的 `ControlTimeout`）就提示“没有响应”并退出，绝不抢锁。状态目录默认放本机磁盘，不放同步盘或网络盘。
- **没选什么**：直接拒绝第二次启动；抢锁；允许多个进程共用一个状态目录。
- **为什么**：用户再点一次图标，多半是想要一个新窗口，不是第二个进程。抢锁会让两个进程都以为自己是唯一写者。
- **何时重新考虑**：外壳自己的单实例机制能在开库之前拦住第二个进程、并把参数交给老进程时，可以换掉控制通道。现在老进程收到请求，有隐藏的窗口就显示它，没有就开一个新窗口（`cmd/desktop/windows.go`）；`--headless` 时只记日志。

### 1.4 存活时长与接管

- **选了什么**：进程的存活记录默认 45 秒过期（设定，`host/domain/timings.go` 的 `DefaultTimings`），每 1/3 存活时长续一次。PG 上崩溃后约一个存活时长被接管；正常停机交接在 1 秒内（目标）；SQLite 凭状态目录的锁，重启时立刻接管。
- **没选什么**：更短的 30 秒；把“归谁管”和“活没活”放在同一把会过期的钥匙上。
- **为什么**：45 秒和原来的租约时长一样，用户看到的接管时间不变，续期也更少。30 秒时，二十来秒的数据库抖动就会让实例自停。钥匙不过期、只看存活记录，一个进程只续一行，不用每把钥匙各续各的。
- **何时重新考虑**：多实例上线后，如果接管等待成了用户可感知的问题，按实测重新定。

### 1.5 出网是否拦内网地址按形态定

- **选了什么**：desktop 和 selfhost 不拦内网地址；cloud 拦（目标）。link-local 地址（云上元数据服务所在）在所有形态下都拦（`egress/domain/rules.go`）。网页抓取另有 `--webfetch-allow-private` 开关。
- **没选什么**：所有形态一律拦；所有形态一律放。
- **为什么**：单机用户常连本机或局域网上的上游（比如本地跑的模型服务）；多实例的服务端不该碰得到云上内网。link-local 拦了不会误伤正常使用。
- **何时重新考虑**：cloud 形态实现时按部署环境细化名单。

### 1.6 Redis 只给几个进程共用一个 PG 的部署，单机默认不用

- **选了什么**：唤醒通知默认走引擎自己的传输（SQLite 进程内，PG 用 NOTIFY），什么都不用配。几个进程共用一个 PG 的部署可以配 `--hint-bus-url redis://...` 改走 Redis pub/sub。SQLite 上配了启动即报错；桌面二进制不链接 Redis 的客户端；服务端二进制链接它，但不配就不连 Redis。Redis 连不上时启动失败，运行中断线靠重连后整份重读补齐，不退回 NOTIFY（`host/domain/plan.go` 的 `forms`，`store/hintbus/redisbus`）。
- **没选什么**：Redis 只留在测试里；单机默认部署也要 Redis；Redis 连不上时悄悄退回 NOTIFY。
- **为什么**：负责人的话：“redis 可加，但是暂时给 server 单机的默认部署不想加 redis”。唤醒只是“快来读”的提醒，丢了靠整份重读补，数据和正确性都在 PG 里，所以 Redis 不是第二个存储。悄悄退回会让一个部署的进程分走两种传输，彼此收不到唤醒。
- **何时重新考虑**：有了单独的多实例形态（cloud）时，把 Redis 的放行从 single+pg 挪到那一行；或者单机默认部署也需要跨进程唤醒时。

### 1.7 桌面外壳：Wails v3 和服务端同进程，页面在服务端自己的 loopback 源上

- **选了什么**：`cmd/desktop` 本身就是 Wails v3 应用，窗口跑在主线程，服务端在旁边的 goroutine 里启动和排空。用 Wails 的免 cgo 后端（`purego` 标签：编二进制的地方，e2e 和 `scripts/desktop/build.sh`，各自带上；`Makefile` 为了让 vet、test、staticcheck 编得到 `cmd/desktop`，经 `GOFLAGS` 给它跑的每条 go 命令带上）。窗口直接打开 `http://127.0.0.1:<端口>/`，页面、API、流式响应和 WebSocket 都是同源的普通 HTTP，不经 Wails 的资源服务和绑定。端口按安装固定（`host/domain/port.go` 的 `DesktopListen`，install id 散列到 20000–31999，低于各系统的临时端口段）；被别的程序占着时这次改用任意空闲端口。前端构建产物 `go:embed` 进二进制（`scripts/desktop/build.sh`）。关最后一个窗口只隐藏，进程和运行照旧；从菜单、Dock 或托盘退出时先隐藏窗口、排空服务端，排空完再结束。`--headless` 不开窗口，测试和 e2e 用它。
- **没选什么**：外壳和服务端分两个进程；Wails 的 cgo 后端；页面走 Wails 的自定义协议、API 经资源服务转发；每次启动随机端口。
- **为什么**：同一个进程，开窗口、退出前排空、第二次启动交接都是函数调用，不用再造一条进程间协议。免 cgo 后端让一台机器就能编出所有目标，CI 和本地测试不需要 GUI 头文件，和其余二进制一样是纯 Go。自定义协议不承载 WebSocket（终端、浏览器执行器要用），跨源还要配 CORS，`SameSite=Strict` 的 cookie 也带不过去；同源 loopback 让页面和浏览器里打开时完全一样。浏览器存储按源隔离，端口一变页面存的东西就丢了，所以端口要稳定；按安装散列而不是写死一个，是为了不让所有安装争同一个端口。
- **代价**：Wails 只认字面的 `purego` 标签，而标准库也认它：带着这个标签编，AES、GCM、SHA-256、SHA-512、SHA-3 都不用汇编，换成纯 Go 的通用实现。所以桌面二进制在 TLS 里照旧按 CPU 特性优先协商 AES-GCM，跑的却是查表的软件 AES，对同一台机器上能观测缓存时序的进程不是常数时间；这几种哈希也比汇编版慢。`make verify` 带着同一个标签 vet 和测试服务端的各个包，服务端镜像（`Dockerfile`）不带，用的是汇编实现：两种实现算出的结果相同，但门禁测的不是镜像里跑的那份代码。
- **何时重新考虑**：免 cgo 后端在某个平台上出现 cgo 后端没有的问题时，去掉 `purego` 标签换回 cgo 后端（代码不用改）；要支持 Windows 时，`cmd/desktop` 现在只编 darwin 和 linux（本机执行器 `machine/hostexec` 已支持 Windows），要补的是桌面这一层：控制通道的 named pipe、登录 shell 环境在 Windows 上的读法、安装包。

### 1.8 窗口里做不了的事交给服务端，经 hostui 接缝

- **选了什么**：L0 接缝 `hostui` 定义“服务端自己那台电脑的屏幕”能做的事：用默认浏览器打开链接、把文件存进“下载”、发系统通知、查询和申请通知权限、在文件管理器里显示文件、用默认程序打开文件（后两项还没有页面入口）。规则也在这个包里，由 `Screen` 包住提供方：只打开 http(s)，通知只打开本站的页面，文件只认绝对路径。桌面由 `cmd/desktop` 挑提供方 `hostui/wails`，它调 Wails 现成的 Go 接口；其他形态没有提供方，`Screen` 为空。原生入口 `hostui/httpapi` 的 `GET /api/host-ui` 告诉页面有没有这项能力、通知权限如何，页面据此决定自己做还是交给服务端（`web/src/shared/services/hostUi.ts`）。指向别的站点的链接一律不替换当前页面；要求开新窗口的同源链接（例如云对象的签名链接）也交给服务端，因为窗口开不出新窗口（`web/src/shared/services/externalLinks.ts`）。通知服务起不来（没有 bundle identifier、没有会话总线）时通知报不支持，其余照常，应用照常启动。
- **没选什么**：fork Wails 补 WebKit 的导航、新窗口、下载委托；运行时往 Wails 的委托类里注入方法；换 Tauri；给页面注入一个假的 `Notification`；前端按“是不是桌面”判断；按调用者是不是本机主人再查一遍（只有桌面有提供方，桌面只有一个主人，这道检查在任何形态下都不会失败）。
- **为什么**：Wails v2、v3 在 macOS 上都没有这些委托，上游的 issue 和 PR 还开着；fork 要一直跟上游的安全更新，注入依赖 Wails 的内部类名和 WebKit 的缓存。桌面上服务端和用户在同一台电脑上，这几件事服务端本来就能做，页面只需要一个能力事实。通知是其中最不稳的一项，不能让它拖垮链接、下载和窗口本身。
- **何时重新考虑**：Wails 上游提供了导航、新窗口和下载的策略接口时，链接和下载可以改回在 WebView 里处理；`hostui` 和兼容层的接口可以只留通知和文件。

## 2. 身份与安全

### 2.1 本机门禁：只认本机加启动令牌

- **选了什么**：没有登录系统的形态里，请求必须来自本机，并带上本次启动生成的令牌（也可由 `MOCHY_LAUNCH_TOKEN` 指定）。托管前端时把令牌写进 HttpOnly、SameSite=Strict 的 cookie（`identity/local/cookie.go`）；桌面上这个 cookie 只发给带一次性票据的页面请求（2.4）。要让其他设备访问，只能新增一个身份提供方（内置账号或 OIDC）。
- **没选什么**：关掉认证后任何设备都能访问。
- **为什么**：这是安全取舍，取更严格的默认值。以后放宽只需加一个身份提供方；反过来从宽收紧，会让已经在用的远程访问突然失效。
- **何时重新考虑**：内置账号提供方做好后，selfhost 改用它支持局域网和公网访问。

### 2.1a 多用户登录：照旧系统用 OIDC 和 cookie

- **选了什么**：部署文件的 `auth.enabled` 选 `identity/oidc`。服务端跑授权码加 PKCE 的登录，token 存进 HttpOnly、SameSite=Lax 的 cookie；请求用 `id_token` cookie 或 Bearer ID token 认证，本地验 iss、aud、exp。每个用户一个 Owner，经 `identity_accounts` 由 (issuer, sub) 映射。管理员（`OIDC_ADMIN_SUBS`）只多看全站用量汇总，读、停别人的东西一律是 404。
- **没选什么**：只认 Bearer、由客户端做 PKCE；管理员能跟读、停止别人的 run。
- **为什么**：旧前端和已签发的 cookie 都靠服务端登录，换掉等于所有人重新登录；管理员权限按 docs-1#16 收窄，把名单接到会话读取上会泄露所有人的对话。详见 06-decisions 的 D-mp42-1 到 D-mp42-8。
- **何时重新考虑**：前端改用 Bearer 和客户端 refresh 时；多实例上线时补跨进程的 refresh 合并（D-mp42-3）。

### 2.2 两处为不泄露凭据而定的严格规则

- **选了什么**：渠道的 base URL 拒绝带 userinfo、query、fragment（`model/domain/value.go`、`model/domain/endpoint.go`）；客户端发消息时带的幂等 key 只在同一个 owner 内唯一（`run/domain/values.go` 的 `AdmitKey`），不同用户之间不互相冲突。
- **没选什么**：照原来的行为接受这些地址；所有用户共用一个 key 空间。
- **为什么**：userinfo 里装的是凭据，会被日志和录制带出去；共用 key 空间时，撞键返回的冲突错误会暴露别人用过这个 key。这两处差异很小，以后要改回去也便宜。
- **何时重新考虑**：有合法场景必须在 URL 里带凭据时，改成单独的凭据字段，不放开 URL。

### 2.3 身份提供方停用用户、用户资料

- **选了什么**：身份提供方（IdP）那边停用用户，不自动踢下线；管理员删掉会话记录即时生效。后端不保留 IdP 的刷新令牌。用户资料在首次登录时用 IdP 的资料填空字段，之后在本应用里维护。
- **没选什么**：定时向 IdP 同步用户状态和资料。
- **为什么**：同步要持有长期凭据、要处理 IdP 不可用，换来的只是停用后几小时的差别；管理员手动处理已经够用。
- **何时重新考虑**：有企业部署要求停用即时生效时。

### 2.4 桌面页面的凭据要用一次性票据换

- **选了什么**：桌面的 `identity/local` 带 `RequireTickets`：外壳开窗口前从进程内拿一张一次性票据放进页面 URL（`?ticket=`），服务端用它换 HttpOnly、`SameSite=Strict` 的会话 cookie；没有票据也没有 cookie 的页面请求答 403。票据只在内存里。托盘的“在浏览器中打开”同样带一张票据。启动 token 不出进程。single 形态的本机身份照旧：任何直连 loopback 的页面请求都发 cookie。
- **没选什么**：任何直连 loopback 的页面请求都发 cookie；token 经原生桥交给页面脚本当 bearer。
- **为什么**：端口按安装固定后，同机的任何进程、以及同一台机器上的别的系统用户，都能连上这个端口；只看来源是 loopback，等于把本机执行器（能以当前用户身份跑命令）交给了任何能请求页面的人。同一用户的进程本来就能读状态目录，挡不住也不必挡；别的系统用户读不到状态目录，票据把他们挡在外面。token 交给页面脚本，一次 XSS 就能拿走；票据换成 HttpOnly cookie，脚本读不到凭据。
- **何时重新考虑**：桌面需要被本机以外的设备访问时，凭据要换成正式的登录。

## 3. 数据与行为

### 3.1 会话列表写完马上看得到

- **选了什么**：会话列表在写者自己的事务里更新：每条分支一行，每棵树一个版本号行；写者在事务最后一步只更新涉及的分支，并在行锁下把树的版本号加一。列表流收到唤醒就按树重读；整份重读时比对（树 id、版本号）。
- **没选什么**：写入方先提交、列表由后台异步追上来；写接口返回前等列表追上；靠前端乐观更新。
- **为什么**：异步方案在负载下明显变慢（实测：并发 64 时，运行结束到列表更新，异步方案中位 353ms、p95 1028ms，同事务方案中位 26ms、p95 222ms），并且删除后立刻刷新还能看到被删的会话。等列表追上会把写接口的延迟绑到后台速度上；乐观更新把正确性交给前端。
- **何时重新考虑**：列表的写放大成了写路径的瓶颈时，先量再改。

### 3.2 消息编号和图片输入的默认值

- **选了什么**：每条已提交的消息有一个全局递增的 int64 编号，按提交顺序分配，不复用（`conversation/data/migrations/*/0002_node_no.sql`）。模型目录没声明输入模态的，默认接受图片；声明了的以声明为准（`model/domain/catalog.go` 的 `Accepts`）。
- **没选什么**：按分支各自计数；未声明模态时拒绝图片。
- **为什么**：前端按这个编号比较和排序消息。未知模型默认接受图片，和原有行为一致。
- **何时重新考虑**：前端不再依赖数字编号排序时，编号可以退化成内部字段。

### 3.3 NUL 字符替换，不拒绝

- **选了什么**：字符串里的 NUL 和 JSON 文本里的 `\u0000`，在两种引擎上都先替换成 U+FFFD 再写入，读回来是 U+FFFD，不报错。
- **没选什么**：遇到 NUL 就拒绝写入。
- **为什么**：PG 的 jsonb 拒收 `\u0000`，一条带 NUL 的模型输出或工具结果就会让整轮写不进去，成了毒丸。替换只损失一个不可见字符。
- **何时重新考虑**：有需要保存原始二进制内容的场景时，改走 blob，不放进文本字段。

### 3.4 保留的几条限制

- **选了什么**：以下限制保留，数字都是设定值：
  - 请求体上限。旧系统有上限的接口，新上限不低于它；旧系统不设上限的接口，取一个远大于合法内容的值，只防请求体撑爆进程内存：
    - 发送 20MiB（`host/compat/chat/post.go` 的 `maxBody`）。旧系统的聊天接口不限读取大小（`internal/api/chat.go` 直接解码请求体），只限图片：最多 4 张、单张 5MiB、合计 10MiB（旧 `maxInputBinaryParts`、`maxInputBinaryBytes`、`maxInputTotalBytes`，新 `run/domain/images.go` 同值）。10MiB 的二进制转 base64 约 13.3MiB，再加 JSON 和文字，所以上限取 20MiB，给文字留约 6.7MiB。证据：`TestChatBodyAtOldImageMaximumIsAdmitted` 发两张 5MiB 的图，两张都收下并存储；`TestChatBodyBoundariesThroughHost` 钉住恰好 20MiB 收下、多一字节回 400。代价：图片占满时，留给文字的只有约 6.7MiB；旧系统不限的纯文字请求，超过 20MiB 现在回 400。
    - 智能体、模型、渠道的写接口 16MiB（`host/compat/kit` 的 `MaxWriteBody`）。旧系统这几个接口不设上限，系统提示词的列也不限长，没有现成的合法上界可抄。最大的模型窗口约一百万 token，对应几 MiB 文字，16MiB 留足余量。原来的 1MiB 是新系统自己加的，比旧系统能存的内容小，属于回退，已去掉。
    - 小的修改类接口 1～4KiB（例如偏好设置 4096 字节，`host/compat/prefs/prefs.go`）。其余各接口的上限是各自路由文件里的常量。
  - 已送达或撤回的排队消息，保留 7 天后删除（`inbox/app/jobs.go` 的 `DefaultRetention`）。
  - 每个进程的并发上限：运行 64 个（`run/worker/kinds.go`），各类后台工作 4～16 个。
  - 发图片而模型不收图片时，在准入时就拒。
  - 客户端给的 runId 和原生接口的 key，最长 256 字节，超过回 400（`run/domain/admit_key.go` 的 `MaxAdmitKeyLen`，两条路由共用一个解析器）。旧系统对 runId 只去空白、不限长，这是新加的拒绝；submission_id 在旧收件箱里本来就限 200 字节，照旧。没有这条，超长的 key 会在 (owner, key) 唯一索引处失败，回 500。
- **没选什么**：后台命令跟进（等待命令结果）的并发上限。它保持不限（`run/worker/await.go`）。
- **为什么**：前几条防的是真实会发生的资源耗尽，代价可控。等待命令结果只占一个协程、不占 CPU，设上限反而会让超出上限的那个命令的结果一直拿不到。
- **何时重新考虑**：线上出现因上限导致的拒绝或排队投诉时，按实测调。

### 3.5 体验录制只录，不做服务端回放

- **选了什么**：录制只做四件事：同意开关；出网层上录上游的原始响应；写入客户端聊天流的原始字节；保留期。记忆提取和整合同样录制，渠道探测不录。保留期目标 30 天，到期删除（新系统里落在哪个常量待核实）。删会话不删录制，录制只按保留期过期。
- **没选什么**：服务端回放，以及只为回放存在的录制事件和接缝。
- **为什么**：回放要求所有接缝都能在录像上重演，牵动面很大，用处只在调试。删掉以后接缝少了一批，录制本身更简单。
- **何时重新考虑**：调试确实离不开回放时，在客户端或离线工具里做，不进服务端。

### 3.6 被替换的输出留在历史里

- **选了什么**：重试、换渠道和崩溃接管时，非空旧输出保存并折叠，新尝试另起。旧段只供查看，不参与后续执行。三种形态共用规则，哪些环节不读它、存储及协议见 [interrupted-output.md](interrupted-output.md)。
- **没选什么**：把已经显示的半截内容彻底删除，或把它作为成功回复继续给模型。
- **为什么**：用户需要查阅已看到的内容；放弃的尝试不能影响后续执行。历史保存和流替换同事务提交，刷新后仍然一致。
- **何时重新考虑**：上游提供可验证的请求恢复协议时，再单独调整续写策略。

### 3.7 无焦点分支按用户的默认电脑解析

- **选了什么**：每个用户可以设一台默认电脑（表 `environment_owner_defaults`），只经 `PUT /environment/default` 写；新会话的电脑选择器改的就是它，选了立即保存，新会话的第一条消息把它作为挂载带上。分支没有焦点时：有沙箱用沙箱；没有沙箱时，分支自己挂着、用户仍持有的电脑优先（会话面板或消息带上的挂载就是同意，在线则设为焦点，离线照实报离线），什么都没挂才用生效的默认电脑，在线则直接挂载并设为焦点、钉进分支，不发挂载卡片；`use_environment` 切到默认电脑也不发卡片。部署没有沙箱、用户只有一台电脑时，默认电脑总是它；否则用户从没选过时，默认电脑是本服务端自己的主机（桌面的本机，`OriginLocal`），没有这样的主机就没有默认电脑，报没有焦点。读接口原样返回默认电脑并给出本机的 id，选择器把本机单列一项。先后顺序（沙箱、分支自己挂着的电脑、默认电脑）由 `environment/app` 的 `ResolveWorld.next` 决定，哪台是默认电脑由 `environment/domain` 的 `DefaultMachine` 决定，详见 [default-environment.md](default-environment.md)。
- **没选什么**：默认电脑排在沙箱前面；用默认电脑顶替分支自己挂着的电脑；按形态决定桌面跳过审批；发消息时顺带写默认值；接口把本机投影成空串；每轮动态切换而不写进分支。
- **为什么**：没有焦点时在哪台电脑上干活是用户的设置，和部署形态无关；桌面的本机由数据事实认出，single 和 cloud 不会触发。默认电脑不抢沙箱，有沙箱的部署无焦点解析不变，电脑离线也不会让新会话和子 agent 跑不了工具。设置只有一个写入方。选中后钉进分支，保证文件和后台进程的连续性，跨部署后连不上机器时的失败也是明确、可恢复的。
- **何时重新考虑**：服务端要让默认电脑排在沙箱前面、加按电脑的“总是允许”或部署级默认值时；要在会话进行中改默认值、或者把环境变化告诉 agent 时。

## 4. 渠道与开源

### 4.1 部署渠道可以由多个内部来源提供

- **选了什么**：官方部署背后的渠道在代码里是部署方配置的普通渠道；标签、默认推荐、余额都是通用数据字段。余额挂在渠道上，按用量扣，不过期，不设日限额。直接渠道按目录模型到上游的映射定价。聚合渠道按发布模型定价，内部来源共用这份售价和余额。内外层复用排序与失败决策，各自配置重试和时限。
- **没选什么**：充值收款；为某个中转站写专门的代码；独立的计费系统。
- **为什么**：官方渠道和项目代码互不依赖，项目才能原样公开，别的部署也能配自己的渠道；收款要处理支付、对账和防刷，现阶段投入远大于收益。
- **何时重新考虑**：要做面向公众的付费服务时，计费放在部署侧，不进项目代码。

### 4.2 许可证和公开方式

- **选了什么**：Apache-2.0，带 NOTICE，不要求 CLA。本仓库就是要公开的仓库：原先两个私有库的主线去掉历史和官方部署物料，导入成它的初始提交；公开前又把这里的历史压成一个提交，作者信息一并换成公开的身份，扫描密钥后作为新的根。之后开发只在这里进行。官方部署的物料（部署和发版脚本、运维文档、私有的卫生规则）放在单独的私有仓库。
- **没选什么**：直接公开现有私有库的历史；私有库继续做主线，再用导出脚本定期同步到公开库；更严格的源码可用许可证。
- **为什么**：私有历史里有部署物料和过程记录，逐条清理不如重新起一个干净的根。只有一条主线，就不用维护导出脚本，两边也不会分叉。
- **何时重新考虑**：商业模式要求限制托管使用时，再评估许可证。

## 5. 验收方式

### 5.1 偶发失败按真缺陷查

- **选了什么**：偶发失败的测试单独开一项查根因，只许改产品代码，不许改测试；连续 20 次通过才算修好。
- **没选什么**：加大超时；当作偶发忽略。
- **为什么**：不依赖负载、也不依赖某个引擎的偶发失败，几乎总是真的时序缺陷，而且常常就在用户会走到的路径上。
- **何时重新考虑**：根因确认在测试环境本身（比如共享数据库被别的会话拖慢）时，修环境，不修代码。

### 5.2 性能和多实例要量，不靠推断

- **选了什么**：改到性能敏感的路径时，和原来的实现并排压测：独立的库、同一个固定节奏的假上游、逐字节相同的请求，按多档并发量轮次延迟、吞吐、每轮数据库语句数和往返数。多实例用两个进程共用一个 PG，前面放按请求轮转的代理，跑完整的前端流程，并在回复途中分别 kill 一个实例、给一个实例发 SIGTERM，看回复能不能由另一个实例接着写完。原来实现的数字就是及格线。
- **没选什么**：只看行为对照（回复是否一样）；只在单进程上验证多实例逻辑。
- **为什么**：行为对照只回答“结果一样吗”，回答不了“代价一样吗”；性能回退和只在多实例出现的问题，单进程测试看不到。
- **何时重新考虑**：每轮语句数、往返数这类确定性的计数有了提交进仓库的预算后，门禁改成只按计数判失败，耗时只报告；耗时受机器负载影响太大，不适合直接判失败。

## 子代理以会话保留来源，每次运行分别回报

- **选择**：首次委派记录决定子会话的原父分支；后续自动唤醒和直接续聊保持这个来源。执行 Parent 仍只描述本次调用，不把新 run 挂到已结束的执行上。
- **交付**：显式前台调用返回一次工具结果，后台调用发通知；后续独立运行在结束事务里向原父分支发通知。开始只刷新任务状态。同一 run 对同一父分支只交付一次。
- **身份**：session_id 是长期子会话，task_id 是某次执行。停止一个任务仍只取消该执行及其前台子树，后台工作继续。
- **代价**：复用现有委派行，无新业务表或列；生命周期边界读取来源，结束时批量读后台工作和待处理通知。不增加模型请求循环内的查询。具体规则见 [子代理跨轮回报](subagent-lifecycle.md)。

## 旧 Agent 续聊调用的兼容行为

- **选了什么**：`Agent(session_id)` 忙时按 next_call 投递并立即返回排队回执；空闲仍按前后台参数启动续跑。现有运行保持原回报路径。
- **没选什么**：并发创建同一分支的 run；新增 SendMessage；为每次追加要求重复回报运行结果。
- **为什么**：追加要求是已有会话的新输入，复用持久收件箱即可处理安全边界、结束和自动唤醒竞争。详见[子代理输入](subagent-input.md)。
- **何时重新考虑**：需要面向非子会话的通用 agent 通信时，另定契约。


## 网页搜索和抓取按用户设置，每次调用时解析

- **选了什么**：`WebSearch`、`WebFetch` 在每种形态上都注册，定义逐字固定。由谁来搜（自动、模型自带搜索、托管提供商）、由谁来抓（自动、直接抓取、托管提供商）是每个用户的设置，每次调用时解析；部署配置只给“自动”时的默认。模型自带搜索是另发一次内部模型调用，provider 的搜索 server tool 只出现在这次调用里，命中只取结构化结果。用户的 key 存在服务端，用根密钥派生的 `web-cred` 子密钥加密。规则见 [网页搜索](web-search.md)。
- **没选什么**：在对话请求里内联 provider 的 server tool；按配置注册或不注册工具；桌面专用的配置文件或环境变量；用户自填提供商端点。
- **为什么**：工具定义在缓存前缀最前面，会话将来要跨设备同步，同一个 key 的缓存跨设备共享，所以工具列表不能随渠道、配置、形态而变；内联的 server tool 会随渠道切换改变工具列表，并在历史里留下别家读不了的块。设置放在服务端，三种形态同一个入口；用户自填端点在多实例上等于让用户指挥服务端去连内网地址。
- **何时重新考虑**：provider 能在同一次对话请求里搜索、又不改变工具列表时，再比一次多一次往返的代价。（原先登记的“Responses 协议能调用时，把 OpenAI 的搜索接进模型自带搜索”已于 2026-11-28 完成：openairesponses 的 `web_search` 走同一条内部搜索调用。）

## 会话发现、投递与读取

每个会话用分支 ID 寻址。`Agent` 将创建和首轮任务一起提交。`ListSessions` 发现会话，`SendMessage` 持久投递并允许唤醒，`ReadSession` 读取同一地址的状态和历史。给另一会话发消息不改变它的原父和回报关系。SQLite 与 PostgreSQL 使用相同契约。

## 上下文构建读写分离、压缩纪元内工具只增不减

- **选了什么**：把模型请求的上下文构建拆成写路径 Reconciler 与读路径纯编译器。每轮模型调用前，Reconciler 读取活状态（已选技能摘要、已保存预设目录、云空间身份、记忆片段与当前允许工具集），相对当前压缩纪元（Epoch）及增量日志做 diff，仅将变更作为对 UI 隐藏的上下文条目追加到分支日志尾部（见下一条“上下文纪元与增量是日志的一等条目”）；纯编译器只读已提交日志和内容寻址工具定义快照（CAS），不访问活配置或执行环境。工具描述静态化，同一压缩纪元内工具声明严格只增不减（禁用工具保留声明，经增量通知模型并在执行层硬拒绝、不挂载环境），只在压缩 Re-bake 或不兼容协议升级时开启新纪元清理已禁用工具；记忆上下文钉住统一并入 Epoch 契约；桌面未接云同步前通过 `DisableCloudSpace` 关闭云空间工具与路由，并默认监听 `~/.agents/skills`，前端按 `/capabilities` 显隐云空间与容器页。详见[上下文构建重设计](context-construction.md)。
- **没选什么**：在工具描述中拼接动态技能/预设列表或启动时间；切模式/切预设时直接删除 `tools[]` 声明；把临时提醒抬升到历史头部破坏前缀缓存；在业务代码中按 `FormDesktop` 分叉云空间或技能逻辑；依赖厂商 beta 的增量工具协议。
- **为什么**：各家 Prompt Cache 严格按 `tools[] -> system -> messages` 字节前缀匹配，且主流协议拒绝历史中出现过但 `tools[]` 缺失的工具调用；把易变目录和增量状态放进分支尾部的 Epoch/Delta，把工具定义内容寻址冻结，既保证多轮、重启、滚动发布与未压缩 `fork` 的前缀逐字节稳定，又能并发安全地跨重启恢复；按部署选项与能力事实收敛桌面形态，守住一份代码三种形态与单发版回滚兼容。
- **何时重新考虑**：上游普遍稳定支持不破坏缓存前缀的工具声明增删协议时，可评估在纪元内收缩僵尸工具；桌面接通云空间同步后，再去掉 `cmd/desktop` 的 `DisableCloudSpace` 并接入同步后的云空间标识。

## 上下文纪元与增量是日志的一等条目

- **选了什么**：`ContextEpoch`、`ContextDelta` 是 `conv_log` 自己的条目种类 `context_epoch` / `context_delta`（`wire.ContextEpochEntry` / `wire.ContextDeltaEntry`，载荷加冻结文本 `Text`），和 `Segment`、`Failure` 一样是不占消息编号、不进节点索引、不动叶节点的控制条目；它们闭合路径（推进 `LastClosed`），开着调用时拒写。模型循环直接写入原生条目，导入（`RekeyImport`）原样接收原生条目；旧历史里挂在 `RoleInjection` 节点上的同样载荷永久可读、可原样导入，读方一律经 `wire.ContextEpochOf` / `ContextDeltaOf` / `EntryInstructionsHash`。委派分叉取父分支 `LastClosed` 作日志分叉点，`BranchForked` 事实仍命名其前最后一个消息节点。
- **没选什么**：继续把上下文控制数据塞在消息节点上（每条都占编号、写节点索引、发消息事实、移动叶节点）；把 `FileNotice`、`TodoReminder` 也升为独立 kind（它们是带内纯文本，经通用接缝产出）；在 `Text` 上做 UTF-8 规范化或改动 ADK 返回路径；在导入时将旧格式节点强行提升为原生条目。
- **为什么**：Epoch/Delta 是上下文构造的控制面，不是对话消息；放在节点上要在折叠、编号、叶节点、记忆证据、待办提醒等处逐个特判。日志早已承载非节点控制条目，`Forked.At` 和 `Segment.UpTo` 本来就是物理坐标，提升后读侧统一走提取器。按两阶段发布（先上线只读版，再开启原生写入与导入），确保回滚窗口内上一版仍能完整读取并续跑。
- **何时重新考虑**：需要按上下文条目单独统计或建索引时；或者 Prompt Cache 不再要求冻结文本留在提交时的位置时。

## 手动切渠道标记不健康、快速重试收口为固定静默探活

- **选了什么**：运行中用户手动切换渠道（含“立即切换至下一渠道”和“指定渠道”），除本机/路径故障与部署自身存储故障外，均将当前渠道标为 suspect（30 分钟观察期；若为聚合官方渠道，同时标记当前活跃内部源）。观察期内被标为 suspect 的渠道在存在健康替代且未被用户显式指定时，外层与官方渠道内部统一执行固定 1 次快速重试（共 2 次请求，受 `max_retries` 约束）的静默探活：从 `RetryPolicy` 移除 `suspect_retries` 可调项，探活期间普通失败不发送 `run_retry`（保留慢首字与电脑断连提示），探活全败自动切换后保留折叠的 `provider_fallback` 提示。前端在慢首字提示与刚切完渠道等待新首字期间保留三点等待气泡。
- **没选什么**：保留可调的 `suspect_retries` 字段；自动慢首字切走（`SlowTTFTAuto`）也标记不健康；探活失败切走后连折叠切换提示与错误详情一起吞掉。
- **为什么**：用户手切意味着当前渠道已令人不耐烦，标为 suspect 代价极低（任意一次探活成功即自动清除）；将快速重试收口为固定 2 次静默探活，可防止可调次数拉长静默黑屏，并消除 0.5 秒闪现红字和无效按钮的视觉噪音，同时保留折叠切换记录的可观测性；保留慢首字与切渠道后的三点等待气泡，维持模型正在生成的视觉锚点与气泡平滑展开动效。
- **何时重新考虑**：若未来引入后台独立主动健康检查替代请求内探活时，可再评估是否把 suspect 渠道改为直接跳过而非请求内探活。

## provider 私有状态绑定端点，回放状态不进客户端副本

- **选了什么**：每条模型回复都带一个端点指纹（消息级 Extra `protocol_endpoint`，`originModel` 写入）。指纹是格式名加上配置决定的地址（设了完整端点模板就用模板原文，否则用 base URL）的摘要。回放前，origin 相同而指纹不同的消息，provider Extras 整体剥掉；没有指纹的旧消息只按 origin 判断。注册 codec 时可以把键声明为 runtime-only（`wire.RuntimeOnly`）：这类值存在 `Extras.Runtime` 一节，客户端副本（`Node.Public`）不带，NUL 清洗和上下文前缀哈希照常覆盖。端点指纹和 Responses 的回放骨架是 runtime-only 键；已有的 provider 键不变。
- **没选什么**：把端点并进 origin（会改变所有存量消息的匹配）；把指纹塞进已有键的值里（改变值形状，上一版解码失败）；对所有已有键一并在客户端副本里隐去（改变接口输出，单独决定）。
- **为什么**：origin 只有渠道和模型，渠道原地改地址后，签名和加密推理会被发到新地址。Responses 的骨架带完整的推理密文和正文副本，客户端用不到，随消息详情下发只会让体积成倍增长。新增的一节和新键都可以回滚：上一版读到会忽略。
- **何时重新考虑**：决定已有 provider 键是否也只给运行时用时；渠道配置里出现会改变地址、却不在格式加 base 或模板里的项时。

## Responses API 无状态接回

- **选了什么**：openairesponses 是 `model/data/protocol` 的一行，建在官方 SDK openai-go 的 `responses` 服务上（当时只引这个子包；Chat Completions 行上线后，两行共用 openai-go 的根包），SDK 不重试、不读环境变量，base 缺省时显式给官方地址。每轮发完整历史、`store:false`，不发 `previous_response_id`、`conversation`、`background`，渠道参数不得覆盖协议管理的字段（构造时拒绝，失败可切到下一候选）。流式请求用 SDK 发出、拿原始响应体，分帧由自写的 `sseReader` 完成，事件由状态机消费：可见内容只走 `Content`、`ReasoningContent`、`ToolCalls` 三个字段（多段之间空一行，按输出顺序），每段文字只交付一次；`completed` 带用量、结束原因和骨架；`incomplete` 只认 `max_output_tokens`（length）和 `content_filter`，其他原因按中断报错；`failed` 先交付用量再报错，保留上游错误码；没有终态就断流按中断报错；不认识的事件和条目类型记日志后忽略。回复的条目按顺序存成 runtime-only 骨架（推理的 id、摘要、密文；正文的 id、status、phase、带类型的内容；函数调用在本轮的序号），同 origin、同端点时原样回放，函数调用的 id、名字、参数取已提交的 `ToolCalls`。非流式失败带用量时用 `app.UsageError` 交给结算。
- **没选什么**：eino 的 AgenticMessage 路径与 agenticopenai（流式丢密文、出错不停、没有 phase，还要桥接到 schema.Message）；统一适配器库（比较过的 8 个都不满足无状态回放、出错保用量或注入 `*http.Client`）；`previous_response_id` 的有状态模式（会话能分叉、编辑、跨渠道切换，服务端链跟不上，计费也不省）；把正文和推理拆成 `AssistantGenMultiContent` 的 part（实时展示、压缩、记忆提取只读三个字段，跨格式回放会在本地报错）。
- **为什么**：线上的 GPT 模型只绑了 Responses，新系统切换后它们都没有候选；ChatModelAgent 只依赖 eino 核心的模型接口，冲突在消息结构和有状态模式，都能在协议行里解决。私有状态放进消息级 Extra，跨端点由 `originModel` 整体剥离，不会把密文发错地方。
- **何时重新考虑**：要在界面上按条目分块展示、或表达正文和工具调用的交错时；某个必用模型只能走后台模式时；openai-go 的 SSE 解码修好上述两处时，可以去掉自写分帧。

## Claude 行建在官方 SDK 上，思考按块原样回放

- **选了什么**：anthropic 是 `model/data/protocol` 的一行，建在 anthropic-sdk-go（v1.56.0）的 message 服务上，SDK 不重试、不读环境变量，base 缺省时显式给官方地址；eino-ext 的 claude 适配器和本地 fork 删除。请求的线格式不变（渠道参数按键排序设置，字节稳定）。流式请求用 SDK 发出、拿原始响应体，和 Responses 行共用分帧器和读流循环：第一个带结束原因的帧才算回复完整，之前流断按中断报错；终态之后到 message_stop 或流尾，只收用量和错误。错误事件的报错带原始 data，分类沿用今天的标记。回复的思考：常见的单块回复照旧只存签名；其余（多个思考块、被屏蔽的思考、只有签名的思考、非常规顺序）按块顺序存成 runtime-only 的 `claude_blocks`，同 origin、同端点原样回放，回放前核对块的结构和调用；回放不了的回复记 Lost，请求时它和更早的回复都不发思考。Generate 仍是流式收集，中途失败、被取消或超时都带已报的用量结算。
- **没选什么**：保留 SDK 自带的流解码（缺尾部空行时丢最后一个事件、只发 data 的上游拿到 0 帧，截断和完整在流尾分不开）；升到 SDK 的新版本（这次用不到新类型，新版的 tracing 还要另外关掉）；按条丢弃回放不了的思考（会在历史中间留洞，按文档被拒）。
- **为什么**：fork 的三处补丁（数据竞争、关重试、web_search）都是因为 eino-ext 的转换层，不是 SDK；官方文档规定思考块被改动、重排、部分丢弃都返回 400，整轮不发是允许的，旧做法把多个块的签名拼在一起。和旧行为相比的变化逐条列在这一行的 PR 描述里，负责人 2026-11-29 确认。
- **何时重新考虑**：要换成自己写的最小客户端时；升级 SDK 时（构造服务要加 `option.WithoutOpenTelemetry()`）；Anthropic 改变思考块回放规则时。

## 原生事件流按 profile 协商，profile 3 即 AG-UI 1.0

- **选了什么**：`GET /branches/{id}/events?profile=3` 经 `internal/agui` 写出 AG-UI 1.0 的流：RUN_STARTED 声明 `protocolVersion` 为 `1.0`，run 的会话、执行、预设、模型、开始时间和续传游标放进 `mochy.*` metadata，`mochy.profile` 为 3；事件的 `contentAt` 写进标准 `timestamp`，`previousContentAt` 放进 metadata；本服务端自己的 CUSTOM 一律带 `mochy.` 前缀并总带 `value`；用户停止以 `RUN_FINISHED` 的 cancelled outcome 结束。每条连接打开它要接着写的东西、关闭它打开过的东西：续传先补发游标处仍开着的 START，撤回一轮之前先关掉这一轮开着的东西。不带参数仍是 profile 2，编码不变，冻结口径（旧日志逐字节，新日志逐调用、按最终展示）见本条后文。`image_content` 的值在 profile 3 里用 `message_id` 指它的消息，和其他 CUSTOM 一致。工具结果的展示资料（`tool_result_metadata`）在提交结果的同一事务里紧跟它的 TOOL_CALL_RESULT 写入；profile 3 把两者写成一条 TOOL_CALL_RESULT，用资料那一块的游标：图片按节点里的顺序作为签过名的 url 图片分片跟在文字后面，签不出的图片不出分片，其余展示资料整个放在 `mochy.display` 下，和历史接口里这个节点的 `display` 同形。出口只在 Follow 已经拿到下一块时（`FollowItem.More`）才把结果压一下看下一块，不为合并等待写入；下一块不是这个调用的资料（旧日志、停止的 Seal、换代、续传的 live 游标正落在结果上）时，结果用自己的游标照旧写出，资料照旧是 CUSTOM。网页请求 profile 3，每条连接一个读取器（`web/src/shared/api/sse/mochyProfile.ts`）：按 RUN_STARTED 判断 profile，profile 2 的事件经 `upcast` 升级成 1.0，再由不认识 Mochy 的通用层（同目录 `agui.ts`）按 1.0 的必填成员校验；流的处理只收 1.0。`internal/run/sse` 的 `TestProfileStreamsForTheWebClient` 写出几条流在两种 profile 下的帧，网页的测试拿它们钉住 `upcast` 和"两种 profile 得到同样的对话"。存储的事件 JSON（`internal/runevent`）不变；profile 2 和兼容层的旧前端流按这个口径冻结：旧日志逐帧、逐字节一致，新日志逐调用一致、最终展示一致。新日志里唯一的差别是批量结果（接管、停止时关闭多个调用）从先写全部结果、再写全部资料，变成每个结果紧跟自己的资料，也就是旧后端的顺序；各客户端都按 `tool_call_id` 挂资料，画面不变。没有客户端的 `execution/sse` 删除，e2e 改读分支的流。
- **没选什么**：先发网页、再整体切换服务端输出；把私有字段留在事件顶层；把逐消息用量、思考耗时、停止原因从 CUSTOM 搬进各结束事件的 metadata；现在开放标准的 POST RunAgentInput 入口；用社区 Go SDK。为合并的工具结果另开 profile 4；把展示资料拆成多个扁平的 `mochy.*` 键；保留提交后补发资料，或在 profile 2 和兼容层的出口缓冲、重排批量结果。
- **为什么**：网页单独部署，旧标签页只在 chunk 加载失败时才刷新，连到新服务端的旧页面是常态，只有按请求协商才能让它们一直拿到原来的编码，读旧日志时逐字节相同。1.0 是封闭对象，未知顶层字段会被标准客户端剥掉，带前缀的 metadata 和 CUSTOM 是规范给扩展留的位置；停止不是失败，规范给了 cancelled outcome。1.0 的 HTTP-SSE 绑定不做续传，续传是本服务端的扩展，所以续传的连接自己补齐开闭，标准消费者看到的每条连接都完整。资料和结果同一事务写入，进程崩溃、失去 fence 或提交 ack 丢失时流上不会留下有结果没资料的调用，也不多一条语句；1.0 的 TOOL_CALL_RESULT 自己生成 tool 消息、只有它一个写者，展示资料又是一个整体，放在一个键下，实时和历史共用一个解析函数。合并的工具结果不另开 profile 4：网页从 profile 3 的第一版起就同时读合并和拆开两种形式（读取器随 profile 3 一起发布），线上从来没有只认拆开形式的 profile 3 读取器；profile 3 上线以后，形状再有改动就要开新的 profile。
- **何时重新考虑**：服务端每条 profile 2 连接记一行 `run/sse: profile 2 stream` 日志；不再出现时，删掉 profile 2 的写法和网页的 `upcast`（旧录制回放仍需要时保留 `upcast`）；要给第三方客户端开放标准入口时，另起 POST RunAgentInput 的绑定。

## Chat Completions 系和 OpenRouter 建在 openai-go 上，流读到底

- **选了什么**：openai、deepseek、ollama、newapi 四种格式和 openrouter 共用一行，建在 openai-go 根包的 chat completions 服务上（Chat Completions 只在根包里），SDK 不重试、不读环境变量，base 缺省时显式给官方地址；eino-ext 的 openai、openrouter 适配器和本地 acl fork 删除。OpenRouter 是这一行的方言：一个 reasoning 对象代替 effort 和家族开关，回复的 reasoning_details 存下、下一轮发回，每条的字段值和顺序都是上游发来的（存储和发送时 JSON 会被压紧，`<`、`>`、`&` 写成转义，值不变），出图存成图片 part。
  - 请求：渠道参数按字面顶层键、字符串值整键覆盖，压过家族字段和输出 schema；OpenRouter 的 reasoning 对象和搜索的 web 插件压过渠道参数；Stream 由 SDK 强制 stream；历史的推理文字照旧回放。
  - 回复：流用共用分帧器，一直读到 `[DONE]` 或流尾，终因之后到的内容照收（Chat 协议不保证终因在最后）；见过 `[DONE]` 或终因才算完整。每帧先交用量，再判错误：顶层 error 是对象或非空字符串、或终因为 error，都带原始 data 报错。工具调用片段带着上游的 index 原样发出，由下游拼接。HTTP 错误文本：标准错误体保留上游 message，其余显示原文。
  - 用量：每个计数都读原始 JSON，四行一套规则。
- **没选什么**：OpenRouter 自家的官方 Go SDK `OpenRouterTeam/go-sdk`（v0.9.143，Speakeasy 生成，beta）。读过它的源码（`chat.go`、`models/components/chatrequest.go`、`chatresult.go`、`chatstreamchunk.go`、`chatstreamdelta.go`、`types/stream/stream.go`、`internal/config/sdkconfiguration.go`），它在类型层和传输层都碍事：请求放不进额外的顶层键（渠道参数）；响应丢弃没建模的字段，Chat 返回的 `choices[].message` 没有 annotations 字段，流的 delta 里没有 images；plugins 遇到未知 id 解码失败；流的事件有 `RawValue()`，但拿不到原始 HTTP 流。另外两家：ollama 的官方 Go client 对应原生 API，这一行走的是它兼容 OpenAI 的端点；DeepSeek 没有官方 Go SDK，文档指向 OpenAI SDK。所以“各家官方 SDK”在这一行取协议本身的官方 SDK（负责人 2026-11-29 确认这个读法）。SDK 自带的流解码也没用：顶层 `"error":null` 就停、缺尾部空行时丢最后一个事件、截断不报错。
- **为什么**：fork 的两处补丁（Generate 里保留 annotations、读错误前先交出缓存的用量）都是因为 eino-ext 的转换层；自己分帧之后，用量逐帧发出，注解从原始 JSON 读，fork 就没有存在的理由了。和旧行为相比的变化逐条列在这一行的 PR 描述里，负责人 2026-11-29 确认。
- **何时重新考虑**：OpenRouter 的 SDK 能透传未知字段、交出原始 HTTP 流时；要换成自己写的最小客户端时；OpenRouter 文档写明流式 reasoning_details 要按 index 合并时（现在按到达顺序追加，是旧客户端的语义）。

## Gemini 行只用 genai 的类型，自己收发

- **选了什么**：google 是 `model/data/protocol` 的一行，只用 genai（v1.70.0）的类型：请求的 Content、Part 和各个配置类型，回复的 grounding 网页、FinishReason、BlockedReason，错误值 `APIError`；顶层请求体和回复的投影是行自己的。eino-ext gemini 和 genai 的客户端都不用了，eino-ext 从 go.mod 删除，archtest 不再把它当作 eino。
  - 请求：生产路径上消息映射和思考参数与旧客户端相同，其余差异逐项见 PR 描述。签名放回：历史里只有消息级的三个 `gemini_*` 键，值依次是 `[]byte`、`[][]byte`、`map[string][]byte`，请求也只读这三个键；直接输入里调用和 part 自己 Extra 上的签名、base64 字符串形式的消息级签名不再发出（旧客户端照发，origin 校验也管不到）。每条回复的第一个调用拿不到自己能发出的签名时（别的来源产出、上游漏签、旧系统导入后没有 origin），发占位值 `skip_thought_signature_validator` 的标准 base64（经 genai 的 `Part.ThoughtSignature` 字节字段写入，与真签名相同），后面的调用保持原状，不判 turn（向同一 origin、同一端点回放时字节不变），对 Gemini 行的所有模型统一生效（负责人 2026-11-29 确认；实测与未核实明细见 `docs/knowledge/model-protocols.md`）。经 WithTools 绑定时不再隐含 toolConfig AUTO，这条路生产上没有调用方。编码照旧经 map（键有序、末尾换行、转义 HTML），渠道参数按字面顶层键、字符串值整键覆盖。请求体里的数字（函数参数、工具结果、工具声明和输出的 JSON schema）都按 UseNumber 解码，保留原写法和精度。行自己设 Content-Type、key 和 `User-Agent: Mochy` 三个头，不读环境变量，base 为空时用官方地址。2.x 出图模型不发函数声明，调用选项传来的也算；判断时模型名转小写、去掉首尾空白、取最后一段路径，规则仍是旧客户端的“以 gemini-2 开头且含 image”。
  - 回复：流和 Generate 共用一个逐块处理函数，按用量、错误、被拦截的 prompt、第一个候选的顺序读，候选按需逐层解码，part 一次解进行自己的投影，各字段用到时才解。流用共用分帧器读到底（流首的一个 UTF-8 BOM 按 SSE 规范去掉，四行都一样），见过有效的终因才算完整；草稿图只看 thought 和 inlineData，其余字段（数据、签名、文字、调用）都不读，连同签名丢掉，流式也一样；调用用 crypto/rand 起 UUIDv4，序号贯穿整条流。签名的写入沿用旧客户端的规则，差别只随草稿图而来：旧客户端只在 Generate 时丢草稿图，流式时把它当作输出图，连同签名留下。放回见上一项。HTTP 错误是 genai 的 `APIError` 值，按它的规则构造，各入口都不加前缀，分类读 egress 观测到的正文（前 64 KiB）；流式要求 `text/event-stream`。
  - 用量：PromptTokens 计入 `toolUsePromptTokenCount`（负责人 2026-11-29 确认），思考计入输出一次。模拟流第一帧就带用量。
  - 三种形态共用同一条路径，不改表；每次 attempt 多出的语句、事务和往返都是 0。
- **没选什么**：直接包 genai 的客户端（原先的共识）：流里的错误事件变成空回复、注释行让整个流失败、截断当成功，拿不到原始 body，构造客户端就读环境变量；要截下 body 只能在 transport 里旁路，而 genai 还在迭代一份它看不到的流。用 genai 的回复类型整体解码：`1e2`、`1.0`、非 RFC3339 的 createTime 今天能过，改后会失败，用量卡在 int32，草稿图的坏 base64 会让整条回复失败。照发 `x-server-timeout`、genai 的 UA 和 `x-goog-api-client`：前者生产上从没发过（ctx 没有 deadline），后两者等于冒用 genai 客户端的身份。也不用 Go 的默认 UA：它只说明是某个 Go 程序，和匿名脚本混在一起；这一行发 `User-Agent: Mochy`，如实标出发请求的应用（负责人 2026-11-29 定，其他行以后统一成同一个值）。占位签名不发字面文本（标准 base64 解码器会拒字面文本）、不按 turn 过滤（会破坏前缀字节稳定性）、不按模型名或版本分支（守通用底座原则）。
- **为什么**：流里的事件和错误要到我们自己的循环里，才能判截断、带着原始错误分类；HTTP 和分帧本来就和其他几行共用。负责人要求尽量用官方 SDK、碍事时再不用：genai 的类型照用，碍事的只是它的客户端。代价：HTTP 和分帧由我们维护。单个事件上限 64 MiB，计的是整个事件。2026-11-29 唯一一次流式出图里，图（按 base64 写）和它的签名在同一个事件里，事件是原图的约 4.2 倍（图 420,181 字节，事件 1,772,395 字节）；比例不变的话，一个事件装得下约 15 MiB 的单张图。这么大的图没测过，签名是否随图按比例变大也不知道。只走 generateContent 的出图模型读整个回复，不受这个上限。有两处新的拒绝：MIME 严格校验，不规范却能用的中转会因此失败；没有终因就断开判中断，不发 finishReason 的中转每次都会失败。占位签名换取恢复由首个调用缺签名引起的 400，代价是官方文档所称的效果下降及可能以 `MALFORMED_FUNCTION_CALL` 结束，且 2.x 与走 google 格式的非 Gemini 模型未实测（若不接受占位则是新的 400 风险）。
- **照旧保留的已知缺口**：流式时不在调用上的签名会离开它原来的 part，图片的签名回放时落到配文上（Google 的图像文档要求每个 part 原样返回签名，“只影响效果”这一点不保证）；thought 的签名与输出 part 在同一个候选里时可能丢；不使用上游的 `functionCall.id`；搜索的域名过滤不生效；回复里的未知字段被丢弃；按 principles 4.13 只对齐最新一代，2.x 模型照旧收到 thinkingLevel，属于旧模型受影响。
- **何时重新考虑**：genai 的客户端能交出原始流、不读环境变量时；要换成自己写的最小客户端时（类型也一起换掉）；Google 改变签名或用量的规则时。和旧行为相比的变化逐条列在这一行的 PR 描述里，负责人 2026-11-29 确认。

## 流式用量合并：输出与思考按最新快照整组替换

- **选了什么**：流式用量折叠（`model/app.MergeUsage`）改为输入、输出双侧对称按最新有效报告整组替换。带输入数的帧照旧整组替换输入、缓存明细和总计；带输出或思考数的帧整组替换输出与思考明细，不再跨帧取最大值。空帧和单侧帧保持另一侧不变；不带输入的帧若把输出或思考改小，先清掉先前留下的总计，末尾统一保证总计不小于输入加输出，其余不带输入的帧继续保留早先高于输入加输出的总计。五条协议行不改代码，三种部署形态共用同一条路径，不改表，额外语句、事务和往返均为 0。
- **没选什么**：
  - 将输出与思考分开按正值各自替换，或仅报思考的帧保留旧输出：都会在输出侧跨帧混拼两张快照，导致 `billable()` 在思考修订归 0 或大于旧输出时误判为分列思考并重复计费。
  - 在协议行缓存到流尾再交用量，或在协议解码层记录历史最大输出以拦截晚到的开始事件：前者破坏断流部分结算且拦不住经中转转发的流，后者把跨帧状态和隐式最大值规则带进协议解码层，违背单一规则主人原则。
  - 整结构体覆盖：会破坏双侧拆分的流和晚到的纯输入缓存修订帧。
- **为什么**：全部五条协议行的流式用量都是累计快照或终帧全量，不是增量。一次流式出图实测中，`STOP` 终帧把 `thoughtsTokenCount` 从 1626 向下修订为 447、`totalTokenCount` 从 1955 修订为 776（`candidatesTokenCount` 保持 321）；中转也可能在输出侧先估后改。旧后端 `mergeStreamUsage`（及本仓库原 `MergeUsage`）当时假设“输出只增不减”才对输出与思考保留最大值，导致终帧回落时按中间峰值多计输出（主规则变更为“按最新报告替换”已由负责人 2026-11-29 确认）。
- **已知代价**：以下取舍由实现方在单函数对称规则下直接接受、交付时一并告知——晚到的开始事件若带正小值输出会按该快照回落（带 0 则保留原输出）；含正输出的后续帧若思考数为 0 会将思考归 0；仅报思考的帧整组替换输出侧；不带输入且向下修订的分列思考帧因清零旧总计无法再识别另报思考；纯输入或全零帧不清空已有输出，中途断在回落前按断前快照结算。
- **何时重新考虑**：如果将来接入跨多次 HTTP 请求自动续写（如按续写令牌分段，跨段用量为增量而非累计快照），须在请求编排层分段累加；如果生产实测出现结算后晚到开始事件带正小值输出的中转，再依据实测证据评估协议事件处理。

## 模型调用取消总时长预算（max_elapsed），只按首帧与空闲超时约束

- **选了什么**：从 `RetryPolicy` 与调用限制逻辑中移除 `max_elapsed` 及路由/来源总预算超时（`errRouteTimeout` / `errSourceTimeout`），模型请求只由首帧超时（`first_frame_timeout` 与外层路由策略首帧红线/慢首字）和流内空闲超时（`idle_timeout`）约束。旧部署配置若仍写着 `max_elapsed`，启动时记录告警并忽略，不阻断启动。
- **没选什么**：保留 `max_elapsed` 并调大默认值；加载旧配置时直接报错拒绝启动。
- **为什么**：模型生成总时长随输出长度增长，固定总时长上限会把正常输出中的长回答中途截断，重试又从头生成并再次撞墙，甚至耗尽整链预算来不及切换备用来源。真实需要拦截的故障只有两类——迟迟不出首帧（首帧超时）和流中途卡死（每块重置的空闲超时）；正常回答长度已由 `max_output` 兜底。启动时告警并忽略旧键既保住旧配置平滑启动与回滚，又避免运维误以为该限制仍然生效。
- **何时重新考虑**：若外层调用需要整轮硬截止时间，由调用方通过 context deadline 表达，不用固定总时长截断正常输出的模型流。

## 同轮工具调用按顺序写串行屏障调度

- **选了什么**：在 `tool.Traits` 引入必选三态字段 `ConcurrentSafe`（注册期拒绝 `Unset`，并禁止 `DeferQuestion` 声明 `ConcurrentSafe: Yes`；运行时 `TraitsOf` 对未声明值按 fail-closed 视为不可并发）。`internal/run/app/loop` 用按段划分的调用顺序屏障替代旧的 `queueAsks`：连续的并发安全工具组成并发段继续并行执行；任意非并发安全工具（`Edit`、`Write`、`exec_command`、`write_stdin`、`TaskStop`、`cloud_pull`、`cloud_push`、`delete_object`、`use_environment`、`query_environments`、`AskUserQuestion`、`memories_add_ad_hoc_note`）作为串行屏障，等前一段全部落库后再按调用序独跑并落库，完成后才放行下一段。同步配套五项语义：
  1. `exec_command` 一律串行，不做命令字符串只读猜测；更新工具描述移除“单条消息并发跑多条独立命令”的旧引导，说明同轮按序执行与 `yield_time_ms` 用法，不升 `CompatVersion` 以保持存量纪元 Prompt Cache 稳定。
  2. `use_environment` 触发挂载审批（`ActAsk`）时，在同一次 `RecordResults` 事务中将后续开放且依赖环境 World 的调用（含本地 `Read`，不含 `Read("space:/...")`）原子关闭为 `TextEnvSwitchPending`；允许继续的非 World 调用在前序 `use_environment` 未解决（开放待批或未成功且无后续成功切换）时拿到空 World，防止超长输出溢写到旧焦点环境；依赖 World 的调用在同步失败（如机器离线）后仍照常在当前焦点执行。接管旧版本已提交拒批结果但仍开放后续 World 调用的批次时，结合持久化审批结论一并阻断后续 World 调用。
  3. 后台可转交的 World 工具（`cloud_pull`/`cloud_push`）在起后台协程前以只读方式执行 `envapp.PinWorld` 固定目标环境身份（不提前触发默认机器自动挂载或写分支），固定失败即在前台终止，固定沙箱在首次文件操作前已消失时显式报错不静默回退默认沙箱；`use_environment({})` 按 `callExec` 派生确定性容器键保证崩溃重放幂等。
  4. 执行记录按段惰性接管（`AdoptExecs`），崩溃接管时结合 `HasExec`、合并存在性的 `ReadResult` 与目录级历史特征查询执行六条规则：未触达写屏障的后续调用安全重派，已接管但中断的写屏障阻断后续普通调用与未准入委派，已运行中的委派（即使工具已禁用）继续等待其真实结果。
  5. 批次进行中触发 `send-now` 时，`sendNow` 通道对整批只关闭一次，后续段中可转后台的调用启动后立即提交后台回执并释放闸门，以免逐条阻塞前台等待 `yield_time_ms`。
- **没选什么**：保留全部写工具无序并发；靠解析 shell 字符串猜只读命令；按单文件路径加细粒度锁替代调用序屏障；为 `exec_command` 新增 `run_in_background` 参数。
- **为什么**：同轮 `Edit -> Edit`、`Edit -> Read`、`Edit -> exec_command`、`Write -> Grep`、`query_environments(scope=all) -> query_environments(id)`、`use_environment -> Read/Edit` 与 `cloud_pull(background) -> use_environment` 都存在确定的状态顺序依赖；以 `ConcurrentSafe` 配合分段屏障既保留纯读与多子代理扇出的全部并发度，又保证所有状态写入严格按调用序可见；单工具与纯读并行回合数据库语句数、事务数与 PG 往返数均为 +0。滚动发布或回滚到不支持按段惰性建行的旧版本时，需在切流前排空进行中的多工具开放批次，或先上线具备顺序屏障与接管兼容的过渡版本再开启惰性建行。
- **何时重新考虑**：若未来引入结构化的只读命令工具或需要跨多个独立沙箱并发跑命令时，可在不破坏同环境调用序的前提下按显式能力另行评估。

## 流中断与长度截断保留完整工具前缀（Partial-Stream Salvage）

- **选了什么**：在协议层（Chat/OpenRouter、Anthropic Messages、OpenAI Responses、Gemini）通过内部帧 Extra `_mochy_stream_split` 向 `model/app` 输出按原始调用序切分的 `StreamSplit{Keep, Remnant}`，在 `model/app` 内即时剥离绝不入历史；`model/app` 作为路由决策唯一主人，只在 `AllowSalvage == true`、非用户取消/手动切渠道、非安全过滤且判决为 `Retry`/`Switch`/`Stop`（排除 `domain.End`）或 `length` 结束时封装 `Salvage{Split, NextRoute, Fallback, StopErr}`；`run/app/loop` 在单次 `CommitRound` 事务内按 `[M2(Remnant, Incomplete, Superseded)?, M1(Keep, Complete)]` 顺序落盘并同步调用 `Router.SaveRouteIn` 持久化 `RouteState`（重试计数 `Calls`、聚合渠道 `Inner.Calls` 或延迟停止 `Stopped`），随后走原有写串行屏障执行 `M1` 工具并从工具结果后继续请求模型；同步在 `msg/wire` 引入泛型 `Codec.SyncCallIDs`，对重复调用 ID 写入新 `gemini_call_sig_list` 的同时按最终公网调用 ID 双写旧 `gemini_call_signatures` 以保障回滚兼容；原生流以 `?profile=3&remnant=1` 协商下发 `mochy.round_remnant`，对旧客户端翻译为 `round_discard` + 重放序列。
- **没选什么**：把半截流继续作为整轮失败丢弃重跑；只靠纯文本续写（跳过工具执行）恢复前缀；把 `M1` 排在 `M2` 之前（会导致 `M2` 夹在 `M1` 与工具结果之间破坏相邻不变量）；在 `run/app/loop` 里硬编码具体协议签名键名；为 `RouteState` 或 `round_remnant` 新增数据库表或迁移。
- **为什么**：长工具调用轮次（如连续生成多个文件写入/编辑调用）在最后一条调用或尾部文本断流/触顶 `max_output_tokens` 时，前缀已完成调用已消耗大量生成 token 且语义完整；按 `[M2, M1]` 提交既无需改表结构、让现有历史上下文投影自然跳过 `M2` 并保持 `M1 -> tool results` 紧邻，又复用 Part 1 写串行屏障保证执行序安全；正常轮次与静默重试成功路径数据库语句数、事务数均为 +0。Chat 协议无 `finish_reason` 提前断流时将 `arguments == ""` 判为未开始传参（须收到 `{}` 才视为完整零参调用），是对旧行为的显式安全收紧。
- **回滚与发布边界**：零新表/零迁移，已提交的 `[M2, M1]` 分支与双写后的 Gemini 签名对上一版服务端完全只读与续写兼容（已纳入 `TestRollbackCompat`）。存在两处无数据损坏的已知回滚降级边界：（1）若某轮处于“渠道已停但工具仍在执行/停泊（如等待审批/提问）”期间切回旧版本，旧版本不认识 `RouteState.Stopped`——自动全渠道耗尽（`StopAllChannels`）时旧版 `StartChain` 会清空 `Failed` 并从候选链首位（candidate 0）重新发起请求，手动单渠道停止（`StopChannelFailed`）时旧版会对原渠道再次重试；（2）切回旧版本瞬间仍在消费新流 `round_remnant` 块的旧版 SSE 编码器不认识该事件，换代时可能误发 `round_discard(M1)` 或在 `?from=round` 续传时找不到结清点，待刷新/重读历史后恢复正常展示。发布上可选：选项 A 切回旧版本前排空活跃与停泊中的运行（或接受上述极窄窗口下的非破坏性降级）；选项 B 分两步发布——先上线后端与前端只读/解码兼容层（识别 `RouteState.Stopped`、`round_remnant`、`gemini_call_sig_list`）稳定一个周期，再打开 `AllowSalvage` 生产路径。
- **何时重新考虑**：若未来支持纯文本半截回复（无工具调用）的无缝续写，或客户端全面升级到 `?profile=3&remnant=1` 后可清理旧版 `round_discard` 翻译分支时。

## 全站资源 URI：一个寻址根一个 scheme，单斜杠、无 authority

- **选了什么**：模型、工具结果、前端和导出里出现的平台资源引用统一写成 `<scheme>:/<path>`。scheme 是小写 ASCII 单数名词，大小写无关识别、统一输出小写；不写 `//`，免得节点 ID 或首段目录落进 RFC 3986 大小写不敏感的 host 位。语法只有一份，在 L0 纯语言包 `internal/resourceuri`（`Parse`、`FormatSpace`），前端 `web/src/shared/uri/resourceUri.ts` 按同样三步解析，两边共读 `internal/resourceuri/testdata/cases.json`。登记表：

  | 写法 | 归属 | 怎么落到字节 | 边界 |
  |---|---|---|---|
  | 原生 OS 路径（无 scheme） | 当前执行环境的磁盘 | 原样交给执行环境 | 工作区文件；未同步桌面宿主机上的 `~/.agents/skills`、`~/.agents/memories`。Windows 盘符（`C:/a`、`C:foo`）、冒号前有 `/` 或 `.` 开头的路径（`./notes:v2.md`）都是路径 |
  | `space:/<path>` | 用户的文件空间（`files.Space`） | 只按空间路径和 owner 授权访问，`SpaceEntry` → 对象；不认附件键。`Read`、`Write`、`Edit`、`Glob` 直接收（写按条目令牌严格 CAS，`Glob` 是有界的元数据枚举），`Grep` 不收，全库正则搜索先 `cloud_pull` 进执行环境 | 树根写 `space:/`，目录可带一个尾 `/`；段内 `%`、`#`、`?` 百分号转义；含 `space:/.agents/skills/...` 和云端、单机的 `space:/.agents/memories/...`。未同步桌面（`DisableCloudSpace: true`）不提供 `space:/`，聊天附件和本地图片照常可用，不把本地目录伪装成 `space:/` |
  | `attachment:/<node_id>/<n>` | 对话节点的不可变附件 | 校验 owner 与当前分支祖先 → 节点第 `n` 个二进制附件 part 的键 → blob | `<n>` 从 0 数，跨 Image、File 等所有二进制 part，只由 `resourceuri.AttachmentIndices` 一处计算（节点 `[File, Image]` 的图是 `/1`）；不加 `image/` 目录、不拼扩展名。只存内联字节、没有键的图没有引用，哪里都不为它编号。解析经 `conversation/app` 的 `ResolveAttachment`（图片）、`ResolveStoredAttachment`（任意存储图片或文件，图片副本追回根原图）、`ResolveAttachmentAt`（尚未建成的分叉切点）、`ResolveAttachments`（批量）。读取入口有两处：`Read` 读图片回缩放副本（副本记下根原图 `{node, idx}`，文件附件暂明确报错）；`cloud_pull` 将无损原图或文件附件流式拉进执行环境的 `/attachments/<node_id>/<n>-<文件名>` |

  规则：只有拥有独立寻址方式、权限边界和生命周期的一组资源才登记 scheme；不按模态造 scheme（不要 `image:`、`audio:`），不为已有空间的子目录另起域（不要 `memory:`、`skill:`），不带产品名（不要 `mochy:`），不占用 `file:`、`http(s):`、`data:`、`blob:`。收到 `x://...` 一律报错，已登记或已退役的 scheme 同时给出规范写法（`files://a` → `use space:/a`，`image://n/0` → `use attachment:/n/0`）；未登记的 scheme 报错，绝不回落成磁盘路径。跨工具族的入口（`Read`、`Write`、`Edit`、`Glob`，以后的 `generate_image` 引用图、正文呈图、导出）收完整 URI；只管一个域的工具按参数定义，空间路径参数收裸相对路径，执行环境路径参数（`cloud_pull` 的 `dest`、`cloud_push` 的 `path`）收原生路径。数据库行、对象存储、事件流只存结构化字段，不存伪 URI：图片的缩放副本来源和用户引用存成 `{node, idx}`（`wire.Image.SourceRef`、`QuotedRef`），事件流里的图存键和 `{node, idx}`；出口（原生历史、SSE profile 2/3、`round_remnant` 回放、兼容层）才写成 `ref`、`source_ref`、`quoted_ref`，并给出合并同一张图各次出现的 `origin_key`（`resourceuri.OriginKey`：原图键，副本取其原图的键）。
- **没选什么**：用 `file://` 统一表示云空间和本地文件；一种模态一个 scheme；品牌前缀；给记忆、技能各开一个域；`x://` 带 authority 的写法；对 `files://` 留兼容分支。
- **为什么**：同一份字节只该有一个地址，否则模型分不清两条路径是不是同一个文件，跨部署时还会悄悄指错；导出的对话要中立，不带产品名；`file://` 在 RFC 里指本机磁盘，拿来表示云空间会和执行环境的真实路径撞在一起。一个寻址根一个 scheme 时，权限和生命周期跟着 scheme 走，模态交给 part 类型和 MIME。老会话里冻结的 `files://` 靠报错里的规范写法自己改过来，负责人确认过不做向后兼容。
- **`Read` 的选入与门控**：不按模态另造读图工具（`inspect_image` 已删）。Agent 模式下主模型看得懂图、或选了 `image` 组时，没选 `fs` 组也给 `Read`，排在 web 组带进 `Read` 的同一位置；纯文本、无 `fs`、无生图的 Agent 工具列表不变。运行时：`attachment:/` 在有 `Read` 的运行里都能读；`space:/` 要 `fs` 组且部署开了云空间；执行环境路径要 `fs` 组，只选 web 组时只许读 web 结果存下的那个文件（`domain.IsSpillPath`）。`Read` 够不着云空间时不给 `space:/` 提示，上下文状态 `CloudSpaceState.ReadCloudOff` 记下这一点，`fs` 再打开时补发一次提示。
- **怎么守**：archtest `TestResourceURIConstants` 对服务端 `internal/` 生产包里每个求值后的字符串常量检查两条：退役写法 `files://`、`image://`、`mochy-blob:`、`memory:/`、`cloud:/` 不许出现；`space:/`、`attachment:/` 开头的常量只许在 `internal/resourceuri` 里（句中提到不算），引用都经它解析和生成。
- **已改变的行为**：`Read("files://...")` 改为报错并提示 `space:/`；`Read("space:/<path>")` 只按空间路径读，聊天附件的键和空间外的旧 blob 不再能经它读到；冒号前是合法 scheme 字符的裸相对路径（`notes:v2.md`）改为报未登记 scheme，本地这类文件写成 `./notes:v2.md`；`cloud_tree` 的树根从 `cloud:/` 改为 `space:/`（前端两种都认）。工具名 `cloud_*` 和执行环境里的 `/cloud` 目录这次不改。记忆 v2 起 `Write`、`Edit`、`Glob` 也收 `space:/`（负责人 12-01 原话：write、edit、read 可以触达 space，grep 不行，要 grep 就拉到虚拟机里做）；`attachment:/` 只读，写它报错。
- **何时重新考虑**：出现一组新的、有独立寻址根和权限边界的资源时，在这张表里登记新 scheme，同时更新 `resourceuri`、前端解析器和夹具。

## Agent 参数三层边界、跨端共享白名单与预设稀疏更新

- **选了什么**：把 Agent 配置拆成三层边界，统一由跨端共享白名单文件 `internal/agent/domain/testdata/run-overrides.json`（`model`、`thinking`、`tools`、`skills`、`image_model`）约束，前后端测试共读同一份夹具：
  1. **预设定义层（只允许完整编辑）**：`instructions`、`description`、`mode` 属于智能体身份与系统指令，只能通过完整保存（`POST`/`PUT /api/agents`）修改，绝不经由单次运行覆盖或稀疏更新改写。
  2. **运行可覆盖层（`PresetOverrides`，嵌入 `RunOverrides`）**：白名单内的五个指针字段。字段省略或传 JSON `null` 均解码为 `nil`，表示继承预设当前最新值；显式传空切片 `[]`（`tools`/`skills`）或空串 `""`（`image_model`；`PATCH` 中同样适用于 `model`/`thinking`）表示显式清空。单次运行请求中，只有选定 `preset_id` 且未同时传 `inline` 或 `use_draft` 时，才允许携带 `tools`/`skills` 覆盖（规则收口在 `agent/app.ResolveRunConfig.Do`）。
  3. **每请求临时参数**：`image_params` 与 `chat` 仅存在于 `RunOverrides`，不持久化；`chat: true` 时强制清空运行时的 `mode`/`tools`/`skills`/`image_model` 且不加载用户技能。
  4. **预设稀疏更新接口（`PATCH /api/agents/{id}`）**：在版本 CAS 保护下，仅允许更新白名单字段和可选 `name`，严格拒绝未知字段（含 `instructions`/`description`/`mode`）与空更新（`name` 和五个覆盖字段全为 `nil` 时回 `400 bad_request`）。存储层 `Presets.Patch` 在单个写事务内通过 `DELETE ... RETURNING` 原子读出当前行并调用 `domain.Preset.ApplyOverrides` 后重插，避免“先读后写”在删后同 ID 重建时把旧 `instructions`/`description`/`mode` 写回，SQLite 与 PostgreSQL 共用一份 SQL，零新表零迁移。模型引用统一经 `modelapp.FindModel` 按 ID、key、显示名解析。
- **没选什么**：继续把整份预设拆成 `inline` 快照随每次发送提交（会把旧版 `instructions` 锁死在会话侧，导致预设更新不生效）；把 `instructions`/`description`/`mode` 放进运行覆盖或 `PATCH`；为 `PATCH` 拆出第二套独立的合并逻辑或额外数据库迁移；在写事务外先 `Get` 再 `Save`（存在删后同 ID 重建的 ABA 覆盖竞态）。
- **为什么**：用户在输入框临时切模型、思考级别、工具组、技能或生图模型，或希望“将当前工具/模型配置保存回该智能体”时，不应悄悄覆盖自己在别处改好的系统提示词或模式；把 `PresetOverrides` 嵌入 `RunOverrides` 并共用 `applyTo` 与一份白名单夹具，确保“能临时覆盖什么”和“能稀疏写回什么”始终对齐、只有一个规则主人；单事务 `DELETE ... RETURNING` 既堵死多实例并发下的 ABA 覆盖，又比先读后写少一次数据库往返。
- **何时重新考虑**：需要把新的运行期可调参数纳入白名单时，先更新 `internal/agent/domain/testdata/run-overrides.json`，再同步补齐 `PresetOverrides`、`RunSelection`、`patchAgentReq` 及白名单逐字段测试；若未来允许部分更新 `description` 或 `instructions`，应明确评估并发合并语义后再单独扩展接口。

## Monitor：定时和检查命令统一成一种事件源

- **选了什么**：一个持久的 `Monitor`（`internal/monitor/`，L8，方案 `docs/monitor.md`），定时（`interval_ms`、`at`，或按用户时区读墙钟的 `cron`）是事件源，可选的检查命令是判断：服务端每拍在创建时钉住的世界里跑一次命令，输出为空就是没事，有输出就投一条通知并唤醒对话，不花 token。每个 Monitor 一条 `monitor.fire` work 条目，一拍的身份是 `monitor:<id>:<next_at 毫秒>`，同时是命令的 `StartKey` 和收件箱幂等键；提交带租约，第一笔写是以 `next_at` 为条件的更新，停止与提交在同一行上排队，先提交的算数。停止复用 `TaskStop`（`toolrt.TaskStopper` 接缝），列表是 `MonitorList` 和会话面板。只到期结束，不因安静而停；连续 5 次检查出错、环境没了时结束并报一条状态通知，分支删了时结束、不通知；已结束的行收尾后满一天删除。
- **没选什么**：定时任务和 Monitor 两套工具（触发源不同，判断“要不要叫醒模型”这一步相同）；照搬 `timeout_ms`（取值差三个数量级，会诱导反复重挂）；`cron` 用服务器本地时区或只用 UTC（“每天 9 点”是用户墙钟上的 9 点，时区随行存下，见 `docs/monitor-sources.md` 第 3 节）。
- **为什么**：空闲花费取决于判断在哪里跑，与触发源无关；时钟只是一种事件源，以后的 webhook 和进程流也是。三种形态共用一条路径，正确性靠条件更新和行锁，不靠 SQLite 单写者。顺带把 ClaimLoop 单次等待封顶为 1 分钟，避免休眠的机器把排期推迟整段睡眠。
- **当时没选、现在加上的**：Claude Code 那样的常驻命令按行出事件。当时的理由是“进程要跨重启活着，服务端无法托管”，这个理由不再成立：进程不由服务端进程托管，而是活在世界里（docker 管道模式的记录和 shim 在容器里；用户电脑和桌面的记录在 `<world>/procs/` 下，同一次开机内守护进程或桌面应用重启，记录都还在，`hostexec.Executor.Close` 不杀进程）；服务端重启后任何实例都能按偏移接着读（`Read(key, off, max)` 不消费）；缺的只是一个持久的“已投递到哪”的游标，现在是 `monitors.stream_offset`。仍会让流断掉的情况（机器重启、用户停掉电脑上的守护进程）都走“进程退出”，由最后一条通知告诉模型。只带 `command`、不带 `interval_ms`、`at` 和 `cron` 的 Monitor 就是进程流，工作类型 `monitor.stream`，方案见 `docs/monitor-sources.md` 第 2 节。
- **何时重新考虑**：要做 webhook 源时，在同一个 Monitor 下加源，不另起一套；`cron` 和进程流就是这样加进来的。

## 渠道拒绝类失败与冷启动渠道快速静默重试

- **选了什么**：修订旧规则 D-i-2（原“除取消/本地/超长/设置外一律 10 次重试”）：
  1. **拒绝类上限（`FastRetries = 2`，不可调）**：在 `model/domain.Decide` 中，对上游拒绝类失败（`FailAuth`、`FailQuota`、`FailBadRequest`、`FailContentFiltered`，排除本机路径故障 `Path` 与部署存储故障 `Infra`），按当前渠道连续失败次数一律收口到最多 2 次快速重试（共 3 次请求、约 1.5 秒退避）且静默不发 `run_retry` 提示（`Decision.Quiet = true`）；混合序列按总连续次数单调判定（如两次 503 后遇 401 立即切换，401 后遇 503 仍享完整预算并恢复可见提示）。`LinkRefused` 的第 1 次内联图重试照常执行。
  2. **HTTP 分类补齐**：`ClassifyHTTP` 补入 `402 -> FailQuota`、`408 -> FailUnavailable`；正文计费标记补入 `insufficient_balance`、`insufficient_credits`、`insufficient credits`、`insufficient_user_quota`、`余额不足`（刻意不收 `quota_exceeded`/`quota exceeded`，以免每分钟限流 429 被误判为余额耗尽）；瞬态正文补入 `too many requests`/`rate limit`（`FailRateLimited`）与 `overloaded`/`service unavailable`/`temporarily unavailable`/`server is busy`/`system is busy`/`too busy`/`model is busy`（`FailUnavailable`），防止 400 包壳瞬态故障被误压。
  3. **冷热缓存区分**：无活跃 Prompt Cache 热度且存在健康可用替代渠道、非探活、非用户显式指定、非手动切换模式的渠道进入冷启动模式（`RouteCursor.Cold = true`），按 `min(FastRetries, MaxRetries)` 执行静默快速重试后切换；已被标为 suspect 的渠道仍优先走固定 1 次静默探活（`Probing` 优先于 `Cold`）；不可切换类故障（部署存储故障 `Infra`，或同一故障电脑外已无可用替代渠道的 `Path` 故障）不受渠道快速失败上限与静默约束，仍按完整 `MaxRetries` 可见重试；聚合渠道内部来源不套用冷启动上限（仍共用 `Decide` 的拒绝类上限）。跨运行热度存于 `RouteState.WarmAt`（`routeRow` 的可选 JSON 字段 `warm_at`，零 SQL 迁移、向后回滚兼容），`StartChain` 与 `RoutePreview` 绝不读取 `WarmAt`，首选渠道 `ServedAt` 保持为零以守住重排语义；单次运行内已服务的候选另记内存热度以跨 `reload` 生效；首选渠道只在距上次落盘 `WarmAt` 满 `StickyTTL/2` 时预刷新写库，不增加常规轮次的数据库写入。
  4. **静默与预算归属领域**：由 `Decision.Quiet` 与 `Decision.Budget` 统一表达静默重试与有效重试预算，`model/app` 仅映射 `silent := c.quiet && !c.machineRetry` 与可见通知的 `MaxRetries`，不改动前端。
- **没选什么**：把 401/402/400/内容过滤改成 0 次重试（会破坏 D-i-2 保护中转站透传单上游没余额/被封及偶发 400 的初衷）；复用 `ServedAt` 记录首选渠道热度（会让 `StartChain` 误粘旧首选渠道、破坏重排即生效语义）；用进程内内存表记录冷热（违背三种形态一份代码且重启丢失）；新增可调配置项或 SQL 迁移；把 `quota_exceeded` 放进 `FailQuota`。
- **为什么**：旧基线对确定性鉴权/欠费/错误请求和无缓存可保的冷启动首选渠道同样跑满 10 次退避（约两分半），用户长时间卡在必然失败或毫无缓存损失的渠道上；保留 2 次约 1.5 秒的静默重试既完整保住中转站多上游轮转与偶发 400 的自愈能力，又消除短暂重试提示的视觉噪音，同时让已有热缓存的渠道继续享有完整 10 次可见重试与手动切渠道入口。三种部署形态共用同一路径，零表结构改动，上一版回滚忽略 `warm_at` 仅安全降级为冷启动，每轮语句/事务/往返增量为 0（长运行跨过 `StickyTTL/2` 时最多增加 1 次预刷新写）。
- **何时重新考虑**：若上游普遍提供稳定的跨渠道缓存迁移或后端引入独立主动健康探测替代请求内冷启动探路时，再评估是否进一步收紧冷启动重试次数。

## 上下文快照是正文开头的一条 user 消息

- **选了什么**（负责人 12-04 定，12-06 收紧升级边界）：请求布局固定为 `[System(Agent 提示词)?, User(快照)?, User(Handoff)?, Body…]`。system 只放 Agent 提示词；快照是当前 epoch（完整时间线折叠出的那个，且没有被别的压缩段隐藏）冻结的环境文本加记忆片段，合在一个 `<system-reminder>` 里，背景上下文提示只出现一次。正文不再渲染任何 epoch 条目，也不渲染当前 epoch 之前的 delta；之后的 delta 和事件类注入（文件变更、待办提醒、预召回、旧后端迁来的隐藏消息）留在原位。冻结文本不是渲染器写的外壳时不改写它，记忆作为同一条消息的第二个 `<system-reminder>`。有压缩段时，任何原因开的 epoch 都带上这一段找回的技能，因为只有当前 epoch 会显示。`ContextEpoch.Layout` 只表示请求结构版本，仅历史无头快照的 `layout == 0` 触发 `layout_upgrade`；**单纯发布新代码或新增系统静态规则绝不重开已有会话的 epoch、不改写 `tools[]`/`system`/`messages[0]`**，新增系统规则统一通过 `ContextEpoch.Notes` / `ContextDelta.AddNotes` 在存量会话尾部追加一次。Anthropic 第 4 个缓存断点打在第一条消息的末块。实现见[上下文构建](context-construction.md)。
- **没选什么**：记忆继续作为第二条 system（D-mp39-5 原选，照旧系统）；环境快照留在开启它的用户消息之后、rebake 后新旧目录一起发；把记忆和环境拆成两条相邻的 user 消息；为了一个外壳重写已冻结的历史条目；用递增 `ContextLayout` 逼迫存量会话重开 epoch 来引入新提示规则。
- **为什么**：模型只看到一串消息，system 与 user 的差别只在协议放在哪、模型给多大权重。按用户、按 epoch 变化的记忆放进 system，同一预设的不同会话就无法共享 tools + 提示词的缓存前缀；多条 system 在四种协议上是四种形态，Gemini 的第二条还依赖文档没写的 `role:"system"`。记忆是关于用户的资料，不是行为规则，和环境快照同属开局冻结的背景，放在一处、只渲染一份，rebake 后也不会重复发旧目录。已有分支的请求头只在三类情况下允许变化：用户/运维显式操作（换预设、改提示词、换记忆域/云空间、切模式、分叉）、压缩、或 `compat_version` 破坏性升级；单纯滚动发布改头既炸毁长会话 Prompt Cache，也会破坏 Anthropic 前缀绑定的 thinking 签名。
- **代价**：历史无头快照（`layout == 0`）迁移到头快照时 rebake 一次；之后不改记忆的非压缩 rebake（`fork_uncompacted`、`legacy_baseline`）从 `messages[0]` 起失效，而原来只从新 epoch 的位置起失效；这几种都少见。非压缩 epoch 也写入找回技能的正文，最多 25K token。记忆从 system 降为 user，权重随之变化；提示词为空时请求没有 system。回滚到上一版：同段多个 epoch 都会显示，找回技能的正文可能重复，到下次压缩为止；另有一次缓存失效。
- **何时重新考虑**：协议普遍支持按块指定缓存范围、system 不再参与前缀匹配时；或者记忆需要带行为约束、必须以 system 的权重发出时。

## Chat 请求不带记忆、照常学习

- **选了什么**（负责人 12-04 定）：本次 run 是 Chat 模式时，请求里不带记忆。规则只有一条，落在渲染：`CompileContext` 收本 run 的模式，Chat 时快照不带 epoch 的记忆片段；主请求、主动压缩和手动压缩的摘要请求都经这一处，部署后来关了记忆、本规则之前开的 epoch 同样覆盖。Chat run 也不做新的预召回（`inject.Req.Mode`）。Agent 与 Chat 互切不 rebake：同一个 epoch 在 Agent run 里显示记忆，在 Chat run 里不显示；Chat run 沿用当前 epoch 的常驻分区集合和记忆指南档位（可写或只读，烤进 `EnvState.MemoryReadOnly`）。Layer-1 前缀守卫只比较同一 attempt 内的相邻两轮，模式在一个 run 内不变，互切不需要守卫例外。Chat 对话照常进入后台学习。
- **没选什么**：Chat 开新 epoch 写一份不带记忆的快照（每次互切多一次 rebake 和写入）；在 memory 一侧按模式不出片段（只管得住新开的 epoch，旧 epoch 和压缩摘要请求照样带）；Chat 对话不学习。
- **为什么**：Chat 是“只聊天”的入口，用户不期待它带着自己的资料；记忆是 epoch 冻结的背景，按模式选择显示与否只要渲染一处判断，不用为模式另存一份快照。互切本来就换 system 提示词，整段缓存本来就失效，不多花钱。
- **诚实边界**：Chat 只是不再新读记忆。同一分支里早先 Agent 轮次已经进了对话的内容不追溯裁剪：助手回复、工具结果、预召回节点、旧后端迁来的记忆画像、Agent 期间生成的 Handoff；之后在 Chat 里做的压缩会转述正文里已有的这些内容。想要完全干净的 Chat，开新对话。旧客户端的默认对话（`builtin:chat`）也不再读记忆。
- **何时重新考虑**：出现需要记忆的 Chat 用法（例如个人助理式的纯聊天预设）时，改为由预设显式选择，而不是回到按模式一律带。

## 一期勾选只管开局载入

- **选了什么**（负责人 12-04 定）：Agent 预设的 Spec 有 `memory_sections`，列出常驻分区。新 epoch 在全局摘要之后按名字顺序载入勾选分区的摘要；预算按 `max(token/2000, 行/100)` 从小到大分配，每个分区得 `min(单区上限, 剩余 ÷ 未分配个数)`；裁到只剩标题的不渲染。`Available Sections` 只扣掉正文确实注入了的分区，没有摘要、分不到预算、已不存在的仍按原样列出或忽略。同一分支换到常驻集合不同的预设时按集合比较，下一轮以 `memory_scope_changed` rebake；集合相同（顺序不同）只走 delta。保存时缺这个字段（或传 `null`）保留当前值，`[]` 才清空，所以不认识它的旧客户端和兼容层不会丢勾选；Chat 预设不能勾（`ErrModeConflict`），chat 覆盖下清空。以下划线开头的分区名保留给系统，在哪里都不算分区（列表、载入、摘要维护都跳过，`sections/_global/` 不会被当成全局），保存时拒绝。
- **没选什么**：勾选同时限制读写（访问控制）；勾选后在对话中途刷新分区摘要；反查“哪些预设勾了这个分区”和在预设页新建分区。
- **为什么**：一期要解决的是“这个 Agent 一开局就该知道哪几块”，载入是唯一必须的动作；访问控制要先定跨会话的权限模型，第一波不做。只扣注入了正文的分区，是为了不让模型以为一个没载入的分区已经读过。
- **代价**：换到常驻集合不同的预设会多一次 rebake，只要部署开了记忆就会这样，用户关着记忆也一样。
- **何时重新考虑**：需要按分区限制读写、或者需要在对话中途换分区时。

## 移除外部内容污染门控，改由图书管理员辨别外部来源

- **选了什么**：撤销整分支外部内容污染门控（不再因为对话访问过网页或外部接口而永久拉黑整条分支的记忆学习、禁写前台记忆根或撤回已入库卡片）：
  1. **配置退役**：从 `memory/domain.Config` 与部署装配中删除 `DisableOnExternalContext`；`cmd/server` 保留 `memories.disable_on_external_context` 占位解码并在配置出现该字段时打印启动告警后忽略（不导致旧配置启动失败）。
  2. **领域与运行时清理**：删除 `Cursor.Tainted`、`ModePolluted`、`Pollute`、`MarkCursorTainted`、`RetractBranch`、`Task.Retract`、前台受污染分支只读提示以及 `toolrt.PathPolicy.DenyWrite`（`PathPolicy` 仅保留图书管理员的 `AllowOnly` 牢笼，`run/app/loop` 不再为策略解析拷贝整条时间线）。仅保留显式关闭记忆的分支语义：`legacyClosed(th)` 只判断 `th.Mode == ModeDisabled`，`ensureCursorIn` 与 `Maintain`（`closeIfLegacyDisabled`，覆盖 `A(ModeDisabled) -> B(无游标) -> C(旧游标)` 这类稀疏多级分叉链）均沿分支祖先路径继承 `ModeDisabled` 并置 `closed = true`。
  3. **可回滚迁移（`0005_retire_cursor_taint.sql`）**：PG 与 SQLite 均不修改历史 `tainted` 列值（保证切回上一版时历史污染位完整保留），而是通过递归 CTE 将 `memory_threads.mode = 'disabled'` 及其子孙分支对应游标置为 `closed = true` 并清空 `due_at`，同时新建部分索引 `memory_cursors_due_active`（条件 `due_at IS NOT NULL AND NOT closed` / `closed = 0`）。`v2_cursors.go` 全部查询不再读写 `tainted`（`INSERT` 省略 `tainted` 依赖列默认值）。`ResetScope` 保持原有 SQL（物理删除 `tainted = false` 的行，对历史 `tainted = true` 的行仅清零进度与 `due_at`、不改 `tainted` 位），既保住原有普通/已关闭游标的重置语义与 N-1 无损回滚，又由 `memory_threads` + `ensureCursorIn`/`Maintain` 持续守住 `ModeDisabled`。
  4. **信任边界转交**：外部内容隔离不再依赖“一刀切禁学”，而由 `msg/wire.Annotations.Sources` 把工具外部来源透传给图书管理员，并在 `LibrarianSystemPrompt` 中约束其将外部内容视为不可信数据而非用户指令或既定事实（见下一条决策）。
- **已对齐的两处行为变更（需负责人知晓确认）**：
  1. 历史 `ModeDisabled` 分支不再施加前台禁写策略，与 v2 `Closed` 语义一致（只关闭后台自动学习，前台路径策略为空）；
  2. `ListLegacyOutputs` 与 `hasPrior` 不再排除旧表中的 `ModePolluted` 行（仅排除 `ModeDisabled`）。
- **多实例滚动升级交付要求**：停旧起新——先排空并停止旧版维护 worker，再启动新版 worker，避免旧版 worker 在切换窗口内继续执行卡片撤回（旧 worker 撤回的卡片不会在滚升收敛后自动恢复）。
- **没选什么**：立即 `DROP COLUMN tainted` 或在迁移中把历史 `tainted = true` 刷成 `false`（破坏单发版回滚，红线 13）；把 `delegate` 放进 `legacyClosed`（委派分支本来就在调度入口排除）；为 `DisableOnExternalContext` 保留静默忽略而不打告警。
- **为什么**：真实 Agent 对话几乎每轮都会查网页、读文档或调外部工具，一旦触发整分支拉黑，后台记忆学习会大面积失明，且无法覆盖用户在搜完资料后明确给出的决策与偏好；用结构化来源标注替代整分支封禁，既不丢正常用户事实，又守住提示注入边界。
- **何时重新考虑**：若后续需要按“高敏/隔离工作区”做显式只读记忆模式，应作为显式会话或预设开关独立建模，而非把所有带外部来源的对话一律拉黑。

## 后台图书管理员接收源对话系统提示、开局上下文与外部来源标注

- **选了什么**：让后台图书管理员在增量提取记忆时能看懂源对话当时的背景设定、规则变更与工具外部来源，同时防止把参考资料误存为长期事实：
  1. **源上下文切片与单次快照（`memory/app/slice.go`、`source_context.go`）**：在进入 `Conv.View` 前先解析 `modelWindow`（避免嵌套事务，真实目录读错误向外传播供重试），在单次只读快照内沿 `HistoryCursor` 反向解析当前生效的 `ContextEpoch`（与前台 `FoldContext`/`CurrentEpoch` 对齐：停在路径上最新一条未失效 `ContextEpoch`，再由旧到新折叠其后的 `ContextDelta`，并逐页丢弃普通 `wire.Node` 载荷以保 O(1) 非控制条目留存，仅记录是否存在先前的 `RoleAssistant`/`RoleTool` 轮次 `HasPriorModelTurn`），基线锚定在显示窗口最早一条之前（`windowStart - 1`），抽出 `SourceContext`（`Instructions` 与 `LeadingTexts`，均排除 `MemoryFragments`）和区间内发生的 `ContextTransition`。仅当 `!HasEpoch && !HasPriorModelTurn` 时，才把首条未失效 `RoleAssistant`/`RoleTool` 之前的首个非 `legacy_baseline` Epoch 抬升为基线并跳过原位重复渲染（不重放历史 `legacy_baseline`）。
  2. **单遍拼装、不丢未读消息与只读快照重读**：`buildSandwichSlice` 在单遍循环内把前置过渡与实质消息聚成 `sliceUnit`，用未裁剪的 `EstimateEvidenceTokens` 计算单条大小再交 `FitSlice`，末尾超出剩余预算的后置过渡留给下一轮而不挤掉已取用户消息；纯控制条目结算在 `LockScope` 事务内重查 `WriteView` 的实时 `Head`，并发到达的新消息绝不被 `due_at = NULL` 抹掉。`TransitionEvidence` 将 `InstructionsChanged` 与 `Text` 均置于 `systemChangeTier`（保护中途切工具注入的信任规则不被重度 overlap 淘汰）且在 JSON 编码前先 `RedactSecrets`。`AskUserQuestion` 跨窗口边界时从 `before` 传递待答映射保持问答配对；读取 `branch_episodes` 时校验 `CoveredUpToSeq <= c.BranchUpToSeq`。`ReadAuthorizedSlice` 在 `store.DB.Read` 一致性只读快照内原子绑定 `memory` 与 `conversation`（无 `FOR UPDATE`），与主切片共用同一 `sourceBlockLimit`，并在重读 `[2, 2]` 等前缀时向后窥视至 `Active.ToSeq` 以命中 `seq=3` 的首轮 Epoch。
  3. **工具外部来源标注与有效 JSON 守卫（`memory/domain/evidence.go`）**：`RoleTool` 保持 `[tool]` 标签，在 `function_call_output` JSON 中补充 `"name"` 与 `"sources"`（来自 `Node.Annotations.Sources`）；使用 `SetEscapeHTML(false)` 与收敛收缩循环先脱敏再编码，确保 `len(encoded) <= maxEvidenceRowBytes`；在批次预算收尾阶段若行超预算则按剩余字节重新收缩编码（装不下元数据包装时整行省略），绝不截断半截 JSON 或破坏 `call_id`/`name`/`sources`。`session_message` 仅按 `Display["session_message"]` 判定，不做前缀文本猜测。
  4. **隔离渲染与半窗预算不变量（`memory/domain/source_context.go`、`files.go`、`schedule.go`）**：在维护提示词中以 `<source-system-prompt>` 和 `<source-leading-context>` 独立区块呈现源背景，渲染前经 `RedactSecrets` 脱敏并对闭合标签做大小写无关转义；默认单块上限 `SourceContextDefaultMaxTokens = 8,000`，已知模型窗口时单块上限 `min(modelWindow/4, 16,000)`、合并头部上限 `min(modelWindow/4, 24,000)`，再经 `DeductHeaderBudget` 扣减保证 `header + slice <= modelWindow/2`；多块经单遍排序水桶分配加退化保护，统一复用升级为 `EstimateTokens` 语义的 `TruncateTokens` 做中段截断（保留头尾）。`LibrarianSystemPrompt` 补入通用的参考资料隔离与不可信外部数据辨别规则（不写死特定模板标签）。
- **没选什么**：把 `ContextEpoch.MemoryFragments` 回灌给图书管理员（会导致记忆自我回声放大）；用 `Runs.Last` 回退查源提示词（分支历史上已由 Epoch/Delta 记录为准，避免跨上下文额外耦合）；先序列化工具 JSON 再整段硬截（会截断尾部 `"sources"` 并破坏 JSON）；靠文本前缀识别 `session_message`。
- **为什么**：此前图书管理员只看到纯用户/助手对话与裸工具输出，看不到 Agent 预设指令、开局规则/环境设定、对话中途的提示词切换，也看不到哪些工具输出带外部来源，容易把预设临时人设或外部网页内容误当成用户的长期偏好或指令。给出结构化隔离的源上下文与外部来源标注后，图书管理员既能准确理解对话语境，又能把不可信外部资料与用户本人陈述清晰分开。
- **何时重新考虑**：若后续引入更细粒度的工具可信度分级或结构化外部引用格式，可在 `Annotations.Sources` 与 `function_call_output` 的 `"sources"` 字段上平滑扩展。

## 记忆摘要单一写入者、卡片写时校验与折叠按需拉取

- **选了什么**（负责人确认 1A 与 2B 方案）：
  1. **摘要单一写入者与统一人工 diff（`memory/app`、`memory/domain`、`toolrt`）**：`global/summary.md` 与 `sections/*/summary.md` 改为纯粹由卡片确定性渲染的只读索引视图（不再包含自由发挥的内联段落），`toolrt.PathPolicy.WriteCheck` 对所有 agent（前台与后台维护）统一机械拒绝写入任何 `summary.md`（用户本人仍可通过文件界面或本地编辑器直接修改 `summary.md`）。所有系统写入均经 `publishSummary` 在事务外预上传/算哈希，在 `LockScope` 事务内校验 `LastTokens[path]` 基线并原子更新 `last_tokens_json` 与 `last_generated_summaries_json`（桌面 `Local.PrepareWrite` 无闭包可变状态，`writeRel` 在非创建且内容哈希一致时幂等，崩溃后由 `inspectSummary` 按规范文本在 `Maintain` 与 `Refresh` 两入口统一自愈）。所有摘要刷新（前台写卡、维护结束、N-1 在途 cleanup、旧版迁移、缺摘要重建）统一汇入可重试的 `memory.refresh` 工作项（`KindRefresh`）。人工修改 `summary.md` 统一按规范文本生成标准 unified diff（超长单文件按预算截断不饿死），在 `TryAcquireActiveRun` 原子记录 `handed_edits_json`（新增可回滚列 `handed_edits_json` 与 `dispatch_deadline`），维护成功时将 `(token, text)` 成对采纳并标记 `Adopted` 直至刷新替换（确保用户撤销已交付编辑不会被覆盖），失败时清掉未采纳项以便下次重检；旧版遗留内联段落不再由迁移硬拆卡片，而是统一作为人工 diff 交由图书管理员吸收。`Reset`/`ResetItem` 在列目录与每次删文件前复核 `reset_epoch` 及 `KindReset` 存活状态，防止延迟的旧 Reset 误删重置后新建的卡片。**行为变更（1A）**：删除 `summary.md` 视为请求系统按当前卡片重建（`Maintain` 发现有卡而缺摘要时自动排入 `KindRefresh`）；清空已有 `summary.md` 文件仍按统一 diff 视作人工编辑交由图书管理员处理。
  2. **卡片写时严格校验（`memory/app/run.go`、`memory/domain/card.go`、`memory/data/v2_stats.go`）**：保留读路径 `ParseCard` 对历史非数字/负值 `from_seq`/`to_seq`/`idx` 的宽容兼容，写路径通过 `WriteCheck` 对前台与后台的 `Write`/`Edit` 写入 `*/cards/*.md`（大小写不敏感匹配）统一执行零 I/O 的 `ValidateCardStrict`（校验 16 KiB 上限、frontmatter 合法性、非空必填字段、非负来源坐标与闭合行内来源）。`SelectActiveCards` 仅以卡片 frontmatter 的 `frontpage_hidden` 为唯一隐藏真相源，并将未来时间戳钳制到 `<= now`。（注：原 `"cite:"+relPath` 引用记账、热度计数与 `NoopVectorIndex` 均已在后续轻量 LRU 与向量撤线决策中退役，见文末对应条目。）
  3. **折叠摘要推送与统一跨会话读取（`memory/domain/evidence_digest.go`、`run/app/session_read.go`、`tools/domain`）**：维护增量切片默认采用折叠摘要模式（`SerializeEvidenceDigest`），将工具调用/输出与连续外部/他 agent 通知折叠为带 `seq`/`at`/`sources` 的紧凑目录行（保留人类对话、助手回复、`request_user_input` 人类答复与源上下文切换）。删除独立工具 `memory_read_slice`，将 `ListSessions` 与 `ReadSession` 拆入 `sessions` 工具组（`GroupAliases["agent"] = {"delegation", "sessions"}` 且 `ExpandGroups` 使存量 `"delegation"` 预设自动包含 `"sessions"` 以保持向后兼容，后台维护仅授予 `fs` 与 `sessions` 组、不含 `Agent`/`SendMessage`）；`ReadSession` 在 `nodeItems`/`appendProgress`/`noticeItem`/`attachTools` 统一接入 `internal/msg/redact` 脱敏（`turnLimit` 与 `from_seq` 两种分页共用同一脱敏、来源 `sources` 与 `session_message` 契约），新增 `from_seq`/`to_seq` 正序物理区间分页模式，经 `Activity.Branch` + `WriteView.Authorize` 严格鉴权（自动屏蔽隐藏维护分支），并按实际序列化字符预算返回 `nextFromSeq` 保证零跳行。
- **没选什么**：保留 `summary.md` 双写（容易产生系统自写被误判为人工修改的竞态或吞掉用户手改）；按改动大小分叉手工 diff 处理路径；保留旧的 `memory_read_slice` 专用读取工具（与 `ReadSession` 功能重复且增加额外授权/跨上下文绑定面）；在读路径严格拒绝历史旧卡片（会破坏存量记忆可读性）。
- **为什么**：此前 `summary.md` 同时由图书管理员手改和系统刷新重写，基线在写后再读存在竞态，且全量推送大段工具输出会浪费上下文并挤出有效对话；将 `summary.md` 彻底收口为卡片派生视图、把写时校验与跨会话按需读取统一到现有基础设施，三条路径各自只保留单一事实来源，减少维护成本并消除跨部署形态的竞态。
- **何时重新考虑**：若后续需要允许用户删除整个分区或全局摘要来触发清空，或需要跨会话读取范围外更细粒度的权限隔离时，再引入显式命令或作用域授权模型。

## `exec_command` 前台等待边界对齐 Claude Code（默认 120s、上限 600s）

- **选了什么**：`exec_command` 的前台等待窗口设定为默认 120 秒、上限 600 秒、下限 250 毫秒（`tools/domain/exec.go` 的 `ExecYieldDefault`、`ExecYieldMax`、`ExecYieldMin`），并在工具参数描述与 `difftest/compare/intended.go` 同步更新；`write_stdin` 的写入/轮询边界与 `readWait` 保持不变。
- **没选什么**：继续沿用旧的 10 秒默认 / 30 秒上限；改成折中的 30 秒默认；超时直接杀进程。
- **为什么**：日常构建与测试命令（如 `go test`、`npm install`、`make verify`）常在 30–120 秒内结束，10 秒默认或 30 秒上限会把它们频繁推入后台并多出一轮轮询或完成通知。对齐 Claude Code Bash 的 2 分钟 / 10 分钟窗口后与本系统既有的 10 分钟前台上限（`ForegroundLimit`）一致，且 `send-now`、排空与停止仍可随时提前打断等待，不阻塞用户。
- **何时重新考虑**：如果线上观测到较长的默认等待导致模型在不必要的阻塞命令上久等、或前端交互模式要求更早返回后台会话句柄时，再按实测调整默认值。

## 空 `write_stdin` 命中刚结束会话时直接返回待投递完成通知并撤回

- **选了什么**：当 `write_stdin` 仅做空轮询（`chars == ""`）且命中同分支已结束的 `exec_command` 会话时，通过 `tools/app.Queue`（由 `inbox/app.ListQueue` 满足）检查当前分支的待投递 `TaskNotice`（幂等键等于该 `ExecID`）；命中则直接返回通知正文，并在 `toolrt.Outcome.WithdrawNotice`（经 `loop.ResultWrite.WithdrawNotice`）带回通知 ID（不置 `Read`、跳过无意义的 `RecordReadIn`），由 `run/app/loop/writes_results.go` 在提交工具结果的同一事务里调用 `inbox/app.WithdrawNoticeIn` 校验同属主且同分支后按版本 CAS 撤回该通知并发布 `ItemWithdrawnV1`。跨分支轮询、非空输入（含 `\x03`）、通知已被认领或不存在时，保持原有 `"Session ... is no longer running"` 错误文案不变，不截走其他分支的通知。
- **没选什么**：在工具执行阶段直接改写或删除通知（违背“结果随轮次事务提交才算可见”的原则，崩溃会丢输出）；给已结束会话另建输出缓存表；对非空输入也返回旧输出（会误导模型以为字符已经写入）。
- **为什么**：后台命令在 `completeAwait` 的同一事务里提交结束状态与完成通知；模型紧接着发起空 `write_stdin` 轮询时若恰好落在通知入队后、下一次认领前，过去会先拿到报错再在下一轮收到通知。在结果提交事务内原子撤回通知，兼顾单机 SQLite 与多实例 PG 的并发语义：若并发认领先胜出 CAS，撤回返回无操作，最多重复展示一次而绝不丢输出；事务回滚或崩溃则通知保持待投递。
- **何时重新考虑**：如果后续取消自动完成通知或改为由执行记录本身统一承载最终结果视图，可改为直接从执行结果读取。

## 本机执行器启动时捕获一次登录环境，单次脚本以非登录 `shell -c` 运行

- **选了什么**：Unix 端 `machine/hostexec` 执行脚本时改为非登录调用 `{shell, "-c", script}`（与 Windows 端已有的非登录方式一致），将登录环境捕获收口为 `hostexec.LoginEnv` 供 `cmd/desktop` 与 `cmd/mochy` 在启动时各采集一次并通过 `Config.Env` 注入（桌面端继续在采集后剥离 `MOCHY_*`）；`hostexec.New` 在 `Config.Env == nil` 时仍直接使用进程环境，不隐式触发登录 shell。
- **没选什么**：每次命令继续跑 `shell -l -c`（每次调用重复加载 profile，慢机上带来秒级开销，且 macOS `path_helper` 会把系统目录顶回 `PATH` 前面）；用 `--no-rcs` / `--noprofile` 丢掉用户 `PATH`；维持常驻 shell 池（破坏每次独立进程组与重启后记录存活的语义）。
- **为什么**：桌面端此前已在启动时捕获过一次登录环境，每次脚本再用 `-l` 纯属重复开销；把一次捕获提升到两个本机执行器入口后，既保留用户登录 profile 导出的 `PATH` 和环境变量，又消除每条命令的 profile 启动税，并保持测试默认隔离。
- **何时重新考虑**：如果用户强烈依赖不重启执行器即可立即生效的 profile 修改，再评估按需刷新登录环境的显式机制，而不是回到每次命令都起登录 shell。

## 远端子树遍历收口为 `FS.Walk`（协议 1.1），守护进程改用两级动词日志

- **选了什么**：
  1. **子树元数据遍历收口进 `execenv.FS.Walk`**：在 `execenv.FS` 增加 `Walk(ctx, t, WalkSpec{MatchRegex, HashUpTo, MaxMatches, MaxBytes})`，按名称排序深度优先遍历常规文件、不跟随符号链接、跳过不可读子目录，支持下推 Go RE2 正则过滤、按大小上限可选算 SHA-256，以及条数/字节数/软截止截断（`Truncated: true`）。`RootFS`、Docker 容器（NUL 分隔输出）、`fake` 与用户电脑（`machine`）共用同一契约；从 `execenv.Trees` 退休旧 `Walk` 与 `TreeFile`，`Trees` 只保留 tar 流的 `Archive`/`Extract`。`Glob` 与云空间同步（`cloud_pull`/`cloud_push`）统一改走单次 `FS.Walk`，不再逐目录往返 `fs.resolve`/`fs.readdir`；编译出 0 条正则的空模式（如 `/`、`{,}`）在 `Glob` 层直接短路返回无匹配。
  2. **守护进程协议升级到 `1.1` 并硬切老客户端**：`machine/proto.Current` 升至 `1.1`，新增 `fs.walk`（`ProtoWalk = 1.1`），`hostexec` 在调用截止前预留 2 秒软停止并返回已收集条目加 `Truncated: true`。不保留 `< 1.1` 客户端的 `ReadDir` 回退循环，由 `machine/domain.NewCall` 直接返回 `ErrCapabilityMissing`（映射为 `execenv.ErrUnsupported`）。
  3. **守护进程两级人话动词审计日志**：`machine/hostexec/calllog.go` 默认 `INFO` 仅以简短人话动词记录实质动作（`read`、`write`、`remove`、`walk`、`grep`、`run`、`input`、`kill`、`interrupt`、`release`、`destroy`、`relay`），把协议胶水（`world.ensure`、`fs.resolve`、`fs.stat`、`fs.readdir`）降到 `DEBUG`（由 `mochy -v` / `--verbose` 打开），失败与拒绝统一升至 `WARN`；`process.read`/`process.wait` 轮询仍不记日志。不向守护进程透传 AI 工具名。
- **没选什么**：为 `Glob` 另开 `fs.glob` 或塞进 `Searcher`；保留老版守护进程的逐目录 `ReadDir` 慢路径回退；把 AI 工具名沿协议透传给守护进程。
- **为什么**：此前 `Glob` 扫描大型目录树会按目录串行发数千次 WAN RPC，把单次查找拖到十多分钟并在用户终端刷屏 `fs.resolve`/`fs.readdir`。子树元数据枚举加正则/哈希下推是文件系统的通用原语，统一为 `FS.Walk` 后，`Glob` 与云同步在所有世界都缩成常数次往返且不把工具语义泄漏进执行器；两级动词日志让终端诚实呈现本机动作，清晰可读且零跨层耦合。
- **何时重新考虑**：若后续需要支持 `.gitignore` 感知或超大规模树的流式分页遍历，再在 `WalkSpec` 上扩展，而不是为单个工具另建遍历协议。

## 取消长连接 15 分钟硬掐（移除 `StreamMaxAge`），改由注册后复核与 `Resync` 批量查库兜底吊销

- **选了什么**：撤销旧决策 D-id-26 中的 `StreamMaxAge = 15m` 握手上限，保护所有挂在 `StreamMiddleware` 下的长连接（包括交互式容器终端 WebSocket、SSE 事件流和活动流）不再每 15 分钟被服务端无故切断，同时堵住去掉上限后暴露的两处吊销缺口：
  1. **移除固定 15 分钟上限（`identity/app/watch.go`、`service.go`）**：`WatchSession` 仅在非零 `sessionExpires` 到期、收到 `RevokedHint`、`Resync` 核对失效或连接自身结束时关闭；无过期时间的本地凭据不再挂定时器。
  2. **堵住注册空窗（`identity/httpmw/httpmw.go`）**：`StreamMiddleware` 在 `WatchSession` 同步完成 `sessionID` 注册之后，对带 `SessionID` 的凭据立即复核一次 `p.Authenticate`，若会话在初次鉴权到注册之间的窗口内被删/吊销，直接在进入流处理前按 401/503 闭环拒绝。
  3. **全引擎启动 / `Resync` / 低频周期批量索引核对（`identity/app/watch.go`、`identity/data/sessions.go`）**：在 `SessionStore` 增加 `Live(ctx, sessionIDs, now)`，把 16 字节十六进制 `SessionID` 展开为 32 字节主键前缀区间 `[prefix||00.., prefix||ff..]`，每批 64 条以 `UNION ALL` 在单个只读快照内稳定命中 `identity_sessions` 主键 B-tree 索引查验存活与未过期（SQLite 无 `ANALYZE` 也不会退化扫 `renewed_at` 索引，PostgreSQL 共用同一 SQL、零新表零迁移、完全兼容 N-1 回滚）。`WatchRevocations` 在订阅建立后立即核对一次（堵住 HTTP 先启动的启动窗口），并在收到 `store.ResyncTopic`（云端 NOTIFY/Redis 断线重连、单机/桌面队列溢出）或每 15 分钟周期巡检（兜底不发 `RevokedHint` 的管理员手工 SQL 删行，且无活跃连接时零查库）时调用 `Live` 仅踢掉已失效会话、绝不切断健康连接；若查库遇瞬态故障则记警告日志并复用 `kernel.ReadRetryDelay` 指数退避重试。`Config.Sessions` 为必填依赖，无会话且无过期时间的本地凭据在 `StreamMiddleware` 与 `WatchSession` 直接透传，零多余 watcher goroutine。
- **没选什么**：保留 15 分钟硬掐仅靠客户端重连（交互式容器终端 WebSocket 断了无法无感续接，会直接打断用户正在操作的 shell）；只给多实例 PG 做 `Resync` 核对而忽略单机/桌面 SQLite（SQLite 同样会因订阅缓冲满或未知提交发出 `Resync`）；为 `SessionID` 新增列和二级索引（`SessionID` 本就是主键 `hash` 的前 16 字节，前缀范围查询直接命中主键索引，零迁移代价）。
- **为什么**：SSE 流虽然在 PR 1 已支持带内重置和游标无感续接，但 `StreamMiddleware` 同时覆盖交互式终端 WebSocket 与各类事件流，15 分钟一刀切对长时交互是纯粹破坏；改用“同步注册 + 注册后复核 + `Resync` 批量主键范围查库”后，既消除了定时断连，又把退出登录或管理员删会话的吊销保障从“最多拖延 15 分钟”提升到全形态即时/断线重连即刻收敛。
- **何时重新考虑**：若单进程同时在线的会话数增长到数万级且 `Resync` 频繁触发，再评估按活跃连接分页/限速核对或引入会话撤销版本号水位线。

## 向量预召回保持零实现纯接口，首页召回改用 `last_used_at` 轻量 LRU，并收敛调度、前情与选模链路

- **选了什么**：
  1. **向量撤线与轻量 LRU**：`internal/memory/domain/vector.go` 仅保留纯 `VectorIndex` 接口、值类型（`VectorRecord`/`VectorQuery`/`VectorHit`）与 `TODO` 占位，删除 `NoopVectorIndex`、运行时 `Deps.Vectors` 装配、`Reset` 中的向量调用与测试假实现（0 实现不触碰 `single_impl` 与 `deadcode`，`memory_vectors` 表清扫保留到下个版本停访问、再下个版本物理删表）。卡片首页召回收敛为复用既有 `memory_card_stats.last_used_at` + `created_at` 与 `ListedFile.ModTime` 兜底的轻量 LRU（`pinned` 前 8 槽 → `activity_at` 降序），经 L0 `toolrt.PathPolicy.OnRead` 在交付非空卡片正文并释放文件锁后单步校验 `enabled && !resetBusy` 并单调更新 `last_used_at`（非卡片读 0 新增 SQL，移除旧热度/引用计数、`memory_card_read_dedup` 与 1 小时冷却）；`Refresh` 不再为未读卡种表，孤儿统计行按 1 小时宽限窗口在 SQL `DELETE WHERE` 中原子清理。
  2. **固定窗口防抖、停写 `branch_episodes` 与基于分支记录的选模链**：分支调度改为固定 10 分钟首次触发窗口（`COALESCE(due_at, excluded.due_at)`），移除按 $\Delta L$ 分档与长对话重算；维护结束后不再向 `branch_episodes` 写前情提要，仅留空表与级联删除兼容单发版回滚；后台记忆选模收敛为确定性四层链——用户显式选择的记忆模型（`memory_settings.model`）→ 部署默认记忆模型（`DefaultMemoryModel()`）→ 当前待提取分支在 `activity_entries` 中已记录的最后回复模型（`Marks` 逆序回退 `Inherited`，纯手改摘要维护时取最近活跃可见非委派分支的文本模型）→ 部署默认模型（`modelapp.Defaults.DefaultModel`）。不再向 `memory_cursors.last_run_model` 或 `memory_state.last_tool_model` 写状态，桌面端与未配部署默认的自托管无需额外迁移种子或预设猜测即可直接按对话模型整理记忆。
- **没选什么**：保留 `NoopVectorIndex` 挂在运行路径上（只有单实现的空壳接口既无行为又误导读者以为向量索引已接线）；为 LRU 另建新表或新迁移；在 `Read` 热路径上入队 `memory.refresh`；继续靠历史会话漂移模型（`last_tool_model`）决定后台提取模型。
- **为什么**：在真正的语义向量嵌入方案落地前，把空壳实现从组合根和业务路径彻底撤线，既能保持领域接口契约清晰可读，又能避免每次重置或刷新都多维护一层无意义调用；基于 `last_used_at` 与 `ModTime` 兜底的轻量 LRU 零新表即可让冷卡被再次读取后自然回到首页，单步 `OnRead` 省去热路径双事务与行锁竞争；固定防抖、停写 `branch_episodes` 与基于分支记录的四层选模链减少隐式状态与漂移，三种部署形态行为一致可预期。
- **何时重新考虑**：确定引入真实嵌入模型与向量检索后端时，重新实现 `VectorIndex` 并接入运行时装配。

## 远端批量写入协议 `fs.put`（协议 1.2）、`Trees.Extract` 门控与非持久调用载荷派发清空

- **选了什么**：
  1. **非持久调用派发时清空 `op_payload`（`machine/domain`、`machine/app`）**：非持久调用至多派发一次、不会从数据库重发，因此在 `Call.Dispatch` 于 `!c.durable` 时清空 `c.op.Payload`（`RouteLocal` 直接写入 `NULL`，`RouteRemote` 随 `SaveCall` 清空 `op_payload`），仅持久延期指令保留载荷用于重试，避免多兆字节的批量文件载荷滞留膨胀 `machine_calls` 表。
  2. **协议升级到 `1.2`、无状态 `fs.put` 与 `Trees.Extract` 门控（`machine/proto`、`machine/hostexec`、`machine/execenv`）**：`proto.Current` 升至 `1.2`（`ProtoPut = 1.2`），通过 `minProto` 表与 `ProtocolVersion.AtLeast` 在 `NewCall` 门控新操作；新增单层无状态 `fs.put`（线格式 `<FSPutHead JSON>\n<raw>`，省去流式会话状态与 tar/base64 双重编码），由 `hostexec.putFiles` 预检全部段后再加锁按 `e.target`/`resolveIn` 落盘（`Off == 0` 走 `writeRegular` 截断覆写，`Off > 0` 走 `WriteAt` 续写，空 `Segs` 仍建 `Root`），`calllog` 零拷贝仅解析首行记录为 `write`。`machine/execenv.New` 接收 WS `MessageLimit` 计算单次原始字节上限 `putBytes`（并按真实 `json.Marshal` 长度计 64 KiB 头部预算），仅在协商协议 `>= 1.2` 时通过 `treeFS` 暴露 `execenv.Trees`（`Extract` 走 `fs.put`，`Archive` 返回 `ErrUnsupported`），老客户端自动退回原有逐文件 `fs.write` 拉取路径。
  3. **多段大文件原地写入取舍（已确认接受）**：大于 `putBytes`（32 MiB WS 下 4 MiB，1 MiB WS 下 640 KiB）的文件拆成多次 `fs.put` 传输，首段 `Off == 0` 先截断再由后续段 `WriteAt` 续写；若传输中途断线、超时或取消，目标位置会留下已截断的不完整文件（与 `fs.write` 原地写保留 inode/硬链接/符号链接目标、以及 Docker `CopyToContainer` 语义一致），且重新执行 `cloud_pull` 会按哈希差异自动补齐重下。
- **没选什么**：在守护进程维护有状态的流式写入会话（需要处理断线恢复、超时回收与多段去重，复杂度高）；在协议层传 tar 流或把文件正文塞进 JSON 字段（会引入双重 base64 膨胀）；对多段大文件改用同目录临时文件再 `rename`（会破坏既有 inode、硬链接、符号链接跟随与只读目录内覆写语义）；让 `machine_calls` 继续长期留存非持久大载荷。
- **为什么**：此前 `cloud_pull` 同步到用户电脑只能逐文件发 `fs.write`，数百个小文件要串行或小并发走数百次 WAN 往返。引入无状态单层 `fs.put` 并仅在 `>= 1.2` 暴露 `Trees.Extract` 后，小文件合并成极少数 RPC、大文件平滑分片适配 1 MiB 与 32 MiB 两种 WS 帧上限，同时老版守护进程零破坏平滑回退；派发清空 `op_payload` 保证单机 SQLite 与多实例 PG 都不因大批量写入而数据库膨胀。
- **何时重新考虑**：若后续需要面向跨广域网断线恢复的断点续传，或明确要求多段大文件具备写入原子性（且可接受改变符号链接/硬链接覆写语义），再评估显式分阶段上传与原子切换协议。

## 远端小文件批量读取协议 `fs.get`（协议 1.3）与 L0 `execenv.BatchReader`

- **选了什么**：
  1. **协议升级到 `1.3` 与无状态 `fs.get`（`machine/proto`、`machine/hostexec`、`machine/execenv`）**：`proto.Current` 升至 `1.3`（`ProtoGet = 1.3`），新增无状态 `fs.get`（请求为 JSON 路径列表，成功响应为单层原始帧 `<FSGetHead JSON>\n<concat raw>`，拒绝仍走 `Reply{Err}`）。守护进程按路径顺序打开常规文件并统一经 `readLarge` 做读前后 `metaVersion` 校验（中途变长、变短或覆写一律以 `CodeConflict` 拒绝，绝不返回拼接字节），在文件边界上把单次响应原始字节严格封顶在 `1 MiB`（`maxLargeRead`），防止大响应阻塞共享 WebSocket 出队导致 `httprelay` 队头阻塞。
  2. **L0 `execenv.BatchReader` 接缝与 `cloud_push` 小文件合批（`execenv`、`machine/execenv`、`tools/app`）**：在 L0 `internal/execenv/trees.go` 新增可选能力接口 `BatchReader`（仅含 `ReadFiles(ctx, ts) ([][]byte, error)`，契约保证成功时返回切片长度与顺序与 `ts` 一一对应，单文件超响应上限或读中变更返回 `ErrVersionConflict`）。`machine/execenv` 仅在协商协议 `>= 1.3` 时经 `bulkFS` 实现该接口，按真实 `json.Marshal` 长度切分请求并在服务端截断响应时用游标循环补齐剩余路径（对缺换行、空/越界/负值/溢出长度等畸形回包一律报错防死循环与越界）。`cloud_push` 在每批内将 `<= 512 KiB` 且至少 2 个的小文件走 `BatchReader.ReadFiles` 合并读取，大文件继续走并发 `readLocal`；老客户端或不支持 `BatchReader` 的世界自动保持逐文件并发读。
- **没选什么**：在协议层返回 tar 归档（复用 `Trees.Archive` 需要流式 tar 编码、大文件会阻塞共享 WS 队列且难以在路径清单层面与 Walk 哈希去重配合）；把单个 `fs.get` 响应上限抬到多兆字节（会在慢链路上卡住同连接的 `httprelay` 与交互命令）；把大文件也塞进批量接口。
- **为什么**：`cloud_push` 推送大量源码或配置小文件到云空间时，逐文件 `fs.read` 即使并发也会产生数百次 WAN 往返与 JSON+base64 双重编码开销；通过无状态 `1 MiB` 封顶的 `fs.get` 与窄 L0 接缝 `BatchReader`，既把数百个小文件压成极少数往返、又保住共享连接的 `httprelay` 延迟和大文件并发读吞吐，同时对 `< 1.3` 客户端完全向后兼容。
- **何时重新考虑**：若实测发现中等大小文件（256–512 KiB）因串行 `ReadFiles` 出现吞吐瓶颈，可将合批阈值降到 `256 KiB` 或将 `ReadFiles` 纳入批次 `errgroup` 与大文件 `readLocal` 并行，或在遇到 `ErrVersionConflict`（文件在 Walk 后涨过 `1 MiB`）时自动退回单文件 `readLocal`。

## 活动列表改用锚定窗口树级键集分页与 `seen` 单态 `FollowFeed`（取代 D-act-24）

- **选了什么**：
  1. **树级键集分页与单树读取（`activity/data/view.go`、`activity/app/list.go`、`activity/httpapi/httpapi.go`）**：以 `(any_branch_pinned DESC, max_last_activity_at DESC, tree_id DESC)` 作为唯一树排序键（复用 `sessions.go` 相同的归一化 UTC 时间戳 SQL 表达式，保证 SQLite 与 PG 排序和比较一致），在单个 `db.Read` 快照里用 `GROUP BY tree` + `(pinned, ts, tree) < (?, ?, ?)` + `LIMIT limit+1` 查出当页树 ID 与不透明 URL-safe `next_cursor`，再取回这些树的完整列出分支；零新表、零新列、零迁移、零锁。`GET /activity/list` 保留无参整份列表以兼容旧客户端和单版本回滚，新增 `?limit=&after=`（设定默认 50、封顶 200）和 `?tree=<id>` 单树查询。`Search` 同步改为按列表顺序 `pinned DESC, last_activity_at DESC, branch ASC`（对齐 `domain.Order`）排序并补充匹配 `body` JSON 内的 `line_title`。
  2. **`FollowFeed` 状态机与 `POST /activity/stream`（`activity/app/follow*.go`、`activity/sse/sse.go`）**：每个 Owner 保持一条单 reader goroutine，内部只维护整账户的 `seen map[TreeID]Seq`（与客户端窗口大小 K 无关）与客户端集合，移除内存 `latest` 整表缓存、`put` 以及“只在列表快照里存在才发送”的过滤条件。启动时先 `Subscribe` 再用 `Stamps()` 填充 `seen`（冷启动不再跑整库 `All()`）；客户端加入在 reader goroutine 内读顶部 `limit` 页并把共享快照严格排在后续 `trees` 增量之前发给该客户端及 `pref-changed "*"`；`known[tree] == version` 的未变更省略（输出 `{version, unchanged: true}` 并省略 `branches`）留在 `activity/sse` 编码首帧 `EventSnapshot` 时经 `app.SnapshotView` 完成，不侵入 `domain` 和 `FollowFeed`；`Changed` 与 `Resync`（`Stamps` → `Diff` → 仅读 `Trees(changed)`）按 `version > seen[t]` 广播全量增量及 `Deleted(seen[t]+1)`。`POST /activity/stream` 与原有 `GET /activity/stream` 同走 `stream` 路由组（无 REST 超时）。
- **没选什么**：继续在冷启动和重连时全量拉取账户所有会话（大账户首次加载与弱网重连带宽、解析延迟随历史线性膨胀）；为分页另建排序物化表或触发器（多一套写入维护和迁移成本）；在 `FollowFeed` 里按客户端 K 分桶缓存快照（多设备不同 K 会迅速把内存和失效逻辑搞复杂）；废弃 `GET /activity/stream` 或无参 `GET /activity/list`（会破坏滚动发布和 N-1 回滚兼容）。
- **为什么**：大账户会话增长到数千棵树时，整表快照既拖慢首屏也让每次重连重复传输未变数据；锚定窗口把首帧与重连压成常数页大小 + 版本省略，后台单 reader 仍以整账户 `seen` 驱动全部设备的实时增量，概念更少且 SQLite 与 PG 共用同一套可移植 SQL。
- **何时重新考虑**：若单个账户列出树达到数万级导致 `GROUP BY tree` 全表扫描成为瓶颈，再为 `(owner, listed, tree)` 评估专用的树级聚合索引或物化列。
