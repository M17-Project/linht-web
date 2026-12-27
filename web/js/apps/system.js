import { h, act, button, bytes, date, duration, fill, toast } from '../ui.js'
import { api, get } from '../api.js'
import { status } from '../status.js'

export default function create(root) {
  root.classList.add('system-app')
  const info = h('div', { class: 'rows' }), time = h('strong'), off = h('p', { class: 'muted' })
  const set = button('Set from this computer', e => act(e.currentTarget, async () => {
    await measure()
    await api('POST', 'clock', { ahead_ms: ahead })
    toast('The clock is set', 'good')
    await measure()
  }))
  const themes = window.linhtTheme
  const swatches = h('div', { class: 'swatches', role: 'radiogroup', 'aria-label': 'Theme' })
  root.append(
    h('section', { class: 'card' }, h('h2', null, 'Radio'), info),
    h('section', { class: 'card' }, h('h2', null, 'Clock'), h('div', { class: 'row' }, h('span', null, 'Radio'), time), off, h('div', { class: 'actions' }, set)),
    h('section', { class: 'card' }, h('h2', null, 'Theme'), h('p', { class: 'muted' }, 'For this browser'), swatches),
    h('p', { class: 'muted about' }, 'linht-web, free software under the GNU AGPL 3.0. ',
      h('a', { href: 'https://github.com/M17-Project/linht-web', target: '_blank', rel: 'noreferrer' }, 'Source code'), '. With xterm.js (', h('a', { href: '/vendor/LICENSES.txt', target: '_blank' }, 'MIT'),
      ') and a font made from Terminus (', h('a', { href: '/img/LinHTField6x12-OFL.txt', target: '_blank' }, 'OFL'), ').'))

  const showThemes = () => fill(swatches, Object.entries(themes.themes).map(([id, t]) =>
    h('button', { type: 'button', role: 'radio', 'aria-checked': String(themes.current === id), class: 'swatch swatch-' + id, onclick: () => themes.choose(id) }, h('i'), t.title)))
  document.addEventListener('theme', showThemes)
  showThemes()

  // As a time server is asked: the answer was made in the middle of the way
  // there and back. The fastest of five is the best one.
  let ahead = null
  async function measure() {
    let best = null
    for (let i = 0; i < 5; i++) {
      const t0 = Date.now(), start = performance.now()
      const { ms } = await get('clock')
      const way = performance.now() - start
      if (!best || way < best.way) best = { way, ahead: ms - (t0 + way / 2) }
    }
    ahead = best.ahead
    clock()
  }
  function clock() {
    if (ahead === null) { time.textContent = '—'; return }
    const s = Math.abs(ahead) / 1000
    time.textContent = date(Date.now() + ahead)
    off.textContent = s < .1 ? 'The same as this computer.' : `${s < 120 ? s.toFixed(1) + ' s' : duration(s)} ${ahead > 0 ? 'ahead of' : 'behind'} this computer.`
  }
  measure().catch(() => { off.textContent = 'The radio does not answer.' })
  const timer = setInterval(clock, 500)

  const row = (name, value) => h('div', { class: 'row' }, h('span', null, name), h('strong', null, value))
  const stop = status.listen((s, online) => {
    if (!s) return
    const b = s.battery
    fill(info, row('Callsign', s.callsign || '—'), row('Name', s.hostname), row('System', s.version + (s.slot ? ` · slot ${s.slot}` : '')),
      row('Running for', duration(s.uptime)),
      row('Battery', b.percent == null ? '—' : `${Math.round(b.percent)} %${b.volts ? ` · ${b.volts.toFixed(2)} V` : ''}${b.charging ? ' · charging' : ''}`),
      row('Processor', `${s.temperature ? s.temperature.toFixed(0) + ' °C · ' : ''}load ${s.load.toFixed(2)} of ${s.cpus}`),
      row('Memory', `${bytes(s.mem_total - s.mem_free)} of ${bytes(s.mem_total)}`), row('Free in /home', bytes(s.free)))
    info.classList.toggle('old', !online)
  })
  return { close() { stop(); clearInterval(timer); document.removeEventListener('theme', showThemes) } }
}
