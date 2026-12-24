# Brand

The Mochy mark and wordmark, and every file made from them.

## Sources (edit these)

| File | What it is |
|---|---|
| `src/mark.mjs` | The mark, built from geometric primitives (ring, planet, eyes) and outlined with exact Bézier path ops. Its proportions are the constants at the top. |
| `src/wordmark.mjs` | The word, its weight and tracking. Set in Plus Jakarta Sans (`src/fonts`, SIL Open Font License), shaped by HarfBuzz and outlined from the font's glyphs. |
| `src/rules.mjs` | How they are used: colors, icon tiles, lockup proportions, the web icon set. |

## Derived (never edit; rebuild)

Everything in `dist/`, listed in `src/rules.mjs`:

- plain-path SVGs: mark, wordmark and lockup in black and white, and `mochy-mark.svg` in `currentColor`;
- app icons (SVG, 1024 px PNG), a square 512 px avatar, and the README banner (light and dark);
- `dist/web/`: the web app's icons (favicon SVG/ICO, apple-touch icon, manifest icons) under the names its `index.html` and manifest use. The web app's `public/` folder holds copies of them.

They are committed so the README and anyone else can use them as they are.

## Build

```sh
cd brand
bun install
bun run build
```

Rebuild after changing a source or a rule, commit the sources together with what they produced, and copy `dist/web/*` into the web app's `public/`.
