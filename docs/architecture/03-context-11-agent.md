## 上下文 agent

> MP-28（11-08）：`CompactionThreshold`、`CompactionPolicy`、`RunConfig.Compaction`、`NewCompactionPolicy`、`ErrInvalidCompaction` 和准入要求模型有窗口都已删掉（D-c28-1）。

> M59 第 3 步（arch-round2 3.2，11-06 定，代码由 r3-handle 落地，r3-move 只落了一部分，未落的见 D-r3-16）对本节的统一改写，正文里旧写法以这里为准：本上下文的 `Atomic` 删掉，独立命令在用例里持有 `store.DB` 直接 `InTx`；data 层导出 `Bind(tx)` 和 `ReadBind(snapshot)`，经 `store/query` 跑 SQL，app 只持有和往下传不透明句柄（D-r3-2、D-r3-3）；追加不带围栏参数，围栏在开事务时用 `Fenced` 声明（D-r3-4）；对下层的读写直接 import 下层的 app 和 domain，用下层的类型，原来“由使用方声明、host 适配”的端口和翻译删掉，只留真有多个实现的和登记点（D-r3-1、D-r3-8）；worker 包导出完整的工作项登记，host 只收集（D-r3-10）；调参常数放在本上下文的 domain（D-r3-12）。 本上下文特有：“这次用哪个 agent”从 host/wire 搬进 agent/app 的一个函数，run 直接调（D-r3-11）；读模型能力直接调 model/app（D-agent-34 被修订）；压缩阈值 0.8 这一步放在 agent/domain，随 arch-round2 3.10 删掉（D-r3-12）。

agent 上下文管的是“这次用哪个 agent、怎么配”。（上下文指一块独立的业务，有自己的数据和规则，代码里是一个顶层目录。）

它定义四样东西：预设（Preset）、技能（Skill）、会话草稿（Draft）和内置 agent。

每个 run 准入时，它把这些配置解析成一份冻结的快照，叫 RunConfig。（run 是用户发一条消息后，助手完整回答一次的过程；准入是决定“这次运行能不能开始”的那一步。）

准入之后，执行方只读这份快照。它不再回头查预设、草稿、技能目录或模型目录。

指令拼装、执行循环和工具实现，都不归本上下文管。

本上下文里的几个基本词：

- **Preset（预设）**：有名字的 agent，分内置和用户自建两类。
- **Draft（草稿）**：只对某一个会话（tree）生效的临时改动。它存的是整份 Spec 的副本。（Spec 是一个 agent 的整份配置，字段见 1.2。）
- **RunConfig**：准入时冻结的快照。里面有所选技能的描述和内容哈希，还有压缩策略。
- **Mode（模式）**：取值 `chat` 或 `agent`。chat 不带工具、技能和执行环境；agent 三者都带。

### 1. 领域（agent/domain）

这一层只放纯业务规则。

#### 1.1 聚合与视图

聚合是要落库、自带规则的数据；视图不落库，读的时候现算。

| 名称 | 形态 | 是否落库 | 键 |
|---|---|---|---|
| Preset | 聚合 | 是 | (Owner, PresetID) |
| Draft | 聚合 | 是 | (Owner, TreeID) |
| Registry | 视图 | 否，读取时派生 | Owner |
| SkillCatalog | 视图 | 否，读取时解析 | Owner |

**Preset 的不变式**（任何时候都必须成立的规则）

1. Spec 必须通过 `ValidateSpec` 校验：
   - Name 匹配 `^[\p{L}\p{N} _-]{1,64}$`。
   - Mode 只能是 chat 或 agent。
   - ToolGroups 和 Skills 里不能有重复项。
   - Model 可以为空。为空时由请求覆盖或草稿来提供（D-agent-28）。
2. Mode=chat 时，ToolGroups 和 Skills 必须为空（D-agent-7）。
3. 同一个 Owner 下，Name 不能重复。
   - 检查这一条要读存储，所以不放在 domain 里。
   - 由 data 层的唯一索引来保证，索引冲突映射成 `ErrNameTaken`（D-agent-11）。
4. PresetID 不能以 `builtin:` 开头。这个前缀留给内置 agent。
5. 每次保存都带 version，由存储做版本 CAS。（CAS：存储里的版本号和带来的一致才写入，否则失败。）

Preset 有四个命令：

- `NewPreset`：校验 Spec 和 ID 前缀，把 version 设为 1，产生 PresetsChanged 事件。
- `Update`：先校验，再整份替换 Spec，version 加一，产生 PresetsChanged。
- `ApplyOverrides`：仅将非 nil 的白名单覆盖字段（`PresetOverrides`）和可选 `name` 叠加到当前 Spec 上，保留 `instructions`、`description`、`mode` 不变，复用 `Update` 校验不变式并递增 version。
- `Delete`：硬删除（直接删掉这一行），产生 PresetsChanged。冻结的 RunConfig 和草稿各自持有完整副本，所以删除后不需要留墓碑（标记“已删除”的记录）（D-agent-13）。

Preset 没有状态机，只有“存在”和“不存在”两种状态。

**Draft 的不变式**

1. 每个 (Owner, TreeID) 最多一份草稿。
2. 草稿存的是整份 Spec 副本，外加 Base（PresetRef 和 BaseVersion），不存补丁（D-agent-2）。基础预设之后被改了或删了，草稿照样能用。
3. Spec 必须通过 `ValidateSpec`。

Draft 的状态机：

```mermaid
stateDiagram-v2
  [*] --> absent
  absent --> editing: "StartDraft + Edit"
  editing --> editing: "Edit"
  editing --> absent: "Discard"
  editing --> absent: "Promote 或 SaveAs 成功"
```

PromoteDraft（提升草稿）是一条跨两个聚合的规则：把草稿写回它的基础预设。结果有三种：

- 基础是用户预设，且它的 version 等于 BaseVersion：就地更新这个预设。
- 基础是内置预设，或者已经被删了：返回 `ErrSaveAsRequired`。
- 基础预设的 version 已经变了：返回 `ErrBaseChanged`。

**Registry 视图**

一个 Owner 的 agent 列表，由 `Builtins()` 加上这个 Owner 的用户预设组成，内置的排在前面。两类 agent 的 ID 互不重叠。

内置 agent 不落库，由代码在读取时生成（D-agent-1），所以是只读的。用户想定制内置 agent，只能另存为一个用户预设（D-agent-3）。

**SkillCatalog 视图**

1. Owner 能看到的技能有两个来源：
   - 全局技能：进程启动时发现的。
   - 用户技能：files 里 `skills/` 前缀下的文件。

   两边同名时，用户技能把全局技能盖住（D-agent-5）。
2. 每个技能由 `ParseSkill` 从内容解析出来，要求：
   - Name、Description 不能为空；以 front matter 声明的名字为名。名字超长、不合 `^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`、和目录不一致只记警告（`SkillWarnings`，D-m31-3）。YAML 在 app 层用现有 yaml.v3 解码，domain 只校验解码后的字段；保留旧文档未加引号冒号的容错。
   - Hash 等于内容的 SHA-256。
3. agent 不存技能的副本，也不存索引。技能内容只有一个来源：files 和全局目录（D-agent-4）。

#### 1.2 值对象

下面是本上下文用到的值类型，注释里写了取值约束。

```go
type Mode string // "chat" | "agent"
type SkillName string   // front matter 声明的名字，非空（D-m31-3）
type SkillSource string // "global" | "user"
type ContentHash string // SHA-256 十六进制串
type CatalogModelID string // 不透明 ID，由 model 上下文解释，空值表示未指定

type Spec struct {
	Name, Description, Instructions string
	Model      CatalogModelID // 可以为空
	ImageModel CatalogModelID // 可以为空
	Thinking   kernel.ThinkingLevel
	Mode       Mode
	ToolGroups []string // 只用字符串，不 import tool（D-agent-12）
	Skills     []SkillName
}

type PresetRef struct { Kind string /* builtin|user|draft|inline */; ID kernel.ID; Version int64 }
type PresetView struct { Ref PresetRef; Spec Spec; ReadOnly bool }

// 白名单见 domain/testdata/run-overrides.json；nil 表示继承，非 nil 空值/空切片表示显式清空
type PresetOverrides struct {
	Model      *CatalogModelID
	ImageModel *CatalogModelID
	Thinking   *kernel.ThinkingLevel
	ToolGroups *[]string
	Skills     *[]SkillName
}

type RunOverrides struct {
	PresetOverrides
	ImageParams *ImageParams
	Chat        bool
} // 不持久化（D-agent-9）
type AgentChoice struct { PresetID kernel.ID; UseDraft kernel.TreeID } // 两个字段只能填一个

type ModelCaps struct { ThinkingLevels []kernel.ThinkingLevel; ContextWindow int } // ContextWindow 单位是 token
type CompactionThreshold float64 // 取值在 (0,1) 内
type CompactionPolicy struct { Window int; Threshold CompactionThreshold }

type Skill struct { Name SkillName; Description string; Source SkillSource; Hash ContentHash }
type SkillPin Skill // 冻结进 RunConfig，拼装提示词时只读这里的 Description（D-agent-27）

type RunConfig struct {
	Source       PresetRef
	Instructions string
	Model        CatalogModelID // 不能为空
	Thinking     kernel.ThinkingLevel
	Mode         Mode
	ToolGroups   []string
	Skills       []SkillPin
	Compaction   CompactionPolicy
}
```

#### 1.3 事件

agent 不发布持久事实（D-agent-10）。（事实：写业务数据时，在同一事务里记下的“发生了什么”，供别的上下文按顺序读。）

下面两个事件只用来通知其他设备刷新：

- `PresetsChanged{Owner}`：用户预设被创建、更新或删除时产生。
- `DraftChanged{Owner, Tree}`：草稿被编辑、丢弃或提升时产生。

data 层在写数据的同一事务里，把它们登记成 `account-pref-changed` Hint（一种刷新提示）。事务提交后才真正发出去。

#### 1.4 领域服务（纯函数）

下面这些函数都是纯函数：不读存储，只按输入算结果。

```go
func ValidateSpec(s Spec) error
func Builtins() []PresetView // ID 以 builtin: 开头，ReadOnly=true，Model 为空，不写死任何目录模型 ID
func ListAgents(builtins []PresetView, user []Preset) []PresetView
func ParseSkill(key SkillName, src SkillSource, content []byte) (Skill, error)
func MergeCatalog(global, user []Skill) []Skill
func Effective(base PresetView, draft *Draft, ov RunOverrides) Spec // 草稿优先于预设，再叠加 RunOverrides
func EffectiveModel(base PresetView, draft *Draft, ov RunOverrides) (CatalogModelID, error)
func NewCompactionPolicy(caps ModelCaps, t CompactionThreshold) (CompactionPolicy, error)
func Resolve(base PresetView, draft *Draft, ov RunOverrides, caps ModelCaps, catalog []Skill, t CompactionThreshold) (RunConfig, error)
func CheckActivation(cfg RunConfig, name SkillName, current Skill) (SkillPin, error)
func PromoteDraft(d Draft, base *Preset) (Preset, error)
```

它们遵守这些规则：

- **取值顺序**：每个字段都按“请求覆盖 > 草稿 > 预设”的顺序，取第一个非空的值。
- **模型**：三处都没给模型，就返回 `ErrModelRequired`。不会退回到某个 owner 默认模型（D-agent-28）。
- **思考级别**：保存和解析都不按 `caps.ThinkingLevels` 检查思考级别和模型（M60，同旧系统 validateToolsAndSkills）：存下的 agent 可能指向后来被删的模型，或别的级别表上的词。实际发什么由 model 的 `ResolveThinking` 在 Bind 时换成最近的级别，没有相近的就不发。
- **压缩策略**：要求 `caps.ContextWindow` 大于 0，Threshold 在 (0,1) 内。不满足就返回 `ErrInvalidCompaction`，不会退回默认窗口（D-agent-31）。
- **钉住技能**：Resolve 把每个选中的技能在 catalog 里找出来，钉成 SkillPin，同时冻结它的 Description 和 Hash。技能不在 catalog 里，返回 `ErrUnknownSkill`。
- **激活技能**：CheckActivation 有两个要求。一是 name 在 `cfg.Skills` 里；二是当前内容的 Hash 等于冻结时的 Hash。Hash 对不上，返回 `ErrSkillChanged`（D-agent-6）。

#### 1.5 错误

| 错误 | 含义 |
|---|---|
| `ErrInvalidSpec` | Spec 字段格式不对 |
| `ErrModeConflict` | chat 模式选了工具组或技能 |
| `ErrReservedID` | 用户预设的 ID 用了 `builtin:` 前缀 |
| `ErrBuiltinReadOnly` | 想更新或删除内置 agent |
| `ErrNameTaken` | 同一 Owner 下重名，由唯一索引冲突映射而来 |
| `ErrPresetNotFound` | 预设不存在 |
| `ErrDraftNotFound` | 草稿不存在；提升或另存后客户端重试，也是这个错 |
| `ErrConflict` | 版本 CAS 失败，或同 id 不同 Spec |
| `ErrBaseChanged` | 提升草稿时，基础预设的 version 已经变了 |
| `ErrSaveAsRequired` | 草稿的基础是内置预设或已被删，只能另存为新预设 |
| `ErrModelRequired` | 请求覆盖、草稿、预设三处都没给模型 |
| `ErrInvalidCompaction` | ContextWindow 不大于 0，或 Threshold 不在 (0,1) 内 |
| `ErrUnknownSkill` | 选中的技能看不到，或要激活的技能不在 RunConfig 里 |
| `ErrSkillManifest` | 技能清单缺描述，或名称和目录键不一致 |
| `ErrSkillChanged` | 激活时，技能内容的哈希和冻结值对不上 |

`ErrDraftNotFound` 和 `ErrConflict` 在战术 JSON 的用例和端口里出现过，但它的 errors 列表里没有。这里补上了。

### 2. 用例（agent/app）

用例是一个完整操作，比如“新建一个预设”。每个用例对应一个类型。

类型有三种：query 是查询，command 是命令，reaction 是对别的上下文的事实做出反应。

| 用例 | 类型 | 输入 | 输出 | 端口 |
|---|---|---|---|---|
| ListAgents | query | Principal | `[]PresetView`，内置在前 | Presets |
| GetAgent | query | Principal, PresetID | PresetView | Presets |
| CreatePreset | command | Principal, PresetID（客户端生成）, Spec | PresetView（version=1） | ModelCatalog, ToolGroups, Presets |
| UpdatePreset | command | Principal, PresetID, Spec, expectedVersion | PresetView | ModelCatalog, ToolGroups, Presets |
| PatchPresetOverrides | command | Principal, PresetID, expectedVersion, `*name`, PresetOverrides | PresetView | ToolGroups, GlobalSkills, UserSkills, Presets |
| DeletePreset | command | Principal, PresetID, expectedVersion | 无 | Presets |
| GetDraft | query | Principal, TreeID | `*Draft`，不存在时为 nil | Atomic, Drafts |
| EditDraft | command | 见表下说明 | Draft | Trees, Presets, Atomic, Drafts, ToolGroups |
| DiscardDraft | command | Principal, TreeID, expectedVersion | 无 | Atomic, Drafts |
| PromoteDraft | command | Principal, TreeID, draftVersion | PresetView | Atomic, Drafts, Presets, Promotions |
| SaveDraftAs | command | Principal, TreeID, draftVersion, PresetID, name | PresetView | Atomic, Drafts, Promotions |
| ListSkills | query | Principal | `[]Skill` 加 `[]SkillProblem` | GlobalSkills, UserSkills |
| ResolveRunConfig | query | Owner, TreeID, AgentChoice, RunOverrides | Resolved | Presets, Atomic, Drafts, ModelCatalog, ToolGroups, GlobalSkills, UserSkills |
| DecodeRunConfig | query（纯函数） | snapshot `[]byte` | RunConfig | 无 |
| ActivateSkill | command（只读） | owner, `tool.Selection`, SkillName | 技能正文字符串 | GlobalSkills, UserSkills |
| PurgeTreeDrafts | reaction | Repos（绑定尾随事务）, TreeID | error | Drafts |

EditDraft 的输入：

- Principal、TreeID、Spec。
- base PresetID：只在第一次创建草稿时需要。
- expectedVersion：填 0 表示创建。
- 树必须是调用者的：先经 `Trees`（conversation 的 `TreeOwner`）查，不存在、已删除、别人的都是 `conversation/domain.ErrTreeNotFound`，HTTP 404 `tree_not_found`，什么都不写（D-olf-1）。

下面展开几个用例。

**幂等与重试**（幂等：同一个请求发两次只算一次）

- CreatePreset 和 SaveDraftAs 用客户端生成的 id。
  - 重试时，如果已经有同 id、同 Spec 的预设，直接把它返回。
  - 同 id 但 Spec 不同，返回 `ErrConflict`。
- PromoteDraft 不另外存一条“提升结果”记录。提交成功后客户端再重试，草稿已经删了，会拿到 `ErrDraftNotFound`。客户端重新读一下预设就行（D-agent-29）。

**ResolveRunConfig**

这个用例在准入事务之外执行，分七步：

1. 取出 base 预设。如果选了 UseDraft，就在 Atomic.Do 里读草稿。
2. 调 `domain.Effective`，得到最终生效的 Spec。
3. 拿 Spec 的 Model 去调 `ModelCatalog.Caps`，得到这个模型支持的思考级别和上下文窗口。
4. 只读 `Spec.Skills` 里列出的技能。全局版和用户版都读，解析后合并。
5. 调 `domain.Resolve`。Threshold 只取运维配置，这个值在构造用例时传进来。
6. 调 `ToolGroups.Known` 校验工具组。
7. 把结果整理成 `Resolved`：
   - Mode、ToolGroups 和 SkillPins 只放进 `tool.Selection`。
   - Snapshot 是整份 RunConfig 编码后的字节。

**DecodeRunConfig**

它把 Snapshot 解回 RunConfig。它和 ResolveRunConfig 的编码互为逆操作，不丢信息，输出里包含 Compaction。host 调它，再把结果转成 AttemptConfig。

**ActivateSkill**

1. 从 `sel.SkillPins` 里解出 Pin。
2. 按 Pin 记录的 Source，读这个技能现在的内容。
3. 先调 ParseSkill，再调 CheckActivation。校验通过后返回正文。

这个用例不 import toolrt 和 eino（D-int-64）。

**PurgeTreeDrafts**

会话被删后，它负责删掉这个会话的草稿。

它是一个导出的写入函数，由 host 组合进删树的事务直接调用（M59 之后没有尾随，D-r1-1）。它自己不开事务，也不调 Atomic.Do（D-int-40）。

### 3. 端口

端口是本上下文自己写的接口，说明“我需要别人帮我做什么”，由别的包来实现。每个接口上面的注释写了谁来实现、行为约定是什么。

先用大白话过一遍：

- **Presets**：存取用户预设，由 agent/data/sql 实现。同 id 同 Spec 重复创建，返回已有的那一行。PG 和 SQLite 跑同一套契约测试（所有实现都必须通过的同一套测试）。
- **Repos、Atomic、Drafts**：读写草稿。
  - Drafts 绑在某一个事务上，自己不开事务。
  - 独立命令通过 Atomic 自开一个短事务。在已经处于事务里的地方（比如尾随处理函数）调 Atomic 会报错。
- **Promotions**：提升草稿和另存。预设的写入和草稿的删除放在同一个事务里，要么都成要么都不成。
- **GlobalSkills**：全局技能，由 agent/data/skilldir 实现。启动时扫一次，之后不变。
- **UserSkills**：用户技能，由 files 上下文实现。每次都读当前内容，不缓存。
- **ModelCatalog**：查模型能力，由 host 实现。只给思考级别和上下文窗口两项。
- **ToolGroups**：校验工具组名字，由 tools 注册表实现。

```go
// 实现方：本上下文的 agent/data/sql。
// 键为 (owner, id)，(owner, name) 唯一。Create 遇到同 id 同 Spec 返回已有行，
// 同 id 不同 Spec 返回 ErrConflict，重名返回 ErrNameTaken。
// version CAS 失败返回 ErrConflict，不存在返回 ErrPresetNotFound。
// 每次写入都在同一事务内发出 Hint。PG 和 SQLite 跑同一套契约测试。
type Presets interface {
	Get(ctx context.Context, owner kernel.OwnerID, id kernel.ID) (domain.Preset, error)
	List(ctx context.Context, owner kernel.OwnerID) ([]domain.Preset, error)
	Create(ctx context.Context, p domain.Preset) (domain.Preset, error)
	Save(ctx context.Context, p domain.Preset, expectedVersion int64) (domain.Preset, error)
	Patch(ctx context.Context, owner kernel.OwnerID, id domain.PresetID, expectedVersion int64, name *string, ov domain.PresetOverrides) (domain.Preset, error)
	Delete(ctx context.Context, owner kernel.OwnerID, id kernel.ID, expectedVersion int64) error
}

// 绑定在单个 store.Tx 上，只能由 agent/data/sql.Bind(tx) 构造，生命周期不超过该 Tx。
type Repos struct{ Drafts Drafts }

// 独立命令自开一个短事务。在已带事务标记的 ctx 上调用返回 ErrNestedTx，
// 所以尾随处理函数里不能用。
type Atomic interface {
	Do(ctx context.Context, fn func(r Repos) error) error
}

// 方法不收 ctx，也不自开事务。expectedVersion=0 表示只在不存在时创建，
// 并发首次编辑恰好一方成功，另一方得到 ErrConflict。DeleteTree 幂等。
// 写入在同一 tx 内登记 Hint。
type Drafts interface {
	Get(owner kernel.OwnerID, tree kernel.TreeID) (*domain.Draft, error)
	Save(d domain.Draft, expectedVersion int64) error
	Delete(owner kernel.OwnerID, tree kernel.TreeID, expectedVersion int64) error
	DeleteTree(tree kernel.TreeID) error
}

// 预设写入和草稿删除在同一事务内完成，任一 CAS 失败就整体回滚并返回 ErrConflict。
type Promotions interface {
	Promote(ctx context.Context, updated domain.Preset, baseVersion int64, owner kernel.OwnerID, tree kernel.TreeID, draftVersion int64) error
	SaveAs(ctx context.Context, created domain.Preset, owner kernel.OwnerID, tree kernel.TreeID, draftVersion int64) (domain.Preset, error)
}

// 实现方：agent/data/skilldir。启动时扫描一次，之后不变，不需要 ctx 和锁。
// 不同进程的版本可能不同，差异由 ErrSkillChanged 暴露。
type GlobalSkills interface {
	List() []SkillFile
	Read(name domain.SkillName) ([]byte, bool)
}

// 实现方：files 上下文，由 main 用 skills/ 授权前缀包装。只读，每次都读当前内容，不缓存。
type UserSkills interface {
	List(ctx context.Context, owner kernel.OwnerID) ([]SkillFile, error)
	Read(ctx context.Context, owner kernel.OwnerID, name domain.SkillName) ([]byte, bool, error)
}

// 实现方：host 从 model/app.GetCapabilities 映射，只映射 Thinking.Levels 和 ContextWindow。
// 不出现 model、llm 或 eino 的任何类型（D-agent-34）。模型不可见时返回 ErrUnknownModel。
type ModelCatalog interface {
	Caps(ctx context.Context, owner kernel.OwnerID, m domain.CatalogModelID) (domain.ModelCaps, error)
}

// 实现方：tools 注册表。纯内存操作，可以并发调用，未知组返回 ErrUnknownToolGroup。
type ToolGroups interface {
	Known(groups []string) error
}
```

### 4. 入口

外部从四个地方调到本上下文。

- **agent/httpapi**：对外的 REST 接口，每个路由调对应的用例。
  - `GET/POST /agents`，`GET/PUT/PATCH/DELETE /agents/{id}`（`PATCH` 仅更新 `run-overrides.json` 白名单字段与可选 `name`，严格拒绝未知字段与空更新）
  - `GET/PUT/DELETE /trees/{tree}/agent-draft`
  - `POST /trees/{tree}/agent-draft/promote` 和 `.../save-as`。save-as 的请求体里带客户端生成的 id。
  - `GET /skills`
- **agent/skilltool**：模型用来激活技能的工具。它实现 `toolrt.Tool`，也就是 eino InvokableTool 加上 `Traits{Idempotent: true}`（标明重复调用是安全的）。
  - 先调 `toolrt.ScopeOf(opts)` 取 Scope。拿不到 Scope 就返回错误。
  - 再把 Scope.Owner、Scope.Selection 和技能名交给 `app.ActivateSkill`。
  - 技能出错时以 error 返回，由 toolrt 转成 IsError 结果。
  - 它是 agent 里唯一允许 import eino 的包（D-agent-33）。
- **agent/tail**：已随 M59 删掉（D-r1-1）。下面是原来的形状，留作对照；`PurgeTreeDrafts` 改由删树事务直接调用。

  ```go
  func Apply(bind func(store.Tx) app.Repos) func(ctx context.Context, tx store.Tx, facts []store.Fact) error
  ```
- **进程内调用**：
  - main 把 ResolveRunConfig 和 ListAgents 适配成 run 上下文声明的端口。委派工具也复用 ListAgents（D-agent-30）。
  - run 只持久化 Snapshot 这一份数据，并且把它当成看不懂的字节，不解析。

### 5. 数据适配器

数据适配器是端口在存储上的具体实现。

- **agent/data/sql**：实现 Presets、Promotions 和 Atomic，并导出 `Bind(tx store.Tx) app.Repos`。
  - 主键是 (owner, id)。(owner, name) 上建唯一索引，唯一冲突映射成 `ErrNameTaken`。
  - 版本 CAS 用 `store.ExpectOne`。Hint 在事务里通过 `Hints.Publish` 登记。
  - (owner, position) 上建唯一索引：读到同一个 MAX(position) 的并发 Create 在索引上相遇，后到者取下一个位置。Reorder 先按 id 顺序锁住该用户的全部 preset 行（PG 上 `ORDER BY id FOR UPDATE`，经 `query.Pick`），并发 Reorder 排队而不死锁（D-r4b-5）。
  - SQL 只写一份各引擎通用的版本。方言差异只通过 `store.Pick` 处理。迁移脚本按引擎分目录。
  - 契约测试用 `storetest/matrix`，在 PG 和 SQLite 上都跑一遍。每个部署只启用一个引擎。
- **agent/data/skilldir**：启动时从 `io/fs`（磁盘目录或内嵌文件）把全局技能读进内存。不用 store。

### 6. 包与允许的 import

每个包只能 import 下表列出的包。

| 包 | 允许 import |
|---|---|
| agent/domain | stdlib, kernel |
| agent/app | agent/domain, kernel, tool（纯语言包）；不得 import toolrt、eino、model |
| agent/data/sql | agent/app, agent/domain, kernel, store |
| agent/data/skilldir | agent/app, agent/domain, io/fs |
| agent/httpapi | agent/app, agent/domain, kernel |
| agent/skilltool | agent/app, agent/domain, kernel, tool, toolrt, eino 的 components/tool 和 schema |
| agent/tail | agent/app, kernel, store |
| agent/contracttest | agent/app, agent/domain, kernel, store |

（语言包：好几个上下文共用的公共类型。）

```mermaid
flowchart TB
  subgraph entry["入口"]
    H["httpapi"]
    T["skilltool<br/>toolrt.Tool"]
    L["tail"]
  end
  subgraph appL["agent/app 用例与端口"]
    A["用例"]
    P["端口接口"]
  end
  D["agent/domain"]
  subgraph dataL["数据适配器"]
    S["data/sql"]
    K["data/skilldir"]
  end
  X["外部上下文<br/>files tools model"]
  H --> A
  T --> A
  L --> A
  A --> D
  A --> P
  S -. "实现" .-> P
  K -. "实现" .-> P
  X -. "经 host 适配实现" .-> P
```

### 7. 本部分的决策

每条决策写成：问题；可选项；选了什么；为什么。

**D-agent-2　草稿存补丁还是存副本**

- 可选：存相对基础预设的补丁；存整份副本加 BaseVersion。
- 选择：整份副本加 BaseVersion。
- 原因：不用定义合并规则。基础预设被改或被删后，草稿也不会悄悄跟着变。

**D-agent-3　用户怎么定制内置 agent**

- 可选：直接覆盖内置的；内置只读，另存为用户预设。
- 选择：内置只读，另存。
- 原因：内置 agent 是读取时生成的，没有可写的那一行。

**D-agent-4　技能要不要建表存起来**

- 可选：agent 自己建技能表；只做解析和合并的视图。
- 选择：只做视图。
- 原因：技能内容已经有唯一的写入口 files。再建一张表，就会有两份事实。

**D-agent-5　同名技能怎么处理**

- 可选：报错；全局优先；用户盖住全局。
- 选择：用户盖住全局。
- 原因：用户写一个同名技能，就是想替换它。Pin 记了 Source，事后查得到用的是哪个。

**D-agent-6　技能内容变了，已冻结的 run 怎么办**

- 可选：悄悄加载新内容；冻结整份内容；冻结哈希。
- 选择：冻结哈希，对不上就报错。
- 原因：不用在每条 run 记录里复制一份技能；内容变了，模型和用户都看得到。

**D-agent-7　chat 能不能带工具或技能**

- 可选：可以；不可以。
- 选择：不可以，写成不变式。
- 原因：chat 的定义就是不用工具，下游不用再判断。

**D-agent-8　模型不支持所选思考级别时怎么办**（被 M60 修订）

- 可选：降到最接近的级别；报错。
- 选择：被 M60 取代：不报错，由 model 在 Bind 时换成最近的级别，没有相近的就不发。原选：报错。
- 原因：旧系统就是这样（Level.Within），用户可以给模型配自己的级别表，存下的 agent 换了模型也要能跑；报错会让这样的 agent 再也起不来。

**D-agent-9　输入框里选的模型存在哪**

- 可选：写进草稿；作为 RunOverrides 跟着请求传进来。
- 选择：RunOverrides，不持久化。
- 原因：每切一次模型就写一次草稿，会产生大量草稿。

**D-agent-10　要不要发布持久事实**

- 可选：发布 PresetChanged 这类事实；只发 Hint。
- 选择：只发 Hint。
- 原因：目前没有哪个消费者需要按顺序读预设的事实。

**D-agent-11　名字不重复由谁保证**

- 可选：domain 读出列表后自己检查；data 层唯一索引。
- 选择：唯一索引。
- 原因：先读后写，在多实例下有竞态；只有索引是原子的。

**D-agent-12　domain 要不要 import tool**

- 可选：RunConfig 里直接嵌 tool.Selection；ToolGroups 用字符串。
- 选择：ToolGroups 用字符串。
- 原因：domain 只依赖 stdlib 和 kernel。

**D-agent-13　删除预设怎么删**

- 可选：软删除加墓碑；硬删除。
- 选择：硬删除。
- 原因：RunConfig 和草稿都有自己的副本，墓碑没人读。

**D-agent-27　SkillPin 要不要带描述**

- 可选：只冻结 Name、Source、Hash；再加上 Description。
- 选择：加上 Description。
- 原因：模型靠描述来挑技能。运行时再去读，拿到的是没冻结的内容。

**D-agent-28　内置 agent 的模型从哪来**

- 可选：写死一个 CatalogModelID；退回到 owner 默认模型；为空时报错。
- 选择：允许为空，三处都为空时报错。
- 原因：
  - 写死的 ID，在用户自己配的目录里一定会失效。
  - owner 默认模型需要新的状态和新的端口。

**D-agent-29　提升草稿后客户端重试**

- 可选：记下提升结果，重试时重放；返回 ErrDraftNotFound。
- 选择：返回 ErrDraftNotFound。
- 原因：草稿已经删了，这件事本身就是已提交的事实，不需要再记第二份。

**D-agent-30　委派工具的子 agent 列表**

- 可选：run 自己合并；复用 ListAgents。
- 选择：复用 ListAgents。
- 原因：合并规则只有一个主人。复制一份，两处列表就会对不上。

**D-agent-31　Threshold 和窗口从哪来**

- 可选：Spec 加一个可选的阈值字段；只用运维值；窗口缺失时退回默认值。
- 选择：只用运维值，窗口缺失时报错。
- 原因：
  - 目前没有按预设调阈值的需求。
  - 猜一个默认窗口，压缩的时机会和模型的真实上限对不上。

**D-agent-31a　尾随事务里怎么删草稿**

- 可选：Drafts 自开事务；用 Bind(tx) 绑到当前事务上。
- 选择：Bind(tx)。
- 原因：在尾随事务里再开事务，会返回 ErrNestedTx。

**D-agent-33　激活工具实现哪个接口**

- 可选：保留旧的 toolrt.Env 形状；实现 toolrt.Tool，从 ScopeOf 取值。
- 选择：实现 toolrt.Tool。
- 原因：toolrt 是工具契约的唯一来源。

**D-agent-34　Caps 返回什么类型**

- 可选：直接用 model/app.Capabilities；agent 自己定义类型。
- 选择：agent 自己的 ModelCaps，只含思考级别和窗口。
- 原因：端口长什么样由使用方决定。模态字段没人读，加上就是 YAGNI（现在用不上的先不做）。

**需要你确认的一处偏离**

战术 JSON 里，D-agent-32 和 ResolveRunConfig 的步骤都写着：Threshold“优先取预设或草稿 Spec 的值”。

但 D-agent-31 写的是 Spec 不加阈值字段。Spec 值对象的定义里也确实没有这个字段。两处互相矛盾。

我按 D-agent-31 写：Threshold 只取运维配置，D-agent-32 里按 Spec 取阈值的那一层不采用。以后要按预设调阈值，在 Resolve 的取值顺序里加一层就行，端口不用改。

另外，战术 JSON 里 D-agent-29、D-agent-30、D-agent-31 各有一条重复的条目：

- 重复的 D-agent-29 和 D-agent-30，结论和第一条一样，上面各合并成一条。
- 重复的 D-agent-31 讲的是尾随事务里删草稿，和 D-agent-31a 是一回事，上面按 D-agent-31a 收录。
