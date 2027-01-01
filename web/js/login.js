// The login over networks other than USB. The password is not sent: the
// page proves that it knows it, as internal/auth describes.
import { pbkdf2, proof, normal } from './sha256.js'
import { keep, forget, sign, target, sessionKey } from './session.js'

const $ = s => document.querySelector(s)
const say = (text, bad = false) => { $('#message').textContent = text; $('#message').className = bad ? 'bad' : 'muted' }

async function call(method, path, body) {
  const sent = body && JSON.stringify(body)
  const headers = body ? { 'Content-Type': 'application/json' } : {}
  const sig = sign(method, target(path), sent ?? '')
  if (sig) headers['X-LinHT-Auth'] = sig
  const r = await fetch('/api/' + path, { method, cache: 'no-store', headers, body: sent })
  const data = await r.json().catch(() => null)
  if (!r.ok) throw new Error(data?.error ?? `The radio answers with error ${r.status}`)
  return data
}

// over USB, or still logged in: nothing to do here
call('GET', 'auth').then(a => { if (a.in) location.replace('/') }).catch(() => {})

$('#login').onsubmit = async e => {
  e.preventDefault()
  const go = $('#go')
  if (go.disabled) return
  go.disabled = true
  try {
    say('Checking')
    const c = await call('POST', 'auth/challenge')
    await new Promise(r => setTimeout(r, 20)) // let the message show first
    const key = pbkdf2(normal($('#password').value), c.salt, c.rounds)
    forget()
    const t0 = Date.now()
    const s = await call('POST', 'auth/login', { nonce: c.nonce, proof: proof(key, c.nonce) })
    keep(s.session, sessionKey(key, c.nonce), s.time - (t0 + Date.now()) / 2)
    location.replace('/')
  } catch (err) {
    say(err instanceof TypeError ? 'The radio does not answer' : err.message, true)
    $('#password').select()
  } finally {
    go.disabled = false
  }
}
