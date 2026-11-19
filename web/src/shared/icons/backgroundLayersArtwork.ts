import { Layers01Icon } from '@hugeicons/core-free-icons'

export const backgroundLayerPaths = Layers01Icon.map(([, attributes]) => String(attributes.d)) as [
  string,
  string,
  string,
]

// The open layers use the same sheet outline with a slightly shorter vertical
// radius. Extend their missing upper halves from the library's complete sheet.
export function completeBackgroundLayer(center: number, bottom: number): string {
  let coordinate = 0
  const scale = (bottom - center) / 4.75
  return backgroundLayerPaths[0].replace(/-?\d*\.?\d+/g, (value) => {
    const isY = coordinate++ % 2 === 1
    return isY ? String(Number(((Number(value) - 6.75) * scale + center).toFixed(6))) : value
  })
}

type Point = [number, number]
type Curve = [Point, Point, Point, Point]
const mix = (a: Point, b: Point, t: number): Point => [
  a[0] + (b[0] - a[0]) * t,
  a[1] + (b[1] - a[1]) * t,
]
function split(curve: Curve, t: number): [Curve, Curve] {
  const [a, b, c, d] = curve
  const ab = mix(a, b, t),
    bc = mix(b, c, t),
    cd = mix(c, d, t)
  const abc = mix(ab, bc, t),
    bcd = mix(bc, cd, t)
  const point = mix(abc, bcd, t)
  return [
    [a, ab, abc, point],
    [point, bcd, cd, d],
  ]
}

// Extend each open endpoint along the library's upper contour. Trimming the
// stroke itself preserves rounded ends without cutting any neighbouring sheet.
export function backgroundLayerCaps(center: number, bottom: number, endpointY: number) {
  const commands = completeBackgroundLayer(center, bottom).match(/[MLCZ][^MLCZ]*/g) as string[]
  const points = (index: number): Point[] => {
    const values = ((commands[index] as string).slice(1).match(/-?\d*\.?\d+/g) as string[]).map(
      Number
    )
    return Array.from(
      { length: values.length / 2 },
      (_, i) => [values[i * 2], values[i * 2 + 1]] as Point
    )
  }
  return [false, true].map((right) => {
    const first = right
      ? ([[21, center], ...points(9)] as Curve)
      : ([[3, center], ...points(2).slice(0, 2).reverse(), points(1)[0] as Point] as Curve)
    let low = 0,
      high = 1
    for (let i = 0; i < 32; i++) {
      const t = (low + high) / 2
      if (split(first, t)[0][3][1] > endpointY) low = t
      else high = t
    }
    const curve = split(first, (low + high) / 2)[1]
    const corner = right ? (points(10)[0] as Point) : (points(0)[0] as Point)
    const last = right ? points(11) : [...points(12).slice(0, 2).reverse(), points(11)[2] as Point]
    const segments: Curve[] = [
      curve,
      [curve[3], curve[3], corner, corner],
      [corner, ...last] as Curve,
    ]
    const { samples, length, boundary } = sampleCurves(segments)
    return {
      d: `M${curve[0]}C${curve.slice(1).join(' ')}L${corner}C${last.join(' ')}`,
      visibleUntil(covered: (point: Point) => boolean): number {
        const index = samples.findIndex(({ point }) => covered(point))
        if (index < 0) return 1
        if (index === 0) return 0
        return boundary(index - 1, index, covered) / length
      },
    }
  })
}

type Sample = { point: Point; length: number }
function sampleCurves(curves: Curve[]) {
  const samples: Sample[] = []
  let length = 0
  for (const curve of curves) {
    for (let i = 0; i <= 128; i++) {
      const point = split(curve, i / 128)[0][3]
      const previous = samples[samples.length - 1]
      if (previous) length += Math.hypot(point[0] - previous.point[0], point[1] - previous.point[1])
      samples.push({ point, length })
    }
  }
  return {
    samples,
    length,
    boundary(beforeIndex: number, afterIndex: number, covered: (point: Point) => boolean) {
      const before = samples[beforeIndex] as Sample,
        after = samples[afterIndex] as Sample
      const wasCovered = covered(before.point)
      let low = 0,
        high = 1
      for (let i = 0; i < 20; i++) {
        const t = (low + high) / 2
        if (covered(mix(before.point, after.point, t)) === wasCovered) low = t
        else high = t
      }
      return before.length + ((after.length - before.length) * (low + high)) / 2
    },
  }
}

function pathSegments(path: string) {
  let current: Point = [0, 0]
  return Array.from(path.matchAll(/([MLCZ])([^MLCZ]*)/g)).flatMap((match) => {
    const values = Array.from((match[2] as string).matchAll(/-?\d*\.?\d+/g), (value) =>
      Number(value[0])
    )
    const points = Array.from(
      { length: values.length / 2 },
      (_, i) => [values[2 * i], values[2 * i + 1]] as Point
    )
    if (match[1] === 'M') {
      current = points[0] as Point
      return []
    }
    if (match[1] === 'Z') return []
    const curve: Curve =
      match[1] === 'L'
        ? [current, current, points[0] as Point, points[0] as Point]
        : ([current, ...points] as Curve)
    current = curve[3]
    return [{ curve, straight: match[1] === 'L' }]
  })
}

export function backgroundLayerBody(path: string) {
  const { samples, length, boundary } = sampleCurves(
    pathSegments(path).map((segment) => segment.curve)
  )
  return (covered: (point: Point) => boolean): [number, number] => {
    const first = samples.findIndex((sample) => !covered(sample.point))
    const last = samples.findLastIndex((sample) => !covered(sample.point))
    if (first < 0) return [0, 0]
    return [
      first === 0 ? 0 : boundary(first - 1, first, covered) / length,
      last === samples.length - 1 ? 1 : boundary(last, last + 1, covered) / length,
    ]
  }
}

// Centreline distance minus the two 0.75-radius strokes gives the visible gap.
// Keeping the native perpendicular distance therefore preserves round-cap clearance.
export function backgroundLayerGap(upper: string, centerY: number, lower: string) {
  const edges = pathSegments(upper)
    .filter(({ straight, curve }) => straight && curve[0][1] > centerY && curve[3][1] > centerY)
    .map(({ curve }) => [curve[0], curve[3]] as [Point, Point])
    .sort((a, b) => a[0][0] - b[0][0])
  const segments = pathSegments(lower)
  const endpoints = [
    (segments[segments.length - 1] as { curve: Curve }).curve[3],
    (segments[0] as { curve: Curve }).curve[0],
  ]
  function distance(point: Point, edge: [Point, Point]) {
    const [a, b] = edge
    const slope = (b[1] - a[1]) / (b[0] - a[0])
    return (point[1] - a[1] - slope * (point[0] - a[0])) / Math.hypot(1, slope)
  }
  const minimum = edges.map((edge, i) => distance(endpoints[i] as Point, edge))
  return {
    edges,
    minimum,
    covered(point: Point, currentEdges: [Point, Point][], dx = 0, dy = 0) {
      const translated: Point = [point[0] + dx, point[1] + dy]
      const side = translated[0] < 12 ? 0 : 1
      // Allow for sampled arc lengths and SVG float rounding without changing the static paths.
      return (
        distance(translated, currentEdges[side] as [Point, Point]) <
        (minimum[side] as number) + 0.001
      )
    },
  }
}
