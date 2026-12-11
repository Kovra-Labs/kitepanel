import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type ButtonHTMLAttributes,
  type InputHTMLAttributes,
  type ReactNode,
  type Ref,
  type SelectHTMLAttributes,
  type TextareaHTMLAttributes,
} from 'react'
import { errorMessage } from '../lib/api'
import { timeOnly } from '../lib/format'
import { tn, tt, useT } from '../lib/i18n'
import { createPortal } from 'react-dom'
import { AlertTriangle, Check, CheckCircle2, Copy, Info, Loader2, MoreHorizontal, X, XCircle } from 'lucide-react'

export function cx(...c: (string | false | null | undefined)[]) {
  return c.filter(Boolean).join(' ')
}

/* ---------- Button ---------- */

type Variant = 'primary' | 'secondary' | 'ghost' | 'danger'
const variants: Record<Variant, string> = {
  primary: 'bg-primary text-on-primary hover:bg-primary-hover shadow-sm',
  secondary: 'bg-surface text-fg border border-border hover:bg-surface-2',
  ghost: 'text-muted hover:bg-surface-2 hover:text-fg',
  danger: 'bg-danger text-white hover:brightness-95 shadow-sm',
}

export function buttonClass(variant: Variant = 'primary', size: 'sm' | 'md' = 'md', className?: string) {
  return cx(
    'inline-flex items-center justify-center gap-2 rounded-lg font-medium transition-colors disabled:cursor-not-allowed disabled:opacity-60 whitespace-nowrap',
    size === 'sm' ? 'h-8 px-3 text-[13px]' : 'h-9 px-4 text-sm',
    variants[variant],
    className,
  )
}

export function Button({
  variant = 'primary',
  size = 'md',
  loading,
  icon,
  className,
  children,
  disabled,
  ...rest
}: ButtonHTMLAttributes<HTMLButtonElement> & { variant?: Variant; size?: 'sm' | 'md'; loading?: boolean; icon?: ReactNode }) {
  return (
    <button
      type="button"
      {...rest}
      disabled={disabled || loading}
      className={buttonClass(variant, size, className)}
    >
      {loading ? <Loader2 className="size-4 animate-spin" aria-hidden /> : icon}
      {children}
    </button>
  )
}

export function IconButton({ label, className, children, ...rest }: ButtonHTMLAttributes<HTMLButtonElement> & { label: string; ref?: Ref<HTMLButtonElement> }) {
  return (
    <button
      type="button"
      aria-label={label}
      title={label}
      {...rest}
      className={cx('inline-flex size-9 items-center justify-center rounded-lg text-muted transition-colors hover:bg-surface-2 hover:text-fg disabled:opacity-50', className)}
    >
      {children}
    </button>
  )
}

/* ---------- Card ---------- */

export function Card({ className, children, ...rest }: { className?: string; children: ReactNode } & React.HTMLAttributes<HTMLDivElement>) {
  return (
    <div {...rest} className={cx('rounded-xl border border-border bg-surface shadow-[0_1px_2px_rgb(0_0_0/0.04)]', className)}>
      {children}
    </div>
  )
}

export function CardHeader({ title, description, actions }: { title: ReactNode; description?: ReactNode; actions?: ReactNode }) {
  return (
    <div className="flex min-h-14 items-center justify-between gap-4 border-b border-border px-5 py-3">
      <div className="min-w-0">
        <h2 className="truncate text-[15px] font-semibold">{title}</h2>
        {description && <p className="mt-0.5 text-[13px] text-muted">{description}</p>}
      </div>
      {actions && <div className="flex shrink-0 items-center gap-2">{actions}</div>}
    </div>
  )
}

export function PageHeader({ title, description, actions }: { title: string; description?: ReactNode; actions?: ReactNode }) {
  return (
    <div className="mb-6 flex flex-wrap items-end justify-between gap-4">
      <div className="min-w-0">
        <h1 className="text-[22px] font-semibold tracking-tight">{title}</h1>
        {description && <p className="mt-1 text-muted">{description}</p>}
      </div>
      {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
    </div>
  )
}

/* ---------- Badge & status ---------- */

type Tone = 'neutral' | 'primary' | 'ok' | 'warn' | 'danger'
const tones: Record<Tone, string> = {
  neutral: 'bg-surface-2 text-muted border-border',
  primary: 'bg-primary-soft text-primary-text border-primary-soft-2',
  ok: 'bg-ok-soft text-ok-text border-transparent',
  warn: 'bg-warn-soft text-warn-text border-transparent',
  danger: 'bg-danger-soft text-danger-text border-transparent',
}

export function Badge({ tone = 'neutral', children, className }: { tone?: Tone; children: ReactNode; className?: string }) {
  return (
    <span className={cx('inline-flex h-6 items-center gap-1 rounded-md border px-2 text-xs font-medium whitespace-nowrap', tones[tone], className)}>
      {children}
    </span>
  )
}

/** Online/offline indicator: dot + text, never colour alone. */
export function StatusDot({ online, label }: { online: boolean; label?: string }) {
  const t = useT()
  return (
    <span className={cx('inline-flex items-center gap-1.5 text-xs font-medium', online ? 'text-ok-text' : 'text-subtle')}>
      <span className={cx('size-2 rounded-full', online ? 'bg-ok shadow-[0_0_0_3px] shadow-ok-soft' : 'bg-subtle/60')} aria-hidden />
      {label ?? t(online ? 'Online' : 'Offline')}
    </span>
  )
}

/* ---------- Form controls ---------- */

const control =
  'rounded-lg border border-border bg-surface px-3 text-sm text-fg placeholder:text-subtle transition-colors focus:border-primary focus:outline-none focus:ring-3 focus:ring-primary-ring disabled:opacity-60'

export function Field({ label, hint, error, children, htmlFor }: { label: string; hint?: ReactNode; error?: string; children: ReactNode; htmlFor?: string }) {
  return (
    <div className="space-y-1.5">
      <label htmlFor={htmlFor} className="block text-[13px] font-medium">
        {label}
      </label>
      {children}
      {error ? <p className="text-xs text-danger-text">{error}</p> : hint ? <p className="text-xs text-muted">{hint}</p> : null}
    </div>
  )
}

const widthOf = (c?: string) => (c && /(^|\s)(w-|min-w-|flex-1)/.test(c) ? '' : 'w-full')

export function Input({ className, ...rest }: InputHTMLAttributes<HTMLInputElement>) {
  return <input {...rest} className={cx(control, widthOf(className), 'h-9', className)} />
}

export function Textarea({ className, ...rest }: TextareaHTMLAttributes<HTMLTextAreaElement>) {
  return <textarea {...rest} className={cx(control, widthOf(className), 'py-2', className)} />
}

/* ---------- CodeArea ---------- */

let editorModule: Promise<typeof import('../lib/codemirror')> | null = null
const loadEditor = () => (editorModule ??= import('../lib/codemirror'))

/**
 * Code editor with Sublime-style (Monokai) syntax colours, line numbers and Tab to indent.
 * language is a name ("nginx", "html") or a file name; Ctrl/Cmd+S calls onSave.
 * A plain textarea stands in while the editor loads or if it cannot load.
 */
export function CodeArea({
  className,
  value,
  onChange,
  onSave,
  readOnly,
  language,
  autoFocus,
  'aria-label': label,
}: {
  className?: string
  value: string
  onChange?: (value: string) => void
  onSave?: () => void
  readOnly?: boolean
  language?: string
  autoFocus?: boolean
  'aria-label'?: string
}) {
  const host = useRef<HTMLDivElement>(null)
  const editor = useRef<import('../lib/codemirror').EditorHandle | null>(null)
  const cb = useRef({ onChange, onSave })
  cb.current = { onChange, onSave }
  const [ready, setReady] = useState(false)
  const initial = useRef({ value, readOnly, autoFocus })
  initial.current.value = value
  initial.current.readOnly = readOnly

  useEffect(() => {
    let gone = false
    loadEditor().then(
      (m) => {
        if (gone || !host.current) return
        const i = initial.current
        editor.current = m.createEditor(host.current, { value: i.value, readOnly: i.readOnly, language, label }, cb)
        if (i.autoFocus) editor.current.focus()
        setReady(true)
      },
      () => {},
    )
    return () => {
      gone = true
      editor.current?.destroy()
      editor.current = null
      setReady(false)
    }
  }, [language, label])
  useEffect(() => editor.current?.setValue(value), [value, ready])
  useEffect(() => editor.current?.setReadOnly(!!readOnly), [readOnly, ready])

  return (
    <div className={cx('relative overflow-hidden rounded-lg border border-border bg-[#272822] focus-within:border-primary', className)}>
      <div ref={host} className={cx('h-full', !ready && 'hidden')} />
      {!ready && (
        <textarea
          aria-label={label}
          value={value}
          readOnly={readOnly}
          wrap="off"
          spellCheck={false}
          onChange={(e) => onChange?.(e.target.value)}
          onKeyDown={(e) => {
            if ((e.ctrlKey || e.metaKey) && e.key === 's') {
              e.preventDefault()
              onSave?.()
            }
            if (e.key === 'Tab' && !readOnly) {
              e.preventDefault()
              const el = e.currentTarget
              const { selectionStart: a, selectionEnd: b } = el
              onChange?.(value.slice(0, a) + '    ' + value.slice(b))
              requestAnimationFrame(() => el.setSelectionRange(a + 4, a + 4))
            }
          }}
          className="h-full w-full resize-none bg-transparent p-3 font-mono text-xs leading-relaxed text-[#f8f8f2] outline-none"
        />
      )}
    </div>
  )
}

export function Select({ className, children, ...rest }: SelectHTMLAttributes<HTMLSelectElement>) {
  return (
    <select {...rest} className={cx(control, widthOf(className), 'h-9 pr-8', className)}>
      {children}
    </select>
  )
}

export function Checkbox({ label, description, ...rest }: InputHTMLAttributes<HTMLInputElement> & { label: ReactNode; description?: ReactNode }) {
  const id = useId()
  return (
    <label htmlFor={id} className="flex cursor-pointer items-start gap-2.5 rounded-lg p-1.5 hover:bg-surface-2">
      <input id={id} type="checkbox" {...rest} className="mt-0.5 size-4 shrink-0 accent-[var(--kp-primary)]" />
      <span className="min-w-0">
        <span className="block text-sm">{label}</span>
        {description && <span className="block text-xs text-muted">{description}</span>}
      </span>
    </label>
  )
}

export function Segmented<T extends string>({ value, onChange, options, label }: { value: T; onChange: (v: T) => void; options: { value: T; label: ReactNode }[]; label: string }) {
  return (
    <div role="radiogroup" aria-label={tt(label)} className="inline-flex rounded-lg border border-border bg-surface-2 p-0.5">
      {options.map((o) => (
        <button
          key={o.value}
          type="button"
          role="radio"
          aria-checked={value === o.value}
          onClick={() => onChange(o.value)}
          className={cx(
            'inline-flex h-7 items-center gap-1.5 rounded-md px-3 text-[13px] font-medium transition-colors',
            value === o.value ? 'bg-surface text-fg shadow-sm' : 'text-muted hover:text-fg',
          )}
        >
          {tn(o.label)}
        </button>
      ))}
    </div>
  )
}

/* ---------- Feedback ---------- */

export function Spinner({ className }: { className?: string }) {
  const t = useT()
  return <Loader2 className={cx('size-5 animate-spin text-subtle', className)} aria-label={t('Loading')} />
}

export function Loading() {
  return (
    <div className="flex h-40 items-center justify-center">
      <Spinner />
    </div>
  )
}

export function Alert({ tone = 'danger', children }: { tone?: 'danger' | 'warn' | 'ok' | 'info'; children: ReactNode }) {
  const map = {
    danger: ['bg-danger-soft text-danger-text', XCircle],
    warn: ['bg-warn-soft text-warn-text', AlertTriangle],
    ok: ['bg-ok-soft text-ok-text', CheckCircle2],
    info: ['bg-primary-soft text-primary-text', Info],
  } as const
  const [cls, Icon] = map[tone]
  return (
    <div role={tone === 'danger' ? 'alert' : 'status'} className={cx('flex items-start gap-2 rounded-lg px-3 py-2.5 text-[13px]', cls)}>
      <Icon className="mt-px size-4 shrink-0" aria-hidden />
      <div className="min-w-0">{children}</div>
    </div>
  )
}

export function EmptyState({ icon, title, description, action }: { icon: ReactNode; title: string; description?: ReactNode; action?: ReactNode }) {
  return (
    <div className="flex flex-col items-center justify-center px-6 py-14 text-center">
      <div className="mb-3 flex size-12 items-center justify-center rounded-xl bg-primary-soft text-primary-text">{icon}</div>
      <h3 className="font-semibold">{title}</h3>
      {description && <p className="mt-1 max-w-sm text-[13px] text-muted">{description}</p>}
      {action && <div className="mt-4">{action}</div>}
    </div>
  )
}

/** Horizontal meter: fill shows severity (primary → warning → critical), value always printed. */
export function Meter({ label, value, detail }: { label: string; value: number; detail?: string }) {
  const v = Math.max(0, Math.min(100, value))
  const fill = v >= 90 ? 'bg-danger' : v >= 75 ? 'bg-warn' : 'bg-primary'
  return (
    <div>
      <div className="mb-1 flex items-baseline justify-between gap-2 text-xs">
        <span className="text-muted">{tt(label)}</span>
        <span className="font-medium tabular-nums">
          {v.toFixed(v < 10 ? 1 : 0)}%{detail && <span className="ml-1 font-normal text-subtle">{detail}</span>}
        </span>
      </div>
      <div className="h-1.5 overflow-hidden rounded-full bg-primary-soft-2" role="meter" aria-label={tt(label)} aria-valuenow={Math.round(v)} aria-valuemin={0} aria-valuemax={100}>
        <div className={cx('h-full rounded-full transition-[width] duration-500', fill)} style={{ width: `${v}%` }} />
      </div>
    </div>
  )
}

/** "● Live · updated 14:31:05": shows a view follows the server by itself. timeOnly drops
 * the label, for views that already have a Live switch. */
export function LiveStamp({ at, paused, timeOnly: bare }: { at: number; paused?: boolean; timeOnly?: boolean }) {
  const t = useT()
  return (
    <span className="inline-flex items-center gap-1.5 text-xs whitespace-nowrap text-muted">
      {!bare && (
        <>
          <span className={cx('size-2 rounded-full', paused ? 'bg-subtle' : 'animate-pulse bg-ok')} aria-hidden />
          <span className="font-medium text-fg">{paused ? t('Paused') : t('Live')}</span>
          <span aria-hidden>·</span>
        </>
      )}
      <span className="tabular-nums">{t('updated {time}', { time: timeOnly(at) })}</span>
    </span>
  )
}

/** Task progress (0–100): primary while running, green when done, red when it failed. */
export function ProgressBar({ value, label, tone = 'primary' }: { value: number; label: string; tone?: 'primary' | 'ok' | 'danger' }) {
  const v = Math.max(0, Math.min(100, value))
  const fill = { primary: 'bg-primary', ok: 'bg-ok', danger: 'bg-danger' }[tone]
  return (
    <div className="h-2 overflow-hidden rounded-full bg-primary-soft-2" role="progressbar" aria-label={label} aria-valuenow={Math.round(v)} aria-valuemin={0} aria-valuemax={100}>
      <div className={cx('h-full rounded-full transition-[width] duration-500 ease-out', fill)} style={{ width: `${v}%` }} />
    </div>
  )
}

export function CopyField({ value, multiline }: { value: string; multiline?: boolean }) {
  const t = useT()
  const [copied, setCopied] = useState(false)
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(value)
      setCopied(true)
      setTimeout(() => setCopied(false), 1500)
    } catch {
      /* clipboard blocked */
    }
  }
  return (
    <div className="flex items-stretch gap-2">
      <code
        className={cx(
          'min-w-0 flex-1 rounded-lg border border-border bg-surface-2 px-3 py-2 font-mono text-xs',
          multiline ? 'break-all whitespace-pre-wrap' : 'truncate',
        )}
      >
        {value}
      </code>
      <Button variant="secondary" size="sm" className="h-auto" onClick={copy} icon={copied ? <Check className="size-4" /> : <Copy className="size-4" />}>
        {t(copied ? 'Copied' : 'Copy')}
      </Button>
    </div>
  )
}

/* ---------- Modal ---------- */

// Open modals, newest last: only the top one takes keys, so a confirm over a modal works.
const modalStack: object[] = []

export function Modal({
  open,
  onClose,
  title,
  description,
  children,
  footer,
  size = 'md',
  keyboard = true,
}: {
  open: boolean
  onClose: () => void
  title: string
  description?: ReactNode
  children: ReactNode
  footer?: ReactNode
  size?: 'sm' | 'md' | 'lg' | 'xl'
  /** false: Escape, Tab and backdrop clicks are left alone (a terminal needs them). */
  keyboard?: boolean
}) {
  const keyboardRef = useRef(keyboard)
  keyboardRef.current = keyboard
  const ref = useRef<HTMLDivElement>(null)
  const closeRef = useRef(onClose)
  closeRef.current = onClose
  const titleId = useId()
  const t = useT()
  useEffect(() => {
    if (!open) return
    const prev = document.activeElement as HTMLElement | null
    const token = {}
    modalStack.push(token)
    const onKey = (e: KeyboardEvent) => {
      if (!keyboardRef.current || modalStack[modalStack.length - 1] !== token) return
      if (e.key === 'Escape') closeRef.current()
      if (e.key === 'Tab' && ref.current) {
        const f = ref.current.querySelectorAll<HTMLElement>('button, [href], input, select, textarea, [tabindex]:not([tabindex="-1"])')
        if (!f.length) return
        const first = f[0]
        const last = f[f.length - 1]
        if (e.shiftKey && document.activeElement === first) {
          last.focus()
          e.preventDefault()
        } else if (!e.shiftKey && document.activeElement === last) {
          first.focus()
          e.preventDefault()
        }
      }
    }
    document.addEventListener('keydown', onKey)
    document.body.style.overflow = 'hidden'
    setTimeout(() => ref.current?.querySelector<HTMLElement>('input, select, textarea, button:not([data-close])')?.focus(), 0)
    return () => {
      document.removeEventListener('keydown', onKey)
      modalStack.splice(modalStack.indexOf(token), 1)
      if (!modalStack.length) document.body.style.overflow = ''
      prev?.focus()
    }
  }, [open])
  if (!open) return null
  const width = { sm: 'max-w-md', md: 'max-w-lg', lg: 'max-w-2xl', xl: 'max-w-6xl' }[size]
  return createPortal(
    <div className="fixed inset-0 z-50 flex items-start justify-center overflow-y-auto bg-black/40 p-4 pt-[10vh] backdrop-blur-[2px]" onMouseDown={(e) => keyboard && e.target === e.currentTarget && onClose()}>
      <div ref={ref} role="dialog" aria-modal="true" aria-labelledby={titleId} className={cx('w-full rounded-xl border border-border bg-surface shadow-2xl', width)}>
        <div className="flex items-start justify-between gap-4 border-b border-border px-5 py-4">
          <div>
            <h2 id={titleId} className="text-base font-semibold">
              {title}
            </h2>
            {description && <p className="mt-0.5 text-[13px] text-muted">{description}</p>}
          </div>
          <IconButton label={t('Close')} data-close onClick={onClose} className="-mr-2 -mt-1">
            <X className="size-4" />
          </IconButton>
        </div>
        <div className="max-h-[65vh] overflow-y-auto px-5 py-4">{children}</div>
        {footer && <div className="flex justify-end gap-2 border-t border-border px-5 py-3">{footer}</div>}
      </div>
    </div>,
    document.body,
  )
}

/* ---------- Confirm dialog ---------- */

export function ConfirmModal({
  open,
  title,
  message,
  confirmLabel,
  danger,
  success,
  onConfirm,
  onClose,
}: {
  open: boolean
  title: string
  message?: ReactNode
  confirmLabel?: string
  danger?: boolean
  /** Toast shown when onConfirm resolves. */
  success?: string
  /** A throw keeps the dialog open and shows the error as a toast. */
  onConfirm: () => Promise<void> | void
  onClose: () => void
}) {
  const [busy, setBusy] = useState(false)
  const t = useT()
  const toast = useToast()
  return (
    <Modal
      open={open}
      onClose={onClose}
      title={title}
      size="sm"
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t('Cancel')}
          </Button>
          <Button
            variant={danger ? 'danger' : 'primary'}
            loading={busy}
            onClick={async () => {
              setBusy(true)
              try {
                await onConfirm()
                if (success) toast('ok', success)
                onClose()
              } catch (e) {
                toast('danger', errorMessage(e))
              } finally {
                setBusy(false)
              }
            }}
          >
            {confirmLabel ?? t('Confirm')}
          </Button>
        </>
      }
    >
      {message && <div className="text-sm text-muted">{message}</div>}
    </Modal>
  )
}

export interface ConfirmOptions {
  title: string
  message?: ReactNode
  confirmLabel?: string
  danger?: boolean
}

const ConfirmContext = createContext<(o: ConfirmOptions) => Promise<boolean>>(() => Promise.resolve(false))

/** Hosts one shared ConfirmModal for useConfirm(); sits inside ToastProvider. */
export function ConfirmProvider({ children }: { children: ReactNode }) {
  const [opts, setOpts] = useState<ConfirmOptions | null>(null)
  const resolver = useRef<((ok: boolean) => void) | null>(null)
  const settle = useCallback((ok: boolean) => {
    resolver.current?.(ok)
    resolver.current = null
    setOpts(null)
  }, [])
  const ask = useCallback(
    (o: ConfirmOptions) =>
      new Promise<boolean>((resolve) => {
        resolver.current?.(false) // a newer question cancels a pending one
        resolver.current = resolve
        setOpts(o)
      }),
    [],
  )
  return (
    <ConfirmContext.Provider value={ask}>
      {children}
      <ConfirmModal
        open={!!opts}
        title={opts?.title ?? ''}
        message={opts?.message}
        confirmLabel={opts?.confirmLabel}
        danger={opts?.danger}
        onConfirm={() => settle(true)}
        onClose={() => settle(false)}
      />
    </ConfirmContext.Provider>
  )
}

/** Promise-based replacement for window.confirm: `if (!(await confirm({ title }))) return`. */
export const useConfirm = () => useContext(ConfirmContext)

/** Resolves true when there is nothing to lose or the user agrees to discard unsaved edits. */
export function useConfirmDiscard() {
  const confirm = useConfirm()
  const t = useT()
  return useCallback(
    (dirty: boolean) =>
      dirty ? confirm({ title: t('Discard unsaved changes?'), message: t('Edits you have not saved are lost.'), confirmLabel: t('Discard'), danger: true }) : Promise.resolve(true),
    [confirm, t],
  )
}

/* ---------- Toasts ---------- */

interface Toast {
  id: number
  tone: 'ok' | 'danger' | 'info'
  text: string
}
const ToastContext = createContext<(tone: Toast['tone'], text: string) => void>(() => {})

export function ToastProvider({ children }: { children: ReactNode }) {
  const [toasts, setToasts] = useState<Toast[]>([])
  const push = useCallback((tone: Toast['tone'], text: string) => {
    const id = Date.now() + Math.random()
    setToasts((t) => [...t.slice(-3), { id, tone, text }])
    setTimeout(() => setToasts((t) => t.filter((x) => x.id !== id)), 4500)
  }, [])
  return (
    <ToastContext.Provider value={push}>
      {children}
      <div className="pointer-events-none fixed right-4 bottom-4 z-[60] flex w-[min(360px,calc(100vw-2rem))] flex-col gap-2" aria-live="polite">
        {toasts.map((t) => {
          const Icon = t.tone === 'ok' ? CheckCircle2 : t.tone === 'danger' ? XCircle : Info
          return (
            <div key={t.id} className="pointer-events-auto flex items-start gap-2.5 rounded-xl border border-border bg-surface px-4 py-3 text-sm shadow-lg">
              <Icon className={cx('mt-px size-4 shrink-0', t.tone === 'ok' ? 'text-ok-text' : t.tone === 'danger' ? 'text-danger-text' : 'text-primary-text')} aria-hidden />
              <span>{tt(t.text)}</span>
            </div>
          )
        })}
      </div>
    </ToastContext.Provider>
  )
}

export const useToast = () => useContext(ToastContext)

/* ---------- Tabs ---------- */

export function Tabs<T extends string>({ value, onChange, tabs }: { value: T; onChange: (v: T) => void; tabs: { value: T; label: ReactNode }[] }) {
  return (
    <div role="tablist" className="kp-noscrollbar flex gap-1 overflow-x-auto overflow-y-hidden shadow-[inset_0_-1px_0_var(--kp-border)]">
      {tabs.map((t) => (
        <button
          key={t.value}
          role="tab"
          type="button"
          aria-selected={value === t.value}
          onClick={() => onChange(t.value)}
          className={cx(
            'inline-flex h-10 shrink-0 items-center gap-2 border-b-2 px-3 text-sm font-medium whitespace-nowrap transition-colors',
            value === t.value ? 'border-primary text-fg' : 'border-transparent text-muted hover:text-fg',
          )}
        >
          {tn(t.label)}
        </button>
      ))}
    </div>
  )
}

/* ---------- Table ---------- */

export function Table({ children }: { children: ReactNode }) {
  return (
    <div className="relative overflow-x-auto">
      <table className="w-full text-left text-sm [&_td]:whitespace-nowrap [&_th]:whitespace-nowrap [&_td]:px-5 [&_td]:py-3 [&_th]:h-10 [&_th]:px-5 [&_th]:text-xs [&_th]:font-medium [&_th]:text-muted [&_th]:uppercase [&_th]:tracking-wide [&_tbody_tr]:border-t [&_tbody_tr]:border-border [&_tbody_tr:hover]:bg-surface-2/60">
        {children}
      </table>
    </div>
  )
}

export interface MenuItem {
  label: string
  icon: ReactNode
  onClick: () => void
  danger?: boolean
  hidden?: boolean
}

/**
 * "…" actions menu. Rendered in a portal with fixed positioning so cards and scrolling
 * tables never clip it; opens upwards when there is no room below.
 */
export function ActionMenu({ items, label }: { items: MenuItem[]; label?: string }) {
  const t = useT()
  label ??= t('Actions')
  const [open, setOpen] = useState(false)
  const [pos, setPos] = useState<{ top: number; left: number } | null>(null)
  const btn = useRef<HTMLButtonElement>(null)
  const menu = useRef<HTMLDivElement>(null)
  const visible = items.filter((i) => !i.hidden)

  useLayoutEffect(() => {
    if (!open || !btn.current || !menu.current) return
    const b = btn.current.getBoundingClientRect()
    const m = menu.current.getBoundingClientRect()
    const gap = 4
    const below = b.bottom + gap + m.height <= window.innerHeight - 8
    setPos({
      top: below ? b.bottom + gap : Math.max(8, b.top - gap - m.height),
      left: Math.min(Math.max(8, b.right - m.width), window.innerWidth - m.width - 8),
    })
  }, [open])

  useEffect(() => {
    if (!open) return
    const close = () => setOpen(false)
    const onDown = (e: MouseEvent) => {
      const t = e.target as Node
      if (!menu.current?.contains(t) && !btn.current?.contains(t)) close()
    }
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        close()
        btn.current?.focus()
      }
    }
    const onScroll = (e: Event) => {
      if (!menu.current?.contains(e.target as Node)) close()
    }
    document.addEventListener('mousedown', onDown)
    document.addEventListener('keydown', onKey)
    window.addEventListener('scroll', onScroll, true)
    window.addEventListener('resize', close)
    return () => {
      document.removeEventListener('mousedown', onDown)
      document.removeEventListener('keydown', onKey)
      window.removeEventListener('scroll', onScroll, true)
      window.removeEventListener('resize', close)
    }
  }, [open])

  if (!visible.length) return null
  return (
    <>
      <IconButton
        ref={btn}
        label={label}
        aria-haspopup="menu"
        aria-expanded={open}
        onClick={() => {
          setPos(null)
          setOpen((o) => !o)
        }}
      >
        <MoreHorizontal className="size-4" />
      </IconButton>
      {open &&
        createPortal(
          <div
            ref={menu}
            role="menu"
            style={{ top: pos?.top ?? 0, left: pos?.left ?? 0, visibility: pos ? 'visible' : 'hidden' }}
            className="fixed z-50 w-48 overflow-hidden rounded-lg border border-border bg-surface py-1 shadow-lg"
          >
            {visible.map((i) => (
              <button
                key={i.label}
                type="button"
                role="menuitem"
                className={cx('flex w-full items-center gap-2.5 px-3 py-2 text-left text-[13px] hover:bg-surface-2 focus-visible:bg-surface-2 focus-visible:outline-none', i.danger && 'text-danger')}
                onClick={() => {
                  setOpen(false)
                  i.onClick()
                }}
              >
                <span className="text-muted [&>svg]:size-4">{i.icon}</span>
                {tt(i.label)}
              </button>
            ))}
          </div>,
          document.body,
        )}
    </>
  )
}
