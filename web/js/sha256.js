// SHA-256, HMAC and PBKDF2 for the login. Browsers have them in
// crypto.subtle only on https and localhost, and the radio serves http.
const K = new Uint32Array([
  0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
  0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
  0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
  0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
  0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
  0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
  0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
  0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2])
const IV = [0x6a09e667, 0xbb67ae85, 0x3c6ef372, 0xa54ff53a, 0x510e527f, 0x9b05688c, 0x1f83d9ab, 0x5be0cd19]
const W = new Uint32Array(64)

// one block of 16 words into the state s
function block(s, m) {
  for (let i = 0; i < 16; i++) W[i] = m[i]
  for (let i = 16; i < 64; i++) {
    const a = W[i - 15], b = W[i - 2]
    const s0 = (a >>> 7 | a << 25) ^ (a >>> 18 | a << 14) ^ a >>> 3
    const s1 = (b >>> 17 | b << 15) ^ (b >>> 19 | b << 13) ^ b >>> 10
    W[i] = W[i - 16] + s0 + W[i - 7] + s1
  }
  let [a, b, c, d, e, f, g, h] = s
  for (let i = 0; i < 64; i++) {
    const t1 = h + ((e >>> 6 | e << 26) ^ (e >>> 11 | e << 21) ^ (e >>> 25 | e << 7)) + (e & f ^ ~e & g) + K[i] + W[i] | 0
    const t2 = ((a >>> 2 | a << 30) ^ (a >>> 13 | a << 19) ^ (a >>> 22 | a << 10)) + (a & b ^ a & c ^ b & c) | 0
    h = g; g = f; f = e; e = d + t1 | 0; d = c; c = b; b = a; a = t1 + t2 | 0
  }
  s[0] += a; s[1] += b; s[2] += c; s[3] += d; s[4] += e; s[5] += f; s[6] += g; s[7] += h
}

// the state after the bytes, which start at byte count done of the message
function hash(bytes, s = new Uint32Array(IV), done = 0) {
  const n = bytes.length, total = done + n
  const padded = new Uint8Array((n + 9 + 63) & ~63)
  padded.set(bytes)
  padded[n] = 0x80
  const v = new DataView(padded.buffer)
  v.setUint32(padded.length - 8, Math.floor(total / 0x20000000))
  v.setUint32(padded.length - 4, total * 8 >>> 0)
  const m = new Uint32Array(16)
  for (let o = 0; o < padded.length; o += 64) {
    for (let i = 0; i < 16; i++) m[i] = v.getUint32(o + 4 * i)
    block(s, m)
  }
  return s
}

const bytesOf = s => {
  const out = new Uint8Array(32), v = new DataView(out.buffer)
  for (let i = 0; i < 8; i++) v.setUint32(4 * i, s[i])
  return out
}
const text = t => new TextEncoder().encode(t)
export const hex = b => Array.from(b, x => x.toString(16).padStart(2, '0')).join('')

export const sha256 = bytes => bytesOf(hash(bytes))

// the states after the inner and the outer pad of a key: HMAC then needs
// only the message
function pads(key) {
  if (key.length > 64) key = sha256(key)
  const ipad = new Uint8Array(64).fill(0x36), opad = new Uint8Array(64).fill(0x5c)
  key.forEach((b, i) => { ipad[i] ^= b; opad[i] ^= b })
  const si = new Uint32Array(IV), so = new Uint32Array(IV), m = new Uint32Array(16)
  const load = (p, s) => { const v = new DataView(p.buffer); for (let i = 0; i < 16; i++) m[i] = v.getUint32(4 * i); block(s, m) }
  load(ipad, si); load(opad, so)
  return [si, so]
}

const mac = ([si, so], msg) => bytesOf(hash(bytesOf(hash(msg, new Uint32Array(si), 64)), new Uint32Array(so), 64))

export const hmac = (key, msg) => mac(pads(key), msg)

// one HMAC of a 32-byte message u (8 words) into out: two blocks, the
// padding is always the same (64 + 32 bytes = 768 bits)
const M = new Uint32Array(16), S = new Uint32Array(8)
function mac32(si, so, u, out) {
  S.set(si); M.set(u); M[8] = 0x80000000; M.fill(0, 9, 15); M[15] = 768
  block(S, M)
  out.set(so); M.set(S)
  block(out, M)
}

// PBKDF2-HMAC-SHA256 with 32 bytes of output, as Key() in internal/auth
export function pbkdf2(password, salt, rounds) {
  const p = pads(text(password))
  const first = mac(p, new Uint8Array([...text(salt), 0, 0, 0, 1]))
  const v = new DataView(first.buffer), u = new Uint32Array(8)
  for (let i = 0; i < 8; i++) u[i] = v.getUint32(4 * i)
  const t = u.slice()
  for (let i = 1; i < rounds; i++) {
    mac32(p[0], p[1], u, u)
    for (let j = 0; j < 8; j++) t[j] ^= u[j]
  }
  return bytesOf(t)
}

// what the radio checks: HMAC(key, nonce) in hex
export const proof = (key, nonce) => hex(hmac(key, text(nonce)))

// spaces and dashes do not count, as Normal() in internal/auth
export const normal = p => p.replace(/[- \t]/g, '')

// SHA-256 of data that comes in pieces, for the uploads
export class Hasher {
  constructor() { this.s = new Uint32Array(IV); this.rest = new Uint8Array(0); this.done = 0 }
  update(bytes) {
    let data = bytes
    if (this.rest.length) { data = new Uint8Array(this.rest.length + bytes.length); data.set(this.rest); data.set(bytes, this.rest.length) }
    const full = data.length & ~63, v = new DataView(data.buffer, data.byteOffset), m = new Uint32Array(16)
    for (let o = 0; o < full; o += 64) {
      for (let i = 0; i < 16; i++) m[i] = v.getUint32(o + 4 * i)
      block(this.s, m)
    }
    this.done += full
    this.rest = data.slice(full)
  }
  digest() { return bytesOf(hash(this.rest, new Uint32Array(this.s), this.done)) }
}

// HMAC with one key for many messages, each given in parts
export class Mac {
  constructor(key) { this.p = pads(key) }
  sum(...parts) {
    const n = parts.reduce((a, b) => a + b.length, 0), msg = new Uint8Array(n)
    let o = 0
    for (const b of parts) { msg.set(b, o); o += b.length }
    return mac(this.p, msg)
  }
}
