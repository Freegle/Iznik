import { computed } from 'vue'
import { useReplyStore } from '~/stores/reply'
import { useMessageStore } from '~/stores/message'
import { useMe } from '~/composables/useMe'
import { action } from '~/composables/useClientLog'
import { trackConversion } from '~/composables/useTrackConversion'

// Sends in flight, by message id. The state machine re-enables Send after its processing timeout while a
// slow send may still be running; a second call joins the first rather than sending the text again.
const sendsInFlight = new Map()

export function useReplyToPost() {
  const replyStore = useReplyStore()
  const messageStore = useMessageStore()
  const { me } = useMe()

  const replyToSend = computed(() => {
    // This is here because we can arrive back at the site after a login which was triggered because we were
    // trying to reply.
    if (me.value) {
      const ret = {
        replyMsgId: replyStore.replyMsgId,
        replyMessage: replyStore.replyMessage,
        replyingAt: replyStore.replyingAt,
        replySource: replyStore.replySource,
        replyImageId: replyStore.replyImage?.id || null,
      }

      if (
        ret &&
        ret.replyingAt &&
        Date.now() - ret.replyingAt < 24 * 60 * 60 * 1000 &&
        ret.replyMessage &&
        ret.replyMsgId
      ) {
        // We have a fairly recent reply to send. Don't want to send old replies which somehow get stuck in
        // local storage.
        return ret
      }
    }

    return null
  })

  const replyToUser = computed(() => {
    if (replyToSend.value?.replyMsgId) {
      const msg = messageStore.byId(replyToSend.value.replyMsgId)

      if (msg && msg.fromuser) {
        return msg.fromuser
      }
    }

    return null
  })

  function replyToPost(chatButtonRef, noNavigate = false) {
    const msgId = replyToSend.value?.replyMsgId

    if (msgId && sendsInFlight.has(msgId)) {
      return sendsInFlight.get(msgId)
    }

    const sending = sendReply(chatButtonRef, noNavigate)

    if (msgId) {
      sendsInFlight.set(msgId, sending)
      const done = () => sendsInFlight.delete(msgId)
      sending.then(done, done)
    }

    return sending
  }

  async function sendReply(chatButtonRef, noNavigate) {
    // We have different buttons which display at different screen sizes. Which of those is visible and hence
    // clicked tells us whether we want to open this chat in a popup or not.
    console.log('Execute reply to post', JSON.stringify(replyToSend.value))

    if (replyToSend.value) {
      // Double-click can result in coming through here after the reply has been sent and cleared.

      const replySent = replyToSend.value.replyMsgId

      // They turned out to be the poster once they logged in. There is no chat with yourself, and a
      // reply left in the store is tried again on every page load for a day.
      if (replyToUser.value && replyToUser.value === me.value?.id) {
        replyStore.clearStoredReply()
        action('reply_to_own_post', { message_id: replySent })
        return null
      }

      // Create the chat and send the first message.

      console.log(
        'Now open chat',
        replyToSend.value.replyMessage,
        replyToSend.value.replyMsgId,
        replyToUser.value
      )

      // Open the chat, which will send the message and go to the chat. The chat will clear the store.
      if (!chatButtonRef) {
        console.error(
          'chatButtonRef is null — ChatButton component not mounted yet'
        )
        return null
      }

      const opened = await chatButtonRef.openChat(
        null,
        replyToSend.value.replyMessage,
        replyToSend.value.replyMsgId,
        false,
        noNavigate,
        replyToSend.value.replySource,
        replyToSend.value.replyImageId
      )

      // No chat means nothing was sent: keep the reply in the store rather than report it sent.
      if (opened === false) {
        return null
      }

      // Clear the store of any message to avoid repeatedly sending it.
      replyStore.replyMsgId = null
      replyStore.replyMessage = null
      replyStore.replyingAt = Date.now()
      replyStore.replySource = null
      replyStore.replyImage = null

      // Clear the composing draft for this item too.  The state-machine path
      // does this via clearReply() → clearDraft() in the COMPLETED transition,
      // but the page-load auto-send path in LayoutCommon goes straight through
      // here without a state machine.  Without this, a stale draft would be
      // restored the next time the user opens the reply pane for the same post,
      // potentially showing already-sent text and risking a duplicate send.
      if (replyStore.draftMsgId === replySent) {
        replyStore.clearDraft()
      }

      action('reply_to_post_success', {
        message_id: replySent,
      })

      // Success-point conversion event for Google Ads (taker engagement).
      trackConversion('Reply Sent', {
        message_id: replySent,
      })

      return replySent
    }

    // Log why replyToSend is null - helps diagnose "can't reply" issues.
    const replyAge = replyStore.replyingAt
      ? Date.now() - replyStore.replyingAt
      : null
    action('reply_to_post_null', {
      is_logged_in: !!me.value,
      has_reply_msg_id: !!replyStore.replyMsgId,
      has_reply_message: !!replyStore.replyMessage,
      has_replying_at: !!replyStore.replyingAt,
      reply_age_ms: replyAge,
      reply_stale: replyAge ? replyAge >= 24 * 60 * 60 * 1000 : null,
    })

    return null
  }

  return {
    replyToSend,
    replyToUser,
    replyToPost,
  }
}
