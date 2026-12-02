import { HISTORY_LATENCY_MS } from './transport'

// The simulated blob store: a stored image's durable key maps to its bytes as a data:
// URL, the form a server hands out inline. A "signed URL" is that data URL; signing
// happens on every read, as the server re-signs history on every GET. (An object URL
// would not do: pictures a reply writes into its text are kept only from links, the
// server's blob path or inline bytes.)
export interface StoredImage {
  key: string
  url: string
  mime: string
  width: number
  height: number
}

/** What the store keeps across a demo reload. */
export interface FilesSnapshot {
  files: StoredImage[]
  expiring: string[]
  unsigned: string[]
  seq: number
}

// A data URL whose bytes do not decode: the browser fails it without a request.
const BROKEN_URL = 'data:image/png;base64,AAAA'
// An expiring key is broken for the reads that start before the first of them is answered.
// A conversation's opening reads start together, so they all hand out the broken link; its
// expired state can only show once an answer arrived, so any 刷新 gets the good one.
const EXPIRED_FOR_MS = HISTORY_LATENCY_MS

const extensionOf = (mime: string) =>
  mime === 'image/jpeg' ? 'jpg' : mime === 'image/webp' ? 'webp' : mime.split('/')[1] || 'png'

const dataUrlOf = (blob: Blob) =>
  new Promise<string>((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(String(reader.result))
    reader.onerror = () => reject(reader.error ?? new Error('reading a stored file failed'))
    reader.readAsDataURL(blob)
  })

export function createFileStore() {
  const files = new Map<string, StoredImage>()
  const expiring = new Map<string, number | undefined>()
  const unsigned = new Set<string>()
  let seq = 0

  /** Keeps a file with data URL `url` under a new key in `dir` (or under `dir/name`). */
  const keep = (image: Omit<StoredImage, 'key'>, dir: string, name?: string) => {
    const key = `${dir}/${name ?? `img-${++seq}.${extensionOf(image.mime)}`}`
    const stored = { key, ...image }
    files.set(key, stored)
    return stored
  }
  /** Keeps `blob` under a new key in `dir` (or under `dir/name`). */
  const add = async (
    image: Omit<StoredImage, 'key' | 'url'> & { blob: Blob },
    dir: string,
    name?: string
  ) => {
    const { blob, ...meta } = image
    return keep({ ...meta, url: await dataUrlOf(blob) }, dir, name)
  }

  return {
    add,
    put: (blob: Blob, mime: string, dir: string, name?: string) =>
      add({ blob, mime, width: 0, height: 0 }, dir, name),
    get: (key: string) => files.get(key),
    /** Stores inline base64 bytes the client sent instead of a key. */
    putBase64: (data: string, mime: string) =>
      keep({ url: `data:${mime};base64,${data}`, mime, width: 0, height: 0 }, 'images/uploaded'),
    /** The URL a read hands out for `key` right now; '' when it cannot be signed. */
    sign(key: string): string {
      const stored = files.get(key)
      if (!stored || unsigned.has(key)) return ''
      if (!expiring.has(key)) return stored.url
      const first = expiring.get(key) ?? Date.now()
      expiring.set(key, first)
      return Date.now() - first < EXPIRED_FOR_MS ? BROKEN_URL : stored.url
    },
    /** Makes `key` fail to load on the conversation's first reads, as an expired link does. */
    expire(key: string) {
      expiring.set(key, undefined)
    },
    /** Makes every signing of `key` fail: reads hand out its identity without a URL. */
    refuseSigning(key: string) {
      unsigned.add(key)
    },
    snapshot: (): FilesSnapshot => ({
      files: [...files.values()],
      expiring: [...expiring.keys()],
      unsigned: [...unsigned],
      seq,
    }),
    restore(snapshot: FilesSnapshot) {
      for (const stored of snapshot.files) files.set(stored.key, stored)
      for (const key of snapshot.expiring) expiring.set(key, undefined)
      for (const key of snapshot.unsigned) unsigned.add(key)
      seq = snapshot.seq
    },
  }
}

export type FileStore = ReturnType<typeof createFileStore>
