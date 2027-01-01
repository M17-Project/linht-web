// The control of a value. Settings and channels are described the same way:
// see Field in internal/settings/schema.go.
import { h, button } from './ui.js'

export const equal = (a, b) => a === b || a !== '' && b !== '' && !isNaN(a) && !isNaN(b) && Number(a) === Number(b)

// what the user sees: MHz instead of Hz
export function shown(f, v) {
  if (f?.options) return f.options.find(o => equal(o.value, v))?.label ?? v
  if (f?.type === 'secret') return v && '••••'
  return f?.scale && v !== '' && !isNaN(v) ? String(+(v / f.scale).toPrecision(12)) : v
}

// change gets each new value. empty is the text for no value, if there may be
// none, and list the id of a datalist.
export function control(f, v, change, { slider, empty, list } = {}) {
  const label = f.label
  if (f.type === 'table') return table(f, v)
  if (f.readonly) {
    const text = f.type === 'bool' ? (v === 'true' ? 'Yes' : 'No') : shown(f, v)
    return h('strong', { class: 'measured' }, text === '' ? '—' : text + (f.unit && f.type !== 'bool' ? ' ' + f.unit : ''))
  }
  if (f.type === 'bool') return h('input', { type: 'checkbox', class: 'switch', 'aria-label': label, checked: v === 'true', onchange: e => change(String(e.target.checked)) })
  if (f.options) {
    const known = f.options.find(o => equal(o.value, v)), none = empty !== undefined && v === ''
    const el = h('select', { 'aria-label': label, onchange: () => change(el.value) },
      empty !== undefined && h('option', { value: '' }, empty), !known && !none && h('option', { value: v }, f.labels?.[v] ?? (v || '—')), f.options.map(o => h('option', { value: o.value }, o.label)))
    el.value = known ? known.value : v
    return el
  }
  const scale = f.scale ?? 1, numeric = f.type === 'int' || f.type === 'number', unit = f.unit ? ' ' + f.unit : ''
  if (numeric && slider) {
    const out = h('output', null, v + unit)
    return h('span', { class: 'slider' }, h('input', { type: 'range', 'aria-label': label, min: String(f.min), max: String(f.max), value: v,
      oninput: e => { out.textContent = e.target.value + unit; change(e.target.value) } }), out)
  }
  const el = h('input', { type: f.type === 'secret' ? 'password' : 'text', 'aria-label': label, value: f.type === 'secret' ? v : shown(f, v), maxLength: f.maxlen || 200, autocomplete: 'off', autocapitalize: 'off', spellcheck: false,
    placeholder: empty, list, inputmode: numeric ? (f.type === 'int' && scale === 1 && !(f.min < 0) ? 'numeric' : 'decimal') : null, class: numeric ? 'num' : '',
    oninput: () => {
      let t = numeric ? el.value.trim().replace(',', '.') : el.value
      if (numeric && t !== '' && !isNaN(t) && scale !== 1) t = String(f.type === 'int' ? Math.round(t * scale) : +(t * scale).toPrecision(12))
      change(t)
    } })
  if (f.type === 'secret') return h('span', { class: 'secret' }, el, button('Show', e => { el.type = el.type === 'password' ? 'text' : 'password'; e.currentTarget.textContent = el.type === 'password' ? 'Show' : 'Hide' }))
  return f.unit ? h('span', { class: 'with-unit' }, el, h('span', { class: 'unit' }, f.unit)) : el
}

// A measured table "X:A:B,X:A:B,..." (caltab.h of LinHT-utils)
export function table(f, v) {
  const rows = String(v ?? '').split(',').map(r => r.trim()).filter(Boolean).map(r => r.split(':'))
  if (!rows.length) return h('span', { class: 'muted' }, 'Not measured')
  return h('table', { class: 'cal-table' },
    h('thead', null, h('tr', null, (f.columns ?? []).map(c => h('th', null, c)))),
    h('tbody', null, rows.map(r => h('tr', null, r.map(c => h('td', null, c))))))
}

// A form of several values that are saved together. rows() makes them, wrong()
// shows what the radio says about them.
export function line(path, label, help, el) {
  return h('div', { class: 'setting', data: { path } },
    h('div', { class: 'setting-name' }, h('span', null, label), h('small', null, help ?? ''), h('small', { class: 'note-line', role: 'alert' })), el)
}

export function wrong(form, problems = []) {
  for (const r of form.querySelectorAll('.setting')) {
    const p = problems.find(p => p.path === r.dataset.path)
    r.classList.toggle('wrong', !!p)
    r.querySelector('.note-line').textContent = p?.error ?? ''
  }
  form.querySelector('.setting.wrong')?.scrollIntoView({ block: 'center' })
}
