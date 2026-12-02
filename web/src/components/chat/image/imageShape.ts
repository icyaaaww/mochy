/**
 * Beyond this ratio of long to short side an image is cut to it in the conversation:
 * fitted whole into the square box it would thin to a strip that shows nothing.
 */
export const MAX_SHOWN_RATIO = 2.5

/** How an image of this natural size is cut in the conversation, if at all. */
export function croppedShape(width: number, height: number): 'tall' | 'wide' | null {
  if (width <= 0 || height <= 0) return null
  if (width / height > MAX_SHOWN_RATIO) return 'wide'
  if (height / width > MAX_SHOWN_RATIO) return 'tall'
  return null
}

/**
 * Whether a loaded picture is drawn larger than it is on either side, as a small one is
 * when a thumbnail tile fills itself with it. Scaling up only blurs: such a picture is
 * shown at its own size instead.
 */
export function scaledUp(img: HTMLImageElement): boolean {
  if (img.naturalWidth <= 0 || img.naturalHeight <= 0) return false
  return img.naturalWidth < img.clientWidth || img.naturalHeight < img.clientHeight
}

/**
 * The width over height an image of this ratio is shown at: its own, cut to the shown
 * range. A placeholder takes it from the requested ratio, so it is the size its image
 * lands at.
 */
export function shownRatio(ratio: number): number {
  return Math.min(MAX_SHOWN_RATIO, Math.max(1 / MAX_SHOWN_RATIO, ratio))
}
