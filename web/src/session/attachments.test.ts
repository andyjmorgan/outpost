import { describe, expect, it } from 'vitest'
import { drawnAs, redrawn } from './attachments'

describe('redrawn', () => {
  it('always draws a photo again, so its EXIF and location stay behind', () => {
    expect(redrawn('image/jpeg', 40_000)).toBe(true)
    expect(redrawn('image/webp', 40_000)).toBe(true)
    expect(redrawn('image/jpeg', 1)).toBe(true)
  })
  it('sends a PNG or GIF of a sendable size as it is', () => {
    expect(redrawn('image/png', 40_000)).toBe(false)
    expect(redrawn('image/gif', 1_500_000)).toBe(false)
  })
  it('draws anything too big again, and anything in another format', () => {
    expect(redrawn('image/png', 1_500_001)).toBe(true)
    expect(redrawn('image/gif', 9_000_000)).toBe(true)
    expect(redrawn('image/heic', 40_000)).toBe(true)
    expect(redrawn('image/avif', 40_000)).toBe(true)
    expect(redrawn('', 40_000)).toBe(true)
  })
})

describe('drawnAs', () => {
  it('keeps what may be see-through as a PNG, when it is of a sendable size', () => {
    expect(drawnAs('image/webp', 40_000)).toBe('png')
    expect(drawnAs('image/avif', 1_500_000)).toBe('png')
  })
  it('keeps a photo a JPEG', () => {
    expect(drawnAs('image/jpeg', 40_000)).toBe('jpeg')
    expect(drawnAs('image/heic', 40_000)).toBe('jpeg')
    expect(drawnAs('', 40_000)).toBe('jpeg')
  })
  it('cuts anything too big down as a JPEG, as before', () => {
    expect(drawnAs('image/webp', 1_500_001)).toBe('jpeg')
    expect(drawnAs('image/png', 9_000_000)).toBe('jpeg')
    expect(drawnAs('image/jpeg', 9_000_000)).toBe('jpeg')
  })
})
