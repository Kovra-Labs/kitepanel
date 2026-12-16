/** Opens a menu page with a full page load, so every page starts fresh: filters, tabs and dialogs are reset. */
export function openPage(to: string) {
  window.location.assign(to)
}

let held = 0
const warn = (e: BeforeUnloadEvent) => e.preventDefault()

/** Asks before the page is left while work that a page load would cut off (an upload) runs. Call the result when done. */
export function holdPage(): () => void {
  if (held++ === 0) window.addEventListener('beforeunload', warn)
  let done = false
  return () => {
    if (done) return
    done = true
    if (--held === 0) window.removeEventListener('beforeunload', warn)
  }
}
