import { h, act, ask, button, choose, fail, fill, hold, menu, toast, tool } from '../ui.js'
import { api, get, query, save as download } from '../api.js'
import { control, line, shown, wrong } from '../controls.js'

const UNSET = 'As it is set'
const mhz = hz => (hz / 1e6).toFixed(6).replace(/(\.\d{4}\d*?)0+$/, '$1')
const hz = text => { const v = text.trim().replace(',', '.'); return v === '' || isNaN(v) ? 0 : Math.round(v * 1e6) }
const shift = c => { const d = (c.tx_freq - c.rx_freq) / 1e6; return (d > 0 ? '+' : '−') + String(+Math.abs(d).toFixed(6)) }

export default function create(root) {
  root.classList.add('channels-app')
  let modes = [], channels = [], group = null, find = '', editing = null
  const picked = new Set()
  const modeOf = key => modes.find(m => m.key === key)

  async function load() {
    const r = await get('channels')
    modes = r.modes
    channels = r.channels
    for (const id of picked) if (!channels.some(c => c.id === id)) picked.delete(id)
    if (group !== null && !channels.some(c => c.group === group)) group = null
    if (!editing) render()
  }

  const groups = () => [...new Set(channels.map(c => c.group))].sort((a, b) => !a - !b) // those without a group last
  const visible = () => channels.filter(c => (group === null || c.group === group) &&
    find.toLowerCase().split(/\s+/).every(w => `${c.name} ${c.group} ${modeOf(c.mode)?.label ?? c.mode} ${mhz(c.rx_freq)}`.toLowerCase().includes(w)))

  // The list

  const list = h('div', { class: 'file-list' })
  const chips = h('div', { class: 'tools places' })
  const foot = h('div', { class: 'tools foot' })
  const search = h('input', { type: 'search', placeholder: 'Find', 'aria-label': 'Find', oninput: () => { find = search.value.trim(); rows() } })
  const more = tool('more', 'Import and export', () => menu(more, [
    ['Import a file', bring],
    null,
    ['Export all', () => download('channels/export')],
    ['Export FM, AM and SSB for CHIRP', () => download('channels/export?format=chirp')],
  ]))
  const head = h('div', { class: 'tools' }, button('New channel', () => edit(null), { icon: 'plus', class: 'primary' }), h('span', { class: 'grow' }), search, more)

  function render() {
    root.classList.remove('editing')
    fill(root, head, chips, list, foot)
    rows()
  }

  function rows() {
    const all = groups()
    chips.hidden = all.length < 2
    fill(chips, [null, ...all].map(g => h('button', { type: 'button', class: 'chip' + (g === group ? ' active' : ''), 'aria-pressed': String(g === group),
      onclick: () => { group = g; rows() } }, g === null ? 'All' : g || 'No group')))
    const show = visible()
    fill(list, show.length ? show.map(row) : h('p', { class: 'empty' }, channels.length ? 'No channel is like this' : 'There are no channels yet'))
    bar()
  }

  // what is special about a channel
  function details(c) {
    const x = c.extra, m = modeOf(c.mode)
    const say = key => shown(m?.fields.find(f => f.path === key), x[key])
    const tone = (key, dir) => x[key] && x[key] !== 'off' && `${dir} ${x[key]}`
    const same = x.rx_tone === x.tx_tone
    return {
      fm: [x.bw && say('bw'), same ? tone('tx_tone', 'Tone') : tone('tx_tone', 'TX'), !same && tone('rx_tone', 'RX')],
      m17: [x.dst, x.can && 'CAN ' + x.can],
    }[c.mode]?.filter(Boolean).join(' · ') ?? [x.gssi && 'Group ' + x.gssi, x.mcc && x.mnc && `${x.mcc}/${x.mnc}`, x.timeslot && 'Slot ' + x.timeslot].filter(Boolean).join(' · ')
  }

  function row(c) {
    const at = () => visible().findIndex(o => o.id === c.id)
    const dots = tool('more', 'More for ' + c.name, () => menu(dots, [
      ['Edit', () => edit(c)],
      ['Duplicate', () => edit({ ...c, id: 0, name: c.name }, c.id)],
      at() > 0 && ['Move up', () => move(c, -1)],
      at() < visible().length - 1 && ['Move down', () => move(c, 1)],
      ['Delete', () => remove([c.id]), 'bad'],
    ].filter(Boolean)))
    const mode = modeOf(c.mode)?.label ?? c.mode, name = group === null && c.group
    const el = h('div', { class: 'file channel', data: { id: c.id } },
      h('span', { class: 'grip', title: 'Drag to move', onpointerdown: e => drag(e, el) }, tool('grip', 'Move ' + c.name, null, { tabIndex: -1 })),
      h('input', { type: 'checkbox', 'aria-label': 'Choose ' + c.name, checked: picked.has(c.id), onchange: e => { e.target.checked ? picked.add(c.id) : picked.delete(c.id); bar() } }),
      h('button', { type: 'button', class: 'entry', onclick: () => edit(c) },
        h('span', { class: 'name' }, c.name, name && h('small', { class: 'wide' }, name), h('small', { class: 'narrow' }, [mode, name].filter(Boolean).join(' · '))),
        h('span', { class: 'mode' }, mode),
        h('span', { class: 'freq num' }, mhz(c.rx_freq), modeOf(c.mode)?.rx_only || c.tx_freq === 0 ? h('small', null, 'RX only') : c.tx_freq && h('small', null, shift(c))),
        h('span', { class: 'details' }, details(c))),
      dots)
    return el
  }

  function bar() {
    const n = picked.size
    fill(foot, n ? [h('span', { class: 'grow' }, n === 1 ? '1 channel chosen' : `${n} channels chosen`), button('None', () => { picked.clear(); rows() }), button('Group', regroup), button('Delete', () => remove([...picked]))]
      : [h('span', { class: 'muted grow' }, channels.length === 1 ? '1 channel' : `${channels.length} channels`), visible().length > 1 && button('Choose all', () => { for (const c of visible()) picked.add(c.id); rows() })])
  }

  // the others stay where they are when only a part of the list is shown
  async function order(ids) {
    const part = new Set(ids), next = [...ids]
    try {
      await api('PUT', 'channels/order', { ids: channels.map(c => part.has(c.id) ? next.shift() : c.id) })
    } catch (e) { fail(e) }
    await load().catch(fail)
  }

  function move(c, by) {
    const ids = visible().map(o => o.id), i = ids.indexOf(c.id)
    ids.splice(i, 1)
    ids.splice(i + by, 0, c.id)
    order(ids)
  }

  function drag(e, el) {
    if (e.button) return
    e.preventDefault()
    const ids = () => [...list.children].map(r => Number(r.dataset.id)), before = ids().join()
    list.setPointerCapture(e.pointerId)
    el.classList.add('moving')
    const step = ev => {
      const box = list.getBoundingClientRect()
      if (ev.clientY < box.top + 24) list.scrollTop -= 10
      if (ev.clientY > box.bottom - 24) list.scrollTop += 10
      for (const r of list.children) {
        const { top, height } = r.getBoundingClientRect()
        if (r === el || ev.clientY < top || ev.clientY >= top + height) continue
        list.insertBefore(el, ev.clientY < top + height / 2 ? r : r.nextSibling)
        break
      }
    }
    const end = ev => {
      list.removeEventListener('pointermove', step)
      list.removeEventListener('pointerup', end)
      list.removeEventListener('pointercancel', end)
      el.classList.remove('moving')
      if (ev.type === 'pointercancel') rows()
      else if (ids().join() !== before) order(ids())
    }
    list.addEventListener('pointermove', step)
    list.addEventListener('pointerup', end)
    list.addEventListener('pointercancel', end)
  }

  async function remove(ids) {
    const one = ids.length === 1 && channels.find(c => c.id === ids[0])
    if (!await ask({ title: one ? `Delete ${one.name}?` : `Delete ${ids.length} channels?`, ok: 'Delete', danger: true })) return
    await act(null, async () => {
      await api('DELETE', 'channels', { ids })
      picked.clear()
      await load()
    })
  }

  async function regroup() {
    const name = await ask({ title: 'Put into a group', text: 'Empty: no group', value: '', label: 'Group', ok: 'Move' })
    if (name === null) return
    await act(null, async () => {
      await api('PUT', 'channels/group', { ids: [...picked], group: name })
      picked.clear()
      await load()
    })
  }

  // One channel

  async function edit(c, after = 0) {
    const d = c ? structuredClone(c) : { id: 0, name: '', group: group ?? '', mode: 'fm', rx_freq: 0, tx_freq: null, extra: {} }
    let how = d.tx_freq === 0 ? 'none' : d.tx_freq ? 'other' : 'same', tx = d.tx_freq || 0
    const values = { ...d.extra } // of all modes, to come back to them
    editing = { dirty: !d.id && !!c }
    const touch = () => { editing.dirty = true; hold('channels', true) }
    if (editing.dirty) touch()
    let contacts = []
    try { contacts = (await get('contacts')).contacts } catch {} // only for suggestions

    const text = (label, key, max, list) => control({ type: 'text', label, maxlen: max }, d[key], v => { d[key] = v; touch() }, { list })
    const number = (label, v, change) => control({ type: 'number', label, unit: 'MHz' }, v, change)
    const transmit = h('div', { class: 'rows' }), special = h('section', { class: 'card' })
    const form = h('div', { class: 'section-page' })
    const m = () => modeOf(d.mode)

    function frequencies() {
      const warn = h('p', { class: 'warn' })
      const check = () => {
        const f = how === 'other' ? tx : how === 'same' ? d.rx_freq : 0
        warn.textContent = f && (f < 420e6 || f > 450e6) ? 'The radio transmits only from 420 to 450 MHz.' : ''
        warn.hidden = !warn.textContent
      }
      const kinds = [['same', 'Same frequency'], ['other', 'Other'], ['none', 'Never']]
      const txIn = number('Transmit frequency', tx ? mhz(tx) : '', v => { tx = hz(v); offset(); check(); touch() })
      const shiftIn = number('Shift', '', v => { if (v !== '' && !isNaN(v)) { tx = d.rx_freq + Math.round(v * 1e6); txIn.firstChild.value = mhz(tx) } check(); touch() })
      const offset = () => { shiftIn.firstChild.value = tx && d.rx_freq ? String(+((tx - d.rx_freq) / 1e6).toFixed(6)) : '' }
      offset()
      check()
      const rx = number('Receive frequency', d.rx_freq ? mhz(d.rx_freq) : '', v => {
        const by = tx - d.rx_freq, moved = hz(v)
        if (how === 'other' && tx && d.rx_freq && moved) { tx = moved + by; txIn.firstChild.value = mhz(tx) } // a repeater keeps its shift
        d.rx_freq = moved
        offset(); check(); touch()
      })
      fill(transmit, line('rx_freq', 'Receive', '400 to 510 MHz', rx),
        !m().rx_only && line('tx_how', 'Transmit', '', h('div', { class: 'segments' }, kinds.map(([id, name]) =>
          h('button', { type: 'button', class: id === how ? 'active' : '', 'aria-pressed': String(id === how), onclick: () => { how = id; touch(); frequencies() } }, name)))),
        !m().rx_only && how === 'other' && [line('tx_freq', 'Transmit frequency', '', txIn), line('shift', 'Shift', 'Minus: transmits below', shiftIn)], warn)
    }

    function mode() {
      const suggest = { dst: contacts.map(c => [c.callsign || c.radioid?.callsign, c.name || c.radioid?.name || '']).filter(([call]) => call), gssi: contacts.filter(c => c.kind === 'group' && c.number).map(c => [c.number, c.name]) }
      fill(special, h('h2', null, m().label), h('p', { class: 'muted' }, 'What is left empty stays as it is set on the radio when the channel is chosen.'),
        m().fields.map(f => {
          const id = suggest[f.path]?.length ? 'suggest-' + f.path : undefined
          return [line(f.path, f.label, f.help, control(f, values[f.path] ?? '', v => { values[f.path] = v; touch() }, { empty: UNSET, list: id })),
            id && h('datalist', { id }, suggest[f.path].map(([v, name]) => h('option', { value: String(v) }, name)))]
        }))
      frequencies()
    }

    const names = groups().filter(Boolean)
    const pick = h('select', { 'aria-label': 'Mode', onchange: () => { d.mode = pick.value; touch(); mode() } }, modes.map(m => h('option', { value: m.key }, m.label)))
    pick.value = d.mode
    fill(form,
      h('section', { class: 'card' }, line('name', 'Name', 'Up to 20 characters', text('Name', 'name', 20)),
        line('group', 'Group', 'For example a town or a region', text('Group', 'group', 20, names.length ? 'channel-groups' : undefined)),
        h('datalist', { id: 'channel-groups' }, names.map(n => h('option', { value: n }))), line('mode', 'Mode', '', pick)),
      h('section', { class: 'card' }, transmit), special)
    mode()

    async function save(e) {
      await act(e.currentTarget, async () => {
        const channel = { group: d.group, name: d.name, mode: d.mode, rx_freq: d.rx_freq, tx_freq: how === 'same' ? null : how === 'none' ? 0 : tx || 1,
          extra: Object.fromEntries(m().fields.map(f => [f.path, values[f.path] ?? '']).filter(([, v]) => v !== '')) }
        try {
          if (d.id) await api('PUT', 'channels/' + d.id, { ...channel, rev: d.rev })
          else await api('POST', 'channels', { channel, after })
        } catch (e) {
          wrong(form, e.data ?? [])
          throw e
        }
        done()
        toast(d.name.trim() + ' is saved', 'good')
        await load()
      })
    }
    root.classList.add('editing')
    fill(root, h('div', { class: 'tools' }, tool('back', 'Back to the list', leave), h('h3', { class: 'grow' }, d.id ? c.name : 'New channel')), form,
      h('div', { class: 'save-bar' }, h('span', { class: 'grow' }), button('Cancel', leave), button('Save', save, { class: 'primary' })))
    if (!d.id) form.querySelector('input').focus()
  }

  function done() {
    editing = null
    hold('channels', false)
    render()
  }
  const discard = async () => !editing?.dirty || await ask({ title: 'Discard the changes?', text: 'The channel is not saved.', ok: 'Discard', danger: true })
  async function leave() { if (await discard()) done() }

  // Files

  async function bring() {
    const file = await choose('.csv,text/csv,text/plain')
    if (!file) return
    await act(null, async () => {
      const r = await api('POST', 'channels/import?mode=check', file)
      const name = h('input', { type: 'text', 'aria-label': 'Group', maxLength: 20, value: '' })
      const how = h('select', { 'aria-label': 'What to do' }, h('option', { value: 'add' }, 'Add them to the list'), channels.length > 0 && h('option', { value: 'replace' }, `Replace all ${channels.length} channels`))
      const body = h('div', { class: 'import' },
        r.skipped.length > 0 && h('details', null, h('summary', null, r.skipped.length === 1 ? '1 line is not possible on this radio' : `${r.skipped.length} lines are not possible on this radio`), h('ul', null, r.skipped.slice(0, 200).map(s => h('li', null, `Line ${s.line}, ${s.name || 'no name'}: ${s.why}`)))),
        r.channels > 0 && [h('label', { class: 'row' }, h('span', null, 'Group for those without one'), name), channels.length > 0 && h('label', { class: 'row' }, h('span', null, 'Channels'), how)])
      const title = r.channels === 1 ? '1 channel' : `${r.channels} channels`
      if (!await ask({ title: `${title} in ${file.name}`, body, ok: r.channels ? 'Import' : 'Close' }) || !r.channels) return
      await api('POST', 'channels/import' + query({ mode: how.value, group: name.value }), file)
      toast(`${title} imported`, 'good')
      picked.clear()
      await load()
    })
  }

  load().catch(fail)
  return {
    visible: on => { if (on && !editing) load().catch(() => {}) },
    mayClose: discard,
    close: () => hold('channels', false),
  }
}
