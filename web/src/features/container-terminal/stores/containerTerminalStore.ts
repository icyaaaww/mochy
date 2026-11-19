import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import type { ContainerDetail } from '@/features/container-inspector'
import type { ContainerTerminalTab, TerminalStatus } from '../types'
import { preflightTerminal } from '../api/terminalApi'

export const useContainerTerminalStore = defineStore('containerTerminal', () => {
  const tabs = ref<ContainerTerminalTab[]>([])
  const activeContainerId = ref<string | null>(null)
  const activationToken = ref(0)
  const openingContainerId = ref<string | null>(null)
  const openError = ref('')
  const pendingOpens = new Map<string, Promise<void>>()

  const activeTab = computed(
    () => tabs.value.find((tab) => tab.containerId === activeContainerId.value) ?? null
  )
  const hasTabs = computed(() => tabs.value.length > 0)

  const open = async (container: Pick<ContainerDetail, 'id' | 'state'>) => {
    openError.value = ''
    const existing = tabs.value.find((tab) => tab.containerId === container.id)
    if (existing) {
      activeContainerId.value = existing.containerId
      activationToken.value++
      return
    }
    const pending = pendingOpens.get(container.id)
    if (pending) {
      await pending
      if (tabs.value.some((tab) => tab.containerId === container.id)) {
        activeContainerId.value = container.id
        activationToken.value++
      }
      return
    }
    if (container.state !== 'running') {
      openError.value = 'The container is not running.'
      throw new Error(openError.value)
    }
    openingContainerId.value = container.id
    const pendingOpen = (async () => {
      await preflightTerminal(container.id)
      tabs.value.push({
        containerId: container.id,
        label: container.id.slice(0, 8),
        status: 'connecting',
        error: '',
        exitCode: null,
        generation: 0,
      })
      activeContainerId.value = container.id
      activationToken.value++
    })()
    pendingOpens.set(container.id, pendingOpen)
    try {
      await pendingOpen
    } catch (error) {
      openError.value = error instanceof Error ? error.message : 'Could not open the terminal.'
      throw error
    } finally {
      pendingOpens.delete(container.id)
      if (openingContainerId.value === container.id) openingContainerId.value = null
    }
  }

  const focus = (containerId: string) => {
    if (!tabs.value.some((tab) => tab.containerId === containerId)) return
    activeContainerId.value = containerId
    activationToken.value++
  }

  const update = (
    containerId: string,
    status: TerminalStatus,
    options: { error?: string; exitCode?: number | null } = {}
  ) => {
    const tab = tabs.value.find((item) => item.containerId === containerId)
    if (!tab) return
    tab.status = status
    tab.error = options.error ?? ''
    if (options.exitCode !== undefined) tab.exitCode = options.exitCode
  }

  const close = (containerId: string) => {
    const index = tabs.value.findIndex((tab) => tab.containerId === containerId)
    if (index < 0) return
    tabs.value.splice(index, 1)
    if (activeContainerId.value === containerId) {
      activeContainerId.value =
        tabs.value[Math.min(index, tabs.value.length - 1)]?.containerId ?? null
    }
  }

  const retry = (containerId: string) => {
    const tab = tabs.value.find((item) => item.containerId === containerId)
    if (!tab) return
    tab.status = 'connecting'
    tab.error = ''
    tab.exitCode = null
    tab.generation++
    activationToken.value++
  }

  const closeAll = () => {
    tabs.value = []
    activeContainerId.value = null
  }

  return {
    tabs,
    activeContainerId,
    activeTab,
    activationToken,
    openingContainerId,
    openError,
    hasTabs,
    open,
    focus,
    update,
    close,
    retry,
    closeAll,
  }
})
