import { h, act, ask, button, fail, fill, hold, toast, tool } from '../ui.js'
import { api, get } from '../api.js'
import { control, equal, shown } from '../controls.js'
import { status } from '../status.js'

const ADVANCED = 'Advanced'
const sliders = /\.(brightness|mic_gain|squelch)$/

// The middle of a Maidenhead square, or null.
function locate(text) {
  const m = /^([A-R])([A-R])(\d)(\d)(?:([A-X])([A-X])(?:(\d)(\d))?)?$/.exec(text.toUpperCase())
  if (!m) return null
  const n = i => /\d/.test(m[i]) ? +m[i] : m[i].charCodeAt(0) - 65
  let lon = n(1) * 20 + n(3) * 2 - 180, lat = n(2) * 10 + n(4) - 90, w = 2, t = 1
  if (m[5]) { w /= 24; t /= 24; lon += n(5) * w; lat += n(6) * t }
  if (m[7]) { w /= 10; t /= 10; lon += n(7) * w; lat += n(8) * t }
  return [(lat + t / 2).toFixed(4), (lon + w / 2).toFixed(4)]
}

export default function create(root, { visible }) {
  root.classList.add('settings-app')
  const nav = h('nav', { class: 'sections', 'aria-label': 'Sections' })
  const page = h('div', { class: 'section-page' })
  const bar = h('div', { class: 'save-bar', hidden: true })
  root.append(nav, h('div', { class: 'section-main' }, page, bar))

  let data = null, fields = new Map(), entries = new Map(), section = null, find = '', saved = false
  const drafts = new Map() // path: new value
  const notes = new Map() // path: what is wrong, or what the radio has done

  async function load() {
    const next = await get('settings')
    if (JSON.stringify(next) === JSON.stringify(data)) return
    data = next
    fields = new Map(data.fields.map(f => [f.path, f]))
    const old = entries
    entries = new Map(data.entries.map(e => [e.path, e]))
    for (const [path, value] of [...drafts]) {
      const e = entries.get(path)
      if (!e || equal(e.value, value)) { drafts.delete(path); notes.delete(path) } else if (old.has(path) && old.get(path).value !== e.value)
        notes.set(path, `The radio has changed this to ${shown(fields.get(path), e.value) || 'empty'} meanwhile. Save again to overwrite it.`)
    }
    const names = data.sections.filter(s => data.fields.some(f => f.section === s && entries.has(f.path)))
    if (data.entries.some(e => !e.known)) names.push(ADVANCED)
    if (!names.includes(section)) section = names[0]
    fill(nav, names.map(name => h('button', { type: 'button', data: { name }, onclick: () => { section = name; mark(); render(); page.scrollTop = 0 } }, name)))
    mark()
    render()
  }

  const value = path => drafts.has(path) ? drafts.get(path) : entries.get(path)?.value ?? ''

  function change(path, v) {
    const e = entries.get(path)
    if (!e) return
    if (equal(e.value, v)) drafts.delete(path)
    else drafts.set(path, v)
    notes.delete(path)
    saved = false
    mark()
  }

  function mark() {
    for (const b of nav.children) {
      b.classList.toggle('active', b.dataset.name === section)
      b.classList.toggle('changed', [...drafts.keys()].some(p => (fields.get(p)?.section ?? ADVANCED) === b.dataset.name))
    }
    for (const r of page.querySelectorAll('.setting')) paint(r)
    hold('settings', drafts.size > 0)
    const n = drafts.size
    bar.hidden = !n && !saved
    fill(bar, n ? [h('span', { class: 'grow' }, n === 1 ? '1 change' : `${n} changes`),
      button('Discard', () => { drafts.clear(); notes.clear(); mark(); render() }), button('Save', save, { class: 'primary' })]
      : [h('span', { class: 'grow' }, 'Saved. The radio reads most settings when its menu starts.'),
        button('Later', () => { saved = false; mark() }), button('Restart the menu', apply, { class: 'primary' })])
  }

  function paint(r) {
    const path = r.dataset.path, note = notes.get(path)
    r.classList.toggle('changed', drafts.has(path))
    r.classList.toggle('wrong', !!note)
    r.querySelector('.note-line').textContent = note ?? ''
    r.querySelector('.undo').hidden = !drafts.has(path)
  }

  function edit(path, v) {
    change(path, v)
    const at = path === 'settings.qth.locator' && locate(v)
    if (at) ['lat', 'lon'].forEach((k, i) => {
      change('settings.qth.' + k, at[i])
      const other = page.querySelector(`[data-path="settings.qth.${k}"] input`)
      if (other) other.value = at[i]
    })
  }

  function row(e) {
    const f = fields.get(e.path)
    const undo = tool('back', 'Undo', () => { drafts.delete(e.path); notes.delete(e.path); mark(); render() }, { class: 'tool undo' })
    const r = h('div', { class: 'setting' + (f?.type === 'table' ? ' wide' : ''), data: { path: e.path } },
      h('div', { class: 'setting-name' }, h('span', { class: f ? '' : 'mono' }, f?.label ?? e.path), h('small', null, f ? f.help ?? '' : (e.comment ?? '').replace(/^#\s*/, '')),
        e.missing && h('small', { class: 'muted' }, 'Not in the file yet: the radio uses this. Saved when changed.'), h('small', { class: 'note-line', role: 'alert' })),
      undo, control(f ?? { type: e.type, label: e.path }, value(e.path), v => edit(e.path, v), { slider: sliders.test(e.path) }))
    paint(r)
    return r
  }

  function render() {
    if (section === ADVANCED) {
      const list = h('div', { class: 'card' })
      const show = () => fill(list, data.entries.filter(e => !e.known && e.path.toLowerCase().includes(find.toLowerCase())).map(row))
      show()
      fill(page, h('p', { class: 'muted' }, `Other entries of ${data.file}, as they are written there.`),
        h('input', { type: 'search', placeholder: 'Find', 'aria-label': 'Find', value: find, oninput: e => { find = e.target.value; show() } }), list)
      return
    }
    const groups = new Map()
    for (const f of data.fields) {
      if (f.section !== section || !entries.has(f.path)) continue
      const g = f.group ?? ''
      groups.set(g, [...groups.get(g) ?? [], row(entries.get(f.path))])
    }
    fill(page, section === 'Calibration' && h('p', { class: 'muted' }, 'What Setup > Calibration of the radio measured. Measure again there. Only the frequency correction can be set here.'),
      [...groups].map(([g, rows]) => h('section', { class: 'card' }, g && h('h2', null, g), rows)),
      section === 'Calibration' && txCal())
  }

  // the predistortion and LO leakage per level: tx_cal.yaml (CAL 4)
  function txCal() {
    const card = h('section', { class: 'card' }, h('h2', null, 'Predistortion'), h('p', { class: 'muted' }, 'Loading'))
    const n = x => x == null ? '—' : String(x)
    get('settings/txcal').then(t => {
      if (!t.entries.length) { fill(card, card.firstChild, h('p', { class: 'muted' }, 'Not measured')); return }
      fill(card, card.firstChild,
        h('p', { class: 'muted' }, t.own ? `Measured on this radio (CAL 4), ${t.file}` : `Not measured on this radio: the default of the system, ${t.file}`),
        h('table', { class: 'cal-table' },
          h('thead', null, h('tr', null, ['Mixer dB', 'Level', 'DC I', 'DC Q', 'DPD Re (c2 c4 c6)', 'DPD Im', 'ACPR dBc'].map(c => h('th', null, c)))),
          h('tbody', null, t.entries.map(e => h('tr', null, [e.mix_gain, e.amplitude, n(e.i_dc), n(e.q_dc),
            e.dpd_re ? e.dpd_re.join(' ') : '—', e.dpd_im ? e.dpd_im.join(' ') : '—', n(e.acpr)].map(c => h('td', null, String(c))))))))
    }).catch(e => fill(card, card.firstChild, h('p', { class: 'bad' }, e.message)))
    return card
  }

  async function save(ev) {
    await act(ev.currentTarget, async () => {
      const changes = [...drafts].map(([path, v]) => ({ path, old: entries.get(path).value, value: v }))
      notes.clear()
      try {
        await api('PATCH', 'settings', { changes })
      } catch (e) {
        if (e.status === 409) await load() // tells where
        for (const p of e.data ?? []) if (p.error) notes.set(p.path, p.error)
        const first = [...notes.keys()][0]
        if (first && !page.querySelector(`[data-path="${CSS.escape(first)}"]`)) { section = fields.get(first)?.section ?? ADVANCED; render() }
        mark()
        page.querySelector('.setting.wrong')?.scrollIntoView({ block: 'center' })
        throw e
      }
      drafts.clear()
      saved = true
      await load()
      mark()
      status.refresh()
    })
  }

  async function apply(ev) {
    const b = ev.currentTarget
    if (!await ask({ title: 'Restart the menu of the radio?', text: 'A radio program that runs now ends.', ok: 'Restart' })) return
    await act(b, async () => {
      await api('POST', 'settings/apply')
      toast('The menu starts again', 'good')
      saved = false
      mark()
    })
  }

  const again = () => load().catch(fail)
  again()
  return {
    visible: on => { if (on) again() },
    mayClose: async () => !drafts.size || await ask({ title: 'Discard the changes?', text: `${drafts.size === 1 ? 'One setting is' : drafts.size + ' settings are'} not saved.`, ok: 'Discard', danger: true }),
    close: () => hold('settings', false),
  }
}
