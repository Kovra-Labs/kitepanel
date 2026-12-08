import { tt } from './i18n'
// Thin fetch wrapper: JSON in/out, CSRF header on writes, typed errors.

export class ApiError extends Error {
  status: number
  data: Record<string, unknown> | null
  constructor(status: number, message: string, data: Record<string, unknown> | null = null) {
    super(message)
    this.status = status
    this.data = data
  }
}

let csrfToken = ''
let onUnauthorized: (() => void) | null = null

export function setCsrf(token: string) {
  csrfToken = token
}

export function setUnauthorizedHandler(fn: () => void) {
  onUnauthorized = fn
}

async function request<T>(method: string, path: string, body?: unknown, raw?: Blob): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json' }
  if (body !== undefined) headers['Content-Type'] = 'application/json'
  if (raw) headers['Content-Type'] = 'application/octet-stream'
  if (method !== 'GET' && csrfToken) headers['X-CSRF-Token'] = csrfToken
  let res: Response
  try {
    res = await fetch('/api' + path, {
      method,
      headers,
      body: raw ?? (body === undefined ? undefined : JSON.stringify(body)),
      credentials: 'same-origin',
    })
  } catch {
    throw new ApiError(0, 'Cannot reach the panel. Check your connection.')
  }
  const data = res.headers.get('content-type')?.includes('application/json') ? await res.json() : null
  if (!res.ok) {
    if (res.status === 401 && !path.startsWith('/auth/')) onUnauthorized?.()
    throw new ApiError(res.status, data?.error ?? `Request failed (${res.status})`, data)
  }
  return data as T
}

export const api = {
  get: <T>(path: string) => request<T>('GET', path),
  post: <T>(path: string, body: unknown = {}) => request<T>('POST', path, body),
  put: <T>(path: string, body: unknown) => request<T>('PUT', path, body),
  del: <T>(path: string) => request<T>('DELETE', path),
  /** POSTs raw bytes (file upload chunks). */
  upload: <T>(path: string, blob: Blob) => request<T>('POST', path, undefined, blob),
}

export function errorMessage(e: unknown): string {
  return tt(e instanceof Error ? e.message : 'Something went wrong')
}
