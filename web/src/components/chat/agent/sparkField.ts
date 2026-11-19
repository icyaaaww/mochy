// The sparks the thinking fill streams back from its thumb, as if the thumb flew forward.
// Each leaves from under the thumb and flies left until it is past the fill's left end, then
// leaves from under the thumb again: every run ends just out of sight, however wide the fill is
// or how it moves meanwhile. How many fly and how fast go by the thumb's place alone, so a place
// looks the same each time. Positions are in CSS px from the fill's left end.

export interface Spark {
  live: boolean
  /** Seconds since it was sent; it fades in over its first moment. */
  age: number
  x: number
  y: number
  /** Its own share of the speed at the thumb's place. */
  pace: number
  /** Core diameter in px. */
  size: number
  alpha: number
}

export const maxSparks = 24
const fadeIn = 0.15

/** How many fly at a place along the track (0 at the left end, 1 at the right): more further. */
export const sparksAt = (place: number) => Math.round(6 + clamp(place) * (maxSparks - 6))
/** Their speed in px/s at a place: faster further right. */
export const speedAt = (place: number) => 60 + clamp(place) * 120

const clamp = (place: number) => Math.min(1, Math.max(0, place))

export const newSparks = (): Spark[] =>
  Array.from({ length: maxSparks }, () => ({
    live: false,
    age: 0,
    x: 0,
    y: 0,
    pace: 0,
    size: 0,
    alpha: 0,
  }))

/** Sends a spark from `origin`, or, joining a trail already under way, from anywhere behind it. */
export function launch(
  spark: Spark,
  origin: number,
  height: number,
  rand: () => number,
  joining = false
) {
  spark.live = true
  spark.age = 0
  spark.x = joining ? rand() * origin : origin
  spark.y = 5 + rand() * Math.max(0, height - 10)
  spark.pace = 0.6 + rand() * 0.8
  spark.size = 1.4 + rand() * 1.6
  spark.alpha = 0.55 + rand() * 0.45
}

/**
 * Moves every spark `dt` seconds on with the thumb at `place` (null: none fly), its centre at
 * `origin`. One past the fill's left end is done and, while its turn lasts, sent again from the
 * thumb; one whose turn has just come (the place moved right) joins along the trail, so a
 * thicker trail never bunches up at the thumb.
 */
export function step(
  sparks: Spark[],
  dt: number,
  origin: number,
  height: number,
  place: number | null,
  rand: () => number
) {
  const count = place === null ? 0 : sparksAt(place)
  const speed = place === null ? 0 : speedAt(place)
  sparks.forEach((spark, i) => {
    const flying = spark.live
    if (flying) {
      spark.age += dt
      spark.x -= (speed || speedAt(0)) * spark.pace * dt
      if (spark.x + spark.size / 2 < 0) spark.live = false
    }
    if (!spark.live && i < count) launch(spark, origin, height, rand, !flying)
  })
}

/** How bright a spark is drawn: faded in over its first moment, out of the thumb's shadow. */
export const shine = (spark: Spark) => spark.alpha * Math.min(1, spark.age / fadeIn)
