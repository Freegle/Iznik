// Signing in draws the whole page again, so the confirm page that sends a key may not be the one that
// is showing when the answer comes. Each key is sent once for each member, and whichever page is showing
// gets that answer. Sending it again would say that it has already been used.
export const keysSent = new Map()

export function confirmEmailKey(authStore, key, userid) {
  const id = `${userid} ${key}`

  if (!keysSent.has(id)) {
    const answer = authStore.saveAndGet({ key })
    keysSent.set(id, answer)
    // One that failed may be tried again.
    answer.catch(() => keysSent.delete(id))
  }

  return keysSent.get(id)
}
