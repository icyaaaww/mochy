import { describe, expect, it } from 'vitest'
import { heldLinkDestination, holdTrailingMarker } from './holdTrailingMarker'

describe('holdTrailingMarker', () => {
  it('holds a closing fence while its backticks or tildes are still arriving', () => {
    expect(holdTrailingMarker('```go\nx\n`', true)).toBe('```go\nx\n')
    expect(holdTrailingMarker('```go\nx\n``', true)).toBe('```go\nx\n')
    expect(holdTrailingMarker('~~~py\nx\n~~', true)).toBe('~~~py\nx\n')
  })

  it('shows a marker on the first line, which has no block above to reshape', () => {
    expect(holdTrailingMarker('``', true)).toBe('``')
    expect(holdTrailingMarker('-', true)).toBe('-')
  })

  it('holds a list marker or rule under a paragraph so it never flashes as a heading', () => {
    expect(holdTrailingMarker('如下：\n-', true)).toBe('如下：\n')
    expect(holdTrailingMarker('如下：\n- ', true)).toBe('如下：\n')
    expect(holdTrailingMarker('标题\n==', true)).toBe('标题\n')
  })

  it('keeps the list indent or quote marker before a held marker', () => {
    expect(holdTrailingMarker('- a\n  ```sh\n  ls\n  ``', true)).toBe('- a\n  ```sh\n  ls\n  ')
    expect(holdTrailingMarker('> ```\n> q\n> `', true)).toBe('> ```\n> q\n> ')
  })

  it('leaves a line with content and inline code alone', () => {
    expect(holdTrailingMarker('```go\nx\n```\n', true)).toBe('```go\nx\n```\n')
    expect(holdTrailingMarker('```go\nx\n```js', true)).toBe('```go\nx\n```js')
    expect(holdTrailingMarker('如下：\n- 第', true)).toBe('如下：\n- 第')
    expect(holdTrailingMarker('运行 `ls`', true)).toBe('运行 `ls`')
    expect(holdTrailingMarker('运行 `', true)).toBe('运行 `')
    expect(holdTrailingMarker('a - b', true)).toBe('a - b')
  })

  it('shows a link whose destination is still arriving as its text, not its source', () => {
    expect(holdTrailingMarker('- [凤凰网](https://feng.ifeng.c', true)).toBe('- 凤凰网')
    expect(holdTrailingMarker('见 [文档](', true)).toBe('见 文档')
    expect(holdTrailingMarker('图：![架构](https://x.io/a.p', true)).toBe('图：')
  })

  it('leaves a closed link, a bracket that is not a link and code alone', () => {
    expect(holdTrailingMarker('[凤凰网](https://feng.ifeng.com)', true)).toBe(
      '[凤凰网](https://feng.ifeng.com)'
    )
    expect(holdTrailingMarker('[凤凰网](https://x.io) 和', true)).toBe('[凤凰网](https://x.io) 和')
    expect(holdTrailingMarker('数组 a[i] 加 (b', true)).toBe('数组 a[i] 加 (b')
    expect(holdTrailingMarker('运行 `[a](b', true)).toBe('运行 `[a](b')
    expect(holdTrailingMarker('```md\n[a](b', true)).toBe('```md\n[a](b')
    expect(holdTrailingMarker('```md\nx\n```\n[a](b', true)).toBe('```md\nx\n```\na')
  })

  it('shows an image by reference as nothing while its label is still arriving', () => {
    expect(holdTrailingMarker('见图：![架构][fig', true)).toBe('见图：')
    expect(holdTrailingMarker('见图：![架构][', true)).toBe('见图：')
    expect(holdTrailingMarker('见图：![架构][fig]', true)).toBe('见图：![架构][fig]')
  })

  it('holds an image that has its alt and waits for what names it', () => {
    expect(holdTrailingMarker('见图：![架构]', true)).toBe('见图：')
    expect(holdTrailingMarker('见图：![]', true)).toBe('见图：')
  })

  it('never holds text that only looks like an image start', () => {
    expect(holdTrailingMarker('Great![1] 是脚注', true)).toBe('Great![1] 是脚注')
    expect(holdTrailingMarker('Great![1', true)).toBe('Great![1')
    expect(holdTrailingMarker('Great![1]', false)).toBe('Great![1]')
    expect(holdTrailingMarker('a[1][2', true)).toBe('a[1][2')
  })

  it('leaves image references in code alone', () => {
    expect(holdTrailingMarker('运行 `![a][b', true)).toBe('运行 `![a][b')
    expect(holdTrailingMarker('```md\n![a]', true)).toBe('```md\n![a]')
  })

  it('shows everything once no more text is coming', () => {
    expect(holdTrailingMarker('```go\nx\n``', false)).toBe('```go\nx\n``')
    expect(holdTrailingMarker('标题\n==', false)).toBe('标题\n==')
    expect(holdTrailingMarker('[a](https://x', false)).toBe('[a](https://x')
    expect(holdTrailingMarker('', true)).toBe('')
  })
})

describe('heldLinkDestination', () => {
  const queue = (text: string) => [...text]
  it('releases the rest of a held destination with what precedes it, up to its ")"', () => {
    expect(heldLinkDestination('- [凤凰网](https://feng', queue('.com/c/8x) 下一'))).toBe(10)
    expect(heldLinkDestination('- [凤凰网](', queue('https://x.io'))).toBe(12)
  })

  it('releases nothing outside a destination, in code, or past whitespace', () => {
    expect(heldLinkDestination('- [凤凰网', queue('](https://x)'))).toBe(0)
    expect(heldLinkDestination('[a](https://x.io) 和', queue('更多'))).toBe(0)
    expect(heldLinkDestination('运行 `[a](b', queue('c)'))).toBe(0)
    expect(heldLinkDestination('[a](b', queue(' c)'))).toBe(0)
    expect(heldLinkDestination('[a](b', [])).toBe(0)
  })

  it('releases a held image reference up to its "]"', () => {
    expect(heldLinkDestination('![图][fi', queue('g] 后文'))).toBe(2)
    expect(heldLinkDestination('![图][', queue('fig'))).toBe(3)
  })

  it('releases what names an image waiting after its alt, or nothing', () => {
    expect(heldLinkDestination('![图]', queue('(attachment:/n1/0) 后'))).toBe(18)
    expect(heldLinkDestination('![图]', queue('[fig] 后'))).toBe(5)
    expect(heldLinkDestination('Great![1]', queue(' 是脚注'))).toBe(0)
  })
})
