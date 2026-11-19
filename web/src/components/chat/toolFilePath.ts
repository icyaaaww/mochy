const WORKSPACE = '/workspace/'

// The path a file tool card shows: relative to the sandbox workspace when the
// file is in it, otherwise the path as given without its leading slashes.
export const displayFilePath = (path: string): string => {
  const workspaceIndex = path.indexOf(WORKSPACE)
  if (workspaceIndex >= 0) return path.slice(workspaceIndex + WORKSPACE.length)
  return path.replace(/^\/+/, '') || path
}
