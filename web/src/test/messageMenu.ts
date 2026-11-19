import { flushPromises, type VueWrapper } from '@vue/test-utils'
import type { MessageMenuAction } from '@/components/chat/messageMenu/types'

// The chat list's message menu, as tests open it: a right click on a row's bubble.

const surfaceOf = (wrapper: VueWrapper, messageId: string, kind?: string) =>
  wrapper.find(
    `.chat-share-message-row[data-message-id="${messageId}"] [data-message-surface${kind ? `="${kind}"` : ''}]`
  )

/** Right-clicks the bubble of `messageId`; false when it has no bubble a menu opens on. */
export async function openMessageMenu(wrapper: VueWrapper, messageId: string, kind?: string) {
  const surface = surfaceOf(wrapper, messageId, kind)
  if (!surface.exists()) return false
  // jsdom has no PointerEvent: the fields the trigger reads.
  const press = new Event('pointerdown', { bubbles: true })
  Object.assign(press, { pointerType: 'mouse', button: 2 })
  surface.element.dispatchEvent(press)
  surface.element.dispatchEvent(
    new MouseEvent('contextmenu', { bubbles: true, cancelable: true, clientX: 0, clientY: 0 })
  )
  await flushPromises()
  return true
}

/** What the open menu offers. */
export const menuActions = (wrapper: VueWrapper) =>
  wrapper
    .findAll('.message-menu [role="menuitem"]')
    .map((item) => item.attributes('data-action') as MessageMenuAction)

export async function closeMessageMenu(wrapper: VueWrapper) {
  const backdrop = wrapper.find('[data-testid="message-menu-backdrop"]')
  if (backdrop.exists()) await backdrop.trigger('click')
  await flushPromises()
}

/** Opens the bubble's menu and chooses `action`; false when the menu does not offer it. */
export async function chooseFromMessageMenu(
  wrapper: VueWrapper,
  messageId: string,
  action: MessageMenuAction
) {
  if (!(await openMessageMenu(wrapper, messageId))) return false
  const item = wrapper.find(`.message-menu [data-action="${action}"]`)
  if (!item.exists()) {
    await closeMessageMenu(wrapper)
    return false
  }
  await item.trigger('click')
  await flushPromises()
  return true
}

/** The rows whose own menu offers `action`. */
export async function rowsOffering(wrapper: VueWrapper, action: MessageMenuAction) {
  const ids: string[] = []
  const rows = wrapper.findAll('.chat-share-message-row[data-message-id]')
  for (const id of rows.map((row) => row.attributes('data-message-id')!)) {
    if (!(await openMessageMenu(wrapper, id))) continue
    if (menuActions(wrapper).includes(action)) ids.push(id)
    await closeMessageMenu(wrapper)
  }
  return ids
}
