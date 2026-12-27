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
    await p.click('.sections button', 'VFO')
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

  async channels(p) {
    await fetch(base + '/api/contacts', { method: 'POST', body: JSON.stringify({ kind: 'person', number: 0, callsign: 'OE3ABC', name: 'Eva', city: '', country: '', note: '' }), headers: { Origin: base } })
    const row = name => `[...document.querySelectorAll('.channel')].find(r => r.querySelector('.name').firstChild.data === '${name}')`
    const names = () => p.eval(`[...document.querySelectorAll('.channel .name')].map(n => n.firstChild.data).join(' ')`)
    const saved = async name => (await (await fetch(base + '/api/channels')).json()).channels.find(c => c.name === name)
    await open(p, 'channels')
    await p.click('#win-channels button', 'New channel')
    await p.set('[data-path=name] input', 'OE3XPA')
    await p.set('[data-path=group] input', 'Repeater')
    await p.set('[data-path=rx_freq] input', '438,8')
    await p.click('[data-path=tx_how] button', 'Other')
    await p.set('[data-path=shift] input', '-7.6')
    equal(await p.eval('document.querySelector("[data-path=tx_freq] input").value'), '431.2000', 'transmit frequency')
    await p.set('[data-path=rx_freq] input', '438.95')
    equal(await p.eval('document.querySelector("[data-path=tx_freq] input").value'), '431.3500', 'transmit frequency with the same shift')
    await p.choose('[data-path=tx_tone] select', '162.2')
    await shot(p, 'channel')
    await p.click('.save-bar button', 'Save')
    await p.until(row('OE3XPA'))
    const { id, rev, ...first } = await saved('OE3XPA')
    equal(first, { group: 'Repeater', name: 'OE3XPA', mode: 'fm', rx_freq: 438950000, tx_freq: 431350000, extra: { tx_tone: '162.2' } }, 'the channel')

    // what the radio refuses is shown at its place
    await p.click('#win-channels button', 'New channel')
    await p.set('[data-path=rx_freq] input', '145.5')
    await p.choose('[data-path=mode] select', 'm17')
    await p.set('[data-path=can] input', '16')
    await p.click('.save-bar button', 'Save')
    await p.until('document.querySelectorAll(".setting.wrong").length === 3')
    await p.set('[data-path=name] input', 'M17 call')
    await p.set('[data-path=rx_freq] input', '433.475')
    await p.set('[data-path=can] input', '0')
    equal(await p.eval(`document.querySelector('[data-path=dst] input').list.options[0].value`), 'OE3ABC', 'the suggested contact')
    await p.set('[data-path=dst] input', '@ALL')
    await p.click('.save-bar button', 'Save')
    await p.until(row('M17 call'))

    // files, order, groups
    const file = join(files, 'chirp.csv')
    writeFileSync(file, 'Location,Name,Frequency,Duplex,Offset,Tone,rToneFreq,cToneFreq,DtcsCode,DtcsPolarity,Mode\n1,FM call,433.5,,0,,88.5,88.5,023,NN,FM\n2,2 m,145.5,,0,,88.5,88.5,023,NN,FM\n3,OE1XUU,438.95,-,7.6,TSQL,88.5,162.2,023,NN,NFM\n')
    await p.click('#win-channels [aria-label="Import and export"]')
    await p.pick(file, () => p.click('.menu button', 'Import a file'))
    await p.until('document.querySelector("dialog")')
    equal(await p.eval('document.querySelector("dialog h2").textContent + "|" + document.querySelector("dialog summary").textContent'), '2 channels in chirp.csv|1 line is not possible on this radio', 'the question')
    await shot(p, 'channels-import')
    await p.set('dialog label input', 'Vienna')
    await p.click('dialog button', 'Import')
    await p.until(row('OE1XUU'))
    equal(await names(), 'OE3XPA M17 call FM call OE1XUU', 'names')
    await shot(p, 'channels')
    const at = name => p.eval(`(() => { const r = ${row(name)}, g = r.querySelector('.grip').getBoundingClientRect(), b = r.getBoundingClientRect(); return [g.x + g.width / 2, b.y, b.height] })()`)
    const [x, y, high] = await at('OE1XUU'), [, top] = await at('OE3XPA')
    await p.drag(x, y + high / 2, x, top + 4)
    await eventually('the new order', async () => (await (await fetch(base + '/api/channels')).json()).channels.map(c => c.name).join(' ') === 'OE1XUU OE3XPA M17 call FM call')
    await p.until(`document.querySelector('.channel .name').firstChild.data === 'OE1XUU'`)
    await p.click('.chip', 'Vienna')
    equal(await names(), 'OE1XUU FM call', 'names of the group')
    await p.click('#win-channels [aria-label="More for FM call"]')
    await p.click('.menu button', 'Move up')
    await p.until(`document.querySelector('.channel .name').firstChild.data === 'FM call'`)
    equal((await (await fetch(base + '/api/channels')).json()).channels.map(c => c.name).join(' '), 'FM call OE3XPA M17 call OE1XUU', 'the others stay')
    await p.click('#win-channels button', 'Choose all')
    await p.click('#win-channels .foot button', 'Delete')
    await p.click('dialog button', 'Delete')
    await p.until('document.querySelectorAll(".channel").length === 2')
    equal(p.dialogs, [], 'dialogs')
  },

  async contacts(p) {
    const text = () => p.eval(`document.querySelector('.contacts-app .file-list').innerText.replace(/\\s+/g, ' ')`)
    const list = join(files, 'user.csv')
    writeFileSync(list, 'RADIO_ID,CALLSIGN,FIRST_NAME,LAST_NAME,CITY,STATE,COUNTRY\n2321001,OE1ABC,Anna,,Wien,Wien,Austria\n2323007,OE3XYZ,Bernd,,Melk,Lower Austria,Austria\n9990001,ZZ9ABC,<b>Hans</b>,,Town,State,Nowhere\n')
    await open(p, 'contacts')
    // the search takes as long as on the radio: nobody may be shown twice meanwhile
    await p.eval(`{ const f = window.fetch; window.fetch = async (u, o) => { if (String(u).includes('/radioid?q')) await new Promise(r => setTimeout(r, 400)); return f(u, o) } }`)
    await p.click('.contacts-app button', 'Get the RadioID list')
    await shot(p, 'radioid')
    await p.pick(list, () => p.click('.contacts-app button', 'Choose the file'))
    await p.until('document.querySelector(".contacts-app .foot")?.textContent.includes("RadioID: 3 people")')
    await p.set('.contacts-app input[type=search]', 'austria')
    await p.until('document.querySelectorAll(".contact").length === 2')
    await p.click('.contact strong', 'OE3XYZ')
    equal(await p.eval('document.querySelector("[data-path=name] input").placeholder'), 'Bernd', 'the name of RadioID')
    await p.type('Bertl')
    await shot(p, 'contact')
    await p.click('.save-bar button', 'Save')
    await p.until('document.querySelector(".list-head")')
    equal(await text(), 'My contacts OE3XYZ Bertl Melk, Lower Austria, Austria 2323007 RadioID OE1ABC Anna Wien, Austria 2321001', 'the list')
    await shot(p, 'contacts')
    await p.set('.contacts-app input[type=search]', 'hans')
    await p.until('document.querySelector(".contact .name")?.firstChild.data === "<b>Hans</b>"')
    await p.click('.contacts-app button', 'New contact')
    await p.click('[data-path=kind] button', 'Group')
    await p.set('[data-path=callsign] input', 'M17-M17 C')
    await p.click('.save-bar button', 'Cancel')
    await p.click('dialog button', 'Discard')
    // a contact with a callsign alone finds its number
    await p.click('.contacts-app button', 'New contact')
    await p.set('[data-path=callsign] input', 'oe1abc')
    await p.until('document.querySelector("[data-path=number] input").placeholder === "2321001"')
    await p.click('.save-bar button', 'Save')
    await p.set('.contacts-app input[type=search]', '')
    await p.until('document.querySelectorAll(".contact").length === 2')
    equal(await text(), 'My contacts OE1ABC Anna Wien, Austria 2321001 OE3XYZ Bertl Melk, Lower Austria, Austria 2323007', 'the own contacts')
    // the same after an import while a search is open
    await p.set('.contacts-app input[type=search]', 'zz9')
    await p.until('document.querySelector(".contact strong")?.textContent === "ZZ9ABC"')
    const own = join(files, 'contacts.csv')
    writeFileSync(own, 'kind,number,callsign,name,city,country,note\nperson,9990001,,,,,Met\n')
    await p.click('.contacts-app [aria-label="Import and export"]')
    await p.pick(own, () => p.click('.menu button', 'Import my contacts'))
    await p.until('document.querySelector(".contacts-app .file-list").innerText.includes("Met")')
    equal(await text(), 'My contacts ZZ9ABC <b>Hans</b> Town, State, Nowhere · Met 9990001', 'the list after an import')
    equal(p.dialogs, [], 'dialogs')
  },

  async phone() {
    await samples()
    const p = await browser.page(390, 844, true)
    await p.goto(base)
    await p.until('document.querySelector("#online").className === "ok"')
    await shot(p, 'phone-apps')
    for (const id of ['radio', 'channels', 'contacts', 'settings', 'services', 'terminal', 'files', 'update', 'system']) {
      await open(p, id)
      await sleep(400)
      // nothing is wider than the screen
      equal(await p.eval(`(() => { const c = document.querySelector('#win-${id} .content'); return [document.documentElement.scrollWidth, c.scrollWidth <= c.clientWidth] })()`), [390, true], id + ': width')
      await shot(p, 'phone-' + id)
      if (id !== 'channels' && id !== 'contacts') continue
      equal(await p.eval(`[...document.querySelectorAll('#win-${id} .entry .name')].every(n => n.clientWidth > 110)`), true, id + ': space for the names')
      if (id === 'channels') equal(await p.eval(`document.querySelector('.channel .entry').innerText.replace(/\\s+/g, ' ')`), 'Repeater FM · A 438.9500 −7.6', 'a channel on the phone')
      await p.click(`#win-${id} ` + (id === 'channels' ? '.channel .name' : '.contact .name'))
      await p.until(`document.querySelector('#win-${id} .save-bar')`)
      equal(await p.eval(`['.content', '.section-page'].map(s => document.querySelector('#win-${id} ' + s)).every(c => c.scrollWidth <= c.clientWidth)`), true, id + ': width of the form')
      await shot(p, `phone-${id}-form`)
      await p.click(`#win-${id} button`, 'Cancel')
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
    await samples()
    const all = ['settings', 'services', 'update', 'system', 'channels', 'contacts', 'radio']
    for (const id of all) await open(p, id)
    await sleep(400)
    const bad = []
    for (const t of await p.eval('Object.keys(linhtTheme.themes)')) {
      await p.eval(`linhtTheme.choose('${t}')`)
      for (const id of all) {
        await p.click('#tasks button', id === 'radio' ? 'SX1255' : id[0].toUpperCase() + id.slice(1))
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

// a few channels and contacts to look at
async function samples() {
  const send = async (path, body) => {
    const r = await fetch(base + '/api/' + path, { method: 'POST', body: JSON.stringify(body), headers: { Origin: base } })
    if (!r.ok) throw new Error(`the sample ${JSON.stringify(body)} is refused: ${await r.text()}`)
  }
  if ((await (await fetch(base + '/api/channels')).json()).channels.length) return
  await send('channels', { channel: { name: 'Repeater', group: 'A', mode: 'fm', rx_freq: 438950000, tx_freq: 431350000, extra: { bw: '12.5' } } })
  await send('channels', { channel: { name: 'Twenty characters OK', group: '', mode: 'fm', rx_freq: 433500000, tx_freq: 0, extra: {} } })
  await send('channels', { channel: { name: 'M17', group: 'B', mode: 'm17', rx_freq: 433475000, extra: { dst: '@ALL' } } })
  await send('contacts', { kind: 'person', number: 2321001, callsign: 'OE1ABC', name: 'Anna', city: 'Vienna', country: 'Austria', note: 'A long note that has no place in one line of the phone' })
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
