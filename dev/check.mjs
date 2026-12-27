// Clicks through the page in a headless Chrome, against the simulated radio:
//   dev/check.mjs [folder for screenshots]
// ONLY=radio,files runs some of the checks. Each run has its own server, so
// several can run at the same time.
import { spawn } from 'node:child_process'
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { createServer } from 'node:net'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { launch, sleep } from './browser.mjs'

const shots = process.argv[2]
if (shots) mkdirSync(shots, { recursive: true })
const work = mkdtempSync(join(tmpdir(), 'linht-web-check-'))
const fake = join(work, 'fake'), files = join(work, 'files'), home = join(work, 'home')
for (const d of [files, home]) mkdirSync(d)
const port = await new Promise(r => { const s = createServer().listen(0, '127.0.0.1', () => { const { port } = s.address(); s.close(() => r(port)) }) })
const base = `http://127.0.0.1:${port}`

let server
async function serve() {
  server = spawn(new URL('run.sh', import.meta.url).pathname, [String(port)], { stdio: ['ignore', 'ignore', 'pipe'], env: { ...process.env, LINHT_FAKE: fake, LINHT_FAKE_STEP: '1', HOME: home } })
  server.log = ''
  server.stderr.on('data', d => { server.log += d })
  for (let i = 0; i < 300; i++) {
    try { await fetch(base + '/api/clock'); return } catch { await sleep(100) }
  }
  throw new Error('The server does not answer: ' + server.log)
}
const kill = signal => new Promise(r => { server.on('exit', r); server.kill(signal) })
const settings = () => readFileSync(join(fake, 'settings.yaml'), 'utf8')
const unit = name => readFileSync(join(fake, 'units', `linht-${name}.service`, 'active'), 'utf8').trim()
const calls = () => existsSync(join(fake, 'calls')) ? readFileSync(join(fake, 'calls'), 'utf8') : ''
const eventually = async (what, f) => { for (let i = 0; i < 160; i++) { if (await f()) return; await sleep(100) } throw new Error('did not happen: ' + what) }
const equal = (got, want, what) => { if (JSON.stringify(got) !== JSON.stringify(want)) throw new Error(`${what}: got ${JSON.stringify(got)}, want ${JSON.stringify(want)}`) }

const tests = {
  async windows(p) {
    const box = id => p.eval(`(() => { const r = document.querySelector('#win-${id}').getBoundingClientRect(), s = document.querySelector('#stage').getBoundingClientRect(); return [r.x, r.y - s.y, r.width, r.height, s.width, s.height].map(Math.round) })()`)
    await open(p, 'files')
    const [x, y, w] = await box('files')
    await p.drag(x + w / 2, y + 66, x + w / 2 + 100, y + 106)
    const moved = await box('files')
    equal([moved[0] - x, moved[1] - y], [100, 40], 'moved by')
    await p.drag(moved[0] + w / 2, moved[1] + 66, 2, 400)
    let b = await box('files')
    equal(b.slice(0, 4), [0, 0, b[4] / 2, b[5]], 'left half')
    await p.drag(300, 66, 700, 300)
    equal((await box('files'))[2], w, 'width after pulling it off')
    await p.click('#win-files .max')
    b = await box('files')
    equal(b.slice(0, 4), [0, 0, b[4], b[5]], 'maximized')
    await p.click('#win-files .max')
    await p.click('#win-files .min')
    await p.until('!document.querySelector("#home").hidden')
    await p.click('#tasks button')
    await open(p, 'system')
    await p.click('#layouts')
    await p.click('.menu button', 'Side by side')
    const [f, s] = [await box('files'), await box('system')]
    equal([f[2], s[2], s[0]], [f[4] / 2, f[4] / 2, f[4] / 2], 'side by side')
    await p.click('#win-system .close')
    equal(await p.eval('!!document.querySelector("#win-system")'), false, 'the window is there')
  },

  async settings(p) {
    await open(p, 'settings')
    await p.set('[data-path="settings.callsign"] input', 'OE1XYZ')
    await p.click('.sections button', 'Position')
    await p.set('[data-path="settings.qth.locator"] input', 'JN88EF')
    equal(await p.eval('document.querySelector(\'[data-path="settings.qth.lat"] input\').value'), '48.2292', 'latitude')
    await p.click('.sections button', 'Channels')
    await p.set('[data-path="channels.vfo_0.rx_freq"] input', '438,5125')
    // the radio changes the callsign meanwhile, with its own way to write
    writeFileSync(join(fake, 'settings.yaml'), settings().replace('"L1NHT"  ', '"OE1ABC" ').replace('squelch: 0 ', 'squelch: 4 '))
    await p.click('.save-bar button', 'Save')
    await p.until('document.querySelector(\'[data-path="settings.callsign"].wrong\')')
    if (settings().includes('OE1XYZ') || settings().includes('438512500')) throw new Error('a change of the radio was overwritten')
    await p.click('.save-bar button', 'Save')
    await p.until('document.querySelector(".save-bar").textContent.startsWith("Saved")')
    for (const line of ['  callsign: "OE1XYZ"            #station', 'rx_freq: 438512500          #Hz', 'squelch: 4 ', 'lat: 48.2292 '])
      if (!settings().includes(line)) throw new Error(`no ${JSON.stringify(line)} in the file`)
    await p.click('.save-bar button', 'Restart the menu')
    await p.click('dialog button', 'Restart')
    await eventually('the menu restarts', () => calls().includes('try-restart linht-menu'))
    // a wrong value is refused and shown where it is
    await p.click('.sections button', 'SSB')
    await p.set('[data-path="settings.ssb.high_cut"] input', '9999')
    await p.click('.save-bar button', 'Save')
    await p.until('document.querySelector(\'[data-path="settings.ssb.high_cut"].wrong .note-line\').textContent.includes("3500")')
    await p.click('#win-settings .close')
    await p.click('dialog button', 'Discard')
    await p.until('!document.querySelector("#win-settings")')
  },

  async services(p) {
    await open(p, 'services')
    const row = '.service:has([data-key="linht-gnssd.service'
    await p.click(`${row}log"]) button`, 'Start')
    await eventually('gnssd runs', () => unit('gnssd') === 'active')
    await p.until(`document.querySelector('${row}log"]) .state').textContent === 'running'`)
    await p.click('[data-key="linht-menu.servicestop"]')
    await p.click('dialog button', 'Cancel')
    equal(unit('menu'), 'active', 'menu')
    await p.click('[data-key="linht-menu.servicelog"]')
    await p.until('document.querySelector(".log").textContent.includes("still <b>here</b>")', 5000)
    equal(await p.eval('document.querySelectorAll(".log b").length'), 0, 'HTML from the log')
    await p.type('')
    await p.set('.log-view input', 'line 41,')
    equal(await p.eval('[...document.querySelectorAll(".log > div")].filter(e => !e.hidden).length'), 1, 'lines found')
  },

  async files(p) {
    writeFileSync(join(files, 'here.txt'), 'old')
    const odd = `it's <img src=x onerror=alert(1)> ");x.txt`
    writeFileSync(join(work, odd), 'new')
    writeFileSync(join(work, 'here.txt'), 'newer')
    await p.eval(`localStorage.setItem('linht.path', ${JSON.stringify(files)})`)
    await open(p, 'files')
    await p.until('document.querySelectorAll(".file").length === 1')
    await p.files('.files-app input[type=file]', [join(work, odd), join(work, 'here.txt')])
    await p.click('dialog button', 'Replace')
    await eventually('the files arrive', () => existsSync(join(files, odd)) && readFileSync(join(files, 'here.txt'), 'utf8') === 'newer')
    await p.until('document.querySelectorAll(".file").length === 2 && !document.querySelector(".upload")')
    await p.click('.foot button', 'New folder')
    await p.type('sub/x')
    await p.key('Enter')
    await p.until('document.querySelector("dialog .bad").textContent.includes("/")')
    await p.set('dialog input', 'sub')
    await p.key('Enter')
    await p.until('document.querySelector(".file.dir .name")?.textContent === "sub"')
    await p.click(`.tool[aria-label=${JSON.stringify('More for ' + odd)}]`.replace(/\\"/g, '\\"'))
    await p.click('.menu button', 'Rename')
    await p.set('dialog input', 'plain.txt')
    await p.key('Enter')
    await eventually('it is renamed', () => existsSync(join(files, 'plain.txt')))
    await p.click('.tool[aria-label="More for plain.txt"]')
    await p.click('.menu button', 'Delete')
    await p.click('dialog button', 'Delete')
    await eventually('it is deleted', () => !existsSync(join(files, 'plain.txt')))
    await p.click('.file.dir .entry')
    await p.until('document.querySelector(".file-list .empty")')
    equal(p.dialogs, [], 'dialogs')
  },

  async terminal(p) {
    await open(p, 'terminal')
    const text = () => p.eval('[...document.querySelectorAll(".term-screen:not([hidden]) .xterm-rows > div")].map(r => r.textContent).join("\\n").replaceAll("\\u00a0", " ")')
    await p.until('document.querySelector(".xterm-rows")?.textContent.includes("$")')
    await p.click('.term-screen')
    await p.type('echo a€b $((6*7)); stty size')
    await p.key('Enter')
    await eventually('the answer', async () => /a€b 42\D+\d+ \d+/.test(await text()))
    await p.click('.term-tabs > .tool')
    await p.until('document.querySelectorAll(".term-tab").length === 2')
    await p.until('document.querySelector(".term-screen:not([hidden]) .xterm-rows").textContent.includes("$")')
    await p.type('exit')
    await p.key('Enter')
    await eventually('the end', async () => (await text()).includes('The shell has ended'))
    await p.click('.term-tab.active .tool')
    await p.until('document.querySelectorAll(".term-tab").length === 1')
    await p.click('#win-terminal .close')
    await p.click('dialog button', 'Close')
    await p.until('!document.querySelector("#win-terminal")')
  },

  async radio(p) {
    await open(p, 'radio')
    await p.until('document.querySelector(".radio-head strong").textContent === "Receiving"')
    equal(await p.eval('[...document.querySelectorAll(".radio-grid button, .radio-grid input")].every(e => e.disabled)'), true, 'all is off')
    if (/ stop|tx-off/.test(calls().split('try-restart').at(-1))) throw new Error('looking has changed something')
    await p.click('.radio-head button')
    await p.click('dialog button', 'Take over')
    await p.until('document.querySelector(".radio-app.held")')
    equal([unit('menu'), await p.eval('document.querySelector("#held").hidden')], ['inactive', false], 'menu, badge')
    await p.set('[aria-label=Receive].num', '438.5')
    await p.key('Enter')
    await p.until('document.querySelector("[aria-label=Receive].num").value === "438.500000" || document.activeElement.blur()')
    await p.choose('[aria-label=lna]', '24')
    await p.until('document.querySelector(".registers tbody tr:nth-child(13) td:nth-child(3)").textContent === "0x98"')
    await p.click('[data-mode=tx_full]')
    await p.click('dialog button', 'Cancel')
    equal(await p.eval('document.querySelector(".radio-app").classList.contains("on-air")'), false, 'on air')
    await p.click('[data-mode=tx_full]')
    await p.click('dialog button', 'Transmit')
    await p.until('document.querySelector(".radio-app.on-air")')
    await shot(p, 'radio-on-air')
    await p.click('#stop')
    await p.until('!document.querySelector(".radio-app.on-air")')
    equal(unit('menu'), 'inactive', 'menu')
    await p.click('.registers tbody tr:nth-child(17) button')
    await p.click('dialog .bits button', '3')
    await p.click('dialog button', 'Write')
    await p.until('document.querySelector(".registers tbody tr:nth-child(17) td:nth-child(3)").textContent === "0x0A"')
    await p.click('.radio-head button')
    await eventually('the menu is back', () => unit('menu') === 'active')
    await p.until('!document.querySelector(".radio-app.held") && document.querySelector("#held").hidden')
  },

  async update(p) {
    await open(p, 'update')
    writeFileSync(join(work, 'system.tar.gz'), 'x'.repeat(3e6))
    await p.files('.update-app input[type=file]', [join(work, 'system.tar.gz')])
    await p.until('document.querySelector(".update-app").textContent.includes("system.tar.gz 3.0 MB")')
    await p.click('.update-app button', 'Install')
    await p.click('dialog button', 'Install')
    await p.until('document.querySelector(".note").textContent.match(/Checking|Writing|Copying/)')
    await p.until('document.querySelector(".note").textContent.includes("restarts")')
    await p.until('document.querySelector(".update-app .log").textContent.includes("Writing slot A")')
    // the radio restarts
    await kill('SIGTERM')
    await p.until('document.querySelector("#online").className === "off"', 20000)
    await p.until('document.querySelector(".note").textContent.includes("finds it again")')
    await serve()
    await p.until('document.querySelector("#online").className === "ok"', 15000)
    await p.until('document.querySelector(".update-app .actions .secondary:not(:disabled)")')
  },

  async phone() {
    const p = await browser.page(390, 844, true)
    await p.goto(base)
    await p.until('document.querySelector("#online").className === "ok"')
    for (const id of ['radio', 'settings', 'services', 'terminal', 'files', 'update', 'system']) {
      await open(p, id)
      await sleep(400)
      // nothing is wider than the screen
      equal(await p.eval(`(() => { const c = document.querySelector('#win-${id} .content'); return [document.documentElement.scrollWidth, c.scrollWidth <= c.clientWidth] })()`), [390, true], id + ': width')
      await shot(p, 'phone-' + id)
    }
    await p.eval('history.back()')
    await p.until('!document.querySelector("#home").hidden')
    await p.click('#running')
    await p.click('#panel [aria-label="Close Files"]')
    await p.until('!document.querySelector("#win-files")')
    await p.click('#panel .running-row button', 'System')
    await p.until('document.querySelector("#win-system").checkVisibility()')
    equal(p.errors, [], 'errors on the phone')
  },

  async themes(p) {
    const theme = () => p.eval('document.documentElement.dataset.theme')
    equal(await theme(), 'classic', 'theme of a new browser')
    // text must be readable on what is behind it
    const contrast = `(() => {
      const c = document.createElement('canvas').getContext('2d', { willReadFrequently: true })
      const rgb = s => { c.clearRect(0, 0, 1, 1); c.fillStyle = s; c.fillRect(0, 0, 1, 1); return c.getImageData(0, 0, 1, 1).data }
      const light = ([r, g, b]) => [r, g, b].map(v => (v /= 255) <= .04045 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4).reduce((s, v, i) => s + v * [.2126, .7152, .0722][i], 0)
      const bad = []
      for (const e of document.querySelectorAll('body *')) {
        if (!e.checkVisibility() || e.closest(':disabled, .xterm, option, .tiles, #launcher') || ![...e.childNodes].some(n => n.nodeType === 3 && n.data.trim())) continue
        let at = e, back
        while (at && !back) { const b = rgb(getComputedStyle(at).backgroundColor); if (b[3] > 200) back = b; at = at.parentElement }
        if (!back) continue
        const [x, y] = [light(rgb(getComputedStyle(e).color)), light(back)], ratio = (Math.max(x, y) + .05) / (Math.min(x, y) + .05)
        if (ratio < 4.4) bad.push(e.textContent.trim().slice(0, 30) + ' ' + ratio.toFixed(1))
      }
      return bad })()`
    for (const id of ['settings', 'services', 'update', 'system', 'radio']) await open(p, id)
    await sleep(400)
    const bad = []
    for (const t of await p.eval('Object.keys(linhtTheme.themes)')) {
      await p.eval(`linhtTheme.choose('${t}')`)
      for (const id of ['settings', 'services', 'update', 'system', 'radio']) {
        await p.click('#tasks button', id[0].toUpperCase() + id.slice(1))
        bad.push(...(await p.eval(contrast)).map(x => `${t}, ${id}: ${x}`))
      }
      await shot(p, 'theme-' + t)
      await p.click('#apps')
      await shot(p, 'theme-' + t + '-apps')
    }
    equal([...new Set(bad)], [], 'hard to read')
    for (const [saved, shown] of [['ade', 'ade'], ['no longer there', 'classic']]) {
      await p.eval(`localStorage.setItem('linht.theme', '${saved}')`)
      await p.goto(base)
      equal(await theme(), shown, `theme with "${saved}" saved`)
    }
  },
}

async function open(p, id) {
  if (await p.eval('document.querySelector("#home").hidden')) await p.click('#apps')
  await p.click(`[data-open=${id}]`)
  await p.until(`document.querySelector('#win-${id} .content')?.childElementCount`)
}
const shot = (p, name) => shots && p.shot(join(shots, name + '.png'))

const only = process.env.ONLY?.split(',')
let failed = 0, browser
try {
  await serve()
  browser = await launch()
  for (const [name, test] of Object.entries(tests)) {
    if (only && !only.includes(name)) continue
    const p = await browser.page()
    try {
      await p.goto(base)
      await p.until('document.querySelector("#online").className === "ok"')
      await test(p)
      // while the radio restarts, requests fail: that is no fault of the page
      equal(p.errors.filter(e => !(name === 'update' && /ERR_|Failed to fetch/.test(e)) && !/status of (409|422)/.test(e)), [], 'errors')
      console.log('ok  ', name)
    } catch (e) {
      failed++
      console.log('FAIL', name, e.message, p.errors.length ? p.errors : '')
      await shot(p, 'failed-' + name)
    }
    await p.close()
  }
} catch (e) {
  failed++
  console.log('FAIL', e)
} finally {
  await browser?.close()
  if (server?.exitCode === null && !server.signalCode) await kill('SIGTERM')
  rmSync(work, { recursive: true, force: true })
}
process.exit(failed ? 1 : 0)
