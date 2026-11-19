// Desktop shell geometry in px, mirroring the CSS tokens in design-tokens.css: a pane sits
// SHELL_EDGE off the window (--shell-edge) and SHELL_SEAM from its neighbour (--shell-seam).
export const SHELL_EDGE = 8
export const SHELL_SEAM = 12
export const RAIL_WIDTH = 40
/** Window edge, rail and seam: what a sidebar column spends before its own content. */
export const SHELL_CHROME = SHELL_EDGE + RAIL_WIDTH + SHELL_SEAM
/** A hidden list leaves only the window edge and the rail. */
export const HIDDEN_SIDEBAR_WIDTH = SHELL_EDGE + RAIL_WIDTH
