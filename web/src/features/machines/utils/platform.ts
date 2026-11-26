// How a device's system reads: the name a person knows the OS by (from the GOOS the client
// reports; any other as reported), then its architecture.
const OS_NAMES: Record<string, string> = { darwin: 'macOS', linux: 'Linux', windows: 'Windows' }

export const platformLabel = (os: string, arch: string): string =>
  [OS_NAMES[os] ?? os, arch].filter(Boolean).join(' · ')
