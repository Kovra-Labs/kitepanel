import { useMemo, useState } from 'react'
import world from '../assets/world.json'
import { cx } from './ui'
import { tt, useT } from '../lib/i18n'

// Choropleth of blocked requests per country. Map: Natural Earth via world-atlas (public domain / ISC).
// One hue, light to dark (sequential); countries without blocks stay neutral.

const map = world as { w: number; h: number; countries: Record<string, string>; centroids: Record<string, number[]> }
const STEPS = [22, 40, 58, 78, 100] // % of the ramp end mixed into the empty-country colour

export const countryName = (() => {
  let dn: Intl.DisplayNames | null = null
  try {
    dn = new Intl.DisplayNames(['en'], { type: 'region' })
  } catch {
    /* very old browsers */
  }
  return (cc: string) => (cc ? (dn?.of(cc) ?? cc) : tt('Unknown'))
})()

export function flag(cc: string) {
  return /^[A-Z]{2}$/.test(cc) ? String.fromCodePoint(...[...cc].map((c) => 0x1f1a5 + c.charCodeAt(0))) : ''
}

export function WorldMap({ counts, label = 'Blocked requests' }: { counts: Record<string, number>; label?: string }) {
  const t = useT()
  const [hover, setHover] = useState<{ cc: string; x: number; y: number } | null>(null)
  const max = Math.max(0, ...Object.values(counts))
  // Log buckets: one noisy country should not wash out the rest.
  const step = useMemo(() => {
    const top = Math.log10(max + 1)
    return (n: number) => (n <= 0 || top === 0 ? -1 : Math.min(STEPS.length - 1, Math.floor((Math.log10(n + 1) / top) * STEPS.length - 1e-9)))
  }, [max])
  const fill = (cc: string) => {
    const s = step(counts[cc] ?? 0)
    return s < 0 ? 'var(--kp-surface-2)' : `color-mix(in oklab, var(--kp-map-hi, var(--kp-primary)) ${STEPS[s]}%, var(--kp-surface-2))`
  }
  const bounds = STEPS.map((_, i) => Math.round(10 ** ((Math.log10(max + 1) * (i + 1)) / STEPS.length) - 1))
  return (
    <figure className="relative m-0">
      <svg viewBox={`0 0 ${map.w} ${map.h}`} className="block h-auto w-full" role="img" aria-label={t('{label} by country', { label })} onMouseLeave={() => setHover(null)}>
        {Object.entries(map.countries).map(([cc, d]) => (
          <path
            key={cc}
            d={d}
            fill={fill(cc)}
            stroke="var(--kp-surface)"
            strokeWidth={0.6}
            className={cx('transition-opacity', hover && hover.cc !== cc && 'opacity-80')}
            onMouseMove={(e) => {
              const r = (e.currentTarget.ownerSVGElement as SVGSVGElement).getBoundingClientRect()
              setHover({ cc, x: e.clientX - r.left, y: e.clientY - r.top })
            }}
          />
        ))}
      </svg>
      {hover && (
        <div
          className="pointer-events-none absolute z-10 rounded-lg border border-border bg-surface px-2.5 py-1.5 text-xs shadow-lg"
          style={{ left: Math.min(hover.x + 12, 9999), top: hover.y + 12, transform: hover.x > 600 ? 'translateX(-110%)' : undefined }}
        >
          <div className="font-medium">
            {flag(hover.cc)} {countryName(hover.cc)}
          </div>
          <div className="text-muted tabular-nums">
            {(counts[hover.cc] ?? 0).toLocaleString()} {label.toLowerCase()}
          </div>
        </div>
      )}
      <figcaption className="mt-3 flex flex-wrap items-center gap-x-4 gap-y-2 text-xs text-muted">
        <span className="flex items-center gap-1.5">
          <span className="size-3 rounded-sm border border-border" style={{ background: 'var(--kp-surface-2)' }} aria-hidden /> {t('None')}
        </span>
        {max > 0 &&
          STEPS.map((p, i) => (
            <span key={p} className="flex items-center gap-1.5">
              <span className="size-3 rounded-sm" style={{ background: `color-mix(in oklab, var(--kp-map-hi, var(--kp-primary)) ${p}%, var(--kp-surface-2))` }} aria-hidden />
              {i === 0 ? 1 : bounds[i - 1] + 1}–{bounds[i]}
            </span>
          ))}
      </figcaption>
      <table className="sr-only">
        <caption>{label} {t('by country')}</caption>
        <tbody>
          {Object.entries(counts)
            .sort((a, b) => b[1] - a[1])
            .map(([cc, n]) => (
              <tr key={cc}>
                <th scope="row">{countryName(cc)}</th>
                <td>{n}</td>
              </tr>
            ))}
        </tbody>
      </table>
    </figure>
  )
}
