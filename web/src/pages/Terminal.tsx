import { useState } from 'react'
import { useSearchParams } from 'react-router'
import { FolderOpen, RotateCcw, ShieldAlert, UserRound } from 'lucide-react'
import { useBranding } from '../lib/branding'
import { useApi, useDocumentTitle } from '../lib/hooks'
import type { Site } from '../lib/types'
import { Button, PageHeader, Segmented } from '../components/ui'
import { TermBadge, TerminalView, type TermState } from '../components/terminalview'
import { tt, useT } from '../lib/i18n'

export default function TerminalPage() {
  const t = useT()
  const { panelName } = useBranding()
  useDocumentTitle(t('Terminal'), panelName)
  const [state, setState] = useState<TermState>('connecting')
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
  const shellUser = siteId && asSite ? 'site' : 'root'

  return (
    <>
      <PageHeader
        title={t('Terminal')}
        description={t('A shell on this server. Sessions are logged in the audit log and close after 30 minutes of inactivity.')}
        actions={
          <>
            <TermBadge state={state} />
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
              { value: 'site', label: t('Website user ({user})', { user: siteData?.sys_user ?? '…' }) },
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
      <TerminalView query={query} session={session} onState={setState} className="h-[calc(100vh-260px)] min-h-[320px] shadow-sm" />
    </>
  )
}
