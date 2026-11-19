/** A file to upload with its slash path relative to the drop/pick root. */
export interface UploadItem {
  file: File
  rel: string
}

/**
 * Items from an <input type="file"> (plain or webkitdirectory). Folder picks
 * carry webkitRelativePath ("proj/src/a.ts"), which keeps the folder itself.
 */
export function itemsFromFileList(list: FileList | File[]): UploadItem[] {
  return Array.from(list).map((file) => ({ file, rel: file.webkitRelativePath || file.name }))
}

const readAllEntries = async (reader: FileSystemDirectoryReader): Promise<FileSystemEntry[]> => {
  const all: FileSystemEntry[] = []
  // readEntries returns at most ~100 entries per call; loop until empty.
  for (;;) {
    const batch = await new Promise<FileSystemEntry[]>((resolve, reject) =>
      reader.readEntries(resolve, reject)
    )
    if (!batch.length) return all
    all.push(...batch)
  }
}

const entryFile = (entry: FileSystemFileEntry) =>
  new Promise<File>((resolve, reject) => entry.file(resolve, reject))

async function walk(entry: FileSystemEntry, prefix: string, out: UploadItem[]): Promise<void> {
  const rel = prefix ? `${prefix}/${entry.name}` : entry.name
  if (entry.isFile) {
    out.push({ file: await entryFile(entry as FileSystemFileEntry), rel })
    return
  }
  if (entry.isDirectory) {
    const children = await readAllEntries((entry as FileSystemDirectoryEntry).createReader())
    for (const child of children) await walk(child, rel, out)
  }
}

/**
 * Items from a drop. Dropped folders are walked recursively so their
 * structure is preserved; browsers without entry support fall back to the
 * flat file list.
 */
export async function itemsFromDataTransfer(dt: DataTransfer): Promise<UploadItem[]> {
  // Entries must be taken synchronously: the list is cleared after the event.
  const entries = Array.from(dt.items ?? [])
    .filter((item) => item.kind === 'file')
    .map((item) => item.webkitGetAsEntry?.() ?? null)
  if (!entries.length || entries.some((e) => e === null)) {
    return itemsFromFileList(dt.files)
  }
  const out: UploadItem[] = []
  for (const entry of entries) await walk(entry as FileSystemEntry, '', out)
  return out
}
