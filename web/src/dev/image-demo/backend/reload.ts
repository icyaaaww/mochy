// A demo reload (demo:reload) keeps the simulated server, as a real one outlives the
// page: what the next page load needs goes to IndexedDB, which holds Maps and Blobs
// as they are, and the boot after it takes it back once. A plain browser reload finds
// nothing there and starts from the seeds.
const DB = 'image-demo'
const STORE = 'reload'
const KEY = 'carried'

const request = <T>(req: IDBRequest<T>) =>
  new Promise<T>((resolve, reject) => {
    req.onsuccess = () => resolve(req.result)
    req.onerror = () => reject(req.error ?? new Error('IndexedDB request failed'))
  })

const openDb = () => {
  const req = indexedDB.open(DB, 1)
  req.onupgradeneeded = () => req.result.createObjectStore(STORE)
  return request(req)
}

/** Keeps `value` for the next page load. */
export async function carryOver(value: unknown) {
  const db = await openDb()
  try {
    await request(db.transaction(STORE, 'readwrite').objectStore(STORE).put(value, KEY))
  } finally {
    db.close()
  }
}

/** What the page load before this one carried over, once; undefined when it carried nothing. */
export async function takeCarried<T>(): Promise<T | undefined> {
  const db = await openDb()
  try {
    const store = db.transaction(STORE, 'readwrite').objectStore(STORE)
    const value = (await request(store.get(KEY))) as T | undefined
    if (value !== undefined) await request(store.delete(KEY))
    return value
  } finally {
    db.close()
  }
}
