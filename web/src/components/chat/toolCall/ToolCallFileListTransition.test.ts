import { mount } from '@vue/test-utils'
import { expect, it } from 'vitest'
import ToolCallFileListTransition from './ToolCallFileListTransition.vue'

it('animates newly appearing completed files without replaying static history', () => {
  const history = mount(ToolCallFileListTransition, { props: { isRunning: false, appear: false } })
  const fresh = mount(ToolCallFileListTransition, { props: { isRunning: false, appear: true } })
  expect(history.attributes('data-animate')).toBe('false')
  expect(history.attributes('data-appear')).toBe('false')
  expect(fresh.attributes('data-animate')).toBe('true')
  expect(fresh.attributes('data-appear')).toBe('true')
  history.unmount()
  fresh.unmount()
})
