// Start of the page: launcher, status bar and dock.
import { $, h, act, bytes, duration, held, toast } from './ui.js'
import { api, get, loggedOut } from './api.js'
import { apps, icon, glyph, svg } from './icons.js'
import { open, showHome, layoutMenu, runningPanel } from './windows.js'
import { status } from './status.js'

// over another network than USB without a session: to the login
get('auth').then(a => { if (!a.in) loggedOut() }).catch(() => {})

const groups = [...new Set(Object.values(apps).map(a => a.group))]
$('#launcher').append(...groups.map(g => h('section', { class: 'group' },
  h('h2', null, g),
  h('div', { class: 'tiles' }, Object.keys(apps).filter(id => apps[id].group === g).map(id =>
    h('button', { class: 'tile', data: { open: id }, onclick: () => open(id) }, icon(id), glyph(id), h('span', null, apps[id].title)))))))

const themes = window.linhtTheme
const themeSelect = h('select', { 'aria-label': 'Theme', onchange: e => themes.choose(e.target.value) },
  Object.entries(themes.themes).map(([id, t]) => h('option', { value: id }, t.title)))
const syncTheme = () => { themeSelect.value = themes.current }
document.addEventListener('theme', syncTheme)
syncTheme()

const row = (name, value) => h('div', { class: 'row' }, h('span', null, name), value)
const cell = {}
for (const k of ['call', 'state', 'battery', 'temp', 'uptime', 'version', 'free']) cell[k] = h('strong')
cell.call.className = 'big'
cell.state.className = 'muted'
$('#station').append(
  h('h2', null, 'This radio'),
  h('div', { class: 'station-head' }, cell.call, cell.state),
  h('div', { class: 'rows' },
    row('Battery', cell.battery), row('Processor', cell.temp), row('Running for', cell.uptime),
    row('System', cell.version), row('Free in /home', cell.free)),
  h('label', { class: 'row theme' }, h('span', null, 'Theme'), themeSelect))

const power = b => b.percent == null ? '—' : `${Math.round(b.percent)} %${b.charging ? ' ⚡\uFE0E' : ''}`

function show(s, online) {
  $('#online').className = online ? 'ok' : 'off'
  $('#online').textContent = online ? 'Connected' : s || online === false ? 'Offline' : 'Connecting'
  document.body.classList.toggle('offline', online === false)
  if (!s) return
  $('#call').textContent = s.callsign
  $('#temp').textContent = online && s.temperature ? Math.round(s.temperature) + ' °C' : ''
  $('#battery').textContent = online && s.battery.percent != null ? power(s.battery) : ''
  $('#battery').classList.toggle('low', s.battery.percent != null && s.battery.percent < 15 && !s.battery.charging)
  document.title = s.callsign ? `LinHT · ${s.callsign}` : 'LinHT'
  cell.call.textContent = s.callsign || s.hostname
  cell.state.textContent = online ? s.hostname : 'does not answer'
  cell.battery.textContent = power(s.battery) + (s.battery.volts ? ` · ${s.battery.volts.toFixed(2)} V` : '')
  cell.temp.textContent = (s.temperature ? Math.round(s.temperature) + ' °C · ' : '') + `load ${s.load.toFixed(2)}`
  cell.uptime.textContent = duration(s.uptime)
  cell.version.textContent = s.version + (s.slot ? ` · slot ${s.slot}` : '')
  cell.free.textContent = bytes(s.free)
}
let first = null
status.listen((s, online) => {
  show(s, online)
  if (!online || !s) return
  // after an update the page belongs to the old system
  first ??= s
  if (s.version !== first.version || s.slot !== first.slot) {
    first = s
    if (held()) toast('The radio runs another system now. Reload this page')
    else location.reload()
  }
})
show(null, undefined)

document.addEventListener('radio-held', e => { $('#held').hidden = !e.detail })
$('#held').onclick = () => open('radio')

const clock = () => { $('#clock').textContent = new Date().toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' }) }
clock()
setInterval(clock, 1000)

$('#apps').prepend(svg('grid'))
$('#layouts').prepend(svg('layers'))
$('#running').prepend(svg('layers'))
$('#stop').prepend(h('i'))
$('#apps').onclick = showHome
$('#brand').onclick = showHome
$('#layouts').onclick = e => layoutMenu(e.currentTarget)
$('#running').onclick = runningPanel
// no question first: this must work at once
$('#stop').onclick = e => act(e.currentTarget, async () => {
  toast('Switching the transmitter off')
  await api('POST', 'radio/stop-tx')
  toast('The transmitter is off', 'good')
})
