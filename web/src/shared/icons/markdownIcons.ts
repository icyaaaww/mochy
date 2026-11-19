import {
  CircleArrowLeft01Icon,
  Copy01Icon,
  PinIcon,
  PinOffIcon,
  Tick02Icon,
} from '@hugeicons/core-free-icons'
import type { CustomIcon } from 'md-editor-v3'

type IconData = ReadonlyArray<readonly [string, Readonly<Record<string, string | number>>]>

const kebab = (name: string) => name.replace(/[A-Z]/g, (c) => `-${c.toLowerCase()}`)

function toSvg(icon: IconData): string {
  const children = icon
    .map(([tag, attrs]) => {
      const pairs = Object.entries(attrs)
        .filter(([name]) => name !== 'key')
        .map(([name, value]) => `${kebab(name)}="${value}"`)
      return `<${tag} ${pairs.join(' ')}/>`
    })
    .join('')
  // md-editor sizes its injected icons by the `md-editor-icon` class.
  return `<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" class="md-editor-icon" data-icon-library="hugeicons">${children}</svg>`
}

/** md-editor injects these as HTML strings (code copy, mermaid copy/zoom); its defaults are Lucide. */
export const markdownIcons: CustomIcon = {
  copy: toSvg(Copy01Icon),
  check: toSvg(Tick02Icon),
  pin: toSvg(PinIcon),
  'pin-off': toSvg(PinOffIcon),
  'collapse-tips': toSvg(CircleArrowLeft01Icon),
}
