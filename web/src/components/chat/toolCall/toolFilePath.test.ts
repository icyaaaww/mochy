import { describe, expect, it } from 'vitest'

import { displayFilePath } from './toolFilePath'

describe('displayFilePath', () => {
  it('shows a sandbox file relative to the workspace', () => {
    expect(displayFilePath('/workspace/src/app.ts')).toBe('src/app.ts')
  })

  it('keeps every directory of a file outside the workspace, whatever the repository is called', () => {
    expect(displayFilePath('/Users/me/code/eino-flow-ui/src/app.ts')).toBe(
      'Users/me/code/eino-flow-ui/src/app.ts'
    )
    expect(displayFilePath('/home/me/other-repo/main.go')).toBe('home/me/other-repo/main.go')
  })

  it('keeps a relative path and a Windows path as given', () => {
    expect(displayFilePath('src/app.ts')).toBe('src/app.ts')
    expect(displayFilePath('C:\\Users\\me\\app.ts')).toBe('C:\\Users\\me\\app.ts')
  })

  it('shows a space reference as written, even one under a workspace directory', () => {
    expect(displayFilePath('space:/workspace/a.txt')).toBe('space:/workspace/a.txt')
    expect(displayFilePath('space:/')).toBe('space:/')
  })

  it('shows an attachment reference whole, never as a workspace file or its last segment', () => {
    expect(displayFilePath('attachment:/n_1/0')).toBe('attachment:/n_1/0')
    expect(displayFilePath('attachment:/workspace/3')).toBe('attachment:/workspace/3')
  })

  it('keeps a malformed or retired reference as written rather than as a workspace file', () => {
    expect(displayFilePath('files://workspace/a.txt')).toBe('files://workspace/a.txt')
    expect(displayFilePath('space://workspace/a.txt')).toBe('space://workspace/a.txt')
  })

  it('keeps a path made only of slashes rather than showing nothing', () => {
    expect(displayFilePath('/')).toBe('/')
  })
})
