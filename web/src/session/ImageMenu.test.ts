import { describe, expect, it } from 'vitest'
import { copySize } from './ImageMenu'

describe('copySize', () => {
  it('keeps a bitmap at its own size', () => {
    expect(copySize({ width: 640, height: 480 }, { width: 320, height: 240 }, false)).toEqual({ width: 640, height: 480 })
  })
  it('draws a drawing at twice its size', () => {
    expect(copySize({ width: 720, height: 1596 }, { width: 173, height: 384 }, true)).toEqual({ width: 1440, height: 3192 })
  })
  it('uses the size on screen when the image reports none', () => {
    expect(copySize({ width: 0, height: 0 }, { width: 300, height: 150 }, true)).toEqual({ width: 600, height: 300 })
  })
  it('keeps the longest side within 4096 pixels', () => {
    expect(copySize({ width: 4000, height: 1000 }, { width: 400, height: 100 }, true)).toEqual({ width: 4096, height: 1024 })
    expect(copySize({ width: 9000, height: 3000 }, { width: 900, height: 300 }, false)).toEqual({ width: 4096, height: 1365 })
  })
})
