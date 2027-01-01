// Line icons (Classic, ADE) and the names of the pixel icons in
// img/icons.svg (Field).
const paths = {
  radio: 'M7 23 53 5M10 22H54Q60 22 60 28V50Q60 56 54 56H10Q4 56 4 50V28Q4 22 10 22M12 32H31M12 39H31M12 46H31M47 32a7 7 0 1 1 0 14 7 7 0 1 1 0-14',
  channels: 'M8 14h5M22 14H57M8 32h5M22 32H57M8 50h5M22 50H57',
  contacts: 'M32 7a11 11 0 1 1 0 22 11 11 0 1 1 0-22M9 56Q10 38 32 38T55 56Z',
  log: 'M14 6H50V58H14ZM22 18H42M22 28H42M22 38H42M22 48H34',
  settings: 'M26 4h12l2 7 5 2 7-3 7 9-5 6 1 5 6 4-3 11-8-1-4 5 1 7-10 5-5-6h-5l-6 5-9-6 2-7-4-5-7-1-1-11 7-3 1-5-4-6 8-8 7 4 5-2ZM32 21a11 11 0 1 1 0 22 11 11 0 1 1 0-22',
  services: 'M12 8H52Q57 8 57 13V21Q57 26 52 26H12Q7 26 7 21V13Q7 8 12 8M12 38H52Q57 38 57 43V51Q57 56 52 56H12Q7 56 7 51V43Q7 38 12 38M17 17h.4M17 47h.4M29 17H47M29 47H47',
  terminal: 'M9 10H55Q60 10 60 15V49Q60 54 55 54H9Q4 54 4 49V15Q4 10 9 10M15 23l10 9-10 9M32 41h15',
  files: 'M6 50V14Q6 10 10 10H23L30 18H54Q58 18 58 22V50Q58 54 54 54H10Q6 54 6 50M6 28H58',
  update: 'M32 6V38M19 26 32 39 45 26M8 40V50Q8 56 14 56H50Q56 56 56 50V40',
  system: 'M9 9H55Q60 9 60 14V42Q60 47 55 47H9Q4 47 4 42V14Q4 9 9 9M12 30h8l6-11 7 18 7-14 5 7h7M32 47v9M20 56h24',
  grid: 'M12 12h.2M32 12h.2M52 12h.2M12 32h.2M32 32h.2M52 32h.2M12 52h.2M32 52h.2M52 52h.2',
  layers: 'M4 20 32 5l28 15-28 15ZM5 32l27 15 27-15M5 44l27 15 27-15',
  down: 'M14 24 32 42 50 24',
  back: 'M40 12 20 32l20 20',
  up: 'M32 54V12M14 30 32 12l18 18',
  close: 'M12 12 52 52M12 52 52 12',
  max: 'M12 12H52V52H12Z',
  min: 'M12 32H52',
  refresh: 'M54 23a24 24 0 1 0 0 20M54 8v16H38',
  plus: 'M32 10V54M10 32H54',
  more: 'M12 32h.2M32 32h.2M52 32h.2',
  grip: 'M23 14h.2M23 32h.2M23 50h.2M41 14h.2M41 32h.2M41 50h.2',
  folder: 'M6 50V14Q6 10 10 10H23L30 18H54Q58 18 58 22V50Q58 54 54 54H10Q6 54 6 50',
  file: 'M14 6H38L52 20V58H14ZM38 6V20H52',
  upload: 'M32 42V8M18 21 32 7 46 21M8 42V56H56V42',
  download: 'M32 7V41M18 28 32 42 46 28M8 42V56H56V42',
  ringtones: 'M32 6q-14 0-14 18v12l-6 8H52l-6-8V24Q46 6 32 6M26 50a6 6 0 0 0 12 0',
  play: 'M22 14 50 32 22 50Z',
  stop: 'M19 19H45V45H19Z',
  link: 'M26 38 38 26M22 28 14 36a10 10 0 0 0 14 14l8-8M42 36l8-8A10 10 0 0 0 36 14l-8 8',
}

export const apps = {
  channels: { title: 'Channels', group: 'Radio', size: [880, 640] },
  contacts: { title: 'Contacts', group: 'Radio', size: [760, 640] },
  log: { title: 'Log', group: 'Radio', size: [820, 640] },
  settings: { title: 'Settings', group: 'Tools', size: [860, 620] },
  services: { title: 'Services', group: 'Tools', size: [860, 620] },
  radio: { title: 'SX1255', group: 'Tools', size: [880, 660] },
  terminal: { title: 'Terminal', group: 'Tools', size: [860, 555] },
  files: { title: 'Files', group: 'Tools', size: [820, 600] },
  ringtones: { title: 'Ringtones', group: 'Tools', size: [640, 620] },
  update: { title: 'Update', group: 'Tools', size: [680, 560] },
  system: { title: 'System', group: 'Tools', size: [620, 640] },
}

const NS = 'http://www.w3.org/2000/svg'
const wide = { grid: 10, more: 10, grip: 9 }

export function svg(id) {
  const el = document.createElementNS(NS, 'svg')
  for (const [k, v] of Object.entries({
    viewBox: '0 0 64 64', fill: 'none', stroke: 'currentColor', 'stroke-width': wide[id] ?? (apps[id] ? 3.3 : 5),
    'stroke-linecap': 'round', 'stroke-linejoin': 'round', 'aria-hidden': 'true',
  })) el.setAttribute(k, v)
  const p = document.createElementNS(NS, 'path')
  p.setAttribute('d', paths[id])
  el.append(p)
  return el
}

export function icon(id) {
  const i = document.createElement('i')
  i.className = 'icon'
  i.append(svg(id))
  return i
}

export function glyph(id) {
  const el = document.createElementNS(NS, 'svg')
  el.setAttribute('viewBox', '0 0 32 24')
  el.setAttribute('class', 'glyph')
  el.setAttribute('aria-hidden', 'true')
  const use = document.createElementNS(NS, 'use')
  use.setAttribute('href', '/img/icons.svg#' + id)
  el.append(use)
  return el
}
