// Small helpers of all apps. Text from the radio only ever becomes a text
// node or a property, never HTML.
import { svg } from './icons.js'

export const $ = (s, root = document) => root.querySelector(s)
export const clamp = (v, lo, hi) => Math.min(Math.max(v, lo), hi)
export const sleep = ms => new Promise(r => setTimeout(r, ms))

// h('button', { class: 'primary', onclick: f }, 'Save') makes an element
export function h(tag, props, ...children) {
  const el = document.createElement(tag)
  for (const [k, v] of Object.entries(props ?? {})) {
    if (v == null || v === false) continue
    if (k === 'class') el.className = v
    else if (k === 'data') Object.assign(el.dataset, v)
    else if (k.startsWith('on') || k in el && k !== 'list' && typeof v !== 'string') el[k] = v
    else el.setAttribute(k, v === true ? '' : v)
  }
  add(el, children)
  return el
}

function add(el, children) {
  for (const c of children) {
    if (Array.isArray(c)) add(el, c)
    else if (c != null && c !== false) el.append(c)
  }
}

export const fill = (el, ...children) => { el.replaceChildren(); add(el, children); return el }

export const button = (text, onclick, { icon, ...props } = {}) =>
  h('button', { type: 'button', class: 'secondary', onclick, ...props }, icon && svg(icon), h('span', null, text))

export const tool = (id, title, onclick, props = {}) =>
  h('button', { type: 'button', class: 'tool', title, 'aria-label': title, onclick, ...props }, svg(id))

const two = n => String(n).padStart(2, '0')

// one format for all dates: 2026-12-27 18:04:05
export function date(ms) {
  if (!ms) return '—'
  const d = new Date(ms)
  return `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())} ${two(d.getHours())}:${two(d.getMinutes())}:${two(d.getSeconds())}`
}

export function bytes(n) {
  if (n < 1000) return n + ' B'
  const units = ['kB', 'MB', 'GB', 'TB']
  let i = -1
  do { n /= 1000; i++ } while (n >= 999.5 && i < units.length - 1)
  return n.toFixed(n < 10 ? 1 : 0) + ' ' + units[i]
}

export function duration(s) {
  const d = Math.floor(s / 86400), hours = Math.floor(s / 3600) % 24, m = Math.floor(s / 60) % 60
  return d ? `${d} d ${hours} h` : hours ? `${hours} h ${m} min` : `${m} min`
}

export function toast(text, kind = '') {
  const el = h('div', { class: 'toast ' + kind }, text)
  const box = $('#toasts')
  box.append(el)
  while (box.childElementCount > 4) box.firstChild.remove()
  setTimeout(() => el.remove(), kind === 'bad' ? 8000 : 3500)
}

export const fail = e => toast(e.message, 'bad')

// Runs an action of a button: the button is off meanwhile, errors are shown.
export async function act(el, f) {
  if (el?.disabled) return
  const had = document.activeElement === el
  if (el) el.disabled = true
  try { return await f() } catch (e) { fail(e) } finally {
    if (el) {
      el.disabled = false
      if (had && document.activeElement === document.body) el.focus()
    }
  }
}

// Lets the user choose a file, or null.
export const choose = accept => new Promise(resolve => {
  const el = h('input', { type: 'file', accept, onchange: () => resolve(el.files[0] ?? null), oncancel: () => resolve(null) })
  el.click()
})

// Calls f only when nothing more came for ms.
export function later(ms, f) {
  let timer
  return (...args) => { clearTimeout(timer); timer = setTimeout(f, ms, ...args) }
}

// Asks the user. Resolves to true or the text of the input, or to null.
export function ask({ title, text, ok = 'OK', danger = false, value, label, body, check }) {
  return new Promise(resolve => {
    const input = value !== undefined && h('input', { type: 'text', value, 'aria-label': label ?? title, autocomplete: 'off', autocapitalize: 'off', spellcheck: false })
    const problem = h('p', { class: 'bad', hidden: true })
    const dialog = h('dialog', { 'aria-label': title },
      h('form', {
        onsubmit: e => {
          e.preventDefault()
          const why = check?.(input ? input.value : undefined)
          if (why) { problem.textContent = why; problem.hidden = false; return }
          done(input ? input.value : true)
        },
      },
      h('h2', null, title),
      [text].flat().map(t => t && h('p', null, t)),
      body, input, problem,
      h('div', { class: 'actions' },
        h('button', { type: 'button', class: 'secondary', onclick: () => done(null) }, 'Cancel'),
        h('button', { type: 'submit', class: danger ? 'danger' : 'primary' }, ok))))
    function done(v) {
      dialog.close()
      dialog.remove()
      resolve(v)
    }
    dialog.addEventListener('cancel', e => { e.preventDefault(); done(null) })
    document.body.append(dialog)
    dialog.showModal()
    if (input) {
      input.focus()
      const dot = value.lastIndexOf('.')
      input.setSelectionRange(0, dot > 0 ? dot : value.length)
    } else if (danger) $('.actions button', dialog).focus()
  })
}

// Opens a menu at an element. Items are [text, action, class] or null.
export function menu(anchor, items) {
  document.querySelector('.menu')?.remove()
  const el = h('div', { class: 'menu', role: 'menu' }, items.map(i =>
    i ? h('button', { type: 'button', role: 'menuitem', class: i[2] ?? '', onclick: () => { close(); i[1]() } }, i[0]) : h('hr')))
  document.body.append(el)
  const r = anchor.getBoundingClientRect(), m = el.getBoundingClientRect()
  el.style.left = clamp(r.right - m.width, 6, innerWidth - m.width - 6) + 'px'
  el.style.top = (r.bottom + m.height + 6 > innerHeight ? Math.max(6, r.top - m.height - 4) : r.bottom + 4) + 'px'
  const away = e => { if (!el.contains(e.target)) { close(); if (anchor.contains(e.target)) { e.preventDefault(); e.stopPropagation() } } }
  const keys = e => {
    const list = [...el.querySelectorAll('button')], at = list.indexOf(document.activeElement)
    if (e.key === 'Escape') { close(); anchor.focus() }
    else if (e.key === 'ArrowDown') list[(at + 1) % list.length].focus()
    else if (e.key === 'ArrowUp') list[(at + list.length - 1) % list.length].focus()
    else return
    e.preventDefault()
  }
  function close() {
    el.remove()
    removeEventListener('pointerdown', away, true)
    removeEventListener('keydown', keys, true)
    removeEventListener('resize', close)
  }
  addEventListener('pointerdown', away, true)
  addEventListener('keydown', keys, true)
  addEventListener('resize', close)
  $('button', el)?.focus()
}

// What must not be lost by closing the page.
const holds = new Set()
export const hold = (key, on) => { on ? holds.add(key) : holds.delete(key) }
addEventListener('beforeunload', e => { if (holds.size) e.preventDefault() })
export const held = () => holds.size > 0

// Calls f now and then every ms while visible() holds, never twice at once.
export function every(ms, f, visible = () => true) {
  let timer, stopped = false, busy = false
  async function run() {
    clearTimeout(timer)
    if (busy || stopped) return
    busy = true
    try { if (!document.hidden && visible()) await f() } catch (e) { console.warn(e) }
    busy = false
    if (!stopped) timer = setTimeout(run, ms)
  }
  const back = () => { if (!document.hidden) run() }
  document.addEventListener('visibilitychange', back)
  run()
  return { now: run, stop() { stopped = true; clearTimeout(timer); document.removeEventListener('visibilitychange', back) } }
}
