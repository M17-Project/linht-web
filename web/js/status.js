// Asks the radio every few seconds how it is, once for the whole page.
import { get } from './api.js'
import { every } from './ui.js'

const listeners = new Set()
let last = null, online, misses = 0

const timer = every(5000, async () => {
  try {
    last = await get('status')
    online = true
    misses = 0
  } catch {
    if (++misses < 2 && online) return // one lost answer is no news
    online = false
  }
  for (const f of listeners) f(last, online)
})

export const status = {
  get last() { return last },
  get online() { return online },
  refresh: () => timer.now(),
  listen(f) {
    listeners.add(f)
    if (online !== undefined) f(last, online)
    return () => listeners.delete(f)
  },
}
