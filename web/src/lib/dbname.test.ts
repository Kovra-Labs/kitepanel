import { describe, expect, it } from 'vitest'
import { dbIdent, freeDbName, siteDbBase } from './dbname'

const valid = /^[a-z][a-z0-9_]{1,31}$/

describe('database names', () => {
  it('turns any text into a valid identifier', () => {
    for (const s of ['My Shop!', '123abc', '__x', 'a', '', 'mysql', 'root', 'x'.repeat(80), "'; DROP TABLE x; --", 'ünïcode']) {
      const id = dbIdent(s)
      expect(id, s).toMatch(valid)
      expect(['mysql', 'root', 'postgres'].includes(id), s).toBe(false)
    }
    expect(dbIdent('My Shop!')).toBe('my_shop')
    expect(siteDbBase('www.example.com')).toBe('example_com')
  })
  it('picks a free name and keeps it short', () => {
    expect(freeDbName('shop', [])).toBe('shop')
    expect(freeDbName('shop', ['shop', 'shop_2'])).toBe('shop_3')
    const long = 'x'.repeat(40)
    const name = freeDbName(long, [dbIdent(long)])
    expect(name).toMatch(valid)
    expect(name.endsWith('_2')).toBe(true)
  })
})
