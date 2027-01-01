// Requests to the radio. Over USB they go as they are. After a login over
// another network they are signed, and so are the answers, which are checked
// here (session.js): an answer that was changed on its way is an error.
import { fail } from './ui.js'
import { active, sign, signed, target, tagOf, forget, fileHash, readSigned, Records, NotSigned, SignedSocket, SignedEvents } from './session.js'

export class ApiError extends Error {
  constructor(message, status, data) {
    super(message)
    this.status = status
    this.data = data
  }
}

export const query = o => '?' + new URLSearchParams(o)

// the login and the logout answer without a signature (internal/auth)
const unsigned = path => path === 'auth' || path.startsWith('auth/') || path.startsWith('auth?')

export async function api(method, path, body, timeout = method === 'GET' ? 15000 : 90000) {
  const file = body instanceof Blob // sent as it is
  const sent = body === undefined || file ? body : JSON.stringify(body)
  const headers = body === undefined ? {} : { 'Content-Type': file ? 'application/octet-stream' : 'application/json' }
  const sig = active() ? sign(method, target(path), file ? await fileHash(body) : sent ?? '') : null
  if (sig) headers['X-LinHT-Auth'] = sig
  let r
  try {
    r = await fetch('/api/' + path, {
      method,
      cache: 'no-store',
      signal: AbortSignal.timeout(timeout),
      headers,
      body: sent,
    })
  } catch (e) {
    throw new ApiError(e.name === 'TimeoutError' ? 'The radio takes too long to answer' : 'The radio does not answer', 0)
  }
  let status = r.status, data
  if (sig && !unsigned(path) && r.headers.get('X-Linht-Framed') === '1') {
    const a = await readSigned(r, tagOf(sig)).catch(e => { throw new ApiError(e.message, 0) })
    status = a.status
    data = await a.body.text().then(JSON.parse).catch(() => null)
  } else if (sig && !unsigned(path) && status !== 401) {
    // only an error may come unsigned, never data
    const e = await r.json().catch(() => null)
    throw new ApiError(e?.error ?? new NotSigned().message, status >= 400 ? status : 0)
  } else {
    data = await r.json().catch(() => null)
  }
  if (status === 401) loggedOut()
  if (status < 200 || status > 299) throw new ApiError(data?.error ?? `The radio answers with error ${status}`, status, data?.data)
  return data
}

export const get = path => api('GET', path)

// the session has ended, or there is none over this network
export function loggedOut() {
  forget()
  location.replace('/login.html')
}

// A file of the radio as a Blob, checked like all answers after a login.
export async function blob(path) {
  const sig = active() ? sign('GET', target(path)) : null
  let r
  try { r = await fetch('/api/' + path, { cache: 'no-store', headers: sig ? { 'X-LinHT-Auth': sig } : {} }) } catch { throw new ApiError('The radio does not answer', 0) }
  if (r.status === 401) { loggedOut(); throw new ApiError('Log in first', 401) }
  let status = r.status, body
  if (sig) {
    const a = await readSigned(r, tagOf(sig)).catch(e => { throw new ApiError(e.message, 0) })
    status = a.status
    body = a.body
  } else {
    body = await r.blob()
  }
  if (status !== 200) {
    const e = await body.text().then(JSON.parse).catch(() => null)
    throw new ApiError(e?.error ?? `The radio answers with error ${status}`, status)
  }
  return body
}

// Saves a file of the radio on this computer. With a session the answer is
// checked first, then saved from memory. Errors are shown.
export const save = (path, name = '') => saveFile(path, name).catch(fail)

async function saveFile(path, name) {
  const a = document.createElement('a')
  if (!active()) {
    a.href = '/api/' + path
    a.download = name
    a.click()
    return
  }
  const sig = sign('GET', target(path))
  let r
  try { r = await fetch('/api/' + path, { cache: 'no-store', headers: { 'X-LinHT-Auth': sig } }) } catch { throw new ApiError('The radio does not answer', 0) }
  if (r.status === 401) return loggedOut()
  const f = await readSigned(r, tagOf(sig)).catch(e => { throw new ApiError(e.message, 0) })
  if (f.status !== 200) {
    const data = await f.body.text().then(JSON.parse).catch(() => null)
    throw new ApiError(data?.error ?? `The radio answers with error ${f.status}`, f.status)
  }
  const cd = f.header['Content-Disposition'] ?? ''
  const m = /filename\*?=(?:UTF-8'')?"?([^";]+)"?/i.exec(cd)
  a.href = URL.createObjectURL(f.body)
  a.download = name || (m ? decodeURIComponent(m[1]) : path.split(/[/?]/).filter(Boolean).at(-1))
  a.click()
  setTimeout(() => URL.revokeObjectURL(a.href), 60000)
}

// Sends a file. progress gets the part that is sent, 0 to 1. The result has
// cancel() and is a promise. With a session the file is read once before,
// for its SHA-256, which the signature covers.
export function upload(path, file, progress) {
  const x = new XMLHttpRequest()
  let sig = null, cancelled = false
  const p = new Promise((resolve, reject) => {
    x.upload.onprogress = e => { if (e.lengthComputable) progress(e.loaded / e.total, e.loaded) }
    x.onload = () => {
      let status = x.status, data
      const done = () => {
        if (status === 401) loggedOut()
        if (status >= 200 && status < 300) resolve(data)
        else reject(new ApiError(data?.error ?? `The radio answers with error ${status}`, status))
      }
      if (!sig || x.getResponseHeader('X-Linht-Framed') !== '1') { // only an error may come unsigned
        if (sig && status >= 200 && status < 300) return reject(new ApiError(new NotSigned().message, 0))
        try { data = JSON.parse(new TextDecoder().decode(x.response)) } catch {}
        return done()
      }
      try {
        if (x.getResponseHeader('X-Linht-Framed') !== '1') throw new NotSigned()
        const rec = new Records(tagOf(sig))
        const parts = rec.push(new Uint8Array(x.response))
        rec.finish()
        status = rec.head.status
        try { data = JSON.parse(new TextDecoder().decode(new Uint8Array(parts.flatMap(b => [...b])))) } catch {}
        done()
      } catch (e) { reject(new ApiError(e.message, 0)) }
    }
    x.onerror = () => reject(new ApiError('The connection broke off', 0))
    x.onabort = () => reject(new ApiError('The upload was cancelled', -1))
    const start = async () => {
      if (active()) sig = sign('PUT', target(path), await fileHash(file))
      if (cancelled) return x.onabort()
      x.open('PUT', '/api/' + path)
      x.responseType = 'arraybuffer'
      x.setRequestHeader('Content-Type', 'application/octet-stream')
      if (sig) x.setRequestHeader('X-LinHT-Auth', sig)
      x.send(file)
    }
    start().catch(e => reject(new ApiError(e.message, 0)))
  })
  p.cancel = () => { cancelled = true; x.abort() }
  return p
}

// A WebSocket, with signed messages after a login.
export function socket(path) {
  const url = `${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}`
  if (!active()) return new WebSocket(url + '/api/' + path)
  const u = signed(path)
  return new SignedSocket(url + u, u.slice(u.lastIndexOf('.') + 1))
}

// An event stream, with signed answers after a login.
export const events = path => active() ? new SignedEvents(path, sign) : new EventSource('/api/' + path)

export { signed }
