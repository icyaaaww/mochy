<template>
  <!-- Admin-only usage statistics. Rendered as the 'usage' settings section, so
       the enclosing SettingsPanel owns the header + scroll container. Cells come
       per (user, model) with server-computed cost; we roll them up client-side. -->
  <div class="py-5 md:py-6 space-y-4">
    <!-- Dimension switch -->
    <div class="flex items-center justify-between">
      <span class="text-sm text-ink">按维度</span>
      <PillToggle
        :model-value="dimension"
        :options="dimensionOptions"
        aria-label="按维度"
        @update:model-value="setDimension"
      />
    </div>

    <!-- Loading -->
    <div v-if="loading" class="py-10 flex justify-center">
      <Loader2 :size="22" class="animate-spin text-ink-3" />
    </div>

    <!-- Error -->
    <p v-else-if="error" class="py-8 text-center text-sm text-danger-ink">{{ error }}</p>

    <!-- Empty -->
    <p v-else-if="cells.length === 0" class="py-8 text-center text-xs text-ink-3">暂无用量数据</p>

    <!-- Table: the one ruled list in settings. Its dense rows of figures need a line to read
         across, so it keeps full-width rules and no frame round it. The figure columns pad
         8px a side so all seven, with the model marks, fit the 42rem column unscrolled. -->
    <div v-else class="overflow-x-auto">
      <table class="w-full text-sm">
        <thead>
          <tr class="text-left text-xs text-ink-3 border-b border-line">
            <th class="px-3 py-2 font-normal">
              {{ dimension === 'user' ? '用户 / 模型' : '模型' }}
            </th>
            <th class="px-2 py-2 font-normal text-right">调用</th>
            <th class="px-2 py-2 font-normal text-right">输入</th>
            <th class="px-2 py-2 font-normal text-right">输出</th>
            <th class="px-2 py-2 font-normal text-right">总 token</th>
            <th class="px-2 py-2 font-normal text-right">约成本</th>
            <th class="px-2 py-2 font-normal text-right">失败</th>
          </tr>
        </thead>

        <!-- By model: one flat row per model. -->
        <tbody v-if="dimension === 'model'">
          <tr
            v-for="row in byModel"
            :key="row.key"
            class="h-9 border-b border-edge last:border-0 hover:bg-fill-1 hover:[--ink-3:var(--ink-2)]"
          >
            <td class="px-3 py-1 text-xs text-ink truncate max-w-[14rem]">
              <AgentAvatar
                :model-id="row.key"
                size="sm"
                :mark="false"
                class="mr-2 align-middle"
              /><span class="font-mono">{{ row.key || '—' }}</span>
            </td>
            <td class="px-2 py-1 text-right tabular-nums">{{ fmt(row.calls) }}</td>
            <td class="px-2 py-1 text-right tabular-nums text-ink-2">
              {{ fmt(row.prompt_tokens) }}
            </td>
            <td class="px-2 py-1 text-right tabular-nums text-ink-2">
              {{ fmt(row.completion_tokens) }}
            </td>
            <td class="px-2 py-1 text-right tabular-nums">{{ fmt(row.total_tokens) }}</td>
            <td class="px-2 py-1 text-right tabular-nums">${{ row.cost_usd.toFixed(3) }}</td>
            <td
              class="px-2 py-1 text-right tabular-nums"
              :class="row.failures > 0 ? 'text-danger-ink' : 'text-ink-3'"
            >
              {{ fmt(row.failures) }}
            </td>
          </tr>
        </tbody>

        <!-- By user: a subtotal row per user, then its per-model breakdown indented. -->
        <tbody v-else>
          <template v-for="group in byUser" :key="group.key">
            <tr class="h-9 border-b border-edge bg-fill-1 [--ink-3:var(--ink-2)]">
              <td class="px-3 py-1 font-medium text-ink truncate max-w-[14rem]">
                {{ group.label || '—' }}
              </td>
              <td class="px-2 py-1 text-right tabular-nums font-medium">
                {{ fmt(group.calls) }}
              </td>
              <td class="px-2 py-1 text-right tabular-nums">{{ fmt(group.prompt_tokens) }}</td>
              <td class="px-2 py-1 text-right tabular-nums">
                {{ fmt(group.completion_tokens) }}
              </td>
              <td class="px-2 py-1 text-right tabular-nums font-medium">
                {{ fmt(group.total_tokens) }}
              </td>
              <td class="px-2 py-1 text-right tabular-nums font-medium">
                ${{ group.cost_usd.toFixed(3) }}
              </td>
              <td
                class="px-2 py-1 text-right tabular-nums"
                :class="group.failures > 0 ? 'text-danger-ink' : 'text-ink-3'"
              >
                {{ fmt(group.failures) }}
              </td>
            </tr>
            <tr
              v-for="m in group.models"
              :key="group.key + '|' + m.model"
              class="h-9 border-b border-edge last:border-0 hover:bg-fill-1 hover:[--ink-3:var(--ink-2)]"
            >
              <td class="pl-7 pr-3 py-1 text-xs text-ink-2 truncate max-w-[14rem]">
                <AgentAvatar
                  :model-id="m.model"
                  size="sm"
                  :mark="false"
                  class="mr-2 align-middle"
                /><span class="font-mono">{{ m.model || '—' }}</span>
              </td>
              <td class="px-2 py-1 text-right tabular-nums text-ink-2">
                {{ fmt(m.calls) }}
              </td>
              <td class="px-2 py-1 text-right tabular-nums text-ink-2">
                {{ fmt(m.prompt_tokens) }}
              </td>
              <td class="px-2 py-1 text-right tabular-nums text-ink-2">
                {{ fmt(m.completion_tokens) }}
              </td>
              <td class="px-2 py-1 text-right tabular-nums">{{ fmt(m.total_tokens) }}</td>
              <td class="px-2 py-1 text-right tabular-nums text-ink-2">
                ${{ m.cost_usd.toFixed(3) }}
              </td>
              <td
                class="px-2 py-1 text-right tabular-nums"
                :class="m.failures > 0 ? 'text-danger-ink' : 'text-ink-3'"
              >
                {{ fmt(m.failures) }}
              </td>
            </tr>
          </template>
        </tbody>

        <tfoot>
          <tr class="h-9 text-xs font-medium border-t border-edge bg-fill-1">
            <td class="px-3 py-1">合计</td>
            <td class="px-2 py-1 text-right tabular-nums">{{ fmt(totals.calls) }}</td>
            <td class="px-2 py-1 text-right tabular-nums">{{ fmt(totals.prompt) }}</td>
            <td class="px-2 py-1 text-right tabular-nums">{{ fmt(totals.completion) }}</td>
            <td class="px-2 py-1 text-right tabular-nums">{{ fmt(totals.total) }}</td>
            <td class="px-2 py-1 text-right tabular-nums">${{ totals.cost.toFixed(3) }}</td>
            <td class="px-2 py-1 text-right tabular-nums">{{ fmt(totals.failures) }}</td>
          </tr>
        </tfoot>
      </table>
    </div>

    <p class="text-xs text-ink-3 leading-relaxed">
      成本由后端按 token 粗略估算（固定单价表，仅供量级参考，非账单）。
    </p>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { Loader2 } from '@/shared/icons'
import { getUsageSummary, type UsageCell } from '@/shared/api/usageApi'
import AgentAvatar from './agent/AgentAvatar.vue'
import PillToggle from './PillToggle.vue'

type Dimension = 'user' | 'model'

const dimension = ref<Dimension>('user')
const cells = ref<UsageCell[]>([])
const loading = ref(false)
const error = ref('')

const dimensionOptions = [
  { value: 'user', label: '用户' },
  { value: 'model', label: '模型' },
]

interface Aggregate {
  key: string
  calls: number
  prompt_tokens: number
  completion_tokens: number
  total_tokens: number
  cost_usd: number
  failures: number
}

const emptyAgg = (key: string): Aggregate => ({
  key,
  calls: 0,
  prompt_tokens: 0,
  completion_tokens: 0,
  total_tokens: 0,
  cost_usd: 0,
  failures: 0,
})

const addCell = (agg: Aggregate, c: UsageCell) => {
  agg.calls += c.calls
  agg.prompt_tokens += c.prompt_tokens
  agg.completion_tokens += c.completion_tokens
  agg.total_tokens += c.total_tokens
  agg.cost_usd += c.cost_usd
  agg.failures += c.failures
}

// Roll up by model: one aggregate row per model.
const byModel = computed<Aggregate[]>(() => {
  const map = new Map<string, Aggregate>()
  for (const c of cells.value) {
    const agg = map.get(c.model) ?? emptyAgg(c.model)
    addCell(agg, c)
    map.set(c.model, agg)
  }
  return [...map.values()].sort((a, b) => b.total_tokens - a.total_tokens)
})

// Roll up by user: an aggregate per user plus its per-model breakdown. Grouping
// keys on the stable user_id, but display prefers the human-readable name snapshot.
const byUser = computed<(Aggregate & { label: string; models: UsageCell[] })[]>(() => {
  const map = new Map<string, Aggregate & { label: string; models: UsageCell[] }>()
  for (const c of cells.value) {
    const group = map.get(c.user_id) ?? {
      ...emptyAgg(c.user_id),
      label: c.user_name || c.user_id,
      models: [],
    }
    if (c.user_name) group.label = c.user_name
    addCell(group, c)
    group.models.push(c)
    map.set(c.user_id, group)
  }
  const groups = [...map.values()].sort((a, b) => b.total_tokens - a.total_tokens)
  for (const g of groups) g.models.sort((a, b) => b.total_tokens - a.total_tokens)
  return groups
})

const totals = computed(() => {
  const acc = { calls: 0, prompt: 0, completion: 0, total: 0, failures: 0, cost: 0 }
  for (const c of cells.value) {
    acc.calls += c.calls
    acc.prompt += c.prompt_tokens
    acc.completion += c.completion_tokens
    acc.total += c.total_tokens
    acc.failures += c.failures
    acc.cost += c.cost_usd
  }
  return acc
})

const fmt = (n: number): string => new Intl.NumberFormat('en-US').format(n)

const setDimension = (v: unknown) => {
  dimension.value = v as Dimension
}

const load = async () => {
  loading.value = true
  error.value = ''
  try {
    cells.value = await getUsageSummary()
  } catch {
    error.value = '加载用量数据失败'
    cells.value = []
  } finally {
    loading.value = false
  }
}

onMounted(load)
</script>
