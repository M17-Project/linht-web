// The desktop: windows that can be moved, sized and snapped. On a phone each
// app fills the screen.
import { $, h, clamp, menu, fail } from './ui.js'
import { apps, icon, svg } from './icons.js'

const windows = new Map()
const phone = matchMedia('(max-width:740px), (max-aspect-ratio:4/5)')
const stage = $('#stage'), snapBox = $('#snap')
let front = null, home = true, top = 10, drag = null, cascade = 0

export const compact = () => phone.matches
export const isOpen = id => windows.has(id)

const area = () => [stage.clientWidth, stage.clientHeight]
const saved = (() => { try { return JSON.parse(localStorage.getItem('linht.windows')) || {} } catch { return {} } })()

function remember(w) {
  saved[w.id] = w.box.map(Math.round)
  try { localStorage.setItem('linht.windows', JSON.stringify(saved)) } catch {}
}

function place(w, [x, y, width, height]) {
  const [W, H] = area()
  if (!W || !H) return
  width = clamp(width, Math.min(W, 340), W)
  height = clamp(height, Math.min(H, 240), H)
  w.box = [clamp(x, 0, W - width), clamp(y, 0, H - height), width, height]
  ;['left', 'top', 'width', 'height'].forEach((k, i) => { w.el.style[k] = w.box[i] + 'px' })
}

function firstPlace(id) {
  const s = saved[id]
  if (Array.isArray(s) && s.length === 4 && s.every(Number.isFinite)) return s
  const [W, H] = area(), gap = Math.min(W * .014, H * .022)
  const width = Math.min(W - 2 * gap, apps[id].size[0]), height = Math.min(H - 2 * gap, apps[id].size[1])
  const step = cascade++ % 5 * 26
  return [(W - width) / 2 + step, (H - height) / 2 + step, width, height]
}

function render() {
  $('#home').hidden = !home
  document.body.classList.toggle('home', home)
  const tasks = []
  for (const [id, w] of windows) {
    const show = !home && !w.min && (!compact() || id === front)
    if (w.el.hidden === show) {
      w.el.hidden = !show
      w.app?.visible?.(show)
    }
    w.el.classList.toggle('focus', id === front)
    tasks.push(h('button', {
      title: apps[id].title, class: w.min ? 'minimized' : !home && id === front ? 'selected' : '',
      onclick: () => !home && id === front && !w.min ? minimize(id) : focus(id),
    }, icon(id), h('span', null, apps[id].title)))
  }
  $('#tasks').replaceChildren(...tasks)
  $('#tasks .selected')?.scrollIntoView({ block: 'nearest', inline: 'nearest' })
  $('#apps').classList.toggle('selected', home)
  $('#running').classList.toggle('selected', !home)
  $('#running').disabled = !windows.size
}

export function showHome() {
  home = true
  render()
  if (compact() && history.state?.app) history.back()
}

export function focus(id) {
  const w = windows.get(id)
  if (!w) return
  home = false
  front = id
  w.min = false
  w.el.style.zIndex = ++top
  render()
  w.app?.focus?.()
  // The back button of a phone leads to the launcher: there is one step in
  // the history while an app is open.
  if (!compact()) return
  if (history.state?.app) history.replaceState({ app: id }, '')
  else history.pushState({ app: id }, '')
}

addEventListener('popstate', e => {
  if (!compact()) return
  if (windows.has(e.state?.app)) focus(e.state.app)
  else showHome()
})

function next() {
  const left = [...windows.values()].filter(w => !w.min).sort((a, b) => b.el.style.zIndex - a.el.style.zIndex)
  if (left.length && !compact()) focus(left[0].id)
  else showHome()
}

function minimize(id) {
  windows.get(id).min = true
  next()
}

export async function close(id) {
  const w = windows.get(id)
  if (!w || w.app?.mayClose && !await w.app.mayClose()) return false
  w.app?.close?.()
  w.el.remove()
  windows.delete(id)
  if (!home) next()
  else render()
  return true
}

function maximize(w) {
  if (compact()) return
  if (w.restore) {
    place(w, w.restore)
    w.restore = null
  } else {
    w.restore = w.box
    place(w, [0, 0, ...area()])
  }
}

export async function open(id, target) {
  if (!apps[id]) return
  $('#panel').hidden = true
  const there = windows.get(id)
  if (there) {
    focus(id)
    if (target) there.app?.show?.(target)
    return
  }
  const content = h('div', { class: 'content' })
  const w = { id, min: false, restore: null }
  w.el = h('section', { class: 'win', id: 'win-' + id, 'aria-label': apps[id].title, hidden: true },
    h('header', { class: 'chrome', ondblclick: e => { if (!e.target.closest('button')) maximize(w) } },
      h('button', { class: 'back', 'aria-label': 'Back to the apps', onclick: showHome }, svg('back')),
      icon(id), h('h1', null, apps[id].title), h('span', { class: 'grow' }),
      h('button', { class: 'min', 'aria-label': 'Minimize', onclick: () => minimize(id) }, svg('min')),
      h('button', { class: 'max', 'aria-label': 'Maximize or restore', onclick: () => maximize(w) }, svg('max')),
      h('button', { class: 'close', 'aria-label': 'Close', onclick: () => close(id) }, svg('close'))),
    content, h('div', { class: 'resize' }))
  w.el.addEventListener('pointerdown', e => {
    if (front !== id) focus(id)
    if (compact() || e.button || e.target.closest('button')) return
    const size = e.target.classList.contains('resize')
    if (!size && !e.target.closest('.chrome')) return
    w.el.setPointerCapture(e.pointerId)
    drag = { w, size, box: w.box, x: e.clientX, y: e.clientY, moved: false }
  })
  $('#windows').append(w.el)
  windows.set(id, w)
  place(w, firstPlace(id))
  focus(id)
  try {
    const { default: create } = await import(`./apps/${id}.js`)
    if (windows.get(id) !== w) return // closed meanwhile
    w.app = create(content, { visible: () => !w.el.hidden && !document.hidden })
    if (target) w.app.show?.(target)
    if (front === id) w.app.focus?.()
  } catch (e) {
    console.error(e)
    fail(new Error(`${apps[id].title} did not start: ${e.message}`))
  }
}

// Where a dragged window snaps to: halves at the sides, quarters in the
// corners, all of it at the top.
function snapAt(e) {
  const r = stage.getBoundingClientRect(), [W, H] = area()
  const x = e.clientX - r.left, y = e.clientY - r.top, edge = 14, corner = 70
  const left = x < edge, right = x > W - edge
  if (left || right) {
    const X = left ? 0 : W / 2
    if (y < corner) return [X, 0, W / 2, H / 2]
    if (y > H - corner) return [X, H / 2, W / 2, H / 2]
    return [X, 0, W / 2, H]
  }
  return y < 5 ? [0, 0, W, H] : null
}

stage.addEventListener('pointermove', e => {
  if (!drag) return
  const dx = e.clientX - drag.x, dy = e.clientY - drag.y, [x, y, width, height] = drag.box
  if (!drag.moved && Math.hypot(dx, dy) < 4) return
  if (!drag.moved && !drag.size && drag.w.restore) { // pulled off its place
    const [, , rw, rh] = drag.w.restore, r = stage.getBoundingClientRect()
    drag.box = [e.clientX - r.left - rw / 2, Math.max(0, y), rw, rh]
    drag.w.restore = null
    drag.x = e.clientX
    drag.moved = true
    place(drag.w, drag.box)
    return
  }
  drag.moved = true
  if (drag.size) {
    const [W, H] = area()
    place(drag.w, [x, y, Math.min(width + dx, W - x), Math.min(height + dy, H - y)])
    return
  }
  place(drag.w, [x + dx, y + dy, width, height])
  drag.snap = snapAt(e)
  snapBox.hidden = !drag.snap
  if (drag.snap) ['left', 'top', 'width', 'height'].forEach((k, i) => { snapBox.style[k] = drag.snap[i] + 'px' })
})

for (const type of ['pointerup', 'pointercancel']) {
  stage.addEventListener(type, () => {
    if (!drag) return
    const { w, snap, box, moved, size } = drag
    drag = null
    snapBox.hidden = true
    if (!moved) return
    if (type === 'pointerup' && snap) {
      w.restore = box
      place(w, snap)
    } else {
      if (size) w.restore = null
      remember(w)
    }
  })
}

const shown = () => [...windows.values()].filter(w => !w.min).sort((a, b) => a.el.style.zIndex - b.el.style.zIndex)

function arrange(kind) {
  const list = shown(), [W, H] = area()
  if (!list.length) return
  home = false
  if (kind === 'cascade') {
    list.forEach((w, i) => place(w, [30 + i * 34, 20 + i * 34, ...apps[w.id].size]))
  } else {
    const columns = kind === 'columns' ? list.length : Math.ceil(Math.sqrt(list.length)), rows = Math.ceil(list.length / columns)
    list.forEach((w, i) => {
      const row = Math.floor(i / columns), inRow = row === rows - 1 ? list.length - row * columns : columns
      place(w, [i % columns * W / inRow, row * H / rows, W / inRow, H / rows])
    })
  }
  for (const w of list) w.restore = null
  render()
}

export function layoutMenu(anchor) {
  menu(anchor, [
    ['Side by side', () => arrange('columns')],
    ['Grid', () => arrange('grid')],
    ['Cascade', () => arrange('cascade')],
    null,
    ['Minimize all', () => { for (const w of windows.values()) w.min = true; showHome() }],
    ['Close all', async () => { for (const id of [...windows.keys()]) await close(id) }],
  ])
}

// the open apps, for the phone
export function runningPanel() {
  const panel = $('#panel')
  if (!panel.hidden) { panel.hidden = true; return }
  panel.replaceChildren(h('h2', null, 'Running'), ...[...windows.keys()].map(id => h('div', { class: 'running-row' },
    h('button', { class: 'grow', onclick: () => { panel.hidden = true; focus(id) } }, icon(id), apps[id].title),
    h('button', { class: 'tool', 'aria-label': 'Close ' + apps[id].title, onclick: async e => {
      const row = e.currentTarget.parentElement
      if (await close(id)) row.remove()
      if (!windows.size) panel.hidden = true
    } }, svg('close')))))
  panel.hidden = false
}
addEventListener('pointerdown', e => {
  if (!e.target.closest('#panel, #running')) $('#panel').hidden = true
}, true)

let shape = area().join()
new ResizeObserver(() => {
  const now = area().join()
  if (now === shape || compact()) return
  shape = now
  for (const w of windows.values()) w.restore ? place(w, w.box[2] >= area()[0] ? [0, 0, ...area()] : w.box) : place(w, saved[w.id] ?? w.box)
}).observe(stage)
phone.addEventListener('change', render)
render()
