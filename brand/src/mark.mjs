// The Mochy mark: its source. Built from geometric primitives and outlined with
// Skia's exact Bézier path ops (stroke-to-path + boolean union/difference), the
// way a vector design tool outlines its artwork. Change the mark here, then run
// the build; never edit the SVG it produces.
//
// Construction, in a 100×100 box (built upright, then the whole is posed):
//   ring    ellipse rx 42, ry 10, stroke 6
//   planet  mochi outline (round top, slightly flat bottom), rx 20, ry 18 on the
//           stroke centre line, so its outer edge is 23 × 21
//   depth   the planet hides the ring's back half, with a gap of 3 around it;
//           the ring's front half passes in front, with a gap of 3 under it
//   eyes    two pills 5.3 × 12, 13.8 apart, a little above centre
//   pose    scaled 1.08 and rotated -24° about the centre

const C = 50
const RING = { rx: 42, ry: 10, w: 6 }
const GAP = 3
const PLANET = { rx: 20, ry: 18 }
const EYE = { w: 5.3, h: 12, dx: 6.9, top: 40.5 }
const POSE = { scale: 1.08, rotate: -24 }

// Mochi outline in a 0–1 box: four cubics, a flat stretch along the bottom.
const MOCHI = [[0.5, 0], [0.774, 0], [1, 0.233], [1, 0.517], [1, 0.8], [0.806, 1], [0.565, 1],
  [0.435, 1], [0.194, 1], [0, 0.8], [0, 0.517], [0, 0.233], [0.226, 0], [0.5, 0]]

const must = (p, what) => {
  if (!p) throw new Error(`${what} failed`)
  return p
}

/** The outlined mark as a CanvasKit Path in a 100×100 box. */
export function buildMark(CK) {
  const { PathBuilder, PathOp, StrokeCap, StrokeJoin } = CK
  const oval = (rx, ry) => CK.LTRBRect(C - rx, C - ry, C + rx, C + ry)
  const stroked = (path, width, cap) => must(path.makeStroked({ width, cap, join: StrokeJoin.Round }), 'stroke')
  // Arc of the ring, t in degrees: 0 is its right end, 90 the point nearest the viewer.
  const ringArc = (t0, sweep) => new PathBuilder().addArc(oval(RING.rx, RING.ry), t0, sweep).snapshot()
  const pill = (cx) => new PathBuilder()
    .addRRect(CK.RRectXY(CK.LTRBRect(cx - EYE.w / 2, EYE.top, cx + EYE.w / 2, EYE.top + EYE.h), EYE.w / 2, EYE.w / 2))
    .snapshot()
  const mochi = (hw, hh) => {
    const p = MOCHI.map(([u, v]) => [C - hw + 2 * hw * u, C - hh + 2 * hh * v])
    return new PathBuilder()
      .moveTo(...p[0])
      .cubicTo(...p[1], ...p[2], ...p[3])
      .cubicTo(...p[4], ...p[5], ...p[6])
      .lineTo(...p[7])
      .cubicTo(...p[8], ...p[9], ...p[10])
      .cubicTo(...p[11], ...p[12], ...p[13])
      .close()
      .snapshot()
  }

  const ring = stroked(new PathBuilder().addOval(oval(RING.rx, RING.ry)).snapshot(), RING.w, StrokeCap.Butt)
  const body = mochi(PLANET.rx + RING.w / 2, PLANET.ry + RING.w / 2)
  // Only the stretch of the front half that crosses the planet carries a gap,
  // so it never bites the ring's own back half near its tips.
  const edge = (Math.acos((PLANET.rx + RING.w + GAP) / RING.rx) * 180) / Math.PI

  // Painter's order: Union adds ink, Difference cuts it.
  let mark = ring
  for (const [shape, op] of [
    [stroked(body, GAP * 2, StrokeCap.Butt), PathOp.Difference],
    [body, PathOp.Union],
    [pill(C - EYE.dx), PathOp.Difference],
    [pill(C + EYE.dx), PathOp.Difference],
    [stroked(ringArc(edge, 180 - 2 * edge), RING.w + GAP * 2, StrokeCap.Butt), PathOp.Difference],
    [stroked(ringArc(0, 180), RING.w, StrokeCap.Round), PathOp.Union],
  ]) mark = must(CK.Path.MakeFromOp(mark, shape, op), 'path op')

  const pose = CK.Matrix.multiply(
    CK.Matrix.translated(C, C),
    CK.Matrix.scaled(POSE.scale, POSE.scale),
    CK.Matrix.rotated((POSE.rotate * Math.PI) / 180),
    CK.Matrix.translated(-C, -C),
  )
  // Path ops already return non-overlapping contours; an extra simplify() is not
  // needed, and in this Skia build it drops the right eye's hole.
  mark = new PathBuilder().addPath(mark, pose).snapshot()
  // Wind each hole against its outline, so the path fills right under nonzero
  // (the SVG default) and evenodd alike, in any tool.
  mark.setFillType(CK.FillType.EvenOdd)
  return must(mark.makeAsWinding(), 'winding')
}
