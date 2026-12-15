import { once } from 'node:events'
import { createServer, request } from 'node:http'

// Forward this context's real HTTP traffic unchanged. Ending just the selected
// response produces an HTTP 200 EOF without a terminal SSE frame or page unload.
export async function startStreamProxy(origin: string) {
  const streams = new Map<string, () => void>()
  const server = createServer((incoming, outgoing) => {
    const url = new URL(incoming.url!, origin)
    if (url.origin !== origin) return outgoing.destroy()
    const upstream = request(
      url,
      { method: incoming.method, headers: incoming.headers },
      (response) => {
        outgoing.writeHead(response.statusCode!, response.headers)
        response.on('error', (error) => outgoing.destroy(error))
        if (url.pathname.endsWith('/events') && response.statusCode === 200) {
          const end = () => {
            response.unpipe(outgoing)
            outgoing.end()
          }
          streams.set(url.pathname, end)
          outgoing.once('close', () => {
            if (streams.get(url.pathname) === end) streams.delete(url.pathname)
          })
        }
        response.pipe(outgoing)
      }
    )
    upstream.on('error', (error) => outgoing.destroy(error))
    outgoing.once('close', () => upstream.destroy())
    incoming.pipe(upstream)
  })
  server.listen(0, '127.0.0.1')
  await once(server, 'listening')
  const address = server.address()
  if (!address || typeof address === 'string') throw new Error('Missing HTTP proxy address')
  return {
    server: `http://127.0.0.1:${address.port}`,
    endStream(path: string) {
      const end = streams.get(path)
      if (!end) throw new Error(`No active stream for ${path}`)
      end()
    },
    async close() {
      const closed = once(server, 'close')
      server.close()
      server.closeAllConnections()
      await closed
    },
  }
}
