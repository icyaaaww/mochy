import { CloudIcon, ServerStack01Icon, Settings01Icon } from '@hugeicons/core-free-icons'

// Optical adjustments belong to the artwork. Preserve the original proportions:
// cloud/server grow uniformly by 4%; cloud moves down 0.275 in the 24px viewBox
// for optical alignment.
// Each outline/fill pair uses the same transform so selection stays in place.
const cloudTransform = 'translate(12 12.275) scale(1.04) translate(-12 -12)'
const serverTransform = 'translate(12 12) scale(1.04) translate(-12 -12)'
export const cloudOutline = CloudIcon.map(
  ([tag, attrs]) => [tag, { ...attrs, transform: cloudTransform }] as const
)
export const serverOutline = ServerStack01Icon.map(
  ([tag, attrs]) => [tag, { ...attrs, transform: serverTransform }] as const
)
export const settingsOutline = Settings01Icon

// Even-odd holes reveal the actual surface under the filled artwork.
export const cloudFilled = cloudOutline.map(
  ([tag, attrs]) =>
    [
      tag,
      {
        ...attrs,
        d: 'M17.4776 10.0001C17.485 10 17.4925 10 17.5 10C19.9853 10 22 12.0147 22 14.5C22 16.9853 19.9853 19 17.5 19H7C4.23858 19 2 16.7614 2 14C2 11.4003 3.98398 9.26407 6.52042 9.0227C6.76233 6.20862 9.12324 4 12 4C15.0376 4 17.5 6.46243 17.5 9.5C17.5 9.66856 17.4924 9.83536 17.4776 10.0001Z',
        fill: 'currentColor',
      },
    ] as const
)

export const serverFilled = ServerStack01Icon.slice(0, 2).map(([tag, attrs], index) => {
  const y = index === 0 ? 7 : 17
  const holes = [6, 10]
    .map((x) => `M${x - 1.75} ${y}a1.75 1.75 0 1 0 3.5 0a1.75 1.75 0 1 0-3.5 0Z`)
    .join('')
  return [
    tag,
    {
      ...attrs,
      transform: serverTransform,
      d: attrs.d + holes,
      fill: 'currentColor',
      fillRule: 'evenodd',
    },
  ] as const
})

export const settingsFilled = Settings01Icon.slice(0, 1).map(
  ([tag, attrs]) =>
    [
      tag,
      {
        ...attrs,
        d: Settings01Icon.map(([, path]) => path.d).join(''),
        fill: 'currentColor',
        fillRule: 'evenodd',
      },
    ] as const
)
