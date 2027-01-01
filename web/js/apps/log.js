import { h, act, ask, button, date, fail, fill, later, menu, toast, tool } from '../ui.js'
import { api, get, query, save as download } from '../api.js'
import { line } from '../controls.js'

// The LOG of linht-menu: what the radio heard and sent. Newest first, 100 at
// a time. A row opens with all it has.

const spans = [['', 'All time'], ['1', 'Today'], ['7', 'Last 7 days'], ['30', 'Last 30 days']]

const mhz = hz => hz ? (hz / 1e6).toFixed(4) + ' MHz' : ''
function length(s) {
  if (!s) return ''
  if (s < 60) return s + ' s'
  const m = Math.floor(s / 60), two = n => String(n).padStart(2, '0')
  return s < 3600 ? `${m}:${two(s % 60)}` : `${Math.floor(s / 3600)}:${two(m % 60)}:${two(s % 60)}`
}
const place = (v, pos, neg) => `${Math.abs(v).toFixed(5)}° ${v < 0 ? neg : pos}`

// who a row is about, in the list
const who = r => r.dir === 'tx' ? 'sent' : r.src || r.text || 'signal'
const about = r => [r.dir === 'tx' ? '' : r.dst && '→ ' + r.dst, r.kind, r.dir === 'tx' || !r.src ? '' : r.text].filter(Boolean).join(' · ')

export default function create(root) {
  root.classList.add('log-app')
  let rows = [], total = 0, more = false, modes = [], q = '', mode = '', span = '', ticket = 0

  // the filter as the server takes it
  function filter() {
    const f = {}
    if (q) f.q = q
    if (mode) f.mode = mode
    if (span) {
      const d = new Date()
      d.setHours(0, 0, 0, 0)
      d.setDate(d.getDate() - Number(span) + 1)
      f.from = Math.floor(d.getTime() / 1000)
    }
    return f
  }
  const filtered = () => !!(q || mode || span)

  async function load(add = false) {
    const mine = ++ticket
    try {
      const r = await get('log' + query({ ...filter(), offset: add ? rows.length : 0 }))
      if (mine !== ticket) return
      rows = add ? rows.concat(r.rows) : r.rows
      total = r.total
      more = r.more
      modes = r.modes
      render()
    } catch (e) { if (mine === ticket) fail(e) }
  }

  // The list

  const list = h('div', { class: 'file-list' })
  const search = h('input', { type: 'search', placeholder: 'Callsign, ISSI, text', 'aria-label': 'Find', oninput: () => { q = search.value.trim(); soon() } })
  const pick = h('select', { 'aria-label': 'Mode', onchange: () => { mode = pick.value; load() } })
  const when = h('select', { 'aria-label': 'Time', onchange: () => { span = when.value; load() } },
    spans.map(([v, t]) => h('option', { value: v }, t)))
  const dots = tool('more', 'Export and delete', () => menu(dots, [
    ['Export as CSV (all)', () => download('log/export' + query({ ...filter(), format: 'csv' }))],
    ['Export as ADIF (amateur contacts)', () => download('log/export' + query({ ...filter(), format: 'adif' }))],
    [filtered() ? 'Delete what is shown' : 'Delete the whole log', removeAll],
  ]))
  const head = h('div', { class: 'tools' }, search, pick, when, tool('refresh', 'Load again', () => load()), dots)
  const foot = h('div', { class: 'tools foot' })
  const soon = later(250, () => load())

  function render() {
    fill(pick, h('option', { value: '' }, 'All modes'), modes.map(m => h('option', { value: m, selected: m === mode }, m)))
    if (mode && !modes.includes(mode)) mode = ''
    fill(root, head, list, foot)
    fill(list,
      rows.map(r => h('div', { class: 'file' }, h('button', { type: 'button', class: 'entry log-row', onclick: () => open(r) },
        h('span', { class: 'when mono' }, date(r.ts * 1000).slice(5, 16)),
        h('span', { class: 'mode' }, r.mode),
        h('span', { class: 'name' }, h('strong', { class: r.dir === 'tx' ? 'sent' : 'mono' }, who(r)), h('small', null, about(r))),
        h('span', { class: 'num' }, length(r.dur))))),
      more && h('div', { class: 'hint' }, button('Show more', e => act(e.currentTarget, () => load(true)))),
      !rows.length && h('p', { class: 'empty' }, filtered() ? 'Nothing is found' :
        'What the radio hears and sends is logged here: calls of M17, TETRA and RADE, own transmissions, pages, APRS, FT8, radiosondes.'))
    fill(foot, h('span', { class: 'grow muted' }, total === 1 ? '1 entry' : total.toLocaleString('en') + ' entries'))
  }

  async function removeAll() {
    const all = !filtered()
    if (!await ask({ title: all ? 'Delete the whole log?' : `Delete ${total === 1 ? 'this entry' : `these ${total} entries`}?`,
      text: 'Export them first if you want to keep them.', ok: 'Delete', danger: true })) return
    await act(null, async () => {
      const r = await api('DELETE', 'log' + query(filter()))
      toast(r.deleted === 1 ? '1 entry deleted' : `${r.deleted} entries deleted`, 'good')
      await load()
    })
  }

  // One entry

  function open(r) {
    const tx = r.dir === 'tx'
    const facts = [
      ['Time', date(r.ts * 1000)],
      ['Mode', `${r.mode}, ${tx ? 'sent' : 'heard'}`],
      ['Frequency', mhz(r.freq)],
      [tx ? 'Own' : 'From', r.src],
      ['To', r.dst],
      ['Length', length(r.dur)],
      ['CAN', r.can ?? ''],
      ['Type', r.kind],
      ['Via', r.via],
      ['Cell', r.cell],
      ['Channel', r.chan],
      ['Bad frames', r.bad == null ? '' : r.bad.toFixed(1) + ' %'],
      ['Position', r.lat == null ? '' : h('a', { href: `https://www.openstreetmap.org/?mlat=${r.lat}&mlon=${r.lon}#map=12/${r.lat}/${r.lon}`, target: '_blank', rel: 'noreferrer' },
        `${place(r.lat, 'N', 'S')}, ${place(r.lon, 'E', 'W')}`)],
      ['Text', r.text],
    ].filter(([, v]) => v !== '' && v != null)
    async function remove() {
      if (!await ask({ title: 'Delete this entry?', ok: 'Delete', danger: true })) return
      await act(null, async () => { await api('DELETE', 'log/' + r.id); await back() })
    }
    async function back() { await load() }
    fill(root, h('div', { class: 'tools' }, tool('back', 'Back to the list', back), h('h3', { class: 'grow' }, `${r.mode} ${who(r)}`)),
      h('div', { class: 'section-page' }, h('section', { class: 'card' },
        facts.map(([k, v]) => line('', k, '', h('span', { class: 'log-value' }, v))))),
      h('div', { class: 'save-bar' }, button('Delete', remove), h('span', { class: 'grow' }), button('Back', back)))
  }

  load()
  // the window: shown again, the list again (linht-menu adds rows meanwhile)
  return {
    visible: on => { if (on && root.querySelector('.file-list')) load() },
  }
}
