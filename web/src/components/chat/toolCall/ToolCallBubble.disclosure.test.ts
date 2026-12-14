import { mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { describe, expect, it } from 'vitest'
import ToolCallBubble from './ToolCallBubble.vue'
import ToolCallDetailsTransition from './ToolCallDetailsTransition.vue'

// Visual polish must not introduce disclosure for inline file previews or raw data.
const cases = [
  { name: 'Read', args: { file_path: '/workspace/sample.ts' }, eligible: false },
  { name: 'Write', args: { file_path: '/workspace/sample.ts', content: 'x' }, eligible: false },
  {
    name: 'Edit',
    args: { file_path: '/workspace/sample.ts', old_string: 'x', new_string: 'y' },
    eligible: false,
  },
  {
    name: 'Grep',
    args: { pattern: 'hello', path: 'src' },
    result: 'Found 1 file\nsrc/a.ts',
    eligible: true,
  },
  { name: 'Glob', args: { pattern: 'src/*.ts' }, eligible: true },
  { name: 'LS', args: { path: 'src' }, eligible: true },
  { name: 'exec_command', args: { cmd: 'pwd' }, eligible: true },
  { name: 'WebFetch', args: { url: 'https://example.com' }, eligible: true },
  {
    name: 'WebSearch',
    args: { query: 'example' },
    result: JSON.stringify({
      results: [
        { content: [{ title: 'Example', url: 'https://example.com', snippet: 'Example result' }] },
      ],
    }),
    eligible: true,
  },
  { name: 'TodoWrite', args: { todos: [] }, eligible: true },
]

describe.each([false, true])('tool disclosure with forced expansion = %s', (expandDetails) => {
  it.each(cases)(
    '$name keeps its disclosure eligibility and exposes no inline raw-view button',
    async ({ name, args, result, eligible }) => {
      const wrapper = mount(ToolCallBubble, {
        props: {
          toolCall: { id: name, name, args, status: 'done', result: result ?? 'result' },
          expandDetails,
        },
        global: { plugins: [createPinia()] },
      })
      try {
        expect(wrapper.find('[aria-label="查看原始数据"]').exists()).toBe(false)
        expect(wrapper.findAll('.tool-header')).toHaveLength(1)
        const shouldDisclose = eligible && !expandDetails
        expect(wrapper.find('.tool-disclosure').exists()).toBe(shouldDisclose)
        if (shouldDisclose) {
          await wrapper.get('.tool-disclosure').trigger('click')
          expect(wrapper.get('.tool-disclosure').attributes('aria-expanded')).toBe('true')
        }
      } finally {
        wrapper.unmount()
      }
    }
  )
})

it('retains the friendly content until a malformed final result has finished folding', async () => {
  const toolCall = {
    id: 'grep',
    name: 'Grep',
    args: { pattern: 'needle', path: 'src', output_mode: 'content' },
    status: 'running' as const,
    result: 'src/a.ts:1:needle',
  }
  const wrapper = mount(ToolCallBubble, {
    props: { toolCall, autoDetails: 'expanded' },
    global: {
      plugins: [createPinia()],
      stubs: {
        ToolCallDetailsTransition: {
          template: '<slot />',
          props: ['flow'],
          emits: ['afterLeave'],
        },
      },
    },
  })
  try {
    const outgoing = wrapper.get('.tool-details').element
    expect(wrapper.text()).toContain('1 个文件中找到 1 处匹配项')
    await wrapper.setProps({
      toolCall: { ...toolCall, status: 'done', result: 'invalid result' },
      autoDetails: 'collapsed',
    })
    expect(wrapper.get('.tool-details').element).toBe(outgoing)
    expect(wrapper.text()).toContain('1 个文件中找到 1 处匹配项')
    wrapper.getComponent(ToolCallDetailsTransition).vm.$emit('afterLeave')
    await wrapper.vm.$nextTick()
    expect(wrapper.find('.tool-friendly').exists()).toBe(false)
    await wrapper.get('.tool-disclosure').trigger('click')
    expect(wrapper.text()).toContain('invalid result')
  } finally {
    wrapper.unmount()
  }
})

describe('exec_command card', () => {
  const mountExec = (args: Record<string, unknown>, result: string) =>
    mount(ToolCallBubble, {
      props: {
        toolCall: { id: 'exec', name: 'exec_command', args, status: 'done', result },
        expandDetails: true,
      },
      global: { plugins: [createPinia()] },
    })
  const exited = 'Wall time: 0.1000 seconds\nProcess exited with code 0\nOutput:\nok\n'

  it('titles the card with the description and falls back to the command', () => {
    const titled = mountExec({ cmd: 'bun run test', description: 'Run unit tests' }, exited)
    const untitled = mountExec({ cmd: 'bun run test' }, exited)
    try {
      expect(titled.get('.tool-header').text()).toContain('Run unit tests')
      expect(titled.get('.tool-header').text()).not.toContain('bun run test')
      expect(untitled.get('.tool-header').text()).toContain('bun run test')
    } finally {
      titled.unmount()
      untitled.unmount()
    }
  })

  it('titles a legacy Bash card the same way, under the friendly name', () => {
    const mountBash = (args: Record<string, unknown>) =>
      mount(ToolCallBubble, {
        props: { toolCall: { id: 'bash', name: 'Bash', args, status: 'done', result: '/root\n' } },
        global: { plugins: [createPinia()] },
      })
    const titled = mountBash({ command: 'pwd', description: 'Print working directory' })
    const untitled = mountBash({ command: 'pwd' })
    try {
      const header = titled.get('.tool-header').text()
      expect(header).toContain('运行命令')
      expect(header).toContain('Print working directory')
      expect(header).not.toContain('Bash')
      expect(untitled.get('.tool-header').text()).toContain('pwd')
    } finally {
      titled.unmount()
      untitled.unmount()
    }
  })

  it('shows where a truncated output was saved', () => {
    const wrapper = mountExec(
      { cmd: 'cat big.log' },
      'Wall time: 0.1000 seconds\nProcess exited with code 0\nOriginal token count: 12000\n' +
        'Full output saved to /tmp/tool-results/a/b.txt; Read or Grep it for the omitted part.\n' +
        'Output:\nhead\n…\ntail\n'
    )
    try {
      expect(wrapper.text()).toContain('完整输出已保存：/tmp/tool-results/a/b.txt')
      expect(wrapper.text()).not.toContain('Read or Grep')
    } finally {
      wrapper.unmount()
    }
  })

  it('keeps non-zero shell exit codes green while lighting the error lamp on {error} results', () => {
    const nonZero = mountExec(
      { cmd: 'false' },
      'Wall time: 0.0500 seconds\nProcess exited with code 1\nOutput:\nfailed\n'
    )
    const toolErr = mountExec({ cmd: 'ls' }, JSON.stringify({ error: 'sandbox down' }))
    try {
      expect(nonZero.get('[data-status]').attributes('data-status')).toBe('done')
      expect(toolErr.get('[data-status]').attributes('data-status')).toBe('error')
      expect(toolErr.get('[role="alert"]').text()).toBe('sandbox down')
    } finally {
      nonZero.unmount()
      toolErr.unmount()
    }
  })

  it('shows a compact saved-output header chip and keeps ToolOutputNotice inside details', async () => {
    const saved = mount(ToolCallBubble, {
      attachTo: document.body,
      props: {
        toolCall: {
          id: 'read-overflow',
          name: 'Read',
          args: { file_path: '/workspace/huge.log' },
          status: 'done',
          result: 'preview',
          meta: {
            toolOutput: {
              path: '/tmp/tool-results/huge.log',
              environment_id: 'sandbox-1',
              original_bytes: 90000,
              saved_bytes: 90000,
              complete: true,
              preview: 'preview',
            },
          },
        },
      },
      global: { plugins: [createPinia()] },
    })
    const failedSave = mount(ToolCallBubble, {
      props: {
        toolCall: {
          id: 'read-overflow-err',
          name: 'Read',
          args: { file_path: '/workspace/huge.log' },
          status: 'done',
          result: 'preview',
          meta: {
            toolOutput: {
              original_bytes: 90000,
              saved_bytes: 0,
              complete: false,
              preview: 'preview',
              error: 'disk full',
            },
          },
        },
      },
      global: { plugins: [createPinia()] },
    })
    try {
      expect(saved.get('[data-status]').text()).toContain('已转存')
      const toggle = saved.get('[aria-label="展开工具详情"]')
      const detailsId = toggle.attributes('aria-controls')
      expect(detailsId).toBeTruthy()
      expect(saved.get(`#${detailsId}`).isVisible()).toBe(false)
      await toggle.trigger('click')
      expect(saved.get('[data-status]').text()).not.toContain('已转存')
      expect(saved.get(`#${detailsId}`).isVisible()).toBe(true)
      expect(saved.get(`#${detailsId}`).text()).toContain('完整结果已保存')
      expect(failedSave.get('[data-status]').text()).toContain('转存失败')
    } finally {
      saved.unmount()
      failedSave.unmount()
    }
  })
})
