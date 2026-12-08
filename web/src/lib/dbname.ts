import type { Database, Server } from './types'

const reserved = new Set(['mysql', 'information_schema', 'performance_schema', 'sys', 'root', 'postgres', 'template0', 'template1', 'admin', 'debian-sys-maint'])

/** Turns any text into a valid database/user name: 2-32 of a-z, 0-9, _ starting with a letter. */
export function dbIdent(v: string): string {
  let s = v.toLowerCase().replace(/[^a-z0-9_]/g, '_').replace(/_+/g, '_').replace(/^[_0-9]+/, '').replace(/_$/, '')
  if (s.length < 2 || reserved.has(s)) s = `db_${s}`.replace(/_$/, '')
  return s.slice(0, 32).replace(/_$/, '')
}

/** A name not used yet: the base itself, else the base with _2, _3… (stable across renders). */
export function freeDbName(base: string, taken: Iterable<string>): string {
  const used = new Set(taken)
  const root = dbIdent(base || 'db')
  if (!used.has(root)) return root
  for (let i = 2; ; i++) {
    const suffix = `_${i}`
    const name = root.slice(0, 32 - suffix.length) + suffix
    if (!used.has(name)) return name
  }
}

/** Database name for a website: example.com → example_com. */
export const siteDbBase = (domain: string) => dbIdent(domain.replace(/^www\./, ''))

/** Engines that can host a database on this server, and their ports. */
export function dbEngines(server?: Server): { engine: Database['engine']; port: number }[] {
  const out: { engine: Database['engine']; port: number }[] = []
  const my = server?.apps.find((a) => a.id === 'mariadb' || a.id === 'mysql')
  if (my) out.push({ engine: 'mysql', port: my.port || 3306 })
  const pg = server?.apps.find((a) => a.id === 'postgresql')
  if (pg) out.push({ engine: 'postgresql', port: pg.port || 5432 })
  return out
}
