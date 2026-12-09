export type Role = 'owner' | 'admin' | 'developer' | 'viewer'
export type ThemeMode = 'light' | 'dark' | 'system'

export interface User {
  id: string
  username: string
  email: string
  role: Role
  totp_enabled: boolean
  theme: ThemeMode
  disabled: boolean
  created_at: number
  last_login_at: number | null
  site_ids: string[] | null
}

export interface Me {
  user: User
  permissions: string[]
  csrf: string
}

export interface Category {
  id: string
  name: string
  color: string
  description: string
  site_count: number
  created_at: number
}

export interface Metrics {
  ts: number
  cpu: number
  load: [number, number, number]
  mem_total: number
  mem_used: number
  swap_total: number
  swap_used: number
  disk_total: number
  disk_used: number
  net_rx: number
  net_tx: number
  disk_read: number
  disk_write: number
  uptime: number
  procs: number
}

export interface InstalledApp {
  id: string
  version: string
  status?: string // systemd: active, inactive, failed…
  port?: number // TCP port the app listens on (databases, Redis)
}

/** The host this panel manages. `enrolled` is false before the agent ever connected. */
export interface Server {
  id: string
  name: string
  hostname: string
  os: string
  os_version: string
  arch: string
  agent_version: string
  ip: string
  cpus: number
  mem_total: number
  apps: InstalledApp[]
  last_seen_at: number | null
  created_at: number
  online: boolean
  enrolled: boolean
  dry_run: boolean
  metrics?: Metrics
}

export interface AppOption {
  id: string
  name: string
  default?: boolean
}

export interface CatalogApp {
  id: string
  name: string
  category: string
  description: string
  homepage: string
  source: string
  versions: string[]
  multi?: boolean
  conflicts?: string[]
  requires?: string[]
  service?: string
  options?: AppOption[]
  config?: { apply: string; fields: ConfigField[] }
  files?: { path: string; label: string }[]
}

export interface ConfigField {
  key: string
  label: string
  help?: string
  type: 'size' | 'pgsize' | 'int' | 'enum' | 'timezone'
  default: string
  options?: string[]
  min?: number
  max?: number
}

export interface AppConfig {
  fields: ConfigField[]
  apply: string
  values: Record<string, string>
}

export interface Catalog {
  categories: { id: string; name: string }[]
  apps: CatalogApp[]
  upstream: Record<string, Record<string, { latest: string; eol: boolean }>>
  checked_at: number
}

export type JobStatus = 'queued' | 'running' | 'paused' | 'success' | 'failed' | 'stopped'

export interface Job {
  id: string
  server_id: string
  site_id: string | null
  user_id: string | null
  action: string
  params: string
  status: JobStatus
  output?: string
  error: string
  created_at: number
  finished_at: number | null
  /** Current "[i/n] step" of an open App Store job. */
  step?: string
}

export interface MetricPoint {
  ts: number
  cpu: number
  mem: number
  disk: number
  load1: number
  net_rx: number
  net_tx: number
}

export interface AuditEntry {
  id: string
  user_id: string | null
  username: string
  action: string
  target: string
  ip: string
  created_at: number
}

export type Settings = Record<string, string>

export type SiteType = 'php' | 'static' | 'proxy' | 'node' | 'python' | 'go' | 'compose'

export interface Site {
  id: string
  domain: string
  aliases: string[]
  type: SiteType
  preset: 'default' | 'laravel' | 'wordpress'
  php_version: string
  proxy_url: string
  runtime_version: string
  app_port: number
  app_command: string
  app_build: string
  env: Record<string, string> | null
  ssl: boolean
  force_https: boolean
  enabled: boolean
  upload_mb: number
  category_id: string | null
  note: string
  status: 'pending' | 'active' | 'error' | 'deleting'
  ssl_expires_at: number | null
  wildcard?: boolean
  ssl_dns?: string
  error_pages?: 'panel' | 'custom' | 'off'
  doc_root?: string
  nginx_custom?: boolean
  /** Files live in the website folder itself; the panel's data is in .kp/. */
  flat?: boolean
  docker_access?: boolean
  created_at: number
}

export interface Database {
  id: string
  engine: 'mysql' | 'postgresql'
  name: string
  username: string
  site_id: string | null
  note: string
  status: 'pending' | 'active' | 'error' | 'deleting'
  created_at: number
  has_password: boolean
}

export interface Cron {
  id: string
  site_id: string | null
  site_domain: string
  name: string
  schedule: string
  command: string
  enabled: boolean
  created_at: number
}

export interface AppStatus {
  state?: string
  sub?: string
  pid?: number
  memory?: number
  restarts?: number
  dry_run?: boolean
  /** Compose websites: their containers. */
  running?: number
  containers?: { Name: string; Service: string; State: string; Status: string; Image: string }[]
}
