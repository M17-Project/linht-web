// Requests to the radio.
export class ApiError extends Error {
  constructor(message, status, data) {
    super(message)
    this.status = status
    this.data = data
  }
}

export const query = o => '?' + new URLSearchParams(o)

export async function api(method, path, body, timeout = method === 'GET' ? 15000 : 90000) {
  const file = body instanceof Blob // sent as it is
  let r
  try {
    r = await fetch('/api/' + path, {
      method,
      cache: 'no-store',
      signal: AbortSignal.timeout(timeout),
      headers: body === undefined ? {} : { 'Content-Type': file ? 'application/octet-stream' : 'application/json' },
      body: body === undefined || file ? body : JSON.stringify(body),
    })
  } catch (e) {
    throw new ApiError(e.name === 'TimeoutError' ? 'The radio takes too long to answer' : 'The radio does not answer', 0)
  }
  const data = await r.json().catch(() => null)
  if (!r.ok) throw new ApiError(data?.error ?? `The radio answers with error ${r.status}`, r.status, data?.data)
  return data
}

export const get = path => api('GET', path)

// Saves a file of the radio on this computer.
export function save(path) {
  const a = document.createElement('a')
  a.href = '/api/' + path
  a.download = ''
  a.click()
}

// Sends a file. progress gets the part that is sent, 0 to 1. The result has
// cancel() and is a promise.
export function upload(path, file, progress) {
  const x = new XMLHttpRequest()
  const p = new Promise((resolve, reject) => {
    x.upload.onprogress = e => { if (e.lengthComputable) progress(e.loaded / e.total, e.loaded) }
    x.onload = () => {
      let data
      try { data = JSON.parse(x.responseText) } catch {}
      if (x.status >= 200 && x.status < 300) resolve(data)
      else reject(new ApiError(data?.error ?? `The radio answers with error ${x.status}`, x.status))
    }
    x.onerror = () => reject(new ApiError('The connection broke off', 0))
    x.onabort = () => reject(new ApiError('The upload was cancelled', -1))
  })
  x.open('PUT', '/api/' + path)
  x.setRequestHeader('Content-Type', 'application/octet-stream')
  x.send(file)
  p.cancel = () => x.abort()
  return p
}

export const socket = path => new WebSocket(`${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}/api/${path}`)
