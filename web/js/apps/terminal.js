import { $, h, ask, hold, tool, toast } from '../ui.js'
import { socket } from '../api.js'
import { svg } from '../icons.js'
import { compact } from '../windows.js'
import { Terminal } from '../../vendor/xterm.mjs'
import { FitAddon } from '../../vendor/addon-fit.mjs'

const INPUT = 0, RESIZE = 1, ACK = 2
const encoder = new TextEncoder()

function colors() {
  const css = getComputedStyle(document.documentElement), v = n => css.getPropertyValue(n).trim()
  const light = css.colorScheme === 'light'
  const base = { background: v('--term-bg'), foreground: v('--term-fg'), cursor: v('--term-cursor'), cursorAccent: v('--term-bg'), selectionBackground: v('--term-select') }
  return light ? {
    ...base, black: '#14213d', red: '#b3261e', green: '#1b6e2b', yellow: '#8a5300', blue: '#1d4e9e', magenta: '#8a2a86', cyan: '#00657a', white: '#5a6478',
    brightBlack: '#4a5468', brightRed: '#c0281b', brightGreen: '#18792b', brightYellow: '#a15c00', brightBlue: '#2560c0', brightMagenta: '#a13a9c', brightCyan: '#007a94', brightWhite: '#14213d',
  } : {
    ...base, black: '#1b1d22', red: '#ff5c57', green: '#5af78e', yellow: '#f3f99d', blue: '#6ab0ff', magenta: '#ff8ad1', cyan: '#7ff0ff', white: '#e4e4e4',
    brightBlack: '#8a8f99', brightRed: '#ff7a75', brightGreen: '#7dffab', brightYellow: '#fbffb8', brightBlue: '#8fc5ff', brightMagenta: '#ffa8de', brightCyan: '#a5f5ff', brightWhite: '#ffffff',
  }
}

export default function create(root, { visible }) {
  root.classList.add('terminal-app')
  const tabs = h('div', { class: 'term-tabs', role: 'tablist' })
  const screens = h('div', { class: 'term-screens' })
  const keys = h('div', { class: 'term-keys' })
  root.append(tabs, screens, keys)
  const sessions = []
  let current = null, count = 0, ctrl = false

  function session() {
    const s = { name: 'Shell ' + ++count, ended: false, closed: false }
    s.el = h('div', { class: 'term-screen' })
    screens.append(s.el)
    s.term = new Terminal({
      fontFamily: getComputedStyle(document.documentElement).getPropertyValue('--mono'),
      fontSize: compact() ? 13 : 14, scrollback: 5000, theme: colors(), cursorBlink: true, macOptionIsMeta: true,
    })
    s.fit = new FitAddon()
    s.term.loadAddon(s.fit)
    s.term.open(s.el)
    const send = (type, data) => { if (s.ws?.readyState === WebSocket.OPEN) s.ws.send(new Uint8Array([type, ...data])) }
    s.send = text => {
      const data = encoder.encode(text), msg = new Uint8Array(data.length + 1)
      msg[0] = INPUT
      msg.set(data, 1)
      if (s.ws?.readyState === WebSocket.OPEN) s.ws.send(msg)
    }
    s.size = () => {
      if (!s.el.clientWidth || !s.el.clientHeight) return
      s.fit.fit()
      const { cols, rows } = s.term
      send(RESIZE, [cols >> 8, cols & 255, rows >> 8, rows & 255])
    }
    s.term.onData(text => {
      if (s.ended) {
        if (text === '\r') connect()
        return
      }
      if (ctrl && text.length === 1) {
        const c = text.toUpperCase().charCodeAt(0)
        if (c >= 63 && c <= 95) text = String.fromCharCode(c === 63 ? 127 : c & 31)
        setCtrl(false)
      }
      s.send(text)
    })
    s.term.onTitleChange(t => { s.name = t || s.name; render() })
    // Ctrl+Shift+C and V as in other terminals
    s.term.attachCustomKeyEventHandler(e => {
      if (!e.ctrlKey || !e.shiftKey || e.type !== 'keydown') return true
      if (e.code === 'KeyC' && s.term.hasSelection()) {
        copy(s.term.getSelection())
        e.preventDefault()
        return false
      }
      return e.code !== 'KeyV' // the browser pastes
    })
    function connect() {
      s.ended = false
      let seen = 0, exit = false
      const ws = s.ws = socket('terminal')
      ws.binaryType = 'arraybuffer'
      ws.onopen = () => { s.term.reset(); s.size() }
      ws.onmessage = e => {
        if (typeof e.data === 'string') { // "exit"
          exit = true
          ws.close()
          return
        }
        const data = new Uint8Array(e.data)
        s.term.write(data, () => {
          seen += data.length
          if (seen > 65536) {
            send(ACK, [seen >>> 24, seen >> 16 & 255, seen >> 8 & 255, seen & 255])
            seen = 0
          }
        })
      }
      ws.onclose = () => {
        if (s.closed) return
        s.ended = true
        s.term.write(`\r\n\x1b[2m${exit ? 'The shell has ended.' : 'The connection is lost.'} Press Enter for a new one.\x1b[0m\r\n`)
        guard()
      }
      guard()
    }
    connect()
    sessions.push(s)
    choose(s)
  }

  const guard = () => hold('terminal', sessions.some(s => !s.ended))

  function choose(s) {
    current = s
    for (const x of sessions) x.el.hidden = x !== s
    render()
    requestAnimationFrame(() => { s.size(); if (!compact()) s.term.focus() })
  }

  function end(s) {
    s.closed = true
    s.ws.close()
    s.term.dispose()
    s.el.remove()
    sessions.splice(sessions.indexOf(s), 1)
    guard()
    if (!sessions.length) session()
    else if (current === s) choose(sessions.at(-1))
    else render()
  }

  function render() {
    tabs.replaceChildren(...sessions.map(s => h('div', { class: 'term-tab' + (s === current ? ' active' : '') },
      h('button', { role: 'tab', 'aria-selected': String(s === current), onclick: () => choose(s) }, s.name),
      h('button', { class: 'tool', 'aria-label': 'Close ' + s.name, onclick: () => end(s) }, svg('close')))),
      sessions.length < 8 && tool('plus', 'New terminal', session) || '')
  }

  async function copy(text) {
    try { await navigator.clipboard.writeText(text) } catch { // only on https or localhost
      const area = h('textarea', { class: 'offscreen' })
      area.value = text
      document.body.append(area)
      area.select()
      document.execCommand('copy')
      area.remove()
      current.term.focus()
    }
    toast('Copied')
  }

  async function paste() {
    let text
    try { text = await navigator.clipboard.readText() } catch {
      text = await ask({ title: 'Paste', text: 'The browser does not let this page read the clipboard. Paste the text here.', value: '', ok: 'Send' })
    }
    if (text) current.term.paste(text)
  }

  function setCtrl(on) {
    ctrl = on
    $('.ctrl', keys).classList.toggle('active', on)
  }

  // keys that a phone does not have
  const key = (label, action, name = label, cls = '') => h('button', {
    type: 'button', class: cls, 'aria-label': name,
    onpointerdown: e => e.preventDefault(), // keeps the keyboard open
    onclick: () => typeof action === 'string' ? current.send(action) : action(),
  }, label)
  const arrow = c => () => current.send((current.term.modes.applicationCursorKeysMode ? '\x1bO' : '\x1b[') + c)
  keys.append(
    key('Esc', '\x1b'), key('Tab', '\t'), key('Ctrl', () => setCtrl(!ctrl), 'Control for the next key', 'ctrl'),
    key('↑', arrow('A'), 'Up'), key('↓', arrow('B'), 'Down'), key('←', arrow('D'), 'Left'), key('→', arrow('C'), 'Right'),
    key('/', '/', 'Slash'), key('-', '-', 'Minus'), key('|', '|', 'Pipe'), key('~', '~', 'Tilde'),
    key('PgUp', () => current.term.scrollPages(-1), 'Scroll up'), key('PgDn', () => current.term.scrollPages(1), 'Scroll down'),
    key('Copy', () => current.term.hasSelection() && copy(current.term.getSelection())), key('Paste', paste))

  const theme = () => {
    for (const s of sessions) {
      s.term.options.theme = colors()
      s.term.options.fontFamily = getComputedStyle(document.documentElement).getPropertyValue('--mono')
      if (s === current) s.size()
    }
  }
  document.addEventListener('theme', theme)
  let wait
  const sizes = new ResizeObserver(() => { clearTimeout(wait); wait = setTimeout(() => current?.size(), 60) })
  sizes.observe(screens)
  session()

  return {
    focus: () => { if (current && !compact()) current.term.focus() },
    visible: on => { if (on) current?.size() },
    async mayClose() {
      const n = sessions.filter(s => !s.ended).length
      return n === 0 || await ask({ title: 'Close the terminal?', text: n > 1 ? `${n} shells and what runs in them will end.` : 'The shell and what runs in it will end.', ok: 'Close', danger: true })
    },
    close() {
      document.removeEventListener('theme', theme)
      sizes.disconnect()
      for (const s of sessions) { s.closed = true; s.ws.close(); s.term.dispose() }
      hold('terminal', false)
    },
  }
}
