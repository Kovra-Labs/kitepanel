import { describe, expect, it } from 'vitest'
import { bytes, duration, fmtPct, pct, rate } from './format'

describe('format', () => {
  it('formats byte sizes', () => {
    expect(bytes(0)).toBe('0 B')
    expect(bytes(-5)).toBe('0 B')
    expect(bytes(NaN)).toBe('0 B')
    expect(bytes(0.25)).toBe('0 B') // axis ticks of a chart without traffic
    expect(bytes(512)).toBe('512 B')
    expect(bytes(1536)).toBe('1.5 KB')
    expect(bytes(150 * 1024 ** 2)).toBe('150 MB')
    expect(bytes(1024 ** 7)).toBe('1048576 PB')
    expect(rate(2048)).toBe('2.0 KB/s')
  })
  it('clamps percentages', () => {
    expect(pct(5, 0)).toBe(0)
    expect(pct(50, 200)).toBe(25)
    expect(pct(300, 200)).toBe(100)
    expect(fmtPct(5.55)).toBe('5.5%')
    expect(fmtPct(42.4)).toBe('42%')
  })
  it('formats durations', () => {
    expect(duration(59)).toBe('0m')
    expect(duration(3 * 3600 + 120)).toBe('3h 2m')
    expect(duration(2 * 86400 + 5 * 3600)).toBe('2d 5h')
  })
})
