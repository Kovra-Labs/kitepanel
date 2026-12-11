import { describe, expect, it } from 'vitest'
import { tn, tt } from './i18n'
import id from '../locales/id'

describe('i18n', () => {
  it('fills placeholders and keeps unknown ones', () => {
    expect(tt('Hello {name}, {n} new', { name: 'Pips', n: 3 })).toBe('Hello Pips, 3 new')
    expect(tt('{missing} stays')).toBe('{missing} stays')
    expect(tt('{x}', { x: null })).toBe('')
    expect(tn(42)).toBe(42)
  })
  it('uses only placeholders the English text has', () => {
    const vars = (s: string) => new Set([...s.matchAll(/\{(\w+)\}/g)].map((m) => m[1]))
    const bad = Object.entries(id).filter(([en, tr]) => [...vars(tr)].some((v) => !vars(en).has(v)))
    expect(bad).toEqual([])
  })
  it('drops only plural suffixes (Indonesian has none)', () => {
    // A placeholder glued to a word ("day{s}") is a suffix; any other must be kept.
    const dropped = Object.entries(id).flatMap(([en, tr]) =>
      [...en.matchAll(/(\w?)\{(\w+)\}/g)].filter((m) => !m[1] && !tr.includes(`{${m[2]}}`)).map(() => en),
    )
    expect(dropped).toEqual([])
  })
})
