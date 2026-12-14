# 限界上下文

这一部分讲理想架构怎么分块：分成哪些业务领域和上下文，它们之间是什么关系，大家共用哪些概念，每种部署形态下跑几个进程。这里不考虑线上现有代码。接口签名放在 seams 部分。

几个基本词：

- 子域：按业务划出的一大块领域。
- 上下文：一块独立的业务，有自己的数据和规则。代码里每个上下文对应一个顶层目录。
- 形态：同一份代码的部署方式，比如桌面客户端里跑、单台服务器、多实例云端。

## 子域

子域分三类：core 是产品的核心竞争力；supporting 是必须有、但不构成差异化的支撑能力；generic 是和本产品无关的通用能力。

| 子域 | 类型 | 理由 |
|---|---|---|
| conversation-history | core | 会话树、分支、fork 和压缩段是唯一事实来源。回放、续跑和地图都从它推出来。 |
| agent-execution | core | 准入、单写者、接管、委派、提问停靠和回合屏障，决定系统在崩溃和多实例下能否做到"像跟真人聊天"。 |
| agent-capabilities | supporting | 工具、执行环境和用户电脑是 agent 的手脚。规则多，但不构成差异化。 |
| model-access | supporting | 管渠道、目录、故障切换判定和发送位置。线格式由 model/data/protocol 的各协议行编解码。 |
| memory | supporting | 只经三条路接入核心：run 的“运行结束”登记点、向下注册的注入贡献、工具。可以整体关闭。 |
| activity | supporting | 由写者在自己事务里直接更新的跨设备读视图。 |
| files | supporting | 用户作用域的 blob 领域，生命周期和对话无关。 |
| usage-metering | supporting | 每个请求记一条用量事件，再加汇总。计价规则单独变化。 |
| experience | supporting | 录制挂在 I/O 边界上，不进入核心模型。 |
| identity | generic | 认证方式按部署形态替换，没有产品特有的规则。 |
| durable-infra | generic | 存储原语和持久工作调度，和业务无关。 |
| delivery | generic | 进程入口、组合根、发布运维。 |

表里第一次出现的几个词：

- 压缩段：对话太长时，把前面的历史压缩成一段摘要存下来。
- 线格式：发给模型厂商的请求、响应的具体报文格式。
- 准入：收到请求后决定"这次运行能不能开始"的那一步。
- 接管：一个进程挂了，另一个进程把它没跑完的工作接过来继续。
- 连带变化：一次写入要让别的上下文跟着变。同一个库里的连带变化，都在写者自己的事务里做完：向下直接调对方的写入函数，向上只经下层声明的登记点（M59，D-r1-1）。原来“写者记事实、别的上下文按水位尾随”的做法删掉了。
- 登记点：下层声明的一个有类型的回调位置。上层把自己的函数登记进去，下层在自己的事务里调用它，不需要认识上层。
- 注入贡献：每次调模型前，往提示里追加的一段内容，比如记忆。
- 向下注册：高层上下文把自己的工具或注入贡献登记到低层的注册表里，低层不需要认识高层。
- blob：按键存取的文件内容。

## 上下文

一块业务要算一个上下文，得有自己的表、自己的不变式和独立的变化原因（arch-round2 3.13）。按这条，已删的 lab 不在清单里；agentloop 并进了 run；client 不是上下文，它用到的服务端能力见末尾的附表。

每个上下文有个层号，从 L0 到 L9，以 archtest 用的层号表 `testkit/layers` 为准（D-int-10）。M59 第 4 步把 agentloop 并进 run 之后 L6 空过一阵（D-r4-17），问题的生命周期归 inbox 之后，inbox 挪到 L3，environment、tools、agent 依次上移一层，agent 在 L6（D-qin-2）；其他文档里写的 agentloop、agentloop/app，读作 run 的 loop 和 `run/app/loop`，memory 用的 `InternalRun` 由 run 的 loop 提供（代码里还没写），仍经 memory 自己声明的端口、由 host 把构造好的服务传进去（L7 同层互不 import）。依赖规则只有一条：调用方向就是依赖方向（M59 第 3 步，D-r3-1）。

- 上层直接 import 下层导出的 app 和 domain，调它的用例和写入函数，用下层自己的类型。data 和入口包只给本上下文和 host 用。同层的上下文互不 import。
- 跨上下文的原子写，由参与方里层号最高的那个用例发起：它开事务，拿到一个不透明的事务句柄，往下传给各方的写入函数（D-r3-2）。哪些写放进同一个事务，只看用户能不能观察到它们不一致，或者其中一个是否必须恰好跟着另一个发生一次（D-r3-6）。
- 向上只有一种路：下层声明有类型的登记点，上层登记，host 收集（D-r3-10）。
- archtest 按层号表检查 import 图（D-r3-13）。

下面逐个列出每个上下文的四件事：负责什么、自己存什么、明确不管什么、边界为什么划在这里。标题括号里是所属子域和层号。

先解释几个反复出现的词：

- 租约（Lease）：数据库里的一行"这件事现在归我管，到某时刻为止"。要定期续，不续就过期，别人可以接手。
- gen（代号）：租约每换一次主人就加一的数字。
- 围栏（fence）：写数据时附上"我是第几代租约持有者"。代号过时，写入就被拒绝，这样旧进程醒过来也写不进去。
- FenceKey：一把租约对应的键，说明这把租约"围住"的是什么。
- Hint：提示消息，告诉别的进程"有新东西了，去看看"。只由数据的拥有方在事务里显式发，提交后才送出。
- attempt（尝试）：一次 run 的一次执行。进程崩溃或发版后换个进程接着跑，就是同一个 run 的下一个 attempt。
- 工作项（work）：存在数据库里的待办任务，比如"跑这个 attempt"。多个进程可以抢着认领。

### store（durable-infra，能力包）

结论：PG 和 SQLite 真正不同的地方都收在这一层，各仓储只写一次。

- 负责：
  - 事务，以及提交后的回调。app 拿到的是不透明的事务句柄，可以持有、往下传，但不能拿它跑 SQL；执行 SQL 的查询面在 `store/query`，只有 data 层和提供方能用（D-r3-2）。
  - 带钥匙围栏的追加，围栏只核代号。围栏在开事务时声明（`store.Fenced`），事务开头核一次；追加不带围栏参数（D-r3-4）。
  - 钥匙操作：Acquire（含 Steal 参数）/Check/Get/Release/Forget。
  - 进程存活：每个进程一行存活记录、一个续期计时器、进程内“正在用的钥匙”登记、对账、自停、Retire（M59 第 2 步，D-r2-1、D-r2-3）。
  - 事务重做：确定没提交的重跑，声明了围栏的提交未知也重跑（D-r2-6）。
  - 事务内发 Hint，只在拥有方显式调用时发。
  - 按引擎选 SQL；迁移脚本按引擎分目录。
  - Isolate：可以凭 id 重新附着。
- 自己存：
  - 钥匙行 `(key, gen, holder)` 和存活行 `(holder, expires_at)`。
  - hint 的传输（PG NOTIFY 或进程内总线）。
  - 迁移台账和全局迁移锁。
  - SQLite 状态目录的排他文件锁。
- 不管：
  - 业务表结构和查询语义。
  - 选择哪种引擎，由 host 按 DSN 决定。
  - 租约键怎么命名，由拥有方提供。
- 为什么边界在这里：两种引擎真正不同的只有锁、认领、通知、围栏、迁移锁和少量方言写法。把这些收进一层后，各仓储只写一次。然后在 PG 和 SQLite 上用同一套 storetest 做矩阵测试。

### work（durable-infra，L1）

结论：负责在多个进程之间可靠地跑持久工作项，和业务无关。

- 负责：在任意数量的进程之间执行持久工作项，崩溃即止：进程崩了就停，由别的进程接管。具体包括：
  - 按 kind（工作类型）声明的 FenceKey 认领。
  - 叫醒持有者、作废没启动过的条目（`VoidTx`）、超时、接管（持有进程死了才接管，没有续租）。work 不存业务取消（D-r4-2）。
  - 退避重试、改期。
  - 保留期到了就清理；排空。
  - work 自己结束 attempt 时（接管、超时或排空时主动结束、进 Dead）执行 attempt 结束钩子。
- 自己存：
  - 工作项。
  - attempt 历史（序号加 lease gen）。
  - 重试预算。
  - deadline 工作项。
- 不管：
  - 交付模式、谱系、取消和结束子树，这些归 execution。
  - 业务终态怎么映射。
  - 租约键的业务含义。
  - 清理哪些业务数据。
- 为什么边界在这里：调度机制变化的原因是可靠性，和业务无关。FenceKey 由拥有方声明。这样同一把 Lease 既能用来认领工作项，又能当业务流的写者围栏，不需要两套令牌。

### conversation（conversation-history，L2）

结论：持有会话树。历史永久保留，只有当前的写者能往里写。

一个对话是一棵树。每次重新生成、从某条消息分叉，都会长出一个新分支。

- 负责：
  - 按分支只追加的历史。
  - fork。
  - 压缩段。
  - BranchMeta（标题、置顶、删除）。
  - 幂等导入：同一份导入做两次只算一次。
- 自己存：
  - 会话树和分支叶指针。
  - 消息节点，用 msg/wire 的版本化格式，图片只存键。
  - 压缩段和 prompt-version 标签。
  - BranchMeta。
  - 导入幂等键。
- 不管：
  - 列表投影和已读，归 activity。
  - 焦点和挂载，归 environment。
  - run 和写者槽，归 run。写者槽就是"每个分支同一时刻只允许一个 run 在写"的那个占位。
  - 上下文重建策略，归 run 的 loop。
- 为什么边界在这里：
  - 历史永久保留。只有持有 WriterKey(branch) 当前 gen 的 attempt 才能写。
  - 元数据单独存放。如果写进分支日志，会和持有者的连续追加在 expected seq 上冲突。

### execution（agent-execution，L2）

结论：执行树是一次运行唯一的业务状态。一次运行的业务状态在执行行上，调度状态在工作项上，两者不互相复制（M59 第 4 步，D-r4-1）。

这里的“执行”指运行（根执行）、委派（带 parent 的运行）、工具调用、后台命令、提问和审批。运行就是根执行，RunID 就是根 ExecID。

- 负责：
  - 给每个执行一个持久身份。业务状态只有一个状态机：live、stopping、ended、delivered；一套结局；一个只交付一次的结果槽；一个交付模式；一份谱系。
  - 取消：stopping 是唯一的取消标记，停止只有一条路（D-r4-2）；进程级 `StopWatch` 让持有者停下（D-r4-16）。
  - 结束：`EndTree` 是结束执行的唯一函数，一次收掉整棵前台子树（D-r4-3）；`LockRoots` 给动执行树的事务先锁根（D-r4-7）。
  - 运行附表和写者槽：准入幂等键、配置快照、前台窗口；每个分支最多一个活跃运行的部分唯一索引。
  - 事件流：以 (gen, offset) 为游标，可以跨进程续读。
- 自己存：
  - 执行行（含 `started_at`）、owner 和谱系。
  - 后台命令的持久句柄：执行行上的 `handle` 列，转后台时由 `SetDelivery` 写入；内容由 tools 编码，接管的进程凭它重新打开执行环境、接着读同一个进程。
  - 运行附表 `execution_runs`。
  - 结果槽。
  - 流事件块。
  - 提前停止记录（EarlyStop：停止可能先于准入提交）。
- 不管：
  - 运行的规则：准入、驱动一轮、作答、send-now、运行结束、删分支，都归 run。
  - 调度：谁在跑、什么时候跑，归 work。
  - 渲染。
- 为什么边界在这里：
  - 状态往下合、规则往上合（D-r4-1）。tools（L5）要读写执行流和子执行，状态如果放进 L7 的 run，tools 就得向上 import，所以状态留在 L2。
  - 流在结束 1 分钟后清理，生命周期和历史不同，所以不放进 conversation。运行这一行和附表按种类定保留期，永久保留（D-r4-11）。
  - 运行中的输入只走 inbox 一条路，原来的 Pending 日志删掉（D-r4-5）。

### inbox（agent-execution，L3）

结论：持有分支已经有写者时才到的持久输入，以及问题从提出到结论的整个生命周期。

- 负责：
  - 寄给分支的持久输入：排队消息、任务通知。分支正忙时，新消息先存进来，由当前运行在回合边界认领；认领只有这一种时点（D-r4-5）。第一条消息不在这里：准入直接写进分支历史。
  - 问题和审批：提问内容、离开计时、在场租约，校验答案（`ValidateAnswer`）和按离开计时算截止的纯规则；作答、在场上报、超时（工作项 `run.question_timeout`，名字沿用）、进程启动时重开离开计时；同时读问题行和结果槽的查询，以及 environment 读的审批状态（D-qin-1）。
  - 结束问题：结论写进 execution 里问题子执行的结果槽（`ConcludeIn` 调 `EndTree`），再经 work 的 `WakeTx` 唤醒提问的运行（D-r4-6、D-qin-1）。运行结束、send-now、本轮写入是 run 的事务，它们在自己的事务里调 inbox 的 `ConcludeIn`。
- 自己存：
  - 收件箱条目。
  - 问题行：提问内容、`wire_call`、owner、根运行、离开计时。
  - 在场租约。
- 不管：
  - 写工具结果和启动运行，归 run。
  - 挂载电脑：批准的审批由续跑的 use_environment 调用落地（D-qin-3）。
- 为什么边界在这里：
  - 问题行、截止规则和结论的读法是同一条规则，只有一个主人。execution 不 import inbox，所以 inbox 可以在它上面一层、直接结束问题子执行；原来“inbox 和 execution 同层”是从预设层号推出来的（D-qin-1，修订 D-r4-6、D-r4-12）。

### files（files，L2）

结论：用户文件只有一个写入口，安全检查都在这里做。

- 负责：
  - 用户作用域的 blob 领域：聊天附件、消息图片、云空间、头像。
  - 受保护前缀授权，以及按 owner 校验的访问。
- 自己存：
  - 附件和图片键。
  - 云空间文件和元数据。
  - 受保护前缀授权。
- 不管：
  - 沙箱里的文件。
  - 记忆和技能内容的语义。
- 为什么边界在这里：写入口只有一个，安全边界就在这里执行。files 不需要知道消费方的内部约定。

### usage（usage-metering，L2）

结论：每个实际发出的模型请求恰好记一条用量。

- 负责：对每个实际发出的模型请求恰好记一条用量事件。再按用户、模型、会话、谱系汇总。
- 自己存：
  - 用量事件（含谱系 id）。
  - 聚合投影。投影就是专门给读用的数据，这里在写用量的同一个事务里更新。
- 不管：
  - 渠道选择。渠道是调某个模型的一条线路（某个服务商、某个 key）。
  - 计费扣款。
- 为什么边界在这里：
  - 一条用量记录会跨过故障切换和接管，有自己的读侧和计价规则。
  - 谱系 id 在 Begin 时冗余写入，所以不依赖 execution。

### machine（agent-capabilities，L2）

结论：管配对上来的用户电脑，把对电脑的调用转到连着它的那个进程。

- 负责：
  - 配对并认证用户电脑。desktop 的本机也登记为一台 machine。
  - 持有出站连接。
  - 把 exec、文件、进程和 HTTP 中继路由到 holder 所在的进程。holder 就是当前握着这条连接的进程。
- 自己存：
  - 已配对电脑：公钥、指纹、元数据、吊销。
  - 待完成的配对。
  - holder 行和 epoch。
  - 跨进程调用行和流式 body 行。
  - 加密的中继请求头，读完即删。
- 不管：
  - 分支挂哪台电脑，归 environment。
  - 模型请求的语义。
  - 审批措辞，归 inbox。
- 为什么边界在这里：
  - 入站连接只活在某一个进程里，路由和围栏是单独的难题。
  - 三种形态走同一条路径，desktop 只是退化情形。

### identity（identity，L3）

结论：回答"调用者是谁"。认证方式按形态替换，核心只看到 Principal。

- 负责：
  - 回答调用者是谁、属于哪个 owner 作用域、是不是管理员。
  - 提供资料和头像。
  - 认证方式按形态替换。
- 自己存：
  - 账户身份快照。
  - 管理员 allowlist。
  - builtin 单用户登录凭据。
- 不管：
  - 各上下文按 Owner 过滤自己的数据。
  - 功能开关的值。
- 为什么边界在这里：
  - 身份是部署轴之一，必须用 seam（接缝）隔开，核心只看到 Principal。接缝指可以换多种实现的边界，每种实现都要通过同一套测试。
  - HTTP 中间件放在 identity/httpmw 这个入口包里，identity/app 不 import net/http。

### egress（model-access，L3）

结论：负责"从哪里把模型请求发出去"，明文凭据只经这一层出网。

- 负责：
  - 从服务端、浏览器标签页或配对电脑发出一个模型 HTTP 请求。
  - 以 http.RoundTripper 的形式注入模型客户端（model/data/protocol 的各行）。
  - 出网前把占位凭据换成明文。
  - 在每个进程给出同样的就绪判断。
- 自己存：浏览器执行器租约和 holder 行。
- 不管：
  - 渠道选择和故障切换，归 model。
  - 线格式，归 model/data/protocol。
  - 失败分类，归 model。
  - 录制，归 capture。回放已被 M47 删除。
- 为什么边界在这里：
  - "从哪里发"本来就有多个实现。原先回放时也要整体替换，M47 已删除回放。
  - 作为 transport 注入后，明文只经 egress.Auth 出网。

### environment（agent-capabilities，L4）

结论：给每个分支一个当前使用的执行环境。新分支只由准入开出，并在准入时继承父分支的焦点。

执行环境（execenv）就是能读写文件、能跑命令的地方：用户的电脑或沙箱。

- 负责：
  - 给每个分支一个聚焦的执行环境：云沙箱，或挂载的电脑。
  - 在准入事务里继承父分支的焦点。
  - 提供浏览、终端、上传。
- 自己存：
  - 分支的聚焦和挂载。
  - 环境引用 (provider id, Ref)。
- 不管：
  - shell 语义，归 tools。
  - 审批的提问、作答和状态，归 inbox；environment 经 `Approvals`、`CallApprovals` 读 inbox 的 `Questions`。批准的挂载由续跑的 use_environment 调用（`UseMachine`）和读修复落地，作答不往下调 environment，和旧系统一样（D-qin-3，修订 D-r4-22）。
- 为什么边界在这里：环境的身份和生命周期只能有一个拥有者。新分支只由准入开出，准入就是唯一的原子点。

### model（model-access，L4）

结论：管渠道和路由，交出一个能直接用的模型对象。编解码在自己的 data 层 `model/data/protocol`，每种格式一行。

- 负责：
  - 管理渠道、目录和绑定。
  - 解析候选渠道，判定故障切换，跨进程固定 run 用的渠道。
  - 交出 eino 的 ChatModel（由 model/data/protocol 的一行实现），加上 adk.ModelFailoverConfig。
  - 按格式编解码线协议：各行建在官方 SDK 上（openai-go、anthropic-sdk-go），Gemini 只用 genai 的类型、自己收发。
- 自己存：
  - 渠道。
  - 目录条目。
  - 绑定。
  - 运维 fallback 配置。
  - run 渠道固定。
- 不管：
  - 压缩和上下文重建，归 run 的 loop。
  - 用量汇总，归 usage。
- 为什么边界在这里：路由、固定、用量和失败分类会随思考级别、图片投递一起变化。编码的变化原因不同，单独放在 data 层的协议行里。

### tools（agent-capabilities，L5）

结论：工具注册表放在这里，其他上下文往下注册自己的工具，依赖环就断开了。

- 负责：
  - 工具注册表。
  - 按 Selection 和显式的 World 组装工具集。
  - 通用工具。
  - 绑定 eino 的 toolrt 运行时。
  - tools/app.Execute 是 run 的 loop 的基础 Exec。
  - 后台调用的续等（`AwaitBackground.Await`）：交回调用怎么结束的，提交和交付归 run（D-rt1-2）。
- 自己存：
  - 进程内的工具注册表。
  - todo 投影。
- 不管：
  - 委派、记忆、技能、提问这些工具，它们各自注册。
  - 进程树管理，由 execenv 的提供方负责。提供方就是接缝的某一个具体实现。
  - 挂载审批。
  - 工具调用编排，由 eino ToolsNode 负责。
- 为什么边界在这里：工具语义在 execenv 之上只写一次。注册表放在这里，其他上下文向下注册，依赖环就断开了。

### agent（agent-execution，L6）

结论：运行配置在准入时冻结，之后执行只读这份快照。

- 负责：
  - 定义预设、技能、会话草稿和内置 agent。
  - 为每个准入的 run 解析出冻结的 RunConfig。
- 自己存：
  - agent 预设。
  - 会话草稿。
  - 用户技能，放在 files 的 skills/ 前缀下。
- 不管：
  - 指令拼装和执行。
  - 工具实现。
- 为什么边界在这里：配置在准入时冻结，之后执行只读快照。内置 agent 在读取时推出来，不落库。

### run（agent-execution，L7）

结论：run 是一次运行全部规则的拥有者，在依赖图最顶上。它没有自己的表：运行的状态是执行树（execution），调度是工作项（work）（D-r4-1）。

run（运行）指用户发一条消息后，助手完整回答一次的过程。round（轮）指一次模型调用加上它发起的工具调用。

- 负责：
  - 幂等准入，含焦点继承和子运行委派；准入直接把第一条消息写进分支历史（D-r4-5）。
  - 驱动一轮和本轮写入：原来的 agentloop 并进来了，规则在 `run/domain/loop`，驱动和写入在 `run/app/loop`（D-r4-17）。只依赖已提交的历史，所以换个进程也能接着跑；在 eino ADK ChatModelAgent 上执行，上下文溢出时压缩，内部 run 也走这条路径。
  - 续跑、委派、send-now、前台截止转后台（D-r4-19）、唤醒、接管、运行结束、删分支。作答和提问超时归 inbox（D-qin-1）；运行结束、send-now、本轮写入在自己的事务里调 inbox 的 `ConcludeIn` 收掉问题。
- 自己开事务、向下调用的跨上下文用例：准入（含 fork、排队、委派）、本轮写入、send-now 与到期转后台、运行结束、后台工具结束（tools.await 作业：tools 续等调用，run 提交并交付，D-rt1-2）、删分支。后台调用和后台委派的结果经同一个函数交到分支收件箱。它们原来在 host/txcompose，M59 第 3、4 步搬回 run（D-r3-7、D-r4-24）。动执行树的事务先锁根（D-r4-7）。
- 自己存：没有表。进程内的 inject 贡献注册表。
- 不管：
  - 流编码、列表投影。
  - 停止入口和结束子树，归 execution。
  - 渠道和故障切换机制，归 model 和 eino。
  - 释放绑定工作项的租约，归 work。
- 为什么边界在这里：
  - 运行的认领键、分支历史的围栏键、根执行流的围栏键是同一个 `WriterKey(branch)`，是一个一致性边界。执行驱动和运行生命周期共用这把钥匙和同一份已提交历史，拆成两个上下文只多出端口和翻译（D-r4-17）。
  - 下游不声明需要 run 满足的端口，也不收 run 填的回调（tools 原来的 `BranchQueued` 随 D-rt1-2 删掉），所以图中没有环。memory 和 run 同在 L7，互不 import：memory 经 run 声明的“运行结束”登记点和 L0 的 `inject` 接进来，都由 host 登记。
  - 接管时按 Traits.Idempotent 决定：重跑，还是记为 interrupted。

### memory（memory，L8）

结论：核心不能依赖 memory，因为它可以整体关掉，也可能被换掉。现行设计是记忆 v2，详见 [`memory-v2.md`](memory-v2.md)；本节只写边界。

- 负责：按用户学习、整理、在开新 epoch 时载入摘要、重置记忆。学习由一个隐藏的图书管理员 run 完成，它是普通的 agent run，用通用文件工具读写记忆根，用 `ReadSession` 自己拉源对话。
- 自己存：
  - 记忆根下的 Markdown 知识库（`global/`、`sections/<名>/` 里的 `summary.md` 和 `cards/*.md`）：云端和单机在用户的文件空间里，未同步桌面在宿主机目录里。
  - 轻状态表：开关与设置、每分支的双段游标与 `due_at`、每个作用域的维护槽位与摘要基线、卡片的最近使用时间、迁移台账。不存污染标记和引用计数，也不存记忆正文。
- 不管：
  - 准入事务、注入节点的追加和记录，归 run。
  - 文件的存取与 CAS，归 files；路径策略的执行，归 tools。
- 为什么边界在这里：
  - 可以整体关闭，也可能被换成通用检索，所以核心不能反向依赖它。它经 run 的“运行结束”登记点和 L0 的 `inject`、`toolrt` 接缝接进来，都由 host 登记。
  - 维护 run 被接管或失败时，游标不前移，下一轮重做同一段区间。

### monitor（monitor，L8）

结论：持久的定时检查和进程流，按条件唤醒对话，不花 token。设计见 [`docs/monitor.md`](../monitor.md) 和 [`docs/monitor-sources.md`](../monitor-sources.md)。

- 负责：`Monitor`、`MonitorList` 工具和停止（复用 `TaskStop`）；定时源（间隔、一次性、按用户时区的 `cron`）每拍在创建时钉住的世界里跑检查命令，有输出就投通知、唤醒原分支；进程流源常驻一条命令，按持久偏移逐行投递。
- 自己存：`monitors` 表（源、下一拍时间、连续出错次数、进程流的已投递偏移），每个 Monitor 一条 `monitor.fire` 或 `monitor.stream` 工作项。
- 不管：
  - 收件箱投递与唤醒规则，归 inbox 和 run。
  - 命令在哪里、怎样执行，归 environment 和执行环境。
- 为什么边界在这里：
  - 触发源和“要不要叫醒模型”的判断是同一件事的两半，放在一个上下文里，以后的 webhook 源也加在这里。
  - 一拍的身份同时是命令的启动键和收件箱的幂等键，提交是以下一拍时间为条件的更新，三种形态的正确性靠条件更新和行锁，不靠 SQLite 单写者。

### activity（activity，L1）

结论：纯读视图，把每个账户的列表和状态实时推到各台设备。

- 负责：
  - 把每个账户的列表投影、运行中和未读状态、已读回执实时推到各台设备。
  - 转发通用的 account-pref-changed Hint。
- 自己存：
  - 列表投影行，每条分支一行。
  - 每棵树一个版本号。
  - 已读回执。
- 不管：
  - 开关的值（memory、capture 的开关）。
  - 核心数据本身。
- 为什么边界在这里：
  - 它是纯读视图。写者（conversation、run、inbox）在自己事务的最后一步直接调它，只改涉及的分支，再给树的版本号加一（M59，D-r1-4）。
  - 它只 import kernel、msg/wire、store，不依赖任何上下文，所以放在 L1，写者都在它上面。
  - 它只转发通用 Hint，所以不依赖 memory 和 capture。

### capture（experience，L8）

结论：在 I/O 边界上录制原始数据，核心感知不到它。

- 负责：
  - 按录制那一刻判定用户是否同意。
  - 在 egress 边界上录每次模型调用的原始字节，热路径不做 I/O。
  - 收下客户端每轮上传的录制。
  - 管理员的列表、下载、标注，和按开始时间过期。
- 自己存：
  - 同意时段（账本）。
  - 录制：每份一个不可变 bundle（在录制自己的 blob 存储里）加一行索引，完整性只是索引行上的 incomplete 原因集合。
- 不管：
  - 回放，已被 M47 删除。
- 为什么边界在这里：
  - 它以装饰器的方式包住 router 的 egress.Sender，谁的调用只从请求上的谱系读。toolrt、WorldResolve、inject 上的装饰器已随 M47 删除。
  - 详见 03-context-19-capture 和 D-mp48-1 到 D-mp48-12。

### host（delivery，L9）

结论：host 是组合根，只有它知道所有具体实现。

组合根就是程序启动时把各上下文组装起来、把端口接到具体实现上的地方。

- 负责三件事（M59 第 3 步，D-r3-11）：
  - 按形态给每个轴选一个提供方。
  - 构造和接线：把各上下文构造出来，收集它们导出的登记（工具、注入贡献、工作项登记、钩子、登记点回调）交给下层。
  - HTTP 入口：路由、挂载认证、前端托管、/capabilities、SIGTERM 排空。
- 自己存：没有业务状态。
- 不管：
  - 业务规则，包括跨上下文事务（归参与方里层号最高的用例）和调参常数（归各自主人的 domain，D-r3-12）。
  - 端口适配：上层直接调下层，host/wire 里不许有实现上下文端口的导出类型（D-r3-11）。
- 为什么边界在这里：只有 main 知道所有具体实现。form=cloud 配 SQLite 时启动即报错。

## 上下文映射

下图画的是上下文之间的关系。边上的缩写是关系模式：

- SK（shared kernel）：共享内核，双方共用同一份定义。
- OHS（open host service）：上游提供一套公开的服务给多方用。
- CS（customer-supplier）：上游供应、下游使用，箭头从上游指向下游。
- PL（published language）：按一份公开约定的格式交换数据。
- CF（conformist）：下游直接照上游的接口来，不做转换。
- ACL（anti-corruption layer）：防腐层，把外部系统的模型翻译成自己的，不让外部概念渗进来。

kernel 到所有上下文都是 SK，store 到所有有状态的上下文都是 OHS。这两类边太多，图里各只画一条代表。

```mermaid
flowchart LR
  kernel["kernel<br/>共享内核"]
  store["store / blob"]
  work["work"]
  conversation["conversation"]
  execution["execution"]
  inbox["inbox"]
  files["files"]
  usage["usage"]
  machine["machine"]
  identity["identity"]
  egress["egress"]
  environment["environment"]
  model["model"]
  tools["tools / toolrt"]
  agent["agent"]
  run["run"]
  memory["memory"]
  activity["activity"]
  capture["capture"]
  host["host<br/>组合根"]
  client["客户端（范围外）"]
  vendor["上游厂商 API"]
  idp["IdP"]
  daemon["客户端守护进程"]

  kernel -->|"SK"| store
  store -->|"OHS 所有有状态上下文"| work
  work -->|"CS KindSpec 与 FenceKey"| run
  work -->|"CS"| execution
  work -->|"CS"| inbox
  work -->|"CS AttemptEnd 钩子"| usage
  activity -->|"CS 列表更新"| conversation
  activity -->|"CS 列表更新"| inbox
  activity -->|"CS 列表更新"| run
  conversation -->|"CS Append 与 Fold"| run
  execution -->|"CS 执行树 EndTree 附表"| run
  execution -->|"CS"| tools
  execution -->|"PL AG-UI SSE"| client
  inbox -->|"CS Claim 与问题的结束"| run
  execution -->|"CS 问题子执行与结果槽"| inbox
  inbox -->|"CS 审批状态"| environment
  run -->|"CF inject.Contributor"| memory
  tools -->|"CF toolrt.Tool"| run
  tools -->|"CF"| agent
  tools -->|"CF"| memory
  tools -->|"CF"| inbox
  model -->|"CS ModelBinder"| run
  model -->|"CS"| memory
  model -->|"CS ReleaseRunPinsIn"| run
  usage -->|"CS UsageRecorder"| model
  egress -->|"CS RoundTripper"| model
  vendor -->|"ACL model/data/protocol"| model
  idp -->|"ACL identity/oidc"| identity
  machine -->|"CS execenv 提供方"| environment
  machine -->|"CS HttpRelay"| egress
  daemon -->|"PL WS 帧协议"| machine
  environment -->|"CS InheritFocus"| run
  run -->|"CS 运行结束 登记点"| memory
  memory -->|"PL account-pref-changed"| activity
  capture -->|"PL account-pref-changed"| activity
  host -.->|"构造与收集登记"| run
```

图里没有“事实”边了：同一个库里的连带变化，都在写者事务里做完（D-r1-1）。

图里的箭头照上面的图例画关系，不是 import 方向。import 方向以层号表为准：上层 import 下层，archtest 按层号检查（D-r3-13）。

向上只有一种形状：登记点（D-r3-10）。下层声明一个有类型的回调位置，上层登记，host 收集，下层在自己的事务里调用。依赖方向从登记方指向低层，所以不形成环。目前有：

- 向下注册的能力：memory、agent、inbox、run 把 Tool、Intent 登记给 tools；`inject.Contributor` 由 host 登记给 run 的 loop，今天只有 tools 的待办提醒，memory 的注入贡献还没接。capture 的装饰器随 M47 删掉，不再登记。
- 工作项登记：每个上下文的 worker 包导出自己完整的 kind 登记（名字、FenceKey、规格、处理函数、钩子），host 只收集交给 work。
- work 的 AttemptEnd 钩子（execution、usage 登记），run 的“运行结束”（memory 登记）。inbox 的“问题已结算”（D-r1-7）随 M59 第 4 步删掉；作答后来归 inbox，也不往下调 environment（D-r4-6、D-qin-1、D-qin-3）。

回调守 D-int-40：只写本上下文自己的表，或入队一个带去重键的工作项；不开事务，不做 I/O；出错就整次写入失败（D-r1-5）。

跨上下文的原子写不再由 host 拼装（M59 第 3 步，D-r3-7）。例如运行结束：run/app 开事务，先锁根（D-r4-7），调 execution 的 `EndTree` 写结局并收掉整棵前台子树（问题子执行也在里面，D-r4-3），再向下调 model 的 `ReleaseRunPinsIn`，最后把列表变化交给 activity 折叠（D-r3-14）。

## 共享内核

下面这些概念在所有上下文里必须取同一个值。任何一方单独改动，都会破坏围栏、回放或关联。

- ID 类型：Owner、Tree、Branch、Node、Run、Exec、Machine。跨上下文只按 ID 引用，用同一个解析函数。
- `WriterKey(branch) string`：分支流的 FenceKey 和 run.attempt 工作项的 FenceKey 必须是同一个值。这样一把 Lease 同时围住认领和写入。storetest 覆盖这一点。
- `ExecFenceKey(exec) = "exec:" + ExecID` 和 `DeriveExecID(scope string, p kernel.Pos)`：committer、工具续作和回放必须算出同一个值。
- `kernel.Pos{Path, Round, Index}`：ExecID 派生、回放匹配和悬空调用判定共用的身份单位。tool.Pos 是它的别名。
- Secret：唯一的明文凭据类型，只经 egress.Auth 发出。
- RequestID：用来把用量和录制对应起来。
- Principal：每个入口都用它确定作用域、判定 admin。
- `Seq`、`Cursor(gen, offset)`、`LeaseRef`：并发令牌。store 和核心对它们的语义必须一致。
- Clock：业务上的到期时间由应用时钟算好，再作为参数传进去；租约到期用 DB 时钟。回放时可以替换应用时钟。
- ThinkingLevel：agent、model、run 共用。是一个级别词（`^[a-z0-9_-]{1,20}$`，用户可以在模型的级别表里写自己的词，原样发给模型），空表示未设。标准级别从少到多是 off、minimal、low、medium、high、xhigh、max，`Rank` 给出它们的次序，其他词为 -1；auto 表示让模型自己决定，不是一个档位（M60）。

可以跨上下文 import 的包分三档。语言包就是好几个上下文都要用的公共类型，比如消息格式 msg/wire、事件格式 agui。每个上下文内部的 domain 层只放纯业务规则。

| 档 | 包 | 规则 |
|---|---|---|
| 纯语言包 | kernel、msg/wire、agui、tool（只有值类型） | 只 import stdlib、kernel 和其他纯语言包。各上下文的 domain 只能 import 这一档。录制元数据 rec 只有 capture 用，在 `capture/domain/rec`，不算语言包。 |
| eino 绑定包 | msg、inject、toolrt | domain 不得 import。 |
| 能力包 | store、blob、identity、execenv、egress | 定义包加契约测试，实现按部署轴替换。契约测试是所有实现都必须通过的同一套测试。 |

eino 的依赖有三条规矩：

- 纯规则层不见 eino。CI 对每个 `*/domain` 和每个纯语言包跑 `go list -deps`，结果里不得出现 eino。
- 直接 import eino 的包只限白名单：msg、toolrt、run/app/loop、model/app、model/data/*、tools 的非 domain 包、inbox/tool、run/delegatetool、agent/skilltool、memory/tool。
- 版本钉死。eino 和各家 SDK（openai-go、anthropic-sdk-go、genai）各固定一个精确版本，见 go.mod。升级单独提 PR，通过 model/data/protocol 的 golden 测试后才能合入。

## 每种部署形态的进程拓扑

三种形态都在同一个进程里跑全部上下文，不按角色拆进程。形态之间只在四个轴的适配器上不同，由启动参数选择。

| 形态 | 进程 | 存储 | blob | 身份 | 执行环境 | Hint | 其他 |
|---|---|---|---|---|---|---|---|
| desktop | 单进程 | SQLite，状态目录加排他文件锁 | localfs | identity/local | 本机登记为一台 machine，走进程内传输 | 进程内总线 | 只监听 loopback，内嵌前端 |
| selfhost | 单进程 | 默认 SQLite，改 DSN 切到 PG | localfs | builtin 登录 | docker | 进程内总线；用 PG 时为 NOTIFY | 由 host 托管前端 |
| cloud | N 个完全相同的进程 | PG（配 SQLite 时启动即报错） | S3 | OIDC | 共享 DOCKER_HOST（mTLS）加配对电脑 | PG NOTIFY | 任意进程可认领任意工作项 |

多实例是否正确，和形态无关。单进程只是 N=1 的情形。下面几条在三种形态里都成立：

- 认领与接管：任何进程都可以认领 work 项。接管时按 FenceKey 列出租约已过期的候选。租约到期后 Acquire 让 gen 加一，旧持有者之后的追加会被 store 拒绝。
- 设备连接：连接落在接受它的那个进程上，holder 行带 epoch。本进程持有时直接调用。跨进程时走 DB 行加 Hint；流式 body 批量持久化，空闲时才发 NOTIFY。
- 流读取：读者可以在任意进程读已持久化的块，用 (gen, offset) 游标续读，不要求连到写者所在的进程。
- 滚动发布：旧进程在已提交的边界让出租约，新进程接管。

## 附表：客户端能力和服务方

客户端（网页和手机）不是上下文：它在后端进程之外，没有服务端的表和规则，只经 HTTP、SSE、WS 契约用服务端（P7）。草稿、列表缓存、缓存的身份、显示偏好只存在客户端本地，权威来源在下表的服务方。

| 客户端能力 | 服务方上下文 | 契约要点 |
|---|---|---|
| 看一次运行的流、停止 | execution | AG-UI 流按 (gen, offset) 续读；停止是唯一入口，目标已结束时返回终态 |
| 会话列表、运行中、已读 | activity | 账户活动 SSE，以树的版本号续接；流内转发 account-pref-changed |
| 发消息、继续、立即发送、作答 | run | RequestID 由客户端生成，重发返回原结果；作答先到者为准 |
| 排队消息、在场心跳 | inbox | 入队和撤回幂等；心跳按根运行续在场租约 |
| 历史、会话地图、标题置顶 | conversation | 历史只追加，可长期缓存；BranchMeta 按 version 做 CAS |
| 附件、云空间、头像 | files | 按内容摘要幂等，key 按 owner 校验 |
| 选模型、选 agent | model、agent | 只读展示，实际选择在准入时冻结进 RunConfig |
| 登录、资料 | identity | 401 清缓存身份；503 或不可达时保留 |
| 浏览文件、终端 | environment | 终端走 WS |
| 配对电脑 | machine | 配对码一次性，吊销幂等；守护进程的帧协议归 machine |
| 用量统计 | usage | 只读，最终一致 |
| 录制开关、上传录制 | capture | 上传按 (客户端会话, 段号) 幂等；同意按录制那一刻判定 |
| 记忆开关、重置 | memory | 幂等，变更经 account-pref-changed 推到其他设备 |
| 能力和版本协商 | host | `/capabilities` 给出形态、协议版本范围和最低客户端版本 |

两条规则对所有契约都成立：重发的请求带客户端自己生成的编号，写操作返回结算结果或终态，不返回笼统的错误；只有旧客户端忽略后状态仍然正确的新增才算兼容，否则要做版本协商（D-client-app-9、D-client-app-11）。
