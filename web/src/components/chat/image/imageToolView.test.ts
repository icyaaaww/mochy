import { describe, expect, it } from 'vitest'
import { buildImageToolView } from './imageToolView'
import { displayMeta } from '@/features/chat/mappers/displayMetadata'

// The pick-image-model action belongs only to failures another image model choice fixes,
// as the server says in the result's display; the model-facing error text is not read.
describe('an image tool failure another model fixes', () => {
  const failed = (display: unknown, text: string) =>
    buildImageToolView(
      'generate_image',
      { prompt: 'cat' },
      { error: text },
      displayMeta(display)?.imageGen
    )

  it('offers the action when the display says so, whatever the text', () => {
    expect(failed({ image_gen: { needs_model: true } }, '模型不可用')?.needsModelConfig).toBe(true)
  })

  it.each([
    [undefined, 'no image generation model is configured; ask the user to pick an image model'],
    [
      { image_gen: { model: 'gpt-image' } },
      'image generation failed (gpt-image): upstream timeout',
    ],
    [{ image_gen: { needs_model: false } }, '内容未通过安全审核'],
  ])('offers no action without it (display %j, text %s)', (display, text) => {
    expect(failed(display, text)?.needsModelConfig).toBe(false)
  })
})
