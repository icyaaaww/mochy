export interface DecodedText {
  text: string
  encoding: 'utf-8' | 'gb18030'
}

const decode = (
  bytes: Uint8Array<ArrayBuffer>,
  encoding: 'utf-8' | 'gb18030',
  allowTrailingPartial: boolean
): string => {
  const decoder = new TextDecoder(encoding, { fatal: true })
  return decoder.decode(bytes, { stream: allowTrailingPartial })
}

// UTF-8, else GB18030; null when the bytes are neither.
export const decodePreviewText = (
  bytes: Uint8Array<ArrayBuffer>,
  allowTrailingPartial = false
): DecodedText | null => {
  try {
    return { text: decode(bytes, 'utf-8', allowTrailingPartial), encoding: 'utf-8' }
  } catch {
    try {
      return { text: decode(bytes, 'gb18030', allowTrailingPartial), encoding: 'gb18030' }
    } catch {
      return null
    }
  }
}
