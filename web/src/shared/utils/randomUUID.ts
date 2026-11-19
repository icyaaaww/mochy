// crypto.randomUUID exists only in secure contexts (HTTPS or localhost);
// getRandomValues exists everywhere, so a plain-HTTP deployment still gets a
// version 4 UUID.
export const randomUUID = (): string => {
  if (typeof crypto.randomUUID === 'function') return crypto.randomUUID()
  return Array.from(crypto.getRandomValues(new Uint8Array(16)), (byte, i) => {
    // Byte 6 carries the version (4), byte 8 the RFC 4122 variant (10xx).
    if (i === 6) byte = (byte & 0x0f) | 0x40
    if (i === 8) byte = (byte & 0x3f) | 0x80
    return ([4, 6, 8, 10].includes(i) ? '-' : '') + byte.toString(16).padStart(2, '0')
  }).join('')
}
