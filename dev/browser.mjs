// Drives a headless Chrome over its debugging protocol, for the checks of the
// page. Needs Node 22 and Chrome, and no packages.
import { spawn } from 'node:child_process'
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

export const sleep = ms => new Promise(r => setTimeout(r, ms))

export async function launch() {
  const profile = mkdtempSync(join(tmpdir(), 'linht-web-chrome-'))
  const chrome = spawn(process.env.CHROME ?? 'google-chrome-stable', ['--headless=new', '--remote-debugging-port=0', '--no-first-run',
    '--user-data-dir=' + profile, '--window-size=1440,900', 'about:blank'], { stdio: ['ignore', 'ignore', 'pipe'] })
  const url = await new Promise((resolve, reject) => {
    let text = ''
    chrome.stderr.on('data', d => { text += d; const m = /ws:\/\/\S+/.exec(text); if (m) resolve(m[0]) })
    chrome.on('exit', () => reject(new Error('Chrome did not start: ' + text)))
  })
  const ws = new WebSocket(url)
  await new Promise(r => { ws.onopen = r })
  let id = 0
  const calls = new Map(), pages = new Map()
  ws.onmessage = e => {
    const m = JSON.parse(e.data)
    if (m.id) {
      const c = calls.get(m.id)
      calls.delete(m.id)
      m.error ? c.reject(new Error(c.method + ': ' + m.error.message)) : c.resolve(m.result)
    } else pages.get(m.sessionId)?.event(m.method, m.params)
  }
  const call = (method, params = {}, sessionId) => new Promise((resolve, reject) => {
    calls.set(++id, { resolve, reject, method })
    ws.send(JSON.stringify({ id, method, params, sessionId }))
  })
  return {
    async page(width = 1440, height = 900, phone = false) {
      const { browserContextId } = await call('Target.createBrowserContext')
      const { targetId } = await call('Target.createTarget', { url: 'about:blank', browserContextId })
      const { sessionId } = await call('Target.attachToTarget', { targetId, flatten: true })
      const cdp = (m, p) => call(m, p, sessionId)
      const page = {
        errors: [], dialogs: [], cdp,
        event(method, p) {
          if (method === 'Runtime.exceptionThrown') page.errors.push(p.exceptionDetails.exception?.description ?? p.exceptionDetails.text)
          if (method === 'Runtime.consoleAPICalled' && p.type === 'error') page.errors.push(p.args.map(a => a.description ?? a.value).join(' '))
          if (method === 'Log.entryAdded' && p.entry.level === 'error') page.errors.push(`${p.entry.text} ${p.entry.url ?? ''}`)
          if (method === 'Page.fileChooserOpened') page.chooser?.(p.backendNodeId)
          if (method === 'Page.javascriptDialogOpening') { page.dialogs.push(p.type); cdp('Page.handleJavaScriptDialog', { accept: true }) }
        },
        async goto(url) { await cdp('Page.navigate', { url }); await page.until('document.readyState === "complete"') },
        async eval(expression) {
          const r = await cdp('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true })
          if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description ?? r.exceptionDetails.text)
          return r.result.value
        },
        async until(expression, ms = 8000) {
          for (const end = Date.now() + ms; ;) {
            if (await page.eval(`(() => { try { return !!(${expression}) } catch { return false } })()`)) return
            if (Date.now() > end) throw new Error('did not happen: ' + expression)
            await sleep(50)
          }
        },
        // where the visible element is; with text: the innermost one that has it
        async find(selector, text) {
          const at = `(() => { const l = [...document.querySelectorAll(${JSON.stringify(selector)})].filter(e => e.checkVisibility() && (${JSON.stringify(text ?? null)} === null || e.textContent.trim() === ${JSON.stringify(text ?? '')}))
            const e = l.at(-1); if (!e) return null; e.scrollIntoView({ block: 'nearest', inline: 'nearest' }); const r = e.getBoundingClientRect(); return [r.x + r.width / 2, r.y + r.height / 2] })()`
          await page.until(at)
          return page.eval(at)
        },
        async mouse(type, x, y, buttons = 1) { await cdp('Input.dispatchMouseEvent', { type, x, y, button: type === 'mouseMoved' ? 'none' : 'left', buttons, clickCount: 1 }) },
        async click(selector, text) {
          const [x, y] = await page.find(selector, text)
          if (phone) {
            await cdp('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: [{ x, y }] })
            await cdp('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] })
          } else {
            await page.mouse('mouseMoved', x, y, 0)
            await page.mouse('mousePressed', x, y)
            await page.mouse('mouseReleased', x, y, 0)
          }
          await sleep(60)
        },
        async drag(x0, y0, x1, y1) {
          await page.mouse('mouseMoved', x0, y0, 0)
          await page.mouse('mousePressed', x0, y0)
          for (let i = 1; i <= 8; i++) await page.mouse('mouseMoved', x0 + (x1 - x0) * i / 8, y0 + (y1 - y0) * i / 8)
          await page.mouse('mouseReleased', x1, y1, 0)
          await sleep(60)
        },
        type: text => cdp('Input.insertText', { text }),
        async key(key, code = key, keyCode = { Enter: 13, Escape: 27 }[key] ?? 0, modifiers = 0) {
          await cdp('Input.dispatchKeyEvent', { type: 'keyDown', key, code, windowsVirtualKeyCode: keyCode, modifiers, text: key === 'Enter' ? '\r' : undefined })
          await cdp('Input.dispatchKeyEvent', { type: 'keyUp', key, code, windowsVirtualKeyCode: keyCode, modifiers })
        },
        // replaces the text of an input
        async set(selector, text) {
          await page.click(selector)
          await page.eval(`document.querySelector(${JSON.stringify(selector)}).select()`)
          await page.type(text)
        },
        async choose(selector, value) {
          await page.find(selector)
          await page.eval(`(() => { const e = document.querySelector(${JSON.stringify(selector)}); e.value = ${JSON.stringify(value)}; e.dispatchEvent(new Event('change', { bubbles: true })) })()`)
        },
        async files(selector, paths) {
          const { root } = await cdp('DOM.getDocument')
          const { nodeId } = await cdp('DOM.querySelector', { nodeId: root.nodeId, selector })
          await cdp('DOM.setFileInputFiles', { nodeId, files: paths })
        },
        // answers the file dialog that action opens
        async pick(path, action) {
          await cdp('Page.setInterceptFileChooserDialog', { enabled: true })
          const opened = new Promise((resolve, reject) => { page.chooser = resolve; setTimeout(reject, 5000, new Error('no file dialog was opened')) })
          await action()
          await cdp('DOM.setFileInputFiles', { backendNodeId: await opened, files: [path] })
        },
        async shot(file) {
          const { data } = await cdp('Page.captureScreenshot', { format: 'png' })
          writeFileSync(file, Buffer.from(data, 'base64'))
        },
        close: () => call('Target.closeTarget', { targetId }),
      }
      pages.set(sessionId, page)
      await Promise.all(['Page', 'Runtime', 'Log', 'DOM', 'Network'].map(d => cdp(d + '.enable')))
      await cdp('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: phone ? 2 : 1, mobile: phone })
      if (phone) await cdp('Emulation.setTouchEmulationEnabled', { enabled: true })
      return page
    },
    async close() {
      const gone = new Promise(r => chrome.on('exit', r))
      ws.close()
      chrome.kill()
      await gone
      rmSync(profile, { recursive: true, force: true })
    },
  }
}
