// The SMS tones of the radio's menu: listen, add, rename, delete, choose
// (internal/ringtones). Sound files play as they are, RTTTL tunes with the
// small player below.
import { h, act, ask, bytes, button, choose, fill, menu, toast, tool } from '../ui.js'
import { api, blob, get, upload } from '../api.js'

// RTTTL, "name:d=4,o=5,b=63:8e6,8d#6,...": square waves, as the radio plays it
function rtttl(text, ctx, at) {
  const [, head = '', notes = ''] = text.split(':')
  const opt = Object.fromEntries(head.split(',').map(p => p.trim().split('=')))
  const d = +opt.d || 4, o = +opt.o || 6, beat = 60 / (+opt.b || 63)
  const semis = { c: -9, d: -7, e: -5, f: -4, g: -2, a: 0, b: 2, h: 2 }
  let t = at
  for (const n of notes.split(',')) {
    const m = /^\s*(\d*)([a-hp])(#?)(\.?)(\d?)(\.?)\s*$/i.exec(n)
    if (!m) continue
    let len = 4 * beat / (+m[1] || d)
    if (m[4] || m[6]) len *= 1.5
    const note = m[2].toLowerCase()
    if (note !== 'p') {
      const f = 440 * 2 ** ((semis[note] + (m[3] ? 1 : 0)) / 12 + ((+m[5] || o) - 4))
      const osc = ctx.createOscillator(), g = ctx.createGain()
      osc.type = 'square'
      osc.frequency.value = f
      g.gain.setValueAtTime(0.08, t)
      g.gain.setValueAtTime(0, t + len * 0.9)
      osc.connect(g).connect(ctx.destination)
      osc.start(t)
      osc.stop(t + len)
    }
    t += len
  }
  return t - at
}

const kinds = { rtttl: 'RTTTL', sound: 'sound' }
const utf8 = s => new TextEncoder().encode(s).length

export default function create(root) {
  root.classList.add('ringtones-app')
  const head = h('div', { class: 'card' }), list = h('div', { class: 'card tone-list' })
  const drop = h('p', { class: 'muted drop-hint' })
  root.append(head, list, drop)
  let data = null, playing = null, changed = false

  function stop() {
    if (!playing) return
    playing.stop()
    playing = null
    draw()
  }

  async function play(t) {
    const was = playing?.name
    stop()
    if (was === t.name) return
    try {
      if (t.kind === 'rtttl') {
        const { rtttl: text } = await get('ringtones/tune?name=' + encodeURIComponent(t.name))
        const ctx = new AudioContext()
        const len = rtttl(text, ctx, ctx.currentTime + 0.05)
        const timer = setTimeout(() => { if (playing?.name === t.name) stop() }, len * 1000 + 200)
        playing = { name: t.name, stop: () => { clearTimeout(timer); ctx.close() } }
      } else {
        const b = await blob('ringtones/tune?name=' + encodeURIComponent(t.name))
        const url = URL.createObjectURL(b), audio = new Audio(url)
        // the radio plays the first 30 s
        const timer = setTimeout(() => { if (playing?.name === t.name) stop() }, 30000)
        audio.onended = () => { if (playing?.name === t.name) stop() }
        playing = { name: t.name, stop: () => { clearTimeout(timer); audio.pause(); URL.revokeObjectURL(url) } }
        await audio.play()
      }
      draw()
    } catch (e) {
      playing = null
      toast(e.message, 'bad')
      draw()
    }
  }

  const nameOf = f => f.name.replace(/\.[^.]+$/, '')

  // the rules of the radio, before the upload: it checks them again
  function wrong(f) {
    const ext = (/\.[^.]+$/.exec(f.name)?.[0] ?? '').toLowerCase()
    if (!['.mp3', '.ogg', '.wav', '.rtttl', '.txt'].includes(ext)) return `${f.name}: the radio plays .mp3, .ogg and .wav, and RTTTL as .rtttl or .txt`
    if (['.rtttl', '.txt'].includes(ext) ? f.size > 4096 : f.size > data.max_bytes) return `${f.name} is too large: ${bytes(f.size)}, at most ${['.rtttl', '.txt'].includes(ext) ? '4 kB' : '5 MB'}`
    if (utf8(nameOf(f)) > data.max_name) return `The name ${nameOf(f)} is too long: the radio shows ${data.max_name} characters. Rename the file first`
    return ''
  }

  async function add(files) {
    for (const f of files) {
      const why = wrong(f)
      if (why) { toast(why, 'bad'); continue }
      try {
        data = await upload('ringtones/file/' + encodeURIComponent(f.name), f, () => {})
        toast(`${nameOf(f)} added`, 'good')
      } catch (e) { toast(e.message, 'bad') }
    }
    draw()
  }

  async function rename(t) {
    const to = await ask({ title: 'Rename', value: t.name, label: 'New name', ok: 'Rename',
      check: v => !v.trim() ? 'A name, please' : utf8(v.trim()) > data.max_name ? `At most ${data.max_name} characters` : '' })
    if (to === null || to === undefined || to.trim() === t.name) return
    data = await api('POST', 'ringtones/rename', { name: t.name, to: to.trim() })
    draw()
  }

  async function remove(t) {
    if (!await ask({ title: `Delete ${t.name}?`, text: t.file, ok: 'Delete', danger: true })) return
    if (playing?.name === t.name) stop()
    data = await api('DELETE', 'ringtones/file?name=' + encodeURIComponent(t.name))
    draw()
  }

  async function pick(name) {
    data = await api('PUT', 'ringtones/chosen', { name })
    changed = true
    draw()
  }

  function row(t) {
    const chosen = data.chosen === t.name
    const about = t.builtin ? `built in, ${kinds[t.kind]}` : `${kinds[t.kind]}, ${bytes(t.size)}`
    return h('div', { class: 'tone' + (chosen ? ' chosen' : '') },
      t.kind && tool(playing?.name === t.name ? 'stop' : 'play', playing?.name === t.name ? 'Stop' : 'Listen', () => play(t)),
      h('div', { class: 'tone-name' }, h('span', null, t.name), h('small', { class: 'muted' }, about)),
      chosen ? h('strong', { class: 'tone-used' }, 'SMS tone')
        : button('Use', e => act(e.currentTarget, () => pick(t.name))),
      !t.builtin && tool('more', 'More', e => menu(e.currentTarget, [['Rename', () => act(null, () => rename(t))], ['Delete', () => act(null, () => remove(t))]])))
  }

  function draw() {
    if (!data) return
    fill(head, h('h2', null, 'SMS tone'),
      h('p', { class: 'muted' }, 'The sound of a message that arrives (M17 SMS, TETRA SDS, APRS, DAPNET). Also in Setup > SMS tone on the radio.'),
      h('div', { class: 'actions' },
        data.chosen === 'off' ? h('strong', { class: 'grow' }, 'No tone') : button('No tone', e => act(e.currentTarget, () => pick('off'))),
        button('Add tones', async e => { const f = await choose('.mp3,.ogg,.wav,.rtttl,.txt'); if (f) act(e.currentTarget, () => add([f])) }, { icon: 'upload', class: 'primary' })),
      changed && h('div', { class: 'row' }, h('span', { class: 'muted grow' }, 'The menu takes a new choice when it starts again.'),
        button('Restart the menu', e => act(e.currentTarget, async () => {
          if (!await ask({ title: 'Restart the menu of the radio?', text: 'A radio program that runs now ends.', ok: 'Restart' })) return
          await api('POST', 'settings/apply')
          changed = false
          toast('The menu starts again', 'good')
          draw()
        }))))
    fill(list, data.tones.map(row))
    drop.textContent = `Or drop files here. MP3, OGG and WAV up to 5 MB (the first 30 s are played), RTTTL tunes as .rtttl or .txt. The name is the file name, at most ${data.max_name} characters. They are in ${data.dir}.`
  }

  root.addEventListener('dragover', e => { e.preventDefault(); root.classList.add('dropping') })
  root.addEventListener('dragleave', () => root.classList.remove('dropping'))
  root.addEventListener('drop', e => {
    e.preventDefault()
    root.classList.remove('dropping')
    act(null, () => add([...e.dataTransfer.files]))
  })

  get('ringtones').then(d => { data = d; draw() }).catch(e => fill(list, h('p', { class: 'bad' }, e.message)))
  return { close: stop }
}
