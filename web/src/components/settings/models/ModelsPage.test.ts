import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { h, nextTick } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { fetchModelPresets, reorderModels } from '@/features/provider/api/modelApi'
import { fetchOfficialChannels } from '@/features/provider/api/providerApi'
import { fetchMachines } from '@/features/machines/api/machineApi'
import { useModelCatalogStore, useProviderStore, type CatalogModel } from '@/features/provider'
import { useMachineStore } from '@/features/machines'
import { markCreated } from '../ui/useJustCreated'
import ModelsPage from './ModelsPage.vue'

vi.mock('@/features/provider/api/modelApi', async (importOriginal) => {
  const mod = await importOriginal<typeof import('@/features/provider/api/modelApi')>()
  return {
    ...mod,
    fetchModelPresets: vi.fn(),
    reorderModels: vi.fn(),
  }
})
vi.mock('@/features/provider/api/providerApi', async (importOriginal) => {
  const mod = await importOriginal<typeof import('@/features/provider/api/providerApi')>()
  return {
    ...mod,
    fetchOfficialChannels: vi.fn(),
  }
})
vi.mock('@/features/machines/api/machineApi', async (importOriginal) => {
  const mod = await importOriginal<typeof import('@/features/machines/api/machineApi')>()
  return {
    ...mod,
    fetchMachines: vi.fn(),
  }
})

const chatModel = (id: string, name: string, over: Partial<CatalogModel> = {}): CatalogModel => ({
  id,
  name,
  description: '',
  providerPriorityEnabled: false,
  thinkingLevels: null,
  officialThinkingLevels: null,
  modalities: { in: ['text', 'image'], out: ['text'] },
  supportsTools: true,
  position: 0,
  createdAt: '',
  updatedAt: '',
  ...over,
})

const imageModel = (id: string, name: string, over: Partial<CatalogModel> = {}): CatalogModel =>
  chatModel(id, name, {
    modalities: { in: ['text', 'image'], out: ['image'] },
    supportsTools: false,
    ...over,
  })

const multimodalImageModel = (
  id: string,
  name: string,
  over: Partial<CatalogModel> = {}
): CatalogModel =>
  chatModel(id, name, {
    modalities: { in: ['text', 'image'], out: ['text', 'image'] },
    supportsTools: false,
    ...over,
  })

const interleavedCatalog = (): CatalogModel[] => [
  chatModel('chat-1', 'Claude Sonnet', { contextWindow: 200_000 }),
  imageModel('img-1', 'GPT Image'),
  chatModel('chat-2', 'DeepSeek Chat'),
  imageModel('img-2', 'Imagen'),
  chatModel('chat-3', 'Grok 5', { contextWindow: 128_000 }),
  multimodalImageModel('img-3', 'Gemini Image', { contextWindow: 32_768 }),
]

let wrapper: VueWrapper | undefined

function seed(list: CatalogModel[]) {
  localStorage.clear()
  setActivePinia(createPinia())
  const catalog = useModelCatalogStore()
  catalog.models = list
  useProviderStore().providers = []
  useMachineStore().loaded = true
  return catalog
}

async function open() {
  const Noop = { render: () => h('div') }
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/chat/settings/:section?/:sub*', name: 'settings', component: Noop }],
  })
  await router.push('/chat/settings/models')
  wrapper = mount(ModelsPage, { attachTo: document.body, global: { plugins: [router] } })
  await flushPromises()
  return wrapper
}

const activeRows = (w: VueWrapper) =>
  w.findAll('[data-drag-item]').filter((r) => !/-leave-/.test(r.classes().join(' ')))
const rowIds = (w: VueWrapper) => activeRows(w).map((r) => r.attributes('data-model-id'))
const rowOf = (w: VueWrapper, id: string) => w.get(`[data-model-id="${id}"]`)
const chatTab = (w: VueWrapper) => w.get('[data-testid="models-tab-chat"]')
const imageTab = (w: VueWrapper) => w.get('[data-testid="models-tab-image"]')

const ROW_HEIGHT = 52
const LIST_TOP = 100
const liftOf = (el: HTMLElement) =>
  Number(/translateY\((-?[\d.e-]+)px\)/.exec(el.style.transform)?.[1] ?? 0)

function layoutRows(w: VueWrapper) {
  activeRows(w).forEach((item, i) => {
    const el = item.element as HTMLElement
    const at = i * ROW_HEIGHT
    Object.defineProperties(el, {
      offsetTop: { configurable: true, value: at },
      offsetHeight: { configurable: true, value: ROW_HEIGHT },
    })
    el.getBoundingClientRect = () => {
      const top = LIST_TOP + at + liftOf(el)
      return {
        top,
        bottom: top + ROW_HEIGHT,
        height: ROW_HEIGHT,
        left: 0,
        right: 300,
        width: 300,
      } as DOMRect
    }
  })
}

const pressHandle = (row: ReturnType<typeof rowOf>, clientY: number, pointerId = 1) => {
  const handle = row.get('[data-reorder-handle]').element as HTMLElement
  handle.dispatchEvent(
    Object.assign(new MouseEvent('pointerdown', { bubbles: true, button: 0, clientY }), {
      isPrimary: true,
      pointerId,
    })
  )
}
const pointerOnWindow = (type: string, clientY: number, pointerId = 1) =>
  window.dispatchEvent(Object.assign(new MouseEvent(type, { clientY }), { pointerId }))

beforeEach(() => {
  vi.mocked(fetchModelPresets).mockResolvedValue([])
  vi.mocked(reorderModels).mockResolvedValue()
  vi.mocked(fetchOfficialChannels).mockResolvedValue([])
  vi.mocked(fetchMachines).mockResolvedValue([])
})

afterEach(() => {
  vi.useRealTimers()
  // Clear any click swallow left armed on window after a drag test.
  window.dispatchEvent(new MouseEvent('pointerdown'))
  markCreated('')
  wrapper?.unmount()
  wrapper = undefined
  document.body.innerHTML = ''
})

describe('ModelsPage', () => {
  it('renders dual-bucket tabs with dynamic counts and switches by click or arrow keys', async () => {
    const catalog = seed(interleavedCatalog())
    const w = await open()

    const tablist = w.get('[role="tablist"]')
    expect(tablist.attributes('aria-label')).toBe('模型类别')
    expect(chatTab(w).attributes('role')).toBe('tab')
    expect(chatTab(w).attributes('aria-selected')).toBe('true')
    expect(chatTab(w).attributes('tabindex')).toBe('0')
    expect(chatTab(w).text()).toContain('对话')
    expect(chatTab(w).text()).toContain('3')

    expect(imageTab(w).attributes('role')).toBe('tab')
    expect(imageTab(w).attributes('aria-selected')).toBe('false')
    expect(imageTab(w).attributes('tabindex')).toBe('-1')
    expect(imageTab(w).text()).toContain('画图')
    expect(imageTab(w).text()).toContain('3')

    expect(w.get('[role="tabpanel"]').attributes('aria-labelledby')).toBe('models-tab-chat')
    expect(rowIds(w)).toEqual(['chat-1', 'chat-2', 'chat-3'])

    // Counts update dynamically when catalog changes.
    catalog.models.push(imageModel('img-4', 'Flux'))
    await nextTick()
    expect(imageTab(w).text()).toContain('4')

    // Click switches to image tab.
    await imageTab(w).trigger('click')
    expect(imageTab(w).attributes('aria-selected')).toBe('true')
    expect(imageTab(w).attributes('tabindex')).toBe('0')
    expect(chatTab(w).attributes('aria-selected')).toBe('false')
    expect(chatTab(w).attributes('tabindex')).toBe('-1')
    expect(w.get('[role="tabpanel"]').attributes('aria-labelledby')).toBe('models-tab-image')
    expect(rowIds(w)).toEqual(['img-1', 'img-2', 'img-3', 'img-4'])

    // ArrowLeft moves back to chat tab and moves focus.
    ;(imageTab(w).element as HTMLButtonElement).focus()
    await imageTab(w).trigger('keydown', { key: 'ArrowLeft' })
    await nextTick()
    expect(chatTab(w).attributes('aria-selected')).toBe('true')
    expect(document.activeElement).toBe(chatTab(w).element)
    expect(rowIds(w)).toEqual(['chat-1', 'chat-2', 'chat-3'])

    // ArrowRight moves forward to image tab and moves focus.
    await chatTab(w).trigger('keydown', { key: 'ArrowRight' })
    await nextTick()
    expect(imageTab(w).attributes('aria-selected')).toBe('true')
    expect(document.activeElement).toBe(imageTab(w).element)
    expect(rowIds(w)).toEqual(['img-1', 'img-2', 'img-3', 'img-4'])
  })

  it('starts synchronously on the image tab when a newly created model outputs images', async () => {
    seed(interleavedCatalog())
    markCreated('img-1')
    const w = await open()

    expect(imageTab(w).attributes('aria-selected')).toBe('true')
    expect(chatTab(w).attributes('aria-selected')).toBe('false')
    expect(rowOf(w, 'img-1').attributes('data-just-created')).toBe('true')
    expect(rowOf(w, 'img-2').attributes('data-just-created')).toBeUndefined()
  })

  it('hides tabs and renders all models directly for single-bucket catalogs', async () => {
    // Chat-only catalog.
    seed([chatModel('chat-1', 'Claude Sonnet'), chatModel('chat-2', 'DeepSeek Chat')])
    let w = await open()
    expect(w.find('[role="tablist"]').exists()).toBe(false)
    expect(w.find('[role="tabpanel"]').exists()).toBe(false)
    expect(rowIds(w)).toEqual(['chat-1', 'chat-2'])
    w.unmount()

    // Image-only catalog never lands on an empty chat tab.
    seed([imageModel('img-1', 'GPT Image'), multimodalImageModel('img-2', 'Gemini Image')])
    w = await open()
    expect(w.find('[role="tablist"]').exists()).toBe(false)
    expect(w.find('[role="tabpanel"]').exists()).toBe(false)
    expect(rowIds(w)).toEqual(['img-1', 'img-2'])
    expect(rowOf(w, 'img-1').find('[data-testid="model-row-chip"]').exists()).toBe(false)
    expect(rowOf(w, 'img-2').get('[data-testid="model-row-chip"]').text()).toBe('多轮')
    w.unmount()

    // Removing the last image model while viewing the image tab falls back to remaining models.
    const catalog = seed([chatModel('chat-1', 'Claude Sonnet'), imageModel('img-1', 'GPT Image')])
    w = await open()
    await imageTab(w).trigger('click')
    expect(rowIds(w)).toEqual(['img-1'])
    catalog.models = catalog.models.filter((m) => m.id !== 'img-1')
    await nextTick()
    expect(w.find('[role="tablist"]').exists()).toBe(false)
    expect(rowIds(w)).toEqual(['chat-1'])
  })

  it('shows 多轮 only on multimodal image models outside search and keeps context window chips for chat models', async () => {
    seed(interleavedCatalog())
    const w = await open()

    expect(rowOf(w, 'chat-1').get('[data-testid="model-row-chip"]').text()).toBe('200K')
    expect(rowOf(w, 'chat-2').find('[data-testid="model-row-chip"]').exists()).toBe(false)

    await imageTab(w).trigger('click')
    expect(rowOf(w, 'img-1').find('[data-testid="model-row-chip"]').exists()).toBe(false)
    expect(rowOf(w, 'img-2').find('[data-testid="model-row-chip"]').exists()).toBe(false)
    expect(rowOf(w, 'img-3').get('[data-testid="model-row-chip"]').text()).toBe('多轮')
  })

  it('searches across both buckets, disables tabs, and tags image rows with 画图 / 画图 · 多轮', async () => {
    seed([
      chatModel('chat-1', 'Claude Sonnet', { contextWindow: 200_000 }),
      chatModel('chat-2', 'DeepSeek Chat'),
      chatModel('chat-3', 'Chat 3'),
      chatModel('chat-4', 'Chat 4'),
      chatModel('chat-5', 'Chat 5'),
      chatModel('chat-6', 'Chat 6'),
      chatModel('chat-7', 'Chat 7'),
      imageModel('gpt-image', 'GPT Image'),
      multimodalImageModel('gemini-image', 'Gemini Image', { contextWindow: 32_768 }),
    ])
    const w = await open()

    // Starts on chat tab; searching finds image models across buckets.
    const search = w.get('input[type="search"]')
    await search.setValue('image')

    expect((chatTab(w).element as HTMLButtonElement).disabled).toBe(true)
    expect((imageTab(w).element as HTMLButtonElement).disabled).toBe(true)
    expect(w.find('[role="tabpanel"]').exists()).toBe(false)
    expect(rowIds(w)).toEqual(['gpt-image', 'gemini-image'])
    expect(rowOf(w, 'gpt-image').get('[data-testid="model-row-chip"]').text()).toBe('画图')
    expect(rowOf(w, 'gemini-image').get('[data-testid="model-row-chip"]').text()).toBe(
      '画图 · 多轮'
    )
    expect(activeRows(w).some((r) => r.find('[data-reorder-handle]').exists())).toBe(false)

    // Searching a chat model keeps its context window chip.
    await search.setValue('claude')
    expect(rowIds(w)).toEqual(['chat-1'])
    expect(rowOf(w, 'chat-1').get('[data-testid="model-row-chip"]').text()).toBe('200K')

    // Clearing search re-enables tabs and restores the previous tab with handles.
    await search.setValue('')
    expect((chatTab(w).element as HTMLButtonElement).disabled).toBe(false)
    expect((imageTab(w).element as HTMLButtonElement).disabled).toBe(false)
    expect(chatTab(w).attributes('aria-selected')).toBe('true')
    expect(w.get('[role="tabpanel"]').attributes('aria-labelledby')).toBe('models-tab-chat')
    expect(activeRows(w).every((r) => r.find('[data-reorder-handle]').exists())).toBe(true)
  })

  it('maps keyboard ArrowDown/ArrowUp reorder back to global catalog indices and guards bounds', async () => {
    const catalog = seed(interleavedCatalog())
    const w = await open()
    await imageTab(w).trigger('click')

    vi.useFakeTimers()

    // Bounds guard: first row ArrowUp and last row ArrowDown do nothing even though global catalog is longer.
    await rowOf(w, 'img-1').get('[data-reorder-handle]').trigger('keydown', { key: 'ArrowUp' })
    await rowOf(w, 'img-3').get('[data-reorder-handle]').trigger('keydown', { key: 'ArrowDown' })
    expect(catalog.models.map((m) => m.id)).toEqual([
      'chat-1',
      'img-1',
      'chat-2',
      'img-2',
      'chat-3',
      'img-3',
    ])

    // Move img-1 down past img-2: global index 1 -> 3; chat order stays intact.
    await rowOf(w, 'img-1').get('[data-reorder-handle]').trigger('keydown', { key: 'ArrowDown' })
    expect(catalog.models.map((m) => m.id)).toEqual([
      'chat-1',
      'chat-2',
      'img-2',
      'img-1',
      'chat-3',
      'img-3',
    ])
    expect(rowIds(w)).toEqual(['img-2', 'img-1', 'img-3'])
    vi.advanceTimersByTime(400)
    expect(reorderModels).toHaveBeenCalledWith([
      'chat-1',
      'chat-2',
      'img-2',
      'img-1',
      'chat-3',
      'img-3',
    ])

    // Move img-3 up above img-1: global index 5 -> 3; chat order still intact.
    await rowOf(w, 'img-3').get('[data-reorder-handle]').trigger('keydown', { key: 'ArrowUp' })
    expect(catalog.models.map((m) => m.id)).toEqual([
      'chat-1',
      'chat-2',
      'img-2',
      'img-3',
      'img-1',
      'chat-3',
    ])
    expect(rowIds(w)).toEqual(['img-2', 'img-3', 'img-1'])
    vi.advanceTimersByTime(400)
    expect(reorderModels).toHaveBeenLastCalledWith([
      'chat-1',
      'chat-2',
      'img-2',
      'img-3',
      'img-1',
      'chat-3',
    ])

    // Chat bucket relative order never changed.
    await chatTab(w).trigger('click')
    expect(rowIds(w)).toEqual(['chat-1', 'chat-2', 'chat-3'])
  })

  it('maps pointer drag reorder (down and up) back to global catalog indices on an interleaved catalog', async () => {
    vi.mocked(window.matchMedia).mockImplementation(
      (query: string) =>
        ({
          matches: query.includes('prefers-reduced-motion'),
          media: query,
          onchange: null,
          addEventListener: vi.fn(),
          removeEventListener: vi.fn(),
          dispatchEvent: vi.fn(),
        }) as unknown as MediaQueryList
    )

    const catalog = seed(interleavedCatalog())
    const w = await open()
    await imageTab(w).trigger('click')

    vi.useFakeTimers()
    try {
      // Drag img-1 (bucket index 0) down past img-3 (bucket index 2): global 1 -> 5.
      layoutRows(w)
      pressHandle(rowOf(w, 'img-1'), LIST_TOP + ROW_HEIGHT / 2)
      pointerOnWindow('pointermove', LIST_TOP + ROW_HEIGHT * 3)
      pointerOnWindow('pointerup', LIST_TOP + ROW_HEIGHT * 3)
      await nextTick()

      expect(catalog.models.map((m) => m.id)).toEqual([
        'chat-1',
        'chat-2',
        'img-2',
        'chat-3',
        'img-3',
        'img-1',
      ])
      expect(rowIds(w)).toEqual(['img-2', 'img-3', 'img-1'])
      await vi.advanceTimersByTimeAsync(400)
      expect(reorderModels).toHaveBeenCalledWith([
        'chat-1',
        'chat-2',
        'img-2',
        'chat-3',
        'img-3',
        'img-1',
      ])

      // Drag img-1 (now bucket index 2) back up above img-2 (bucket index 0): global 5 -> 2.
      layoutRows(w)
      pressHandle(rowOf(w, 'img-1'), LIST_TOP + ROW_HEIGHT * 2 + ROW_HEIGHT / 2)
      pointerOnWindow('pointermove', LIST_TOP - 20)
      pointerOnWindow('pointerup', LIST_TOP - 20)
      await nextTick()

      expect(catalog.models.map((m) => m.id)).toEqual([
        'chat-1',
        'chat-2',
        'img-1',
        'img-2',
        'chat-3',
        'img-3',
      ])
      expect(rowIds(w)).toEqual(['img-1', 'img-2', 'img-3'])
      await vi.advanceTimersByTimeAsync(400)
      expect(reorderModels).toHaveBeenLastCalledWith([
        'chat-1',
        'chat-2',
        'img-1',
        'img-2',
        'chat-3',
        'img-3',
      ])

      // Chat bucket relative order stayed intact.
      await chatTab(w).trigger('click')
      expect(rowIds(w)).toEqual(['chat-1', 'chat-2', 'chat-3'])
    } finally {
      vi.useRealTimers()
    }
  })
})
