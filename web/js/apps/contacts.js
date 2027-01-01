import { h, act, ask, button, choose, date, fail, fill, hold, later, menu, toast, tool } from '../ui.js'
import { api, get, query, save as download, upload } from '../api.js'
import { control, line, wrong } from '../controls.js'

const people = n => n === 1 ? '1 person' : n.toLocaleString('en') + ' people'
const site = (href, text) => h('a', { href, target: '_blank', rel: 'noreferrer' }, text)
const place = o => [o.city, o.state, o.country].filter((v, i, a) => v && a.indexOf(v) === i).join(', ')

export default function create(root) {
  root.classList.add('contacts-app')
  let contacts = [], radioid = { count: 0 }, found = [], more = false, q = '', editing = null, busy = false, ticket = 0

  // the search is asked again too: who is a contact is not shown under RadioID
  async function load() {
    const r = await get('contacts')
    contacts = r.contacts
    radioid = r.radioid
    await look()
    if (!editing) render()
  }

  // The list

  const list = h('div', { class: 'file-list' })
  const search = h('input', { type: 'search', placeholder: 'Callsign, name, place or number', 'aria-label': 'Find', oninput: () => { q = search.value.trim(); rows(); soon() } })
  const dots = tool('more', 'Import and export', () => menu(dots, [['Import my contacts', bring], ['Export my contacts', () => download('contacts/export')]]))
  const head = h('div', { class: 'tools' }, search, button('New contact', () => edit({}), { icon: 'plus', class: 'primary' }), dots)
  const foot = h('div', { class: 'tools foot' })

  const soon = later(250, look)
  async function look() {
    const mine = ++ticket
    try {
      const r = q.length > 1 && radioid.count ? await get('radioid' + query({ q })) : { people: [], more: false }
      if (mine !== ticket) return
      found = r.people
      more = r.more
      rows()
    } catch (e) { if (mine === ticket) fail(e) }
  }

  function render() {
    fill(root, head, list, foot)
    fill(foot, h('span', { class: 'grow muted' }, radioid.error ?? (radioid.count ? `RadioID: ${people(radioid.count)}, ${date(radioid.made).slice(0, 10)}` : 'There is no RadioID list on the radio yet')),
      button(radioid.count ? 'Update the list' : 'Get the RadioID list', lists, { class: radioid.count ? 'secondary' : 'primary' }))
    rows()
  }

  // what is known about a contact: the own values go first
  const known = c => ({ ...c, callsign: c.callsign || c.radioid?.callsign || '', name: c.name || c.radioid?.name || '',
    place: place(c.city || c.country ? { ...c.radioid, ...c.city && { city: c.city, state: '' }, ...c.country && { country: c.country } } : c.radioid ?? c), number: c.number || c.radioid?.id || 0 })

  function rows() {
    const words = q.toLowerCase().split(/\s+/)
    const own = contacts.map(c => [c, known(c)]).filter(([c, k]) => words.every(w => `${k.callsign} ${k.name} ${k.place} ${k.number || ''} ${c.note}`.toLowerCase().includes(w)))
      .sort(([a, x], [b, y]) => (a.kind === 'group') - (b.kind === 'group') || (x.callsign || x.name).localeCompare(y.callsign || y.name) || x.number - y.number)
    const others = found.filter(p => !p.own)
    fill(list,
      own.length > 0 && [h('h3', { class: 'list-head' }, 'My contacts'), own.map(([c, k]) =>
        entry(k.callsign, k.name, [c.kind === 'group' ? 'Group' : '', k.place, c.note].filter(Boolean).join(' · '), k.number, () => edit(c)))],
      others.length > 0 && [h('h3', { class: 'list-head' }, 'RadioID'), others.map(p => entry(p.callsign, p.name, place(p), p.id, () => edit({ number: p.id, radioid: p }))),
        more && h('p', { class: 'muted hint' }, 'There are more. Type more to find them.')],
      !own.length && !others.length && h('p', { class: 'empty' }, q ? 'Nobody is found' : 'Your contacts are shown here. They go before the RadioID list: a name you enter replaces the one from there.'))
  }

  const entry = (call, name, about, number, onclick) => h('div', { class: 'file' }, h('button', { type: 'button', class: 'entry contact', onclick },
    h('strong', { class: 'mono' }, call || '—'), h('span', { class: 'name' }, name, h('small', null, about)), h('span', { class: 'num' }, number ? String(number) : '')))

  // One contact

  function edit(c) {
    const d = { kind: 'person', number: 0, callsign: '', name: '', city: '', country: '', note: '', ...c }
    editing = { dirty: false }
    const touch = () => { editing.dirty = true; hold('contacts', true) }
    const form = h('div', { class: 'section-page' })
    let match = d.radioid ?? null

    const lookup = later(300, async () => {
      if (d.kind !== 'person') return
      const asked = d.number ? String(d.number) : d.callsign.trim().toUpperCase()
      const r = asked.length > 2 && radioid.count ? await get('radioid' + query({ q: asked })).catch(() => null) : null
      match = r?.people.find(p => d.number ? p.id === d.number : p.callsign === asked) ?? null
      hints()
    })
    const text = (label, key, max) => control({ type: 'text', label, maxlen: max }, d[key], v => { d[key] = v; touch(); if (key === 'callsign') lookup() })
    function hints() {
      const from = d.kind === 'person' ? match : null
      for (const [key, v] of Object.entries({ number: from?.id, callsign: from?.callsign, name: from?.name, city: from?.city, country: from?.country })) {
        const input = form.querySelector(`[data-path=${key}] input`)
        if (input) input.placeholder = v ? String(v) : ''
      }
      const note = form.querySelector('.from')
      if (note) {
        note.hidden = !from
        note.textContent = from ? `In grey: ${from.callsign} at RadioID. What you enter goes before it.` : ''
      }
    }
    function fields() {
      const group = d.kind === 'group'
      fill(form, h('section', { class: 'card' },
        line('kind', 'Kind', '', h('div', { class: 'segments' }, [['person', 'Person'], ['group', 'Group']].map(([id, name]) =>
          h('button', { type: 'button', class: d.kind === id ? 'active' : '', 'aria-pressed': String(d.kind === id), onclick: () => { d.kind = id; touch(); fields() } }, name)))),
        line('number', group ? 'TETRA group' : 'DMR ID', group ? 'GSSI' : 'Also the ISSI in TETRA', control({ type: 'int', label: 'Number', maxlen: 8 }, d.number ? String(d.number) : '', v => { d.number = /^\d+$/.test(v) ? Number(v) : v === '' ? 0 : -1; touch(); lookup() })),
        line('callsign', group ? 'M17 address' : 'Callsign', group ? 'For example M17-M17 C' : 'Also the address in M17', text('Callsign', 'callsign', 9)),
        line('name', 'Name', '', text('Name', 'name', 40)),
        !group && [line('city', 'Town', '', text('Town', 'city', 40)), line('country', 'Country', '', text('Country', 'country', 40))],
        line('note', 'Note', '', text('Note', 'note', 200))), h('p', { class: 'muted from', hidden: true }))
      hints()
    }
    fields()

    async function save(e) {
      await act(e.currentTarget, async () => {
        const { kind, number, callsign, name, city, country, note, rev } = d
        const body = { kind, number, callsign, name, note, city: kind === 'group' ? '' : city, country: kind === 'group' ? '' : country }
        try {
          if (d.id) await api('PUT', 'contacts/' + d.id, { ...body, rev })
          else await api('POST', 'contacts', body)
        } catch (e) {
          wrong(form, e.data ?? [])
          throw e
        }
        toast('The contact is saved', 'good')
        await done()
      })
    }
    async function remove() {
      if (!await ask({ title: `Delete ${d.name || d.callsign || d.number}?`, text: match && 'The entry of RadioID stays.', ok: 'Delete', danger: true })) return
      await act(null, async () => { await api('DELETE', 'contacts/' + d.id); await done() })
    }
    fill(root, h('div', { class: 'tools' }, tool('back', 'Back to the list', leave), h('h3', { class: 'grow' }, d.id ? known(d).name || known(d).callsign || String(d.number) : 'New contact')), form,
      h('div', { class: 'save-bar' }, d.id && button('Delete', remove), h('span', { class: 'grow' }), button('Cancel', leave), button('Save', save, { class: 'primary' })))
    if (!d.id) form.querySelector('[data-path=name] input').focus()
  }

  // back to the list, when both halves of it are known
  async function done() {
    const mine = editing = { dirty: false }
    hold('contacts', false)
    try { await load() } finally { if (editing === mine) { editing = null; render() } }
  }
  const discard = async () => busy ? await ask({ title: 'Close Contacts?', text: 'The new list is not on the radio yet. The old one stays.', ok: 'Close', danger: true })
    : !editing?.dirty || await ask({ title: 'Discard the changes?', text: 'The contact is not saved.', ok: 'Discard', danger: true })
  async function leave() { if (!busy && await discard()) { editing = null; hold('contacts', false); render() } }

  // The list of RadioID

  function lists() {
    editing = { dirty: false }
    const state = h('p', { class: 'muted', role: 'status' }), bar = h('progress', { max: 1, hidden: true })
    const working = on => {
      busy = on
      hold('radioid', on)
      byFile.disabled = on
      bar.hidden = !on
      bar.removeAttribute('value')
      if (!on) state.textContent = ''
    }
    async function send(file) {
      working(true)
      state.textContent = 'Sending the file'
      try {
        radioid = await upload('radioid' + query({ made: file.lastModified }), file, part => {
          bar.value = part
          if (part === 1) { bar.removeAttribute('value'); state.textContent = 'The radio writes the list' }
        })
        working(false)
        toast(`${people(radioid.count)} are on the radio now`, 'good')
        await done()
      } catch (e) {
        working(false)
        fail(e)
      }
    }
    const byFile = button('Choose the file', async () => { const f = await choose('.csv,text/csv'); if (f) send(f) }, { class: 'primary', icon: 'upload' })
    const drop = h('div', { class: 'section-page', ondragover: e => { e.preventDefault(); drop.classList.add('drop') }, ondragleave: () => drop.classList.remove('drop'),
      ondrop: e => { e.preventDefault(); drop.classList.remove('drop'); if (!busy && e.dataTransfer.files[0]) send(e.dataTransfer.files[0]) } },
    h('p', null, 'The list comes from ', site('https://radioid.net', 'RadioID.net'), ', which gives out the DMR IDs of radio amateurs. With it the radio can show callsigns and names. It is for your own radio, do not pass it on. ', radioid.count ? `The list on the radio has ${people(radioid.count)}, it is from ${date(radioid.made).slice(0, 10)}.` : ''),
    h('section', { class: 'card' }, h('p', null, 'Download user.csv (17 MB) from ', site('https://radioid.net/database/dumps', 'the page of RadioID'), ', then choose the file or drop it here.'), h('div', { class: 'actions' }, byFile)),
    bar, state)
    fill(root, h('div', { class: 'tools' }, tool('back', 'Back to the contacts', leave), h('h3', { class: 'grow' }, 'RadioID list')), drop)
  }

  async function bring() {
    const file = await choose('.csv,text/csv')
    if (!file) return
    await act(null, async () => {
      const r = await api('POST', 'contacts/import', file)
      const skipped = r.skipped.length
      await load()
      if (!skipped) toast(r.contacts === 1 ? '1 contact imported' : `${r.contacts} contacts imported`, 'good')
      else await ask({ title: `${r.contacts} imported, ${skipped} not`, body: h('ul', null, r.skipped.slice(0, 200).map(s => h('li', null, `Line ${s.line}, ${s.name.trim() || 'no name'}: ${s.why}`))), ok: 'Close' })
    })
  }

  load().catch(fail)
  return {
    visible: on => { if (on && !editing) load().catch(() => {}) },
    mayClose: discard,
    close: () => { hold('contacts', false); hold('radioid', false) },
  }
}
