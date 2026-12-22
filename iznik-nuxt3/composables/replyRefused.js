// A 403 "User banned from group" on a reply send or a bulk interest is the server refusing this
// member's reply because of a ban (the page was loaded before the ban, or it would not offer the
// reply). Only that message counts, so the other 403s keep their own handling.
export function isReplyRefusedError(error) {
  if (!error) return false
  const status = error.status || error.response?.status
  if (status !== 403) return false
  const body = error.response?.data ?? error.data ?? ''
  const bodyText = typeof body === 'string' ? body : JSON.stringify(body || '')
  return `${error.message || ''} ${bodyText}`.includes('User banned from group')
}

export const REPLY_REFUSED_SENTENCE = "You can't reply to this post."

// The reply gate closed without an answer. The reply is kept and the next send asks again.
export const GATE_DISMISSED_SENTENCE =
  "Your reply hasn't been sent. To send it, press Send and check one post for us first."
