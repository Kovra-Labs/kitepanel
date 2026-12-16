import { afterEach, describe, expect, it, vi } from 'vitest'
import { holdPage, openPage } from './page'

afterEach(() => vi.unstubAllGlobals())

describe('page', () => {
  it('opens menu pages with a full page load', () => {
    const assign = vi.fn()
    vi.stubGlobal('window', { location: { assign } })
    openPage('/databases')
    expect(assign).toHaveBeenCalledWith('/databases')
  })
  it('warns only while something holds the page', () => {
    const on = new Set<unknown>()
    vi.stubGlobal('window', { addEventListener: (_: string, f: unknown) => on.add(f), removeEventListener: (_: string, f: unknown) => on.delete(f) })
    const a = holdPage()
    const b = holdPage()
    a()
    a() // twice is harmless
    expect(on.size).toBe(1)
    b()
    expect(on.size).toBe(0)
  })
})
