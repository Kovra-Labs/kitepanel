import { tt } from '../lib/i18n'
import type { ReactNode } from 'react'
import { Card } from './ui'

export interface Count {
  key: string
  count: number
  country?: string
}

export function StatTile({ label, value, sub }: { label: string; value: string; sub?: string }) {
  return (
    <Card className="p-4">
      <div className="text-[13px] text-muted">{tt(label)}</div>
      <div className="mt-1 text-2xl font-semibold tabular-nums">{value}</div>
      {sub && <div className="mt-0.5 truncate text-xs text-subtle">{tt(sub)}</div>}
    </Card>
  )
}

/** Horizontal bars for a ranked list; values as text, never colour alone. */
export function Ranked({ items, label, render, empty = 'No data in this period.' }: { items: Count[]; label: (c: Count) => ReactNode; render?: (c: Count) => ReactNode; empty?: string }) {
  const max = Math.max(1, ...items.map((i) => i.count))
  if (!items.length) return <p className="px-5 py-8 text-center text-[13px] text-muted">{tt(empty)}</p>
  return (
    <ul className="space-y-2.5 p-5">
      {items.map((c) => (
        <li key={c.key} className="text-[13px]">
          <div className="mb-1 flex items-center justify-between gap-3">
            <span className="min-w-0 truncate" title={typeof c.key === 'string' ? c.key : undefined}>
              {label(c)}
            </span>
            <span className="flex shrink-0 items-center gap-2">
              <span className="text-muted tabular-nums">{c.count.toLocaleString()}</span>
              {render?.(c)}
            </span>
          </div>
          <div className="h-1.5 overflow-hidden rounded-full bg-surface-2">
            <div className="h-full rounded-full bg-primary" style={{ width: `${(c.count / max) * 100}%` }} />
          </div>
        </li>
      ))}
    </ul>
  )
}
