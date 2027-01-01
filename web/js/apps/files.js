import { $, h, act, ask, button, bytes, date, fail, fill, hold, menu, toast, tool } from '../ui.js'
import { api, get, query, save, upload } from '../api.js'
import { active } from '../session.js'
import { svg } from '../icons.js'

const places = ['/', '/home', '/root', '/usr/share/linht', '/var/log', '/tmp']
const join = (dir, name) => (dir === '/' ? '' : dir) + '/' + name
const parent = path => path.slice(0, path.lastIndexOf('/')) || '/'

export default function create(root) {
  root.classList.add('files-app')
  let path = '/', entries = [], hidden = false, ticket = 0
  try { path = localStorage.getItem('linht.path') || '/' } catch {}

  const crumbs = h('nav', { class: 'crumbs', 'aria-label': 'Folder' })
  const list = h('div', { class: 'file-list' })
  const uploads = h('div', { class: 'uploads' })
  const free = h('span', { class: 'muted' })
  const picker = h('input', { type: 'file', multiple: true, hidden: true, onchange: () => { send([...picker.files]); picker.value = '' } })
  const dots = h('input', { type: 'checkbox', onchange: () => { hidden = dots.checked; render() } })
  root.append(
    h('div', { class: 'tools places' }, places.map(p => h('button', { type: 'button', class: 'chip', title: p, onclick: () => go(p) }, p.split('/').at(-1) || '/'))),
    h('div', { class: 'tools' }, tool('up', 'Folder above', () => go(parent(path))), crumbs, tool('refresh', 'Read again', () => go(path))),
    uploads, list,
    h('div', { class: 'tools foot' },
      button('Upload', () => picker.click(), { icon: 'upload', class: 'primary' }),
      button('New folder', folder, { icon: 'plus' }),
      h('label', { class: 'check' }, dots, 'Hidden files'), h('span', { class: 'grow' }), free, picker))

  async function go(to) {
    const mine = ++ticket
    try {
      const r = await get('files' + query({ path: to }))
      if (mine !== ticket) return
      const same = r.path === path
      path = r.path
      entries = r.entries
      free.textContent = bytes(r.free) + ' free'
      try { localStorage.setItem('linht.path', path) } catch {}
      render()
      if (!same) list.scrollTop = 0
    } catch (e) {
      if (mine !== ticket) return
      fail(e)
      if (!entries.length && to !== '/' && e.status) go('/')
    }
  }

  function render() {
    const parts = path.split('/').filter(Boolean)
    fill(crumbs, h('button', { type: 'button', onclick: () => go('/') }, '/'), parts.map((name, i) =>
      [i > 0 && '/', h('button', { type: 'button', onclick: () => go('/' + parts.slice(0, i + 1).join('/')) }, name)]))
    crumbs.scrollLeft = crumbs.scrollWidth
    const shown = entries.filter(e => hidden || !e.name.startsWith('.'))
    fill(list, shown.length ? shown.map(row) : h('p', { class: 'empty' }, entries.length ? 'Only hidden files are in this folder' : 'This folder is empty'))
  }

  function row(e) {
    const full = join(path, e.name)
    const name = [svg(e.dir ? 'folder' : 'file'), h('span', { class: 'name' }, e.name, e.link && h('small', null, ' → ' + e.link))]
    const open = e.dir ? h('button', { type: 'button', class: 'entry', onclick: () => go(full) }, name)
      : e.special ? h('span', { class: 'entry' }, name)
        : h('a', { class: 'entry', href: '/api/files/content' + query({ path: full }), download: e.name, title: 'Download',
          // with a session the answer is checked before it is saved
          onclick: ev => { if (active()) { ev.preventDefault(); save('files/content' + query({ path: full }), e.name) } } }, name)
    const more = tool('more', 'More for ' + e.name, () => menu(more, [
      !e.dir && !e.special && ['Download', () => $('a', el).click()],
      ['Rename', () => rename(e)],
      ['Copy the path', () => copyPath(full)],
      ['Delete', () => remove(e), 'bad'],
    ].filter(Boolean)))
    const el = h('div', { class: 'file' + (e.dir ? ' dir' : '') }, open,
      h('span', { class: 'size' }, e.dir ? '' : e.special ? 'special' : bytes(e.size)), h('span', { class: 'time' }, date(e.modified)), more)
    return el
  }

  async function copyPath(text) {
    try { await navigator.clipboard.writeText(text); toast('Copied') } catch { ask({ title: 'Path', value: text }) }
  }

  const checkName = name => !name.trim() ? 'A name is needed' : name.includes('/') ? 'A name cannot have a /' : name === '.' || name === '..' ? 'This name is not possible' : ''

  async function folder() {
    const name = await ask({ title: 'New folder', value: '', label: 'Name', ok: 'Create', check: checkName })
    if (name) act(null, async () => { await api('POST', 'files/folder', { path: join(path, name) }); await go(path) })
  }

  async function rename(e) {
    const name = await ask({ title: 'Rename', value: e.name, label: 'New name', ok: 'Rename', check: checkName })
    if (name && name !== e.name) act(null, async () => { await api('POST', 'files/rename', { from: join(path, e.name), to: join(path, name) }); await go(path) })
  }

  async function remove(e) {
    const full = join(path, e.name), folder = e.dir && !e.link
    if (!await ask({ title: `Delete ${e.name}?`, text: folder ? `The folder ${full} and all that is in it will be deleted.` : `${full} will be deleted.`, ok: 'Delete', danger: true })) return
    act(null, async () => {
      await api('DELETE', 'files' + query({ path: full, ...folder && { recursive: 1 } }))
      toast(e.name + ' is deleted')
      await go(path)
    })
  }

  let queue = Promise.resolve(), waiting = 0
  function send(files) {
    const dir = path
    for (const file of files) {
      const bar = h('progress', { max: 1, value: 0 }), text = h('span', { class: 'muted' }, 'waiting')
      let running = null, cancelled = false
      const el = h('div', { class: 'upload' }, h('span', { class: 'name' }, file.name), bar, text,
        tool('close', 'Cancel the upload of ' + file.name, () => { cancelled = true; running?.cancel(); el.remove() }))
      uploads.append(el)
      hold('upload', ++waiting > 0)
      queue = queue.then(async () => {
        if (cancelled) return
        const to = join(dir, file.name)
        const { entries: now } = await get('files' + query({ path: dir }))
        const there = now.find(e => e.name === file.name)
        if (there?.dir) throw new Error(`${file.name} is a folder on the radio`)
        if (there && !await ask({ title: `Replace ${file.name}?`, text: `It is already in ${dir}, with ${bytes(there.size)}, changed ${date(there.modified)}.`, ok: 'Replace', danger: true })) return
        if (cancelled) return
        running = upload('files/content' + query({ path: to, ...there && { overwrite: 1 } }), file, (part, sent) => {
          bar.value = part
          text.textContent = `${bytes(sent)} of ${bytes(file.size)}`
        })
        await running
        toast(file.name + ' is uploaded', 'good')
        if (path === dir) await go(path)
      }).catch(e => { if (e.status !== -1) fail(new Error(`${file.name}: ${e.message}`)) }).finally(() => {
        el.remove()
        hold('upload', --waiting > 0)
      })
    }
  }

  root.addEventListener('dragover', e => { if (e.dataTransfer.types.includes('Files')) { e.preventDefault(); root.classList.add('drop') } })
  root.addEventListener('dragleave', e => { if (!root.contains(e.relatedTarget)) root.classList.remove('drop') })
  root.addEventListener('drop', e => {
    e.preventDefault()
    root.classList.remove('drop')
    const files = [...e.dataTransfer.items].filter(i => i.kind === 'file').map(i => [i.getAsFile(), i.webkitGetAsEntry?.()])
    if (files.some(([, entry]) => entry?.isDirectory)) toast('Folders cannot be uploaded, only files', 'bad')
    send(files.filter(([f, entry]) => f && !entry?.isDirectory).map(([f]) => f))
  })

  go(path)
  return {
    show: go,
    mayClose: async () => !waiting || await ask({ title: 'Close Files?', text: 'The uploads go on.', ok: 'Close' }),
  }
}
