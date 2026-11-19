// 模型图标匹配工具
import logoGPT from '../../assets/logo_GPT.svg'
import logoClaude from '../../assets/logo_claude2.svg'
import logoGemini from '../../assets/logo_gemini.svg'
import logoMeta from '../../assets/logo_meta.svg'
import logoGrok from '../../assets/logo_grok.svg'
import logoDeepseek from '../../assets/logo_deepseek.svg'
import logoDoubao from '../../assets/logo_doubao.svg'
import logoKimi from '../../assets/logo_kimi.svg'
import logoMinimax from '../../assets/logo_minimax.svg'
import logoQwen from '../../assets/logo_qwen.svg'
import logoZhipu from '../../assets/logo_zhipuai.svg'
import logoXiaomi from '../../assets/logo_xiaomi.svg'

// 图标类型
export type ModelIcon = string

// 模型关键词与图标的映射关系。纯小写字母的关键词是家族名，与 ID 的单个 token 整词相等才算命中；
// 其余（中文名，没有分隔符）按子串匹配原串。键是厂商的稳定标识，label 只用于显示。
const iconKeywords = {
  gpt: {
    label: 'GPT',
    keywords: ['gpt', 'openai', 'chatgpt', 'davinci', 'o'],
    icon: logoGPT,
  },
  claude: {
    label: 'Claude',
    keywords: ['claude', 'anthropic', 'opus', 'sonnet', 'haiku'],
    icon: logoClaude,
  },
  gemini: {
    label: 'Gemini',
    keywords: ['gemini', 'bard', 'palm'],
    icon: logoGemini,
  },
  meta: {
    label: 'Meta',
    keywords: ['llama', 'meta', 'facebook', 'codellama', 'muse'],
    icon: logoMeta,
  },
  grok: {
    label: 'Grok',
    keywords: ['grok', 'xai'],
    icon: logoGrok,
  },
  deepseek: {
    label: 'DeepSeek',
    keywords: ['deepseek'],
    icon: logoDeepseek,
  },
  doubao: {
    label: '豆包',
    keywords: ['doubao', '豆包', 'bytedance', '字节', 'skylark', '云雀'],
    icon: logoDoubao,
  },
  kimi: {
    label: 'Kimi',
    keywords: ['kimi', 'moonshot', '月之暗面', 'mooncake'],
    icon: logoKimi,
  },
  xiaomi: {
    label: 'MiMo',
    keywords: ['mimo', 'xiaomi', '小米'],
    icon: logoXiaomi,
  },
  minimax: {
    label: 'MiniMax',
    keywords: ['minimax', 'abab'],
    icon: logoMinimax,
  },
  qwen: {
    label: 'Qwen',
    keywords: ['qwen', '千问', '通义', 'alibaba', '阿里', 'tongyi'],
    icon: logoQwen,
  },
  zhipu: {
    label: 'GLM',
    keywords: ['zhipu', 'glm', 'chatglm', '智谱', 'cogview', 'codegeex'],
    icon: logoZhipu,
  },
} satisfies Record<string, { keywords: string[]; icon: string; label: string }>

/** 厂商的稳定标识（claude、gpt、gemini…），规则按它取值，不按显示名。 */
export type ModelVendor = keyof typeof iconKeywords

const familyKeyword = /^[a-z]+$/
const vendors = (Object.keys(iconKeywords) as ModelVendor[]).map((key) => ({
  key,
  ...iconKeywords[key],
}))
const keywordVendors = vendors.flatMap((vendor) =>
  vendor.keywords.map((keyword) => ({ keyword, vendor }))
)
const vendorByFamily = new Map(
  keywordVendors.filter((k) => familyKeyword.test(k.keyword)).map((k) => [k.keyword, k.vendor])
)
const substringVendors = keywordVendors.filter((k) => !familyKeyword.test(k.keyword))

// token 的家族名：开头的字母段，去掉其后的版本号与后缀（qwen3→qwen、gpt4o→gpt、o3→o）。
function tokenFamily(token: string): string {
  return token.replace(/[^a-z].*$/, '')
}

/**
 * 根据模型名称或 ID 匹配对应的图标
 * 按非字母数字字符切成 token，最早一个家族名命中的 token 决定图标；再按中文名子串匹配；
 * 都不命中时返回 null，由头像画首字母。
 * @param modelNameOrId - 模型的名称或 ID
 */
export function getModelIcon(modelNameOrId: string): ModelIcon | null {
  return vendorOf(modelNameOrId)?.icon ?? null
}

/** 模型所属厂商的名称（Claude、DeepSeek…），与图标同一套匹配；未识别时返回 null。 */
export function getModelVendor(modelNameOrId: string): string | null {
  return vendorOf(modelNameOrId)?.label ?? null
}

/** 模型所属厂商的稳定标识（claude、deepseek…），与图标同一套匹配；未识别时返回 null。 */
export function getModelVendorKey(modelNameOrId: string): ModelVendor | null {
  return vendorOf(modelNameOrId)?.key ?? null
}

function vendorOf(modelNameOrId: string) {
  const lowerModel = modelNameOrId.toLowerCase()

  for (const token of lowerModel.split(/[^a-z0-9]+/)) {
    const vendor = vendorByFamily.get(tokenFamily(token))
    if (vendor) return vendor
  }

  return substringVendors.find((k) => lowerModel.includes(k.keyword))?.vendor
}

/**
 * 获取所有可用的图标及其关键词
 */
export function getAvailableIcons(): Array<{ name: string; icon: string; keywords: string[] }> {
  return Object.entries(iconKeywords).map(([name, config]) => ({
    name,
    icon: config.icon,
    keywords: config.keywords,
  }))
}

/**
 * 根据关键词建议图标
 * @param text - 输入的文本（模型名称或描述）
 * @returns 建议的图标路径
 */
export function suggestIcon(text: string): ModelIcon | null {
  return getModelIcon(text)
}
