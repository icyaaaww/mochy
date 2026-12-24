// How the mark and the wordmark are used: colors, icon tiles, lockup layout,
// and every file the build produces. Design decisions live here; build.mjs
// only carries them out.

export const COLORS = { ink: '#111113', paper: '#ffffff', mist: '#f4f4f6' }

// Icon tiles, in the mark's 100-unit box. `scale` sizes the mark on the tile.
export const TILES = {
  rounded: { radius: 22.5, scale: 0.82 }, // app icon, transparent corners
  favicon: { radius: 22.5, scale: 0.92 }, // a larger mark reads at 16-48 px
  square: { radius: 0, scale: 0.82 }, // the platform masks it (iOS, avatars)
  maskable: { radius: 0, scale: 0.72 }, // the mark stays inside Android's 80% safe zone
}

// Lockup, relative to the wordmark's cap height.
export const LOCKUP = {
  markHeight: 1.35, // the mark's ink height
  gap: 0.42, // between the mark's ink and the word's
  padding: 0.04, // around the whole
}

// README banner: a wide card, the lockup left of centre and the mark large and
// faint at the right, its face in the frame and the ring cropped by the edges.
// Lengths are fractions of the card's height, positions of its width/height.
// GitHub swaps the two with <picture> by the reader's theme.
const BANNER = { width: 1280, height: 400, radius: 24, lockup: { height: 0.3, x: 0.42 }, mark: { size: 1.55, x: 0.87, y: 0.65 } }

const ink = COLORS.ink
const paper = COLORS.paper
const mist = COLORS.mist
const lightEdge = { color: '#000000', opacity: 0.1 } // keeps a white tile visible on white

// Every output, by path under brand/dist. Kinds:
//   mark / wordmark / lockup  { fill }                     plain-path SVG
//   tile                      { tile, bg, fg, edge?, size? }  SVG, or PNG when size is set
//   ico                       { tile, bg, fg, sizes }       PNG-in-ICO
// dist/web holds the web app's icons under the names its index.html and
// manifest use; the frontend copies them into its public/ folder.
export const OUTPUTS = {
  'mochy-mark.svg': { kind: 'mark', fill: 'currentColor' },
  'mochy-mark-black.svg': { kind: 'mark', fill: ink },
  'mochy-mark-white.svg': { kind: 'mark', fill: paper },
  'mochy-wordmark-black.svg': { kind: 'wordmark', fill: ink },
  'mochy-wordmark-white.svg': { kind: 'wordmark', fill: paper },
  'mochy-lockup-black.svg': { kind: 'lockup', fill: ink },
  'mochy-lockup-white.svg': { kind: 'lockup', fill: paper },
  'mochy-icon-dark.svg': { kind: 'tile', tile: 'rounded', bg: ink, fg: paper },
  'mochy-icon-light.svg': { kind: 'tile', tile: 'rounded', bg: paper, fg: ink, edge: lightEdge },
  'mochy-icon-1024.png': { kind: 'tile', tile: 'rounded', bg: ink, fg: paper, size: 1024 },
  'mochy-banner-light.svg': { kind: 'banner', ...BANNER, bg: mist, fg: ink, edge: { color: '#000000', opacity: 0.06 }, markOpacity: 0.07 },
  'mochy-banner-dark.svg': { kind: 'banner', ...BANNER, bg: ink, fg: paper, edge: { color: '#ffffff', opacity: 0.08 }, markOpacity: 0.1 },
  'mochy-avatar-512.png': { kind: 'tile', tile: 'square', bg: ink, fg: paper, size: 512 },

  'web/favicon.svg': { kind: 'tile', tile: 'favicon', bg: ink, fg: paper },
  'web/favicon.ico': { kind: 'ico', tile: 'favicon', bg: ink, fg: paper, sizes: [16, 32, 48] },
  'web/apple-touch-icon.png': { kind: 'tile', tile: 'square', bg: ink, fg: paper, size: 180 },
  'web/icon-192.png': { kind: 'tile', tile: 'rounded', bg: ink, fg: paper, size: 192 },
  'web/icon-512.png': { kind: 'tile', tile: 'rounded', bg: ink, fg: paper, size: 512 },
  'web/icon-maskable-512.png': { kind: 'tile', tile: 'maskable', bg: ink, fg: paper, size: 512 },
}
