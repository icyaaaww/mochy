# 接缝：谁定义、谁提供、谁使用

接缝是一种特殊的端口：用哪个实现，只在 host 组装时选定。端口是一个接口，说明“我需要别人帮我做什么”。host 是负责把各部分组装起来的那一层。

本文覆盖全部 8 个接缝。三种部署形态记作：

- desktop：桌面客户端里跑；
- single：单机自托管；
- cloud：多实例云。

这里只回答四个问题：

- 接缝由谁定义；
- 由谁提供（提供方，即具体实现）；
- 被谁使用（消费方）；
- 是哪条“轴”逼出了第二个实现。

轴指的是让实现必须不止一种的那个变化方向，比如“数据存在哪种数据库里”。设不设接缝不看今天有没有第二个实现：按 D-r4b-4（取代 P4），看契约能不能让第二个实现保持正确、代价多少；其余边界由消费方声明的端口预留契约，第二个实现不提前写。每个接缝的签名、保证和消费方义务放在后面各节。

```mermaid
graph LR
  subgraph P["提供方（按形态）"]
    Ppg["store/pg<br/>cloud | single"]
    Psq["store/sqlite<br/>desktop | single"]
    Plfs["blob/localfs<br/>desktop | single"]
    Ps3["blob/s3<br/>cloud（single 可选）"]
    Ploc["identity/local<br/>desktop"]
    Pbi["identity/builtin<br/>single"]
    Poidc["identity/oidc<br/>cloud（single 可选）"]
    Pdk["execenv/docker<br/>single | cloud"]
    Pmc["machine<br/>全部形态"]
    Pvm["vm<br/>cloud（示例）"]
    Pdir["egress/direct、browser、machine<br/>全部形态"]
    Pcap["capture 装饰器<br/>全部形态"]
    Pcs["credsealed、credenv<br/>全部形态"]
    Phf["tools/web/httpfetch<br/>全部形态"]
    Pse["搜索后端子包，如 tools/web/firecrawl<br/>按运维配置"]
    Pwall["wall<br/>全部形态"]
    Plog["logical<br/>仅测试"]
  end

  subgraph S["接缝（定义包）"]
    Sstore["store"]
    Sblob["blob"]
    Sid["identity"]
    Sexec["execenv.Provisioner"]
    Seg["egress.Sender"]
    Scred["model.CredentialSource<br/>（model/app 自持）"]
    Sweb["tools.Web<br/>（tools/web 自持）"]
    Sclk["kernel.Clock"]
  end

  subgraph C["消费方"]
    Chost["host（组装）"]
    Cdata["各有状态上下文的 data 层<br/>conversation、execution、memory、capture、run、inbox、environment、model、usage、files、agent、identity、activity"]
    Cwork["work"]
    Cfiles["files"]
    Ccap["capture"]
    Cmodel["model"]
    Cidapp["identity app 层与 identity/httpmw"]
    Cenv["environment"]
    Ctools["tools"]
    Cexec["execution"]
    Cloop["run 的 loop"]
    Call["work、inbox、run、execution、conversation、usage、memory、activity、capture"]
  end

  Ppg --> Sstore
  Psq --> Sstore
  Plfs --> Sblob
  Ps3 --> Sblob
  Ploc --> Sid
  Pbi --> Sid
  Poidc --> Sid
  Pdk --> Sexec
  Pmc --> Sexec
  Pvm --> Sexec
  Pdir --> Seg
  Pcap --> Seg
  Pcs --> Scred
  Phf --> Sweb
  Pse --> Sweb
  Pwall --> Sclk
  Plog --> Sclk

  Sstore --> Chost
  Sstore --> Cdata
  Sstore --> Cwork
  Sblob --> Cfiles
  Sblob --> Ccap
  Sblob --> Cmodel
  Sid --> Cidapp
  Sid --> Chost
  Sexec --> Cenv
  Sexec --> Ctools
  Sexec --> Cexec
  Sexec --> Cloop
  Sexec --> Chost
  Seg --> Cmodel
  Seg --> Ccap
  Seg --> Chost
  Scred --> Cmodel
  Scred --> Chost
  Sweb --> Ctools
  Sclk --> Call
```

图的说明：

- 服务端回放已被 M47 删除，回放用的提供方和消费方都不在图里。
- capture（录制）在图里两边都出现。它把 egress.Sender 包了一层，所以既是消费方，也是提供方。
- run 的 loop（原 agentloop）给内部运行用的 World 只有文件系统，由 host 用 execenv/scratch 造出来。scratch 不是 Provisioner 的提供方，所以图里没把它画成提供方节点。

## 总览

| 接缝 | 定义包 | 哪条轴逼出第二个实现 |
|---|---|---|
| store | `store` | 存储引擎：PG 还是 SQLite |
| blob | `blob` | 对象存储：本地文件还是共享对象存储 |
| identity | `identity` | 身份：launch token、内置账号还是 OIDC |
| execenv.Provisioner | `execenv` | 工具在哪跑：容器沙箱、用户电脑还是 VM |
| egress.Sender | `egress` | 模型请求从哪发出：服务端、浏览器还是用户电脑 |
| model.CredentialSource | `model/app` | 凭据来源：界面填写的 key 还是 env 注入 |
| tools.Web | `tools/web` | 不是部署轴：搜索后端由运维选 |
| kernel.Clock | `kernel` | 测试需要可推进的逻辑时间 |

下面逐个列出定义包、提供方和消费方。

### store（数据库存储）

为什么有两个实现：存储引擎不同。cloud 多实例用 PG，desktop 用 SQLite，single 二选一。每次部署只用一种。

定义：`store` 包里放接口、错误、值类型、Migrations、IsolationID。事务和只读快照是不透明句柄，执行 SQL 的查询面在子包 `store/query`，只给各上下文的 data 层和提供方用（M59 第 3 步，D-r3-2）。它不 import 任何提供方。契约套件（检查提供方是否守约的公共测试）是 `store/storetest`；两种引擎的测试矩阵在 `store/storetest/matrix`。

提供方：

- `store/pg`：cloud、single。
- `store/sqlite`：desktop、single。它会给状态目录加排他锁，拿到锁后作废上一次启动的存活行，崩溃后的钥匙立刻可被接管（D-r2-10）。

消费方：

- host：ProviderCatalog 按 DSN 的 scheme 选对应的 Open，并汇总 Migrations。cloud 配 sqlite 时直接拒绝。
- 各有状态上下文的 data 层：经 `store/query` 跑 SQL，导出 `Bind(tx)`、`ReadBind(snapshot)`（D-r3-3）。
- 各上下文的 app：持有 `store.DB` 开事务（`InTx`，开事务时用 `Fenced` 声明围栏），持有、往下传句柄，调 Leases、Logs、Hints 这些有类型的操作；不跑 SQL。
- work：用 Leases（钥匙）和 Process（进程存活）驱动认领和接管，用 Hints 和 Resync 叫醒派活循环。
  - 认领：多个进程抢同一个待办；
  - 接管：一个进程挂了，另一个接着跑。
  - 原来还用 Facts（事实）驱动尾随 kind，M59 删掉了（D-r1-1）。
- machine 与 egress：用于 holder epoch（持有者代号）和跨进程路由。

### blob（文件对象存储）

为什么有两个实现：对象存储这一侧的存储引擎不同。单机用本地文件就够；多实例需要一个大家共享、强一致的对象存储。

定义：`blob` 包，归 store 上下文的 durable-infra 管。契约套件 `blob/blobtest`。

提供方：

- `blob/localfs`：desktop、single。
- `blob/s3`：cloud；single 可以配置选用。

消费方：

- files：生成 key，记下上传意向，用 Stat 核对文件确实在了，再提交引用。
- memory：经 files 间接使用。
- capture：在自己的 Store 里写录制的 bundle、整份读出、按日前缀清理过期的。
- model：只用一个窄接口，只调 Capabilities。

### identity（身份认证）

为什么有三个实现：不同形态认人的方式不同。desktop 用本机的 launch token（启动令牌），single 用内置账号，cloud 用外部 OIDC 登录。

定义：`identity` 包是认证签名的唯一来源，里面也有 builtin 需要的依赖端口。中间件入口在 `identity/httpmw`。契约套件 `identity/identitytest`。

提供方：

- `identity/local`：desktop。
- `identity/builtin`：single。
- `identity/oidc`：cloud；single 可选。

消费方：

- identity 的 app 层：Service.Resolve 是唯一直接使用接缝的地方。
- host：只挂 httpmw 和 /auth/ticket。
- 长连接入口：经 StreamMiddleware 认证。
- 其他上下文：只读 `kernel.PrincipalFrom(ctx)` 拿到当前用户。

### execenv.Provisioner（执行环境）

为什么有多个实现：工具要在不同的地方运行，可能是容器沙箱、用户自己的电脑，或者 VM。

定义：`execenv` 包，契约套件 `execenv/execenvtest`。shim 协议放在 `execenv/shim`，它是提供方内部代码。

提供方：

- `execenv/docker`：single、cloud。
- `machine`：全部形态；desktop 走进程内传输。
- `vm`：cloud，作为示例。
- fake：测试用。

消费方：

- environment：Worlds 注册表按 Ref.Provider 选提供方。
- tools：只用 Open。
- execution：按 run id 加 tool_call_id 调 Start，重复调用只算一次；执行结束后 Release。
- run 的 loop：内部运行用 scratch World。
- host：构造各提供方，并维护注册表。

### egress.Sender（模型请求出网）

为什么有多个实现：模型请求可以从不同地方发出，可能是服务端直连、用户浏览器，或者用户电脑。

定义：`egress` 包。值类型只在 `egress/domain` 定义一次。契约套件 `egress/egresstest`，按 Caps（能力）挑选要跑的用例。

提供方：

- `egress/direct`、`egress/browser`、`egress/machine`：全部形态。
- capture 装饰器：包在 Sender 外面。M47 之后只录上游的原始响应。

消费方：

- model：protocol 的每次 Generate、Stream，以及 Probe。
- capture：作为装饰器。
- host：组装 ByLocation，回放时替换。

### model.CredentialSource（模型凭据）

为什么有两个实现：凭据来源不同。用户在界面上填的 key 密封后存进库；运维的 key 从 env 注入。回放用的零凭据已随 M47 删除。

定义：端口在 `model/app`，由使用它的 model 自己持有。Binding 和 CredentialRef 在 `model/domain`，Secret 在 `kernel`。契约套件 `model/app/credtest`。

提供方：

- `model/data/credsealed`、`model/data/credenv`：全部形态。
- credtest 里的内存夹具：测试用。

消费方：

- model：Caller.Call 的每次尝试、Probe、SetChannelKey。
- host.Assemble：调 CheckKeyring，失败只报告、照常启动（D-r4b-8）。

### tools.Web（联网搜索和抓取）

为什么有第二个实现：这不是部署轴。fetch（抓取网页）只有一个实现。第二个实现来自搜索后端，由运维选择，每个后端一个子包。

定义：`tools/web`，是 tools 上下文内部的端口包。拨号守卫 `host/netguard` 由 host 注入。

提供方：

- `tools/web/httpfetch`：全部形态。
- 托管后端子包，每个后端一个：今天只有 `tools/web/firecrawl`（Firecrawl v2），`cmd/server` 按 `--search-backend`（旧配置的 `web.provider`）选，配了才启用。和旧系统一样，配了它，搜索和抓取都走它，httpfetch 只在没配时用。它连的是运维配置的端点，走代理环境变量，不经抓取的拨号守卫；被抓的地址先由工具层的 URL 检查拦。

消费方：

- tools：web_search、web_fetch 两个模型工具。

### kernel.Clock（时钟）

为什么有第二个实现：测试需要可以往前推的逻辑时间。原先的回放栈已随 M47 删除。

定义：`kernel` 包（`kernel/clock.go`），契约套件 `kernel/clocktest`。

提供方：

- wall：真实时钟，全部形态。
- logical：逻辑时钟，各上下文的测试用。

消费方：work、inbox、run、execution、conversation、usage、memory、activity、capture。
