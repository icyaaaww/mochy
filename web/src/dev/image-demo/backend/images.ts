import { paint } from '../pictures'
import type { ImageParams } from '@/shared/models/imageCapabilities'
import type { FileStore, StoredImage } from './files'

export interface PaintBatch {
  prompt: string
  params?: ImageParams
  /** The batch size; `skip` is an index that does not arrive, `pick` the only one painted. */
  count: number
  skip?: number
  pick?: number
  /** Another attempt at the same prompt: its pictures differ in their details. */
  variant?: number
  dir?: string
  mime?: 'image/png' | 'image/jpeg' | 'image/webp'
  size?: number
}

/** Paints a batch and stores each image under its own key. */
export async function paintBatch(files: FileStore, batch: PaintBatch): Promise<StoredImage[]> {
  const indexes = Array.from({ length: batch.count }, (_, i) => i).filter(
    (i) => i !== batch.skip && (batch.pick === undefined || i === batch.pick)
  )
  const painted = await Promise.all(
    indexes.map((index) =>
      paint({
        prompt: batch.prompt,
        aspectRatio: batch.params?.aspect_ratio,
        index: (batch.variant ?? 0) * batch.count + index,
        total: batch.count,
        transparent: batch.params?.background === 'transparent',
        ...(batch.mime ? { mime: batch.mime } : {}),
        ...(batch.size ? { size: batch.size } : {}),
      })
    )
  )
  return Promise.all(
    painted.map((p) =>
      files.add(
        { blob: p.blob, mime: p.mime, width: p.width, height: p.height },
        batch.dir ?? 'images/generated'
      )
    )
  )
}

/** The first picture a batch paints, for a caller that shows exactly one. */
export async function paintOne(files: FileStore, batch: PaintBatch) {
  const [image] = await paintBatch(files, batch)
  if (!image) throw new Error(`nothing painted for ${batch.prompt}`)
  return image
}
