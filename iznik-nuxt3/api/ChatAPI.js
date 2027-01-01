import BaseAPI from '@/api/BaseAPI'

export default class ChatAPI extends BaseAPI {
  fetchMessages(chatid, params = {}) {
    return this.$getv2(`/chat/${chatid}/message`, params)
  }

  async unseenCountMT() {
    const { count } = await this.$getv2('/chatrooms', {
      count: true,
      chattypes: ['User2Mod', 'Mod2Mod'],
    })
    return count
  }

  allSeen() {
    return this.$postv2('/chatrooms', { action: 'AllSeen' })
  }

  async fetchReviewChatsMT(params) {
    return await this.$getv2(`/chatmessages`, params)
  }

  async listChatsMT(params) {
    return await this.$getv2('/chat/rooms', params)
  }

  async listChats(since, search, keepChat, logError) {
    return await this.$getv2(
      '/chat',
      {
        since,
        search,
        keepChat,
        chattypes: ['User2User', 'User2Mod'],
      },
      logError,
      { query: { includeClosed: true } }
    )
  }

  fetchChat(chatid, logError) {
    return this.$getv2('/chat/' + chatid, {}, logError)
  }

  markRead(chatid, lastmsg, allowback) {
    return this.$postv2('/chatrooms', {
      id: chatid,
      lastmsgseen: lastmsg,
      allowback,
    })
  }

  deleteMessage(messageId) {
    return this.$delv2('/chatmessages', undefined, true, {
      query: { id: messageId },
    })
  }

  openChat(params, logError) {
    return this.$putv2('/chat/rooms', params, logError)
  }

  async send(data) {
    // The server refuses to attach one uploaded image to a second message (409 "Image already
    // used"). The earlier send is the message the chat shows and stores/chat.js treats the
    // repeat as sent, so keep that one response out of Sentry.
    return await this.$postv2(
      '/chat/' + data.roomid + '/message',
      data,
      (body) => !(data?.imageid && body?.message === 'Image already used')
    )
  }

  // Moderation actions on chat messages (approve, reject, hold, release, redact).
  // Different from send() which creates new messages.
  async sendMT(data) {
    return await this.$postv2('/chatmessages', data)
  }

  nudge(chatid) {
    return this.$postv2('/chatrooms', {
      id: chatid,
      action: 'Nudge',
    })
  }

  // Answer a Freegle prompt - one of the tappable options on a type='Prompt'
  // message. The server applies whatever the answer means (e.g. setting the
  // post's deadline) as well as recording it, so there is nothing to patch here
  // afterwards.
  answerPrompt(chatid, chatmsgid, answer) {
    return this.$postv2(`/chat/${chatid}/message/${chatmsgid}/prompt`, {
      answer,
    })
  }

  hideChat(chatid) {
    return this.$postv2('/chatrooms', { id: chatid, status: 'Closed' })
  }

  blockChat(chatid) {
    return this.$postv2('/chatrooms', { id: chatid, status: 'Blocked' })
  }

  unHideChat(chatid) {
    return this.$postv2('/chatrooms', { id: chatid, status: 'Online' })
  }

  rsvp(id, chatid, value) {
    return this.$patchv2('/chatmessages', {
      roomid: chatid,
      id,
      replyexpected: value,
    })
  }

  typing(chatid) {
    return this.$postv2('/chatrooms', { id: chatid, action: 'Typing' })
  }

  // Queues the referral: Support gets one mail, from the community's volunteers address.
  referToSupport(chatid, reason) {
    const data = { id: chatid, action: 'ReferToSupport' }
    if (reason) data.reason = reason
    return this.$postv2('/chatrooms', data)
  }

  commonGroups(chatid) {
    return this.$getv2('/chat/' + chatid + '/commongroups')
  }

  reportNoGroup(chatid, reason, comment) {
    return this.$postv2('/chatrooms', {
      id: chatid,
      action: 'ReportNoGroup',
      reason,
      comment,
    })
  }
}
