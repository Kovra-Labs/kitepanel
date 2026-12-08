;(function () {
  try {
    var mode = localStorage.getItem('kp-theme') || 'system'
    var dark = mode === 'dark' || (mode === 'system' && matchMedia('(prefers-color-scheme: dark)').matches)
    if (dark) document.documentElement.classList.add('dark')
    var c = localStorage.getItem('kp-primary')
    if (c && /^#[0-9a-f]{6}$/i.test(c)) document.documentElement.style.setProperty('--kp-primary', c)
  } catch (e) {}
})()
