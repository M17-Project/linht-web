import { $, h, act, ask, button, bytes, date, every, fill, toast, tool } from '../ui.js'
import { api, get } from '../api.js'

const short = name => name.replace(/^linht-/, '').replace(/\.service$/, '')
const warnings = {
  'linht-web.service': 'This page needs it. Until it runs again, the radio cannot be reached from here.',
  'linht-usb-gadget.service': 'It makes the network over USB. If you are connected by USB, the radio cannot be reached any more.',
  'linht-menu.service': 'It is the screen of the radio. Radio programs that it has started end too.',
}

export default function create(root, { visible }) {
  root.classList.add('services-app')
  const list = h('div', { class: 'service-list' })
  const log = h('section', { class: 'log-view', hidden: true })
  root.append(list, log)
  let units = [], source = null, before = ''

  const poll = every(4000, async () => {
    if (!log.hidden) return
    units = await get('services')
    const now = JSON.stringify(units)
    if (now !== before) { before = now; render() }
  }, visible)

  async function run(el, u, action) {
    if (['stop', 'restart', 'disable'].includes(action) && warnings[u.name] &&
      !await ask({ title: `${action[0].toUpperCase() + action.slice(1)} ${short(u.name)}?`, text: warnings[u.name], ok: action[0].toUpperCase() + action.slice(1), danger: true })) return
    await act(el, async () => {
      await api('POST', `services/${encodeURIComponent(u.name)}/${action}`)
      toast(`${short(u.name)}: ${{ start: 'started', stop: 'stopped', restart: 'restarted', enable: 'starts with the radio', disable: 'does not start with the radio' }[action]}`, 'good')
    })
    before = ''
    poll.now()
  }

  function render() {
    const focus = document.activeElement?.dataset.key
    fill(list, units.length ? units.map(u => {
      const on = u.active === 'active' || u.active === 'activating', fixed = !['enabled', 'disabled'].includes(u.enabled)
      const b = (text, action) => { const el = button(text, () => run(el, u, action), { data: { key: u.name + action } }); return el }
      const auto = h('input', { type: 'checkbox', checked: u.enabled === 'enabled', disabled: fixed, data: { key: u.name + 'auto' },
        onchange: () => { const to = auto.checked; auto.checked = !to; run(auto, u, to ? 'enable' : 'disable') } })
      return h('article', { class: 'service' },
        h('div', { class: 'service-head' },
          h('span', { class: 'dot ' + (on ? 'good' : u.active === 'failed' ? 'bad' : 'idle') }),
          h('div', { class: 'grow' }, h('h3', null, short(u.name)), h('p', { class: 'muted' }, u.description)),
          h('span', { class: 'state ' + (u.active === 'failed' ? 'bad' : '') }, u.active === 'active' ? u.sub : u.active)),
        h('div', { class: 'service-foot' },
          h('span', { class: 'muted grow' }, [on && u.since && 'since ' + date(u.since), on && u.memory && bytes(u.memory), u.restarts > 0 && `${u.restarts} restarts`].filter(Boolean).join(' · ')),
          h('label', { class: 'check', title: fixed ? 'This one is started by others' : '' }, auto, 'Autostart'),
          button('Log', () => showLog(u), { data: { key: u.name + 'log' } }),
          on ? [b('Restart', 'restart'), b('Stop', 'stop')] : b('Start', 'start')))
    }) : h('p', { class: 'empty' }, 'There are no services of the radio'))
    if (focus) list.querySelector(`[data-key="${CSS.escape(focus)}"]`)?.focus()
  }

  function showLog(u) {
    list.hidden = true
    log.hidden = false
    const out = h('div', { class: 'log', tabIndex: 0 })
    const filter = h('input', { type: 'search', placeholder: 'Filter', 'aria-label': 'Filter', oninput: () => { for (const l of out.children) match(l) } })
    const state = h('span', { class: 'muted' }, 'reading')
    const count = h('select', { 'aria-label': 'Lines', onchange: start }, [100, 200, 1000, 5000].map(n => h('option', { value: String(n), selected: n === 200 }, `last ${n}`)))
    const match = l => { l.hidden = !!filter.value && !l.textContent.toLowerCase().includes(filter.value.toLowerCase()) }
    fill(log, h('div', { class: 'tools' }, tool('back', 'Back to the services', hideLog), h('h3', { class: 'grow' }, short(u.name)), state, count, filter), out)

    function start() {
      source?.close()
      out.replaceChildren()
      source = new EventSource(`/api/services/${encodeURIComponent(u.name)}/logs?lines=${count.value}`)
      let fresh = true
      source.onopen = () => { state.textContent = 'live'; if (fresh) out.replaceChildren() }
      source.addEventListener('lines', e => {
        const end = out.scrollHeight - out.scrollTop - out.clientHeight < 30
        out.append(...JSON.parse(e.data).map(l => {
          const el = h('div', { class: l.p <= 3 ? 'bad' : l.p === 4 ? 'warn' : '' }, h('time', null, date(l.t)), ' ', l.m)
          match(el)
          return el
        }))
        while (out.childElementCount > 6000) out.firstChild.remove()
        if (end) out.scrollTop = out.scrollHeight
      })
      source.addEventListener('end', () => { state.textContent = 'ended'; source.close() })
      source.onerror = () => { state.textContent = 'no connection' }
    }
    start()
  }

  function hideLog() {
    source?.close()
    source = null
    log.hidden = true
    list.hidden = false
    poll.now()
  }

  return {
    visible: on => { if (on) poll.now() },
    close() { poll.stop(); source?.close() },
  }
}
