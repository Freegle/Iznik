import { ref, onBeforeUnmount } from 'vue'

const UNCONFIRMED_WAIT_MS = 60 * 1000

// The API's own message for a refusal, when it sent one.
export function apiMessage(e) {
  const m = e?.response?.data?.message
  return typeof m === 'string' && m.trim() ? m : null
}

// The API's refusals that mean the suggestion is finished: sent, discarded, dealt with, replaced or gone.
const FINISHED =
  /^(Already sent|Already discarded|Already dealt with|This suggestion was replaced|Suggestion not found)/

// The API's message when another volunteer has already dealt with this suggestion, or null. Any other refusal
// leaves it open: someone may be sending it right now and the forum may yet refuse, and a 404 can also mean
// the API has no such route.
export function finishedElsewhere(e) {
  const code = e?.response?.status
  if (code !== 409 && code !== 404) return null
  const message = apiMessage(e)
  return message && FINISHED.test(message) ? message : null
}

// Posts a reply to Discourse and keeps what came of it. post(text, force, newposts) makes the API call.
// onSent({queued, replyurl}) is called when it is posted, and onElsewhere(message) when another volunteer got
// there first. Both come after the button has been finished with, since they may take it off the page.
export function useForumReplySend(post, { onSent, onElsewhere }) {
  const result = ref(null)
  // Set for a minute after Discourse did not confirm a post, so Send is not pressed again straight away.
  const unconfirmedWait = ref(false)
  let waitTimer = null

  async function send(callback, text, force, newposts) {
    if (!text.trim()) {
      result.value = {
        sent: false,
        reason: 'error',
        message: 'Write a reply before sending.',
      }
      callback(false)
      return
    }

    try {
      result.value = (await post(text, force, newposts)) || {
        sent: false,
        reason: 'unconfirmed',
      }
      if (result.value.reason === 'unconfirmed') {
        unconfirmedWait.value = true
        clearTimeout(waitTimer)
        waitTimer = setTimeout(() => {
          unconfirmedWait.value = false
        }, UNCONFIRMED_WAIT_MS)
      }
      callback(!!result.value.sent)
      if (result.value.sent) {
        onSent({
          queued: !!result.value.queued,
          replyurl: result.value.replyurl || null,
        })
      }
    } catch (e) {
      // A 4xx rejects: another volunteer has usually dealt with it already.
      result.value = {
        sent: false,
        reason: 'error',
        message:
          apiMessage(e) ||
          'Could not send this reply. It may already have been dealt with. Reload the list to check.',
      }
      callback(false)
      const message = finishedElsewhere(e)
      if (message) onElsewhere(message)
    }
  }

  onBeforeUnmount(() => clearTimeout(waitTimer))

  return { result, unconfirmedWait, send }
}
