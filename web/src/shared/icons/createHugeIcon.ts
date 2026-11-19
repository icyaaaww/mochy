import { defineComponent, h } from 'vue'
import { HugeiconsIcon } from '@hugeicons/vue'

type IconData = ReadonlyArray<readonly [string, Readonly<Record<string, string | number>>]>

export function createHugeIcon(name: string, icon: IconData, filledIcon?: IconData) {
  return defineComponent({
    name: `AppIcon-${name}`,
    inheritAttrs: false,
    props: {
      size: { type: [Number, String], default: 24 },
      color: { type: String, default: 'currentColor' },
      strokeWidth: { type: [Number, String], default: undefined },
      absoluteStrokeWidth: { type: Boolean, default: false },
      filled: { type: Boolean, default: false },
    },
    setup(props, { attrs }) {
      return () =>
        h(HugeiconsIcon, {
          'aria-hidden': attrs['aria-label'] || attrs['aria-labelledby'] ? undefined : true,
          ...attrs,
          icon: props.filled && filledIcon ? filledIcon : icon,
          size: props.size,
          color: props.color,
          strokeWidth: props.strokeWidth === undefined ? undefined : Number(props.strokeWidth),
          absoluteStrokeWidth: props.absoluteStrokeWidth,
          class: ['app-icon', `app-icon-${name}`, attrs.class],
          'data-icon': name,
          'data-icon-library': 'hugeicons',
        })
    },
  })
}
