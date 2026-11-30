# 目标结构设计：总览

## 1. 目标与约束

这一节把 owner 的原话拆成一条条必须满足的要求，并说明每条要求落在结构的哪个地方。

### 需求 1：按理想架构重新划分

- 要求：以理想架构为准，不考虑线上代码现状。
  落点：上下文和包按需求重新划分。现有包名不保留，迁移路径也不保留。
- 要求：划分限界上下文。上下文就是一块独立的业务，有自己的数据和规则。
  落点：一块业务要有自己的表、不变式和独立的变化原因，才算一个上下文（arch-round2 3.13）。按这条数，是 01-contexts 列的 19 个，分属 12 个子域；已删的 lab、并进 run 的 agentloop、客户端都不算。核心子域只有 conversation-history 和 agent-execution 两个。
- 要求：分开领域和用例，并给出各自的边界。
  落点：每个上下文内部按"会因为什么而改"分包。分成 `domain`（纯业务规则）、`app`（用例）、`data/*`（存储实现），以及各入口包。`domain` 只能 import stdlib、kernel 和纯语言包。语言包是几个上下文共用的公共类型。
- 要求：接口解耦良好。
  落点：一个上下文要用另一个上下文的能力时，接口（叫"端口"）由使用的一方声明。提供的一方只导出用例类型。两者之间由 host 写一层薄适配器。host 是组合根，负责把各部分装配起来。
  seam 是可以换不同实现的边界，比如存储用 PG 还是 SQLite。seam 的签名只有一份，host 用 `var _ Port = (seam.Iface)(nil)` 在编译期断言两边对得上。

### 需求 2：参考 deepseek harness 的插件边界

- 要求：参考 deepseek harness 的插件边界，并为多实现留出位置。
  落点：采用三方结构：定义包、兄弟提供方包、组合根选择（第 3 节）。提供方就是 seam 的某个具体实现。

### 需求 3：决策点自己定

- 要求：决策点自行决断，并记录选项和理由。
  落点：决策统一编入决策表，用 D-xxx 编号。本总览只引用编号。

### 常驻约束

- 要求：存储引擎可换，一个部署只用一个引擎。
  落点：`store` seam 有两个提供方，`store/pg` 和 `store/sqlite`，按 DSN scheme 选择。cloud 配 SQLite 时启动即报错。SQLite 持有状态目录的排他锁。
- 要求：一套代码服务三种形态，差异只在各轴的适配器上。
  落点：轴有 identity、storage（store、blob）、execution（execenv）和进程拓扑。切换形态只靠 `--form` 加 DSN。
- 要求：先保证多实例正确，单机只是退化情况。
  落点：cloud 由 N 个相同的进程组成，单机就是 N=1。所有 job、计时器、在场状态和截止时间，都存成持久的 work 项（数据库里的待办任务）或 DB 行（D-p5-1）。
  写入由 `store.Lease(key, gen)` 围栏（D-fence-1、D-fence-2）。租约表示某件事现在归哪个持有者管。gen 是租约的代号，每换一次持有者就加一。围栏指写入时带上代号，代号过时的写入被拒。
- 要求：KISS/YAGNI，不做推测性抽象。
  落点：seam 按契约判断：契约能让第二个实现保持正确、预留不多花运行时代价，就设；预留是契约加契约套件，第二个实现不提前写（D-r4b-4，取代 P4 的“已有第二实现才设”）。eino 当作具体依赖直接用，锁定精确版本（D-int-60）；线格式由 model/data/protocol 的各行直接用各家官方 SDK，Gemini 只用 genai 的类型。

由这些要求推出几条硬约束：

- 依赖必须是有向无环图。分层表从 L0 kernel 排到 L9 host，以 archtest 用的 `testkit/layers` 为准，每条依赖边只能指向更低的层。向下注册和下层声明的登记点不算向上的边。CI 检查整张图无环（D-int-10、D-int-71）。
  M59 之后没有"事实"和"尾随"：同一个库里的连带变化，都在写者自己的事务里做完，向下直接调用，向上只经下层声明的有类型登记点（D-r1-1、D-r1-5）。
- 领域包和语言包不能依赖 eino。每个 `*/domain` 包和每个纯语言包，`go list -deps` 的结果里都不能有 eino。只有白名单里的包可以直接 import eino（D-int-64）。
- desktop 二进制不能带用不到的客户端。`cmd/desktop` 不能链接 PG、S3、OIDC 或 docker 客户端。按形态选择的提供方包只由 cmd 的 `ProviderCatalog` 引用，`host/wire` 不 import 它们（D-int-38 一类的决策）。

## 2. 参考规则怎么用

`refs-ddd.json` 里标为 `direct` 的规则原样采用：A1–A4、A7–A16、F1–F7、F9、F11、T1–T3、T5、R1–R4、R6、R7、R12–R14、R17、R19、R20、R25。

下面只列标为 `adapt` 的规则：原规则说什么，本设计改成什么，为什么改。

### A5 聚合

- 原规则：一个事务对应一个聚合，加载整个聚合后再保存。
- 改法：一致性单元改成"一次追加"：在当前 lease 围栏下，按期望的 seq（事件序号），向一条历史流追加一次。不变式在追加时检查，检查的是把已有事件依次折叠（重放）后得到的状态。
- 原因：会话树没有上界，而且只追加。每次写都整体加载，开销太大。

### A6、R9 仓储

- 原规则：只有聚合根有仓储，只提供 Get/Save。
- 改法：历史改用日志式的端口：`Append(stream, expectedSeq, fence, events)`、`ReadRange`/Fold、`Tail(cursor)`。Get/Save 只留给小聚合：渠道、agent、machine、BranchMeta。通用 Update 仍然禁止。
- 原因：整体 Get/Save 的开销是 O(历史)。

### T4、R10 并发

- 原规则：用行 version 做 CAS。
- 改法：历史用 `(stream, seq)` 唯一键加 lease 围栏。冲突时返回 `ErrConflict` 或 `ErrLeaseLost`。持有 lease 期间，写者可以连续追加，不用重读。配置类聚合继续用行 version。
- 原因：run 是在租约下长时间只有一个写者的一串写入，不是一次"读出、修改、写回"。

### F8 重复

- 原规则：超时和重试会产生重复请求。
- 改法：重复的写者还会来自僵尸进程、守护进程重连和 SSE 续读。所以除了版本检查，还必须有 fencing token（带代号的围栏凭证）。
- 原因：重复的来源比 HTTP 重试多。

### F10、T6 恢复

- 原规则：恢复时只校验形状，不重跑创建时的校验。
- 改法：每种历史事件版本都必须永久可读。恢复时用 upcaster（把旧版本事件转成新版本的转换器）折叠。每个事件只断言形状：类型已知、seq 单调、父节点存在。形状不对就报错停止。
- 原因：历史永远不改写，问题是按事件版本存在的。

### T7 事务位置

- 原规则：事务放在 Save 内部。
- 改法：事务放在 `Append` 内部。一个事务同时覆盖围栏校验、seq 校验、事件插入和内联投影，PG 和 SQLite 一致。投影是专门给读用、由事件算出来的数据。
- 原因：围栏校验必须和写入是原子的。

### R5 data 包

- 原规则：一个外部系统一个文件。
- 改法：data 按技术分子包。按形态选择的提供方（`store/pg`、`blob/s3`、`identity/oidc`、`execenv/docker`）做成定义包的兄弟包，不放进各上下文的 data。
- 原因：desktop 二进制不能链接用不到的引擎；每个实现都要单独跑契约测试。契约测试是同一条 seam 的所有实现都必须通过的同一套测试。

### R8 创建与恢复

- 原规则：用 NewXxx 创建，用 Restore(Snapshot) 恢复。
- 改法：历史聚合以第一个事件作为创建。恢复就是"快照加尾部事件"的折叠。修改方法返回待追加的事件。配置类聚合原样采用 R8。
- 原因：历史聚合是由事件重建的。

### R11 读写分离

- 原规则：读写分开，但不做 CQRS。
- 改法：允许内联投影：在同一个 Append 事务、同一个库里写投影表，查询读投影表。仍然没有异步读库。
- 原因：会话列表、对话地图和用量汇总，每次读都重算太贵。

### R15 缓存

- 原规则：缓存包在写者的 data 实现外面。
- 改法：只缓存不可变的数据，也就是按 seq 存取的、已经追加的事件。其余缓存靠尾随历史或 Hint 失效。Hint 是"有新东西了"的唤醒信号。
- 原因：多实例下，写数据的进程和读缓存的进程不是同一个。

### R16 入口

- 原规则：入口只做解析和错误映射。
- 改法：流开始之后再出错，就变成流里或历史里的一个终止事件。认证中间件是按轴替换的适配器：`identity/httpmw` 加 local、builtin、oidc 三个提供方。
- 原因：流比请求活得长；认证方式随形态变化。

### R18 用例 I/O

- 原规则：输入输出是普通结构体。
- 改法：流式用例返回不含协议的 `iter.Seq2[event, error]`，或者接收一个 sink。读取从 `(gen, offset)` 游标开始，由入口转成 AG-UI SSE（前后端之间的流式事件协议）。
- 原因：流式用例没有单一的返回值。

### R21 outbox

- 原规则：在 Save 事务里写 outbox，再由 relay 投递。
- 改法：一个部署只有一个库，同一个库里的连带变化在写者事务里做完，原子提交直接给出“恰好一次”。离开写者事务只有工作项一条路，理由只有外部 I/O、重试、延迟、换执行者四种。Hint（PG NOTIFY 或进程内总线）只负责唤醒，只由拥有方显式发（M59，D-r1-1、D-r1-2）。原来“消费方按提交安全水位尾随事实”的做法删掉了。
- 原因：只追加的历史已经是持久、有序的日志；desktop 也没有 MQ。

### R22 消费幂等

- 原规则：用去重表或消息 ID。
- 改法：消费方的游标和副作用在同一个事务里提交。或者让副作用的键取事件身份（DedupeKey），同一个事件处理两次只算一次。
- 原因：消费的是有序日志，不是 broker。

### R23 跨系统对账

- 原规则：以第三方为准，由 job 对账。
- 改法：只依据自己的历史做崩溃即止恢复：进程随时可能挂，接手的一方只凭历史恢复。新的持有者找出"有开始事件、没有结果"的步骤：幂等的重跑，其余记为中断。
- 原因：模型厂商和工具环境都没有可供查询的记录。

### R24 main 装配

- 原规则：手工装配，main 读配置。
- 改法：每个二进制一个 main（`cmd/server`、`cmd/desktop`、`cmd/mochy`）。由 `ProviderCatalog` 给每个轴选一个提供方。app 不读配置。
- 原因：三种形态在各轴上用不同的适配器。

### R26 分层测试

- 原规则：用真实 DB 的测试在没有 DSN 时跳过。
- 改法：每个 seam 一套共享契约套件（`storetest`、`identitytest`、`execenvtest` 等），所有提供方都要跑。SQLite 总是运行，PG 在没有 DSN 时跳过。仓储测试经 `storetest/matrix.Run` 在两个引擎上都跑。
- 原因：两个引擎的行为必须一致。

### 部分不适用的地方

规则表里每条规则的 fit 都是 `direct` 或 `adapt`，没有整条不适用的。下面几处是部分不适用：

- R21 的 outbox 表和 relay 循环不需要，历史已经承担了这个角色。
- R11 的"不做 CQRS"只保留一半：不建异步读库，但允许同事务的内联投影。
- 有一处偏离了 R5 adapt：store 的可移植 SQL 只写一份，迁移按引擎分目录；而不是每个上下文的 data 再按引擎拆子包（见 D-store 组）。

## 3. 从 harness 插件接口借了什么

我把 harness 为插件抽出的边界理解为三个角色：契约、提供方、宿主。本设计把它们对应到下面三处。

| harness 角色 | 本设计中的对应 | 例子 |
|---|---|---|
| 契约（插件接口定义） | seam 定义包：只放接口、错误、值类型，不 import 任何提供方。另配一套共享契约套件 | `store` + `store/storetest`、`identity` + `identity/identitytest`、`execenv` + `execenvtest` |
| 提供方（插件实现） | 定义包的兄弟包，各自导出形状相同的构造函数 | `store/pg`、`store/sqlite`、`blob/s3`、`blob/localfs`、`identity/{local,builtin,oidc}`、`execenv/docker`、`machine/execenv`、`egress/{direct,browser,machine}` |
| 宿主（加载并选择插件） | `host` 组合根加 cmd 的 `ProviderCatalog`，按形态和 DSN 给每个轴选一个提供方 | cloud 选 pg、s3、oidc、docker。desktop 选 sqlite、localfs、local，本机登记为 machine |

借用了这几点：

- 契约必须写下来，并由测试强制执行。Go 的接口是隐式实现的，没有人替它保证契约（F3）。所以每个 seam 都有契约套件，每个提供方都要通过。
- 提供方之间互不依赖，使用方只认定义包。替换或新增实现时，只加一个包。比如新增一种 VM 执行环境，只加一个 execenv 提供方，shell 语义仍然只写一次。
- 宿主是唯一知道所有提供方的地方，这一点和 R24 一致。

没有借用这几点：

- 不用运行时 DI 注册表，也不动态加载插件（D-p1-1）。提供方在编译期由 main 选定。
  例外：同一形态内需要在运行时挑选的提供方（llm 线格式、egress 发送位置），用带显式 id 的注册表，选择有歧义时报错。
- 不把"凡是外部依赖"都抽成插件（D-seam-1）。设为 seam 的是 store、blob、identity、execenv、egress、clock；其余边界按 D-r4b-4 由消费方声明的端口预留契约。
  - toolrt 不算 seam。它是绑定 eino 的语言包，只有一个实现。它原先的第二个实现是回放，已随 M47 删除（D-seam-1 被 M47 取代）。
  - eino 是稳定依赖，它的 ChatModel 和工具接口本身就是契约，第二个实现直接实现它们，所以当作具体依赖，不另包一层（D-r4b-4）。只隔离会坏的两处：持久历史的格式，以及作为 HTTP transport 的 egress（D-int-60 至 D-int-63）。egress 是负责把 HTTP 请求发出去的那一层。
- 只有一个使用方的端口，不设 seam，由使用方自己定义（P2）。
  - 凭据源由 `model` 自己声明为 `model.CredentialSource`。
  - `tools.Web` 由 `tools` 自己声明。
  - `inject.Contributor` 目前只有 tools 的待办提醒一个实现。它只是一个用来向下注册的语言包，作用是让依赖方向正确，不算 seam。
- 变更通知没有单独做成插件，而是并入 store（D-store-2）。Hint 必须和业务写入在同一个事务里发出，传输方式由引擎决定，不存在第二种有意义的组合。

## 4. 整体结构图

下图把上下文按子域类别分组，列出各 seam 和它的提供方，以及所有入口。箭头表示主要的依赖方向；完整的依赖边以分层表为准。

```mermaid
flowchart TB
  subgraph ENTRY["入口"]
    E1["httpapi<br/>每个上下文一个包"]
    E2["sse<br/>execution.Follow 和 activity"]
    E3["ws<br/>machine 守护进程、浏览器执行器、终端"]
    E4["job<br/>work kind"]
    E5["signal<br/>SIGTERM 触发 work.Drain"]
    E6["cmd/server 加 --form 和 DSN<br/>cmd/desktop<br/>cmd/mochy"]
  end

  subgraph DELIVERY["generic 子域 delivery"]
    host["host<br/>组合根和 ProviderCatalog"]
  end

  subgraph CORE["core 子域"]
    subgraph CH["conversation-history"]
      conversation["conversation"]
    end
    subgraph AE["agent-execution"]
      run["run<br/>含原 agentloop（D-r4-17）"]
      execution["execution"]
      inbox["inbox"]
      agent["agent"]
    end
  end

  subgraph SUPPORT["supporting 子域"]
    tools["tools"]
    environment["environment"]
    machine["machine"]
    model["model"]
    egress["egress"]
    memory["memory"]
    activity["activity"]
    files["files"]
    usage["usage"]
    capture["capture"]
  end

  subgraph GENERIC["generic 子域"]
    identity["identity"]
    work["work"]
    store["store"]
    kernel["kernel 共享内核<br/>ID、WriterKey、Pos、Clock 等"]
  end

  subgraph SEAMS["seam 及其提供方"]
    Sstore["store seam"]
    Pstore["store/pg 用于 cloud 和 selfhost<br/>store/sqlite 用于 desktop 和 selfhost"]
    Sblob["blob seam"]
    Pblob["blob/s3 用于 cloud<br/>blob/localfs 用于 desktop 和 selfhost"]
    Sid["identity seam"]
    Pid["identity/local 用于 desktop<br/>identity/builtin 用于 selfhost<br/>identity/oidc 用于 cloud"]
    Senv["execenv seam"]
    Penv["execenv/docker 用于 selfhost 和 cloud<br/>machine 提供方用于所有形态<br/>execenv/scratch 只供记忆整合"]
    Segr["egress.Sender seam"]
    Pegr["egress/direct、browser、machine"]
    Sllm["llm 线格式"]
    Pllm["model/data/protocol 的各行：openai-go、anthropic-sdk-go、genai 的类型"]
    Sclk["kernel.Clock"]
    Pclk["wall<br/>logical 只供测试"]
  end

  E1 --> host
  E2 --> host
  E3 --> host
  E4 --> work
  E5 --> work
  E6 --> host

  host --> run
  host --> memory
  host --> activity
  host --> Pstore
  host --> Pblob
  host --> Pid
  host --> Penv
  host --> Pegr

  run --> environment
  run --> conversation
  run --> execution
  run --> inbox
  run --> agent
  run --> tools
  run --> model
  conversation --> activity
  capture --> egress
  agent --> model
  agent --> tools
  tools --> environment
  model --> egress
  model --> usage
  environment --> machine
  egress --> machine
  identity --> files

  conversation --> work
  execution --> work
  inbox --> work
  usage --> work
  work --> store

  Pstore --> Sstore
  Pblob --> Sblob
  Pid --> Sid
  Penv --> Senv
  Pegr --> Segr
  Pllm --> Sllm
  Pclk --> Sclk

  store --> Sstore
  files --> Sblob
  identity --> Sid
  environment --> Senv
  egress --> Segr
  model --> Sllm
  CORE --> kernel
  SUPPORT --> kernel
```

图里省略了这些：

- 客户端没画。它不是上下文，不在本设计范围内（P7）；它用到哪些服务端能力，见 01-contexts 末尾的附表。
- 写者对 activity 的列表更新、各登记点的边没画。它们都按分层表计入依赖（M59 之后没有尾随边）。
- 使用方自己持有的端口没画进 seam 组，因为它们不是全局 seam：
  - `model.CredentialSource`，提供方是 credsealed、credenv；credzero 已随 M47 删除。
  - `tools.Web`，提供方是 httpfetch 和各搜索后端。

进程拓扑：三种形态都在一个进程里跑全部上下文，不按角色拆进程（D-topo-1）。

- desktop 和 selfhost 是单进程。
- cloud 是 N 个相同的进程，共用 PG、S3、OIDC 和共享的 DOCKER_HOST。
- 任意进程都可以认领 work 项。接管时 `Acquire` 让 gen 加一，旧持有者再追加就会被 store 拒绝。
