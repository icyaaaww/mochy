/** Gives a jsdom image the size it loaded at and the size its box is drawn at. */
export function sizeImage(
  img: Element,
  natural: readonly [number, number],
  shown: readonly [number, number]
) {
  const set = (key: string, value: number) =>
    Object.defineProperty(img, key, { value, configurable: true })
  set('naturalWidth', natural[0])
  set('naturalHeight', natural[1])
  set('clientWidth', shown[0])
  set('clientHeight', shown[1])
}
