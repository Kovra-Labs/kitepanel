import { useEffect, useRef, useState } from 'react'
import { useSearchParams } from 'react-router'
import { Terminal as XTerm } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import { FolderOpen, RotateCcw, ShieldAlert, UserRound } from 'lucide-react'
import { useBranding } from '../lib/branding'
import { useApi, useDocumentTitle } from '../lib/hooks'
import type { Site } from '../lib/types'
import { Badge, Button, Card, PageHeader, Segmented } from '../components/ui'
import { tt, useT } from '../lib/i18n'

type State = 'connecting' | 'open' | 'closed'

export default function TerminalPage() {
  const t = useT()
  const { panelName } = useBranding()
  useDocumentTitle(t('Terminal'), panelName)
  const box = useRef<HTMLDivElement>(null)
  const [state, setState] = useState<State>('connecting')
  const [session, setSession] = useState(0)
  const [params, setParams] = useSearchParams()
  const siteId = params.get('site') ?? ''
  const asSite = params.get('as') === 'site'
  const sub = params.get('sub') ?? ''
  const path = params.get('path') ?? ''
  const site = useApi<Site>(siteId ? `/sites/${siteId}` : null)
  const siteData = site.data
  const query = params.toString()
  const folder = siteId ? (siteData ? `/www/wwwroot/${siteData.domain}${sub ? '/' + sub.replace(/^\/+|\/+$/g, '') : ''}` : '…') : path || tt('home folder')
  const shellUser = siteId && asSite ? `kp${siteId}` : 'root'

  useEffect(() => {
    const el = box.current
    if (!el) return
    const term = new XTerm({
      cursorBlink: true,
      fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Consolas, monospace',
      fontSize: 13,
      scrollback: 5000,
      theme: { background: '#0f1020', foreground: '#d6d7ec', cursor: '#a5a6f6', selectionBackground: '#3b3d6b' },
    })
    const fit = new FitAddon()
    term.loadAddon(fit)
    term.open(el)
    fit.fit()
    setState('connecting')

    const proto = location.protocol === 'https:' ? 'wss' : 'ws'
    const ws = new WebSocket(`${proto}://${location.host}/api/terminal${query ? `?${query}` : ''}`)
    ws.binaryType = 'arraybuffer'
    const enc = new TextEncoder()
    const sendSize = () => ws.readyState === WebSocket.OPEN && ws.send(`${term.cols},${term.rows}`)
    ws.onopen = () => {
      setState('open')
      sendSize()
      term.focus()
    }
    ws.onmessage = (m) => term.write(new Uint8Array(m.data as ArrayBuffer))
    ws.onclose = (e) => {
      setState('closed')
      term.write(`\r\n\x1b[33m[session closed${e.reason ? `: ${e.reason}` : ''}]\x1b[0m\r\n`)
    }
    const input = term.onData((d) => ws.readyState === WebSocket.OPEN && ws.send(enc.encode(d)))
    const resize = term.onResize(sendSize)
    const ro = new ResizeObserver(() => {
      try {
        fit.fit()
      } catch {
        /* element hidden */
      }
    })
    ro.observe(el)
    return () => {
      ro.disconnect()
      input.dispose()
      resize.dispose()
      ws.close()
      term.dispose()
    }
  }, [session, query])

  return (
    <>
      <PageHeader
        title={t('Terminal')}
        description={t('A shell on this server. Sessions are logged in the audit log and close after 30 minutes of inactivity.')}
        actions={
          <>
            <Badge tone={state === 'open' ? 'ok' : state === 'connecting' ? 'primary' : 'neutral'}>{state === 'open' ? t('Connected') : state === 'connecting' ? t('Connecting…') : t('Closed')}</Badge>
            <Button variant="secondary" icon={<RotateCcw className="size-4" />} onClick={() => setSession((n) => n + 1)}>
              {t('New session')}
            </Button>
          </>
        }
      />
      <div className="mb-3 flex flex-wrap items-center gap-x-5 gap-y-2 text-[13px]">
        <span className="flex min-w-0 items-center gap-1.5 text-muted">
          <FolderOpen className="size-4 shrink-0" aria-hidden />
          <span className="truncate font-mono text-fg">{folder}</span>
        </span>
        {siteId ? (
          <Segmented
            label={t('Run as')}
            value={asSite ? 'site' : 'root'}
            onChange={(v) => {
              const next = new URLSearchParams(params)
              if (v === 'site') next.set('as', 'site')
              else next.delete('as')
              setParams(next, { replace: true })
            }}
            options={[
              { value: 'site', label: t('Website user (kp{siteId})', { siteId }) },
              { value: 'root', label: 'root' },
            ]}
          />
        ) : (
          <span className="flex items-center gap-1.5 text-muted">
            <UserRound className="size-4" aria-hidden /> root
          </span>
        )}
        {shellUser === 'root' ? (
          <span className="flex items-center gap-2 text-warn-text">
            <ShieldAlert className="size-4 shrink-0" aria-hidden /> {t('Commands run as root: double-check before pressing Enter.')}
          </span>
        ) : (
          <span className="text-muted">{t('Files you create belong to the website, and other websites are out of reach.')}</span>
        )}
      </div>
      <Card className="overflow-hidden bg-[#0f1020] p-2">
        <div ref={box} className="h-[calc(100vh-260px)] min-h-[320px]" aria-label={t('Terminal')} />
      </Card>
    </>
  )
}
