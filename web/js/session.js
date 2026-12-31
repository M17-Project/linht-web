// The session after a login over a network that is not USB (internal/auth
// describes it). Each request is signed with the session key, which is never
// sent: somebody who listens on a radio link can neither send a heard
// request again nor make one of their own. Over USB there is no session and
// nothing is signed.
import { hmac, sha256, hex, Hasher, Mac } from './sha256.js'

const NAME = 'linht-session' // id, key in hex, offset of the radio's clock in ms
const text = t => new TextEncoder().encode(t)
const bytes = h => new Uint8Array(h.match(/../g).map(x => parseInt(x, 16)))

let s = null
try { s = JSON.parse(localStorage.getItem(NAME)) } catch {}
let key = s ? bytes(s.key) : null
let macs = key ? new Mac(key) : null

export function keep(id, sessionKey, offset) {
  s = { id, key: hex(sessionKey), offset }
  key = sessionKey
  macs = new Mac(key)
  localStorage.setItem(NAME, JSON.stringify(s))
}

export function forget() {
  s = key = macs = null
  localStorage.removeItem(NAME)
}

// HMAC(key of the password, "session " + nonce), as SessionKey() in Go
export const sessionKey = (k, nonce) => hmac(k, text('session ' + nonce))

// the path and query as the browser sends them
export function target(path) {
  const u = new URL('/api/' + path, location.origin)
  return u.pathname + u.search
}

export const active = () => !!s

// the value of X-LinHT-Auth, or null without a session. body: the text that
// is sent ('' for none), or the SHA-256 of a file as bytes.
export function sign(method, path, body = '') {
  if (!s) return null
  const t = String(Math.round(Date.now() + s.offset))
  const rnd = hex(crypto.getRandomValues(new Uint8Array(8)))
  const b = 'b' + hex(typeof body === 'string' ? sha256(text(body)) : body)
  const mac = hex(hmac(key, text([method, path, t, rnd, b].join('\n'))))
  return [s.id, t, rnd, b, mac].join('.')
}

// a URL with the signature as its last parameter, for WebSockets, event
// streams and downloads. Make it just before it is used: it is good for a
// minute and once.
export function signed(path) {
  const p = target(path), sig = sign('GET', p)
  return sig ? p + (p.includes('?') ? '&' : '?') + 'auth=' + sig : p
}

// the MAC of a request, which its answer and its WebSocket are bound to
export const tagOf = sig => sig.slice(sig.lastIndexOf('.') + 1)

// SHA-256 of a file, read in pieces of 4 MiB
export async function fileHash(file) {
  const h = new Hasher()
  for (let o = 0; o < file.size; o += 4 << 20) h.update(new Uint8Array(await file.slice(o, o + (4 << 20)).arrayBuffer()))
  return h.digest()
}

export class NotSigned extends Error {
  constructor() { super('The answer of the radio is not signed: it was changed on its way') }
}

// Reads the signed records of an answer (internal/auth/framed.go) as they
// come: push() gives the data of the records that are complete. The first
// record is the status and the headers, then data, then the end.
export class Records {
  constructor(tag) { this.tag = tag; this.n = 0; this.buf = new Uint8Array(0); this.head = null; this.ended = false }
  push(chunk) {
    const b = new Uint8Array(this.buf.length + chunk.length)
    b.set(this.buf); b.set(chunk, this.buf.length)
    const out = []
    let o = 0
    while (b.length - o >= 5) {
      const kind = String.fromCharCode(b[o]), len = new DataView(b.buffer, o + 1, 4).getUint32(0)
      if (b.length - o < 5 + len + 32) break
      const data = b.subarray(o + 5, o + 5 + len), got = b.subarray(o + 5 + len, o + 5 + len + 32)
      const want = macs.sum(text(`r\n${this.tag}\n${this.n}\n${kind}\n`), data)
      if (this.ended || got.some((x, i) => x !== want[i]) || (this.n === 0) !== (kind === 'h')) throw new NotSigned()
      this.n++
      if (kind === 'h') this.head = JSON.parse(new TextDecoder().decode(data))
      else if (kind === 'd') out.push(data.slice())
      else if (kind === 'e') this.ended = true
      else throw new NotSigned()
      o += 5 + len + 32
    }
    this.buf = b.slice(o)
    return out
  }
  // all of it is there
  finish() { if (!this.ended || this.buf.length) throw new NotSigned() }
}

// the whole answer: status, headers and the body as bytes
export async function readSigned(r, tag) {
  if (r.headers.get('X-Linht-Framed') !== '1') throw new NotSigned()
  const rec = new Records(tag)
  const parts = rec.push(new Uint8Array(await r.arrayBuffer()))
  rec.finish()
  return { status: rec.head.status, header: rec.head.header, body: new Blob(parts) }
}

// A WebSocket whose messages are signed (internal/auth/socket.go): the same
// properties as a WebSocket, as far as the apps use them.
export class SignedSocket {
  constructor(url, tag) {
    this.tag = tag; this.sent = 0; this.got = 0
    this.ws = new WebSocket(url)
    this.ws.binaryType = 'arraybuffer'
    this.binaryType = 'blob'
    this.ws.onopen = e => this.onopen?.(e)
    this.ws.onclose = e => this.onclose?.(e)
    this.ws.onerror = e => this.onerror?.(e)
    this.ws.onmessage = e => {
      const textual = typeof e.data === 'string'
      let mac, data
      if (textual) { mac = e.data.slice(0, 64); data = e.data.slice(64) } else { const b = new Uint8Array(e.data); mac = hex(b.subarray(0, 32)); data = b.slice(32) }
      const want = hex(this.mac('s', this.got, textual, textual ? text(data) : data))
      if (mac !== want) { this.ws.close(1008, 'not signed'); this.onerror?.(new NotSigned()); return }
      this.got++
      const payload = textual ? data : this.binaryType === 'arraybuffer' ? data.buffer : new Blob([data])
      this.onmessage?.({ data: payload })
    }
  }
  mac(side, n, textual, data) { return macs.sum(text(`ws\n${this.tag}\n${side}\n${n}\n${textual ? 't' : 'b'}\n`), data) }
  get readyState() { return this.ws.readyState }
  send(d) {
    if (typeof d === 'string') {
      this.ws.send(hex(this.mac('c', this.sent++, true, text(d))) + d)
    } else {
      const b = d instanceof Uint8Array ? d : new Uint8Array(d.buffer ?? d)
      const out = new Uint8Array(32 + b.length)
      out.set(this.mac('c', this.sent++, false, b)); out.set(b, 32)
      this.ws.send(out)
    }
  }
  close(code, reason) { this.ws.close(code, reason) }
}

// An event stream over signed answers, as an EventSource: onopen, onerror,
// addEventListener(name), close(). It starts again 3 s after it broke off.
export class SignedEvents {
  constructor(path, sign) {
    this.path = path; this.sign = sign; this.on = {}; this.closed = false
    this.start()
  }
  addEventListener(name, f) { (this.on[name] ??= []).push(f) }
  close() { this.closed = true; this.abort?.abort() }
  async start() {
    if (this.closed) return
    this.abort = new AbortController()
    try {
      const sig = this.sign('GET', target(this.path))
      const r = await fetch('/api/' + this.path, { cache: 'no-store', headers: { 'X-LinHT-Auth': sig }, signal: this.abort.signal })
      if (r.headers.get('X-Linht-Framed') !== '1') throw new NotSigned()
      const rec = new Records(tagOf(sig)), reader = r.body.getReader(), dec = new TextDecoder()
      let textBuf = '', opened = false
      for (;;) {
        const { value, done } = await reader.read()
        if (done) break
        for (const d of rec.push(value)) {
          if (!opened) { opened = true; if (rec.head.status !== 200) throw new Error(rec.head.status); this.onopen?.() }
          textBuf += dec.decode(d, { stream: true })
          let k
          while ((k = textBuf.indexOf('\n\n')) >= 0) {
            const blockText = textBuf.slice(0, k); textBuf = textBuf.slice(k + 2)
            let name = 'message', data = []
            for (const line of blockText.split('\n')) {
              if (line.startsWith('event:')) name = line.slice(6).trim()
              else if (line.startsWith('data:')) data.push(line.slice(5).replace(/^ /, ''))
            }
            if (data.length) for (const f of this.on[name] ?? []) f({ data: data.join('\n') })
          }
        }
        if (!opened && rec.head) { opened = true; if (rec.head.status !== 200) throw new Error(rec.head.status); this.onopen?.() }
      }
      rec.finish()
    } catch (e) {
      if (this.closed) return
      if (e instanceof NotSigned) console.error(e.message)
    }
    if (this.closed) return
    this.onerror?.()
    setTimeout(() => this.start(), 3000)
  }
}
