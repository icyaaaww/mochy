import { readFile } from 'node:fs/promises'
import { expect, recordWindowErrors, test } from './fixtures/cdp'
import { installAgentApi } from './fixtures/agent-api'

test('repeated JPG exports include the picture at full opacity', async ({ page }) => {
  const windowErrors = await recordWindowErrors(page)
  const { histories } = await installAgentApi(page)
  const url = await page.evaluate(() => {
    const canvas = document.createElement('canvas')
    canvas.width = canvas.height = 96
    const ctx = canvas.getContext('2d')!
    ctx.fillStyle = 'red'
    ctx.fillRect(0, 0, 96, 96)
    return canvas.toDataURL()
  })
  histories.get('tree-a')![1]!.node.parts = [
    { t: 'text', text: 'A red square' },
    { t: 'image', url, mime: 'image/png', ref: 'attachment:/picture/1' },
  ]
  await page.goto('/chat/c/tree-a')
  await expect(page.getByTestId('chat-image')).toBeVisible()
  await page.getByRole('button', { name: /会话面板/ }).click()
  await page.getByRole('button', { name: /截图分享|截图.*分享对话/ }).click()

  // The second capture mounts a fresh copy of the picture with the renderer already cached.
  for (let i = 0; i < 2; i++) {
    const [download] = await Promise.all([
      page.waitForEvent('download'),
      page.getByTestId('share-download').click(),
    ])
    const jpeg = await readFile(await download.path(), 'base64')
    const red = await page.evaluate(async (data) => {
      const image = new Image()
      image.src = 'data:image/jpeg;base64,' + data
      await image.decode()
      const canvas = document.createElement('canvas')
      canvas.width = image.width / 4
      canvas.height = image.height / 4
      const ctx = canvas.getContext('2d')!
      ctx.drawImage(image, 0, 0, canvas.width, canvas.height)
      const pixels = ctx.getImageData(0, 0, canvas.width, canvas.height).data
      let count = 0
      for (let p = 0; p < pixels.length; p += 4) {
        if (pixels[p]! > 240 && pixels[p + 1]! < 15 && pixels[p + 2]! < 15) count++
      }
      return count
    }, jpeg)
    expect(red).toBeGreaterThan(80 * 80)
  }
  expect(await windowErrors()).toEqual([])
})
