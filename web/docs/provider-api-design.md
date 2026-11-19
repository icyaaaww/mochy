# Provider 管理后端接口设计

## 背景

`feat/provider-management` 分支新增了 **模型目录（Model Catalog）** 和 **供应商管理（Provider Management）** 功能。当前两者持久化到 localStorage，所有业务逻辑在客户端运行。

核心问题：
1. **安全**：API Key 以明文存储在 localStorage
2. **一致性**：多设备/多用户场景无法共享状态

## 设计原则

**后端只做配置 blob 的整体存取**，不承接业务逻辑。

理由：Provider/Model 配置是用户级配置数据，不是关系型业务实体。客户端（两个 Pinia store）已完整实现所有业务规则（格式级联、绑定唯一性、解析优先级、排序等），将这些逻辑搬到后端是重复实现且没有额外收益。

服务端职责：
- 配置 blob 整体读写
- API Key 加密存储 + 脱敏返回
- 乐观并发控制（version 冲突检测）

客户端职责（不变）：
- 模型 ID 唯一性、绑定唯一性
- 格式层级约束和级联更新
- 模型删除时级联清理绑定
- 排序、解析、校验等全部业务逻辑

---

## 接口设计

基础路径：`/api/v1`，通过 `chatApiClient` 调用。沿用现有 `requestWithPolicy` 模式。

### 端点总览

| 方法 | 路径 | 用途 |
|------|------|------|
| `GET` | `/config/models` | 读取模型目录配置 |
| `PUT` | `/config/models` | 写入模型目录配置（整体替换） |
| `GET` | `/config/providers` | 读取供应商配置（API Key 脱敏） |
| `PUT` | `/config/providers` | 写入供应商配置 |

**共 4 个端点**。

---

## 数据类型

与 `src/features/provider/types.ts` 对齐，API 传输使用 camelCase（与前端一致）。

```typescript
type RequestFormat = 'OpenAI' | 'OpenAI-Response' | 'Anthropic' | 'Google' | 'Ollama' | 'NewAPI' | 'openrouter'

interface CatalogModel {
  id: string
  name: string
  description: string
  created_at: string
  providerPriority?: string[]      // 供应商 ID 优先级顺序
}

interface ProviderModelBinding {
  modelId: string
  overrideApiId?: string            // 发送给上游的自定义模型 ID
  supportedFormats: RequestFormat[]
}

interface Provider {
  id: string
  name: string
  enabled: boolean
  baseUrl?: string
  apiKey?: string                   // GET: 掩码值; PUT: 三态协议
  hasApiKey?: boolean               // GET only: 是否已配置 key
  supportedFormats: RequestFormat[]
  models: ProviderModelBinding[]
  created_at: string
  updated_at: string
}
```

---

## 各端点详情

### `GET /api/v1/config/models`

```
响应 200:
{
  "version": number,               // 乐观并发版本号
  "updated_at": string,            // ISO 8601
  "models": CatalogModel[]         // 有序数组，顺序即显示顺序
}
```

首次无配置时返回 `version: 0` + 服务端默认模型目录。

### `PUT /api/v1/config/models`

```
请求:
{
  "version": number,               // 必须匹配当前存储的 version
  "models": CatalogModel[]
}

响应 200:
{
  "version": number,               // 递增后的新 version
  "updated_at": string,
  "models": CatalogModel[]
}

响应 409:
{
  "error": "version_conflict",
  "current_version": number,
  "current_data": { ... }          // 当前最新配置，供客户端合并/重载
}
```

`version: 0` 的 PUT 视为首次创建（INSERT）。

### `GET /api/v1/config/providers`

```
响应 200:
{
  "version": number,
  "updated_at": string,
  "providers": Provider[]           // 有序数组，顺序即优先级
}
```

**API Key 脱敏**：`apiKey` 返回掩码值（如 `"sk-****032b"`），`hasApiKey: true` 表示已配置。无 key 时 `apiKey` 为 undefined，`hasApiKey: false`。

首次无配置时返回 `version: 0` + 服务端默认供应商配置。

### `PUT /api/v1/config/providers`

```
请求:
{
  "version": number,
  "providers": Provider[]
}

响应 200: 同 GET 格式（含脱敏后的 apiKey）
响应 409: 同 models 的 409 格式
```

#### API Key 三态协议

PUT 中每个 Provider 的 `apiKey` 字段：

| 客户端发送 | 服务端行为 |
|---|---|
| `"apiKey": "sk-newkey..."` (非掩码格式的真实 key) | 加密存储新 key |
| `"apiKey": undefined` / 字段缺失 / 掩码值原样回传 | 保留已存储的 key 不变 |
| `"apiKey": ""` (空字符串) | 清除已存储的 key |

服务端识别掩码值的方式：匹配 `****` 模式。客户端正常使用时，GET 返回的掩码值会原样存在 Provider 对象中，PUT 时服务端识别为"保留"。

---

## 乐观并发控制

- 每个配置 blob 独立维护单调递增 `version`（从 1 开始，0 表示未创建）
- GET 返回当前 version
- PUT 必须携带 version，服务端比对：
  - 匹配 → 写入成功，version + 1
  - 不匹配 → 409，返回当前最新配置
- 客户端收到 409 后的处理：提示用户配置已被其他设备更新，重新加载

---

## 后端存储

### 数据库 Schema

```sql
CREATE TABLE IF NOT EXISTS user_configs (
    user_id     VARCHAR NOT NULL DEFAULT '',  -- 无 auth 时为空串
    config_key  VARCHAR NOT NULL,             -- 'models' 或 'providers'
    version     INTEGER NOT NULL DEFAULT 1,
    data        JSONB   NOT NULL DEFAULT '{}',
    updated_at  TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (user_id, config_key)
);

CREATE TABLE IF NOT EXISTS provider_api_keys (
    user_id       VARCHAR NOT NULL DEFAULT '',
    provider_id   VARCHAR NOT NULL,
    encrypted_key BYTEA   NOT NULL,
    updated_at    TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (user_id, provider_id)
);
```

- `user_configs.data`：存储完整的 models 数组或 providers 数组（providers 中不含明文 apiKey）
- `provider_api_keys`：独立存储加密后的 API Key，与配置 blob 解耦
- 加密方式：AES-256-GCM，密钥从环境变量 `PROVIDER_ENCRYPTION_KEY` 读取

### PUT 处理流程

1. 校验 version：`SELECT version FROM user_configs WHERE user_id = $1 AND config_key = $2`
2. version 不匹配 → 409
3. 对 providers 配置：遍历 providers 数组处理 apiKey 三态
4. 去除明文 apiKey 后存入 `user_configs.data`
5. 更新 `provider_api_keys`（新增/保留/删除）
6. `UPDATE ... SET version = version + 1, data = $3, updated_at = NOW()`
7. 返回脱敏后的完整配置

---

## Chat 集成

客户端解析模型后，在 `forwardedProps` 中携带 provider 上下文：

```typescript
forwardedProps: {
  model: "deepseek/deepseek-v3.2",       // 解析后的 API 模型 ID
  provider: {                             // 用户配置的 provider 信息
    id: "2",                              // provider config ID
    baseUrl: "https://openrouter.ai/api/v1",
    format: "openrouter",                 // 告诉后端使用哪个 SDK adapter
  },
}
```

后端处理：
1. 若 `forwardedProps.provider` 存在 → 从 `provider_api_keys` 查找加密 key，解密后创建对应 SDK client
2. 若不存在 → 回退到现有 `MixedProvider`（YAML 配置的服务端 provider）

API Key 绝不经过客户端传输（chat 请求中不含 key，仅含 provider ID 供服务端查找）。

---

## 前端迁移方案

### Phase 1：双写（向后兼容）

1. Store 初始化：先尝试 API GET，失败则 fallback localStorage
2. API 返回 `version: 0` 且 localStorage 有数据 → 自动 PUT 到 API（一次性迁移）
3. `debouncedSave` 同时写 API 和 localStorage

### Phase 2：API 为主

1. Store 从 API 加载为主，localStorage 仅作为离线缓存
2. 每次 API 写入成功后同步写 localStorage

---

## 验证方案

1. **并发控制**：两个客户端同时修改 → 后者收到 409 → 重载后可正常保存
2. **API Key 安全**：GET 响应中 apiKey 为掩码、Chat 请求中无 apiKey
3. **三态协议**：新增 key → 掩码返回 → 原样回传保留 → 空串清除
4. **首次加载**：无配置 → version:0 + 默认值 → PUT 创建 → 后续正常读写
5. **localStorage 迁移**：有 localStorage 数据 → API 返回 version:0 → 自动推送 → 后续从 API 读取
6. **Chat 集成**：选择用户配置的 provider 发送消息 → 后端正确使用对应 key 和 baseUrl
