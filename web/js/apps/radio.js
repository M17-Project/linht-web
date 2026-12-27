import { h, ask, button, every, fill, hold, toast } from '../ui.js'
import { get, socket } from '../api.js'

const modes = [['sleep', 'Sleep'], ['standby', 'Standby'], ['rx', 'Receive'], ['tx', 'TX, no driver'], ['tx_full', 'Transmit'], ['full_duplex', 'Full duplex']]
const lna = [48, 42, 36, 24, 12, 0], dac = [0, -3, -6, -9]
const hex = n => '0x' + n.toString(16).toUpperCase().padStart(2, '0')
const bin = n => n.toString(2).padStart(8, '0').replace(/(....)/, '$1 ')
const mhz = hz => (hz / 1e6).toFixed(6)
const short = name => name.replace(/^linht-/, '').replace(/\.service$/, '')

export default function create(root, { visible }) {
  root.classList.add('radio-app')
  let st = null, ws = null, held = false, serial = 0
  const waiting = new Map()
  const edited = new Set() // inputs that the user is changing

  // one command at a time; asks before the radio may transmit
  async function send(cmd) {
    if (!held) return
    const id = ++serial
    const answer = await new Promise(resolve => {
      waiting.set(id, resolve)
      ws.send(JSON.stringify({ ...cmd, id }))
    })
    if (answer.confirm) {
      const yes = await ask({ title: 'Switch the transmitter on?', danger: true, ok: 'Transmit',
        text: ['This can make the radio transmit. Is an antenna or a dummy load connected, and may you use this frequency?', `TX frequency: ${mhz(st.chip.freq_tx)} MHz`] })
      if (yes) return send({ ...cmd, confirm: true })
    } else if (answer.error) toast(answer.error, 'bad')
    show()
  }

  // header
  const summary = h('div', { class: 'grow' }), take = button('Take over radio', toggle, { class: 'primary' })
  const problem = h('p', { class: 'note bad', hidden: true })

  // controls
  const mode = h('div', { class: 'segments', role: 'group', 'aria-label': 'Mode' }, modes.map(([id, name]) =>
    h('button', { type: 'button', data: { mode: id }, onclick: () => send({ cmd: 'mode', name: id }) }, name)))
  const part = (name, label) => h('input', { type: 'checkbox', class: 'switch', 'aria-label': label, onchange: e => send({ cmd: 'enable', name, on: e.target.checked }) })
  const parts = { rx: part('rx', 'Receiver'), tx: part('tx', 'Transmitter'), pa: part('pa', 'Driver') }
  const antenna = h('div', { class: 'segments' }, [['rx', 'Receiver'], ['tx', 'Transmitter']].map(([id, name]) =>
    h('button', { type: 'button', data: { side: id }, onclick: () => send({ cmd: 'switch', on: id === 'tx' }) }, name)))

  function entry(label, unit, read, commit) {
    const el = h('input', { type: 'text', inputmode: 'decimal', class: 'num', 'aria-label': label, autocomplete: 'off', oninput: () => edited.add(el), onblur: () => { edited.delete(el); el.value = read() },
      onkeydown: async e => {
        if (e.key === 'Escape') { edited.delete(el); el.value = read() }
        if (e.key !== 'Enter') return
        const v = parseFloat(el.value.replace(',', '.'))
        edited.delete(el)
        if (isNaN(v)) return show()
        await commit(v)
      } })
    el.refresh = () => { if (!edited.has(el)) el.value = read() }
    const set = button('Set', () => el.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' })), { onpointerdown: e => e.preventDefault() })
    return { el, row: h('div', { class: 'row' }, h('span', null, label), h('span', { class: 'with-unit' }, el, h('span', { class: 'unit' }, unit), set)) }
  }
  const chip = () => st?.chip
  const freq = { rx: entry('Receive', 'MHz', () => chip() ? mhz(chip().freq_rx) : '', v => send({ cmd: 'freq', name: 'rx', value: Math.round(v * 1e6) })),
    tx: entry('Transmit', 'MHz', () => chip() ? mhz(chip().freq_tx) : '', v => send({ cmd: 'freq', name: 'tx', value: Math.round(v * 1e6) })) }

  const choice = (name, list) => h('select', { 'aria-label': name, onchange: e => send({ cmd: 'gain', name, value: +e.target.value }) }, list.map(v => h('option', { value: String(v) }, v + ' dB')))
  const steps = (from, to, by) => Array.from({ length: Math.round((to - from) / by) + 1 }, (_, i) => to - i * by)
  const gains = { lna: choice('lna', lna), pga: choice('pga', steps(0, 30, 2)), dac: choice('dac', dac), mixer: choice('mixer', steps(-37.5, -7.5, 2)) }

  const attenuator = (n, label) => {
    const out = h('output', null, '—'), el = h('input', { type: 'range', min: '0', max: '31.5', step: '0.5', value: '0', 'aria-label': label,
      oninput: () => { edited.add(el); out.textContent = (+el.value).toFixed(1) + ' dB' },
      onchange: async () => { await send({ cmd: 'attenuate', name: n, value: +el.value }); edited.delete(el) } })
    el.refresh = v => { if (!edited.has(el)) { out.textContent = v == null ? 'not known' : v.toFixed(1) + ' dB'; if (v != null) el.value = v } }
    return { el, row: h('div', { class: 'row' }, h('span', null, label), h('span', { class: 'slider' }, el, out)) }
  }
  const att = [attenuator('1', 'Attenuator 1'), attenuator('2', 'Attenuator 2'), attenuator('both', 'Both')]
  const locks = h('strong')
  const registers = h('table', { class: 'registers' })
  const reset = button('Reset the chip', async () => {
    if (await ask({ title: 'Reset the chip?', text: 'All registers go back to their start values.', ok: 'Reset', danger: true })) send({ cmd: 'reset' })
  })
  const safe = button('Transmitter off', () => send({ cmd: 'safe' }))
  const row = (name, el) => h('div', { class: 'row' }, h('span', null, name), el)

  root.append(
    h('div', { class: 'card radio-head' }, summary, take), problem,
    h('div', { class: 'radio-grid' },
      h('section', { class: 'card' }, h('h2', null, 'Mode'), mode, row('Receiver', parts.rx), row('Transmitter', parts.tx), row('Driver', parts.pa), row('Antenna to', antenna), row('Locked', locks), h('div', { class: 'actions' }, reset, safe)),
      h('section', { class: 'card' }, h('h2', null, 'Frequency'), freq.rx.row, freq.tx.row, h('p', { class: 'muted' }, '400 to 510 MHz')),
      h('section', { class: 'card' }, h('h2', null, 'Gain'), row('LNA', gains.lna), row('PGA', gains.pga), row('TX DAC', gains.dac), row('TX mixer', gains.mixer)),
      h('section', { class: 'card' }, h('h2', null, 'Attenuators'), att.map(a => a.row))),
    h('section', { class: 'card' }, h('h2', null, 'Registers of the SX1255'), h('div', { class: 'table-wrap' }, registers)))

  let before = ''
  function show() {
    if (!st) return
    const c = st.chip
    problem.hidden = !st.error
    problem.textContent = st.error ? `The radio chip cannot be read: ${st.error}` : ''
    const users = st.users.map(short).join(', ')
    fill(summary, h('strong', null, !c ? 'No answer' : c.pa ? 'Transmitting' : c.tx ? 'Transmitter on' : c.rx ? 'Receiving' : 'Idle'),
      h('p', { class: 'muted' }, held ? 'You have the radio. Its programs start again when you release it or close this window.'
        : st.held ? 'Another page has taken over the radio.' : users ? `In use by ${users}. You can look, but not change anything.` : 'No program uses the radio now.'))
    take.firstChild.textContent = held ? 'Release radio' : 'Take over radio'
    take.className = held ? 'secondary' : 'primary'
    root.classList.toggle('held', held)
    root.classList.toggle('on-air', !!(c?.tx || c?.pa))
    for (const el of root.querySelectorAll('.radio-grid :is(button, input, select), .registers button')) el.disabled = !held
    if (!c) return
    for (const b of mode.children) b.classList.toggle('active', b.dataset.mode === c.mode)
    for (const b of antenna.children) b.classList.toggle('active', b.dataset.side === st.switch)
    parts.rx.checked = c.rx
    parts.tx.checked = c.tx
    parts.pa.checked = c.pa
    freq.rx.el.refresh()
    freq.tx.el.refresh()
    for (const [name, el] of Object.entries(gains)) if (document.activeElement !== el) el.value = String(c[name])
    att[0].el.refresh(st.attenuators[0])
    att[1].el.refresh(st.attenuators[1])
    att[2].el.refresh(st.attenuators[0] === st.attenuators[1] ? st.attenuators[0] : null)
    locks.textContent = [c.clock && 'clock', c.lock_rx && 'RX PLL', c.lock_tx && 'TX PLL'].filter(Boolean).join(', ') || 'nothing'
    const now = held + JSON.stringify(c.registers)
    if (now === before) return
    before = now
    fill(registers, h('thead', null, h('tr', null, ['Address', 'Name', 'Value', 'Bits', ''].map(t => h('th', null, t)))),
      h('tbody', null, c.registers.map(r => h('tr', null, h('td', { class: 'mono' }, hex(r.address)), h('td', null, r.name, h('small', null, r.text)),
        h('td', { class: 'mono' }, hex(r.value)), h('td', { class: 'mono' }, bin(r.value)), h('td', null, held && !r.readonly && button('Change', () => write(r)))))))
  }

  async function write(r) {
    let v = r.value
    const input = h('input', { type: 'text', class: 'num mono', value: hex(v), 'aria-label': 'Value', oninput: () => { const n = Number(input.value); if (input.value.trim() && Number.isInteger(n) && n >= 0 && n < 256) { v = n; paint() } } })
    const bits = h('div', { class: 'bits' }, [7, 6, 5, 4, 3, 2, 1, 0].map(b => h('button', { type: 'button', 'aria-label': 'Bit ' + b, data: { bit: b }, onclick: () => { v ^= 1 << b; input.value = hex(v); paint() } }, String(b))))
    const paint = () => { for (const b of bits.children) { const on = !!(v >> b.dataset.bit & 1); b.classList.toggle('active', on); b.setAttribute('aria-pressed', on) } }
    paint()
    const ok = await ask({ title: `${r.name} ${hex(r.address)}`, text: r.text, body: h('div', { class: 'register-edit' }, bits, input), ok: 'Write', check: () => { const n = Number(input.value); return !input.value.trim() || !Number.isInteger(n) || n < 0 || n > 255 ? 'The value must be from 0x00 to 0xFF' : '' } })
    if (ok) send({ cmd: 'write', address: r.address, value: v })
  }

  function setHeld(on) {
    held = on
    hold('radio', on)
    document.dispatchEvent(new CustomEvent('radio-held', { detail: on }))
  }

  async function toggle() {
    if (held) {
      take.disabled = true
      ws.close()
      return
    }
    if (st?.users.length && !await ask({ title: 'Take over the radio?', text: ['The menu of the radio and the radio programs stop. The screen of the radio stays dark.', 'They start again when you release the radio, close this page or lose the connection.'], ok: 'Take over' })) return
    take.disabled = true
    take.firstChild.textContent = 'Taking over'
    ws = socket('radio/session')
    let refused = false
    ws.onmessage = e => {
      const m = JSON.parse(e.data)
      if (m.type === 'refused') { refused = true; toast(m.error, 'bad'); return }
      if (m.state) st = m.state
      if (m.type === 'held') { setHeld(true); take.disabled = false }
      if (m.type === 'reply') { waiting.get(m.id)?.(m); waiting.delete(m.id) }
      show()
    }
    ws.onclose = () => {
      const had = held
      setHeld(false)
      for (const f of waiting.values()) f({ error: 'The connection to the radio is lost' })
      waiting.clear()
      take.disabled = false
      if (had) toast('The radio is released. Its programs start again')
      else if (!refused) toast('The radio was not taken over', 'bad')
      show()
      poll.now()
    }
  }

  const poll = every(2000, async () => {
    if (held || take.disabled) return
    st = await get('radio')
    if (!held) show()
  }, visible)

  return {
    visible: on => { if (on) poll.now() },
    mayClose: async () => !held || await ask({ title: 'Release the radio?', text: 'Closing this window switches the transmitter off and starts the programs of the radio again.', ok: 'Release' }),
    close() { poll.stop(); if (held) ws.close() },
  }
}
