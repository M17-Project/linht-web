// Sets the theme of this browser before the page is painted.
(() => {
  const key = 'linht.theme', root = document.documentElement
  const themes = {
    field: { title: 'Field Dark', color: '#000000' },
    day: { title: 'Field Light', color: '#fffdf7' },
    classic: { title: 'Classic', color: '#06162d' },
    ade: { title: 'ADE Night', color: '#3a3d42' },
    'ade-day': { title: 'ADE Day', color: '#d9d6d0' },
    legacy: { title: 'Legacy', color: '#0d0d0d' },
  }
  const family = { field: 'field', day: 'field', ade: 'ade', 'ade-day': 'ade', classic: 'classic', legacy: 'legacy' }
  function apply(name) {
    if (!Object.hasOwn(themes, name)) name = 'field'
    root.dataset.theme = name
    root.dataset.family = family[name]
    document.querySelector('meta[name=theme-color]').content = themes[name].color
    document.dispatchEvent(new Event('theme'))
  }
  let saved
  try { saved = localStorage.getItem(key) } catch {}
  apply(saved)
  addEventListener('storage', e => { if (e.key === key) apply(e.newValue) })
  window.linhtTheme = {
    themes,
    get current() { return root.dataset.theme },
    choose(name) {
      apply(name)
      try { localStorage.setItem(key, name) } catch {}
    },
  }
})()
