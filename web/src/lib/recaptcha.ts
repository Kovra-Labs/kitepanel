/** Google reCAPTCHA v3: loads the script once per site key and asks for a token. */
interface Grecaptcha {
  ready(cb: () => void): void
  execute(siteKey: string, opts: { action: string }): Promise<string>
}

declare global {
  interface Window {
    grecaptcha?: Grecaptcha
  }
}

let loaded: { key: string; promise: Promise<Grecaptcha> } | null = null

export function loadRecaptcha(siteKey: string): Promise<Grecaptcha> {
  if (loaded?.key === siteKey) return loaded.promise
  // One page can only hold one site key.
  if (loaded) return Promise.reject(new Error('reload the page to use the new site key'))
  const script = document.createElement('script')
  const promise = new Promise<Grecaptcha>((resolve, reject) => {
    script.src = 'https://www.google.com/recaptcha/api.js?render=' + encodeURIComponent(siteKey)
    script.async = true
    script.onload = () => {
      const g = window.grecaptcha
      if (g) g.ready(() => resolve(g))
      else reject(new Error('reCAPTCHA did not load'))
    }
    script.onerror = () => reject(new Error('reCAPTCHA did not load'))
    document.head.appendChild(script)
  })
  loaded = { key: siteKey, promise }
  promise.catch(() => {
    script.remove()
    loaded = null
  })
  return promise
}

function timeout<T>(p: Promise<T>, ms: number): Promise<T> {
  return Promise.race([p, new Promise<T>((_, reject) => setTimeout(() => reject(new Error('reCAPTCHA timed out')), ms))])
}

/** A token for one action, or '' when Google cannot be reached (the server then asks for the image code). */
export async function recaptchaToken(siteKey: string, action: string): Promise<string> {
  try {
    const g = await timeout(loadRecaptcha(siteKey), 8000)
    return await timeout(g.execute(siteKey, { action }), 8000)
  } catch {
    return ''
  }
}
