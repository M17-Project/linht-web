import { h, act, ask, button, bytes, date, every, fail, fill, hold, toast } from '../ui.js'
import { api, get, upload } from '../api.js'

const kinds = ['.tar.gz', '.wic.zst', '.tar.zst']

export default function create(root, { visible }) {
  root.classList.add('update-app')
  let st = null, sending = null
  let watching = false, away = false // an update runs; the radio restarts after it
  const version = h('strong'), state = h('p', { class: 'note', hidden: true }), file = h('p'), log = h('pre', { class: 'log', hidden: true })
  const bar = h('progress', { max: 1, value: 0 }), sent = h('span', { class: 'muted' })
  const progress = h('div', { class: 'upload', hidden: true }, bar, sent, button('Cancel', () => sending?.cancel()))
  const picker = h('input', { type: 'file', hidden: true, onchange: () => { if (picker.files[0]) send(picker.files[0]); picker.value = '' } })
  const choose = button('Upload a file', () => picker.click(), { icon: 'upload' })
  const remove = button('Delete', e => act(e.currentTarget, async () => { await api('DELETE', 'update/file'); await poll.now() }))
  const install = button('Install', start, { class: 'primary' })
  root.append(
    h('div', { class: 'card' }, h('div', { class: 'row' }, h('span', null, 'Running system'), version)),
    h('div', { class: 'card' }, h('h2', null, 'New system'),
      h('p', { class: 'muted' }, 'A package of linht-build (.tar.gz), the image from it (.wic.zst) or a root file system archive (.tar.zst). It goes into the slot that is not running, then the radio restarts. /home is kept.'),
      file, progress, h('div', { class: 'actions' }, choose, remove, install), picker),
    state, log)

  const poll = every(2000, async () => {
    try {
      st = await get('update')
      if (away) watching = away = false
      show()
    } catch (e) {
      if (watching) {
        away = true
        note('The radio restarts. This page finds it again.', 'busy')
      } else note(e.message, 'bad')
    }
  }, () => visible() && !(sending && !watching))

  function note(text, kind) {
    state.hidden = !text
    state.textContent = text
    state.className = 'note ' + kind
  }

  function show() {
    const running = st.state === 'running'
    const why = !st.data_partition ? 'This system has no data partition for /home. It cannot be updated from here, flash a current image first.'
      : !st.slot ? 'This system has no slots A and B. It cannot be updated from here, flash a current image first.' : ''
    version.textContent = st.version + (st.slot ? ` · slot ${st.slot}` : '')
    if (running) {
      watching = true
      note(st.message, 'busy')
    } else if (st.state === 'failed') {
      watching = false
      note('The last update failed: ' + st.message, 'bad')
    } else if (st.state === 'done') {
      note(watching ? 'The update is installed. The radio restarts.' : 'The last update was installed.', watching ? 'busy' : 'good')
    } else note(why, 'bad')
    if (why && st.state) note(why, 'bad')
    fill(file, st.archive ? [h('strong', null, st.archive.name), h('span', { class: 'muted' }, ` ${bytes(st.archive.size)}, uploaded ${date(st.archive.modified)}`)]
      : h('span', { class: 'muted' }, `No file is uploaded. ${bytes(st.free)} are free.`))
    const busy = running || !!sending || watching
    choose.disabled = busy
    remove.disabled = busy || !st.archive
    install.disabled = busy || !st.archive || !!why
    const end = log.scrollHeight - log.scrollTop - log.clientHeight < 30
    log.hidden = !st.log
    log.textContent = st.log
    if (end) log.scrollTop = log.scrollHeight
  }

  async function send(f) {
    if (!kinds.some(k => f.name.endsWith(k))) return fail(new Error('This is no LinHT package (.tar.gz), image (.wic.zst) or archive (.tar.zst)'))
    if (st && f.size > st.free + (st.archive?.size ?? 0)) return fail(new Error(`The file has ${bytes(f.size)}, but only ${bytes(st.free)} are free`))
    if (st?.archive && !await ask({ title: 'Replace the uploaded file?', text: `${st.archive.name} will be deleted.`, ok: 'Replace' })) return
    const began = Date.now()
    progress.hidden = false
    bar.value = 0
    sent.textContent = ''
    hold('update', true)
    sending = upload('update/file/' + encodeURIComponent(f.name), f, (part, n) => {
      bar.value = part
      const left = (Date.now() - began) / n * (f.size - n) / 1000
      sent.textContent = `${bytes(n)} of ${bytes(f.size)}` + (part === 1 ? ', storing it' : Date.now() - began > 3000 ? `, ${left > 90 ? Math.round(left / 60) + ' min' : Math.ceil(left) + ' s'} left` : '')
    })
    if (st) show()
    try {
      await sending
      toast('The file is uploaded', 'good')
    } catch (e) { fail(e) }
    sending = null
    progress.hidden = true
    hold('update', false)
    poll.now()
  }

  async function start() {
    const other = st.slot === 'A' ? 'B' : 'A'
    if (!await ask({ title: 'Install the update?', text: [`${st.archive.name} is written into slot ${other}. Then the radio restarts from there.`, 'Keep the radio on power. Its programs stop when it restarts.'], ok: 'Install' })) return
    await act(install, async () => { await api('POST', 'update/install'); watching = true })
    poll.now()
  }

  return {
    visible: on => { if (on) poll.now() },
    mayClose: async () => {
      if (!sending) return true
      if (!await ask({ title: 'Cancel the upload?', text: 'Closing this window cancels it.', ok: 'Cancel the upload', danger: true })) return false
      sending?.cancel()
      return true
    },
    close() { poll.stop(); hold('update', false) },
  }
}
