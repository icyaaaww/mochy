<template>
  <!-- A channel's mark: the site's own for the official channel; a known channel's own;
       a vendor's when its name or address names one; else its first letter on the
       neutral fill. -->
  <span class="ms-avatar" :class="small && 'ms-avatar-sm'" aria-hidden="true">
    <img v-if="official" :src="siteMark" alt="" />
    <img v-else-if="mark" :src="mark" alt="" />
    <template v-else>{{ name.slice(0, 1).toUpperCase() }}</template>
  </span>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { getModelIcon } from '@/shared/utils/modelIcons'
import logoOpenRouter from '@/assets/logo_channel_openrouter.svg'
import logoAiHubMix from '@/assets/logo_channel_aihubmix.svg'
import logoSiliconFlow from '@/assets/logo_channel_siliconflow.svg'
import logoBailian from '@/assets/logo_channel_bailian.svg'
import logoXai from '@/assets/logo_channel_xai.svg'

const props = defineProps<{
  name: string
  baseUrl?: string
  /** The known channel it is (Provider.presetId, or the preset's own id). */
  presetId?: string
  official?: boolean
  small?: boolean
}>()

const siteMark = `${import.meta.env.BASE_URL}favicon.svg`

// The known channels' marks, by their id: the platform's own where its mark is not its
// models' (Bailian is not Qwen, xAI not Grok), else the vendor's model mark.
// A channel the server adds without one here falls back to the rules below.
const presetMarks: Record<string, string | null> = {
  openrouter: logoOpenRouter,
  aihubmix: logoAiHubMix,
  'siliconflow-cn': logoSiliconFlow,
  deepseek: getModelIcon('deepseek'),
  'moonshotai-cn': getModelIcon('kimi'),
  zhipuai: getModelIcon('glm'),
  'alibaba-cn': logoBailian,
  'minimax-cn': getModelIcon('minimax'),
  openai: getModelIcon('gpt'),
  anthropic: getModelIcon('claude'),
  google: getModelIcon('gemini'),
  xai: logoXai,
}

// Vendors a channel's name or address can name, mapped to their model mark. A channel
// is a vendor or a gateway, so model-family keywords ("llama" in "Ollama") do not count.
const vendors: [RegExp, string][] = [
  [/deepseek/, 'deepseek'],
  [/anthropic|claude/, 'claude'],
  [/openai|chatgpt/, 'gpt'],
  [/gemini|googleapis|google/, 'gemini'],
  [/moonshot|kimi/, 'kimi'],
  [/minimax/, 'minimax'],
  [/dashscope|aliyun|qwen|通义|百炼/, 'qwen'],
  [/bigmodel|zhipu|智谱/, 'glm'],
  [/x\.ai|grok/, 'grok'],
]
const mark = computed(() => {
  const own = props.presetId && presetMarks[props.presetId]
  if (own) return own
  const text = `${props.name} ${props.baseUrl ?? ''}`.toLowerCase()
  const hit = vendors.find(([re]) => re.test(text))
  return hit ? getModelIcon(hit[1]) : null
})
</script>
