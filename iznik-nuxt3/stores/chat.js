import { defineStore } from 'pinia'
import dayjs from 'dayjs'
import api from '~/api'
import { useAuthStore } from '~/stores/auth'
import { useGroupStore } from '~/stores/group'
import { useMessageStore } from '~/stores/message'
import { useMiscStore } from '~/stores/misc'
import { useUserStore } from '~/stores/user'

// A chat send goes through useFetchRetry, which retries the POST on a network
// error or a 5xx - neither of which proves the write failed. If the original
// POST actually reached the server but its response was lost, the retry inserts
// a SECOND, genuinely-persisted chat_messages row (different id, identical
// content). The batch `cleanup:chat-duplicates` cron removes one eventually, but
// until then the sender briefly sees two copies of their message (Discourse
// 9913). We filter these out on read so the duplicate never shows.
//
// A duplicate is the SAME author with byte-identical CONTENT - not just the
// message text: the type, refmsgid, refchatid, imageid, addressid and modnote
// must all match too, so two genuinely-different messages that happen to share
// text are never merged. We also require the rows to be within the retry window
// of each other, so a member deliberately repeating a message much later is left
// alone. The `sending` guard means a member can't interleave their own messages
// during a retry; only the other party's message can fall between the two rows,
// so we scan back over recently-kept messages (bounded by the window) rather than
// only comparing adjacent ones.
const DUP_WINDOW_MS = 15 * 1000

// Counts fetchReviewChatsMT calls, so a load overtaken by a newer one can tell.
let reviewFetchSeq = 0

// Per chat: how many message fetches have started, and the newest one whose answer was kept. A
// fetch that comes back after a newer one has been kept is older data and is not stored.
const messageFetchStarted = {}
const messageFetchKept = {}

// The timer of the next chat poll. The layout starts a poll each time it is mounted, so a second
// start must replace the pending timer rather than add a second loop.
let chatPollTimer = null
let moderatorCountTimer = null

// The list answer carries the unread count and status, which change without the last message
// changing: a chat read on another device, or one blocked here. Replace the stored entry when any
// of them differs, and leave an identical one alone to avoid reactivity churn.
function listEntryChanged(existing, listed) {
  return (
    !existing ||
    existing.lastdate !== listed.lastdate ||
    existing.unseen !== listed.unseen ||
    existing.status !== listed.status
  )
}

// The load of the next review page in progress, so a second request for it joins this one.
let reviewMoreInFlight = null

function chatMessageContentKey(m) {
  return JSON.stringify([
    m.userid ?? null,
    m.type ?? '',
    m.message ?? '',
    m.refmsgid ?? null,
    m.refchatid ?? null,
    m.imageid ?? null,
    m.addressid ?? null,
    m.modnote ?? false,
  ])
}

export function dedupeRetriedChatMessages(messages) {
  if (!Array.isArray(messages) || messages.length < 2) return messages
  const out = []
  for (const m of messages) {
    const mDate = new Date(m.date).getTime()
    const key = chatMessageContentKey(m)
    let dup = false
    // A retry duplicate must be within the retry window, so we can only dedupe
    // when both rows have a valid timestamp. A message with a missing/invalid
    // date is never treated as a duplicate (keep both).
    if (!Number.isNaN(mDate)) {
      // messages arrive oldest-first, so walk back only while inside the window.
      for (let j = out.length - 1; j >= 0; j--) {
        const kDate = new Date(out[j].date).getTime()
        if (Number.isNaN(kDate)) continue
        if (mDate - kDate > DUP_WINDOW_MS) break
        if (chatMessageContentKey(out[j]) === key) {
          dup = true
          break
        }
      }
    }
    if (!dup) out.push(m)
  }
  return out
}

export const useChatStore = defineStore('chat', {
  state: () => ({
    list: [],
    listByChatId: {},
    listByChatMessageId: {},
    messages: {},
    searchSince: null,
    showContactDetailsAskModal: false,
    showClosed: false,
    currentChatMT: null,
    lastSearchMT: null,
    currentCountMT: 0,
    // Where the next page of the chat review queue starts: { id, wider } from the last page, or null
    // when there is no more.
    reviewContext: null,
  }),
  actions: {
    clear() {
      this.list = []
      this.listByChatId = {}
      this.listByChatMessageId = {}
      this.messages = {}
      this.searchSince = null
      this.showContactDetailsAskModal = false
      this.currentChatMT = null
      this.lastSearchMT = null
      this.reviewContext = null
    },
    init(config) {
      this.config = config
      this.route = useRoute()
    },
    async listChatsMT(params, selectedChatId) {
      params = params || {
        chattypes: ['User2Mod', 'Mod2Mod'],
        search: params && params.search ? params.search : null,
      }
      params.summary = true

      this.lastSearchMT = params.search

      try {
        // let current = null

        // We might have a current chat selected.  We want to make sure that we don't lose it.  This can happen if
        // we search for an old chat that we wouldn't normally return.
        // const chatid = parseInt(this.currentChatMT)
        // current = chatid && this.list[chatid] ? this.list[chatid] : null

        const { chatrooms } = await api(this.config).chat.listChatsMT(params)
        this.list = chatrooms
        chatrooms.forEach((c) => {
          // If we already have the chat with this date then don't set it - this avoids reactivity causing a slew of
          // component updates for no good reason.
          if (listEntryChanged(this.listByChatId[c.id], c)) {
            this.listByChatId[c.id] = c
          }
        })

        if (selectedChatId) {
          try {
            const chatroom = await api(this.config).chat.fetchChat(
              selectedChatId,
              false
            )
            if (chatroom) {
              this.listByChatId[chatroom.id] = {
                ...this.listByChatId[chatroom.id],
                ...chatroom,
              }
            }
          } catch (e) {
            console.error(
              'listChatsMT selectedChatId fetch failed',
              selectedChatId,
              e
            )
          }
        }
      } catch (e) {
        // This happens a lot on mobile when the network is flaky.  It's not necessarily an end-user visible error,
        // so there is no point letting it ripple up to Sentry.
        if (!params.noerror) {
          throw e
        }
      }
    },
    async fetchLatestChatsMT() {
      try {
        const authStore = useAuthStore()
        const me = authStore.user

        if (me && me.id) {
          const newCount = await api(this.config).chat.unseenCountMT()

          if (newCount !== this.currentCountMT) {
            // Always update the badge count, even during a search.
            this.currentCountMT = newCount

            // Only refresh the chat list if we're not in a search, to avoid
            // overwriting search results.
            if (!this.lastSearchMT) {
              this.listChatsMT({
                chattypes: ['User2Mod', 'Mod2Mod'],
                summary: true,
                noerror: true,
              })
            }
          }
        }
      } catch (e) {
        console.log('Error fetching latest chats', e)
      }

      // Continuously check for updated chats. Would be nice if this was event driven instead but requires server work.
      // No need to clear the timeout. The try/catch ensures we always reach this point.
      if (moderatorCountTimer) clearTimeout(moderatorCountTimer)
      moderatorCountTimer = setTimeout(this.fetchLatestChatsMT, 30000)
    },
    async fetchReviewChatsMT(id, params) {
      // The review page reloads whenever its count rises, so a second load can
      // start while this one is still waiting. That load clears the store, and
      // if this one then wrote its list, its ids would no longer resolve in the
      // cleared listByChatMessageId and every review card would get an
      // undefined message. A load that has been superseded stops at each await.
      const seq = ++reviewFetchSeq
      this.clear()
      const { chatmessages, context } = await api(
        this.config
      ).chat.fetchReviewChatsMT(params)
      if (seq !== reviewFetchSeq) return
      const deduped = await this.takeInReviewMessages(chatmessages, seq)
      if (deduped === null) return
      this.reviewContext = context?.id ? context : null
      this.messages[id] = deduped
    },
    // Loads the page of the review queue after the last one and adds it to the list. Returns how
    // many messages it added (0 when there is no more), or null when a full reload overtook it. A
    // second call while one is loading joins it rather than asking for the same page again.
    fetchMoreReviewChatsMT(id) {
      if (!reviewMoreInFlight) {
        reviewMoreInFlight = this.loadNextReviewPage(id).finally(() => {
          reviewMoreInFlight = null
        })
      }
      return reviewMoreInFlight
    },
    async loadNextReviewPage(id) {
      const ctx = this.reviewContext
      if (!ctx?.id) return 0
      const seq = reviewFetchSeq
      const { chatmessages, context } = await api(
        this.config
      ).chat.fetchReviewChatsMT({ context: ctx.id, contextwider: !!ctx.wider })
      if (seq !== reviewFetchSeq) return null
      const fresh = await this.takeInReviewMessages(chatmessages, seq)
      if (fresh === null) return null
      const existing = this.messages[id] || []
      const seen = new Set(existing.map((m) => m.id))
      const added = fresh.filter((m) => !seen.has(m.id))
      this.messages[id] = [...existing, ...added]
      this.reviewContext = context?.id ? context : null
      return added.length
    },
    // Stores a page of review messages and attaches their users and groups. Returns the messages,
    // or null when a newer full load has started meanwhile.
    async takeInReviewMessages(messages, seq) {
      messages = messages || []
      const deduped = [] // Chat review seems to have duplicate message id so only save last

      const messageStore = useMessageStore()
      messages.forEach((m) => {
        const foundIndex = deduped.findIndex((m2) => m2.id === m.id)
        if (foundIndex === -1) deduped.push(m)
        else deduped[foundIndex] = m

        if (m.refmsg) {
          m.refmsgid = m.refmsg.id
          messageStore.fetch(m.refmsg.id, true)
        }
        // Merge rather than overwrite — preserves icon and other fields
        // from the listing that the message response doesn't include (#327).
        this.listByChatId[m.chatid] = {
          ...this.listByChatId[m.chatid],
          ...m.chatroom,
        }
        this.listByChatMessageId[m.id] = m
      })

      // V2 pattern: fetch user and group details by ID, then attach to messages.
      const userStore = useUserStore()
      const groupStore = useGroupStore()

      const userIds = new Set()
      const groupIds = new Set()

      for (const m of deduped) {
        if (m.fromuserid) userIds.add(m.fromuserid)
        if (m.touserid) userIds.add(m.touserid)
        if (m.groupid) groupIds.add(m.groupid)
        if (m.groupidfrom) groupIds.add(m.groupidfrom)
      }

      await Promise.all([
        ...[...userIds].map((uid) => userStore.fetch(uid)),
        ...[...groupIds].map((gid) => groupStore.fetch(gid)),
      ])
      if (seq !== reviewFetchSeq) return null

      for (const m of deduped) {
        if (m.fromuserid) {
          m.fromuser = userStore.list[m.fromuserid] || null
        }
        if (m.touserid) {
          m.touser = userStore.list[m.touserid] || null
        }
        if (m.groupid) {
          m.group = groupStore.get(m.groupid) || null
        }
        if (m.groupidfrom) {
          m.groupfrom = groupStore.get(m.groupidfrom) || null
        }
      }

      return deduped
    },
    removeMessageMT(chatid, id) {
      const foundix = this.messages[chatid].findIndex((m) => m.id === id)
      console.log('removeMessageMT', foundix)
      if (foundix !== -1) delete this.messages[chatid][foundix]
    },
    async fetchChats(search, logError, keepChat) {
      let since = null

      if (this.searchSince) {
        since = dayjs(this.searchSince).toISOString()
      }

      let chats
      const miscStore = useMiscStore() // MT
      if (miscStore.modtools) {
        const { chatrooms } = await api(this.config).chat.listChatsMT({
          chattypes: ['User2Mod', 'Mod2Mod'],
        })
        chats = chatrooms
      } else {
        chats = await api(this.config).chat.listChats(
          since,
          search,
          keepChat,
          logError
        )
      }
      if (!chats) return

      this.list = chats

      chats.forEach((c) => {
        // If we already have the chat with this date then don't set it - this avoids reactivity causing a slew of
        // component updates for no good reason.
        if (listEntryChanged(this.listByChatId[c.id], c)) {
          this.listByChatId[c.id] = c
        }
      })
    },
    async fetchChat(id) {
      if (id > 0) {
        try {
          const chat = await api(this.config).chat.fetchChat(id, false)
          if (chat) {
            // Merge to preserve any existing data (e.g. from listing).
            this.listByChatId[id] = {
              ...this.listByChatId[id],
              ...chat,
            }
            // If this chat isn't in the list (e.g. too old to appear in fetchChats
            // results), add it so it can be rendered in the chat list panel.
            if (!this.list.find((c) => c.id === id)) {
              this.list.push(chat)
            }
          }
        } catch (e) {
          if (e?.response?.status === 404) {
            // Chat was deleted — remove stale reference.
            console.log('Chat 404, removing stale reference', id)
            delete this.listByChatId[id]
          } else {
            throw e
          }
        }
      }
    },
    async fetchMessages(id, force) {
      let messages = []
      const miscStore = useMiscStore() // MT
      const params = miscStore.modtools ? { modtools: true } : {}
      const started = (messageFetchStarted[id] =
        (messageFetchStarted[id] || 0) + 1)
      messages = await api(this.config).chat.fetchMessages(id, params)

      // A newer fetch of this chat has already been kept, so this answer is older than what we
      // hold. Storing it would drop a message that has since arrived or been sent.
      if (started < (messageFetchKept[id] || 0)) {
        return dedupeRetriedChatMessages(messages)
      }
      messageFetchKept[id] = started

      // Drop retry-duplicate rows (see dedupeRetriedChatMessages) so a message
      // sent once over a flaky connection never shows twice.
      messages = dedupeRetriedChatMessages(messages)

      const update = () => {
        this.messages[id] = messages

        messages.forEach((m) => {
          // Merge rather than overwrite — preserves review-context fields
          // (touserid, fromuserid, etc.) written by fetchReviewChatsMT when
          // per-room fetchMessages runs for the same message afterwards.
          this.listByChatMessageId[m.id] = {
            ...this.listByChatMessageId[m.id],
            ...m,
          }
        })
      }

      // Update the store with care - we want to pick up new/changed messages but we don't want to trigger
      // unnecessary reactivity updates if we have fetched a message that is already in the cache. The `force` argument
      // skips the check.
      //
      // Chat messages usually don't change; if they do then you need to use the force parameter
      if (this.messages[id]?.length !== messages.length) {
        update()
      } else if (force) {
        update()
      }

      return messages
    },
    async markAllReadMT() {
      await api(this.config).chat.allSeen()
      this.currentCountMT = 0
    },
    async markAllRead() {
      await api(this.config).chat.allSeen()
      Object.keys(this.listByChatId).forEach((id) => {
        this.listByChatId[id].unseen = 0
      })
    },
    async markRead(id) {
      const chat = this.listByChatId[id]

      if (chat?.unseen > 0) {
        // Cheat and set the value in the store, which makes it look like it worked very rapidly.
        const unseen = chat.unseen
        this.listByChatId[id].unseen = 0

        // Use lastmsg from the chat data. Fall back to the highest message
        // ID we have loaded in memory for this chat.
        let lastmsg = chat.lastmsg
        if (!lastmsg && this.messages[id]?.length) {
          const msgs = this.messages[id]
          lastmsg = msgs[msgs.length - 1].id
        }

        if (lastmsg) {
          try {
            await api(this.config).chat.markRead(id, lastmsg, false)
          } catch (e) {
            // The server did not record the read, so the chat is still unread. Showing it as read
            // would also stop the next focus retrying, which only runs for a chat with unread messages.
            if (this.listByChatId[id]?.unseen === 0) {
              this.listByChatId[id].unseen = unseen
            }
            throw e
          }
        }
      }
    },
    async markUnread(chatid, prevmsgid) {
      await api(this.config).chat.markRead(chatid, prevmsgid, true)
      await this.fetchChat(chatid)
    },
    async deleteMessage(chatId, messageId) {
      await api(this.config).chat.deleteMessage(messageId)
      this.fetchMessages(chatId, true)
    },
    async nudge(id) {
      await api(this.config).chat.nudge(id)
      this.fetchMessages(id)
    },
    async answerPrompt(chatid, chatmsgid, answer) {
      const ret = await api(this.config).chat.answerPrompt(
        chatid,
        chatmsgid,
        answer
      )

      // Refetch so the prompt comes back in its answered state rather than us
      // guessing what the server did with it.
      await this.fetchMessages(chatid, true)

      return ret
    },
    async typing(chatid) {
      await api(this.config).chat.typing(chatid)
    },
    async send(
      chatid,
      message,
      addressid,
      imageid,
      refmsgid,
      modnote,
      replysource
    ) {
      const data = {
        roomid: chatid,
      }

      // Need to omit these if they are not set otherwise server doesn't like it.
      if (message) {
        data.message = message
      }

      if (addressid) {
        data.addressid = addressid
      }

      if (imageid) {
        data.imageid = imageid
      }

      if (refmsgid) {
        data.refmsgid = refmsgid
      }

      if (modnote) {
        data.modnote = true
      }

      // Advisory reply provenance (which surface the reply came from) - only
      // meaningful alongside refmsgid; the server sanitises and stores it with
      // the rippling reply attribution.
      if (refmsgid && replysource) {
        data.replysource = replysource
      }

      try {
        await api(this.config).chat.send(data)
      } catch (e) {
        // The server refuses to attach one uploaded image to a second message (409). The
        // earlier send of the same image is the message the chat shows, so a repeat is
        // not a failure for the user.
        if (!(imageid && e?.response?.status === 409)) throw e
      }

      // Update the snippet in the chat list entry so it shows immediately.
      if (message && this.listByChatId[chatid]) {
        this.listByChatId[chatid].snippet = message
      }

      // Get the latest messages back.
      this.fetchMessages(chatid)

      if (refmsgid) {
        // The message might have changed (e.g. number of replies).
        useMessageStore().fetch(refmsgid, true)
      }
    },
    async report(chatid, reason, comments, refchatid) {
      await api(this.config).chat.send({
        roomid: chatid,
        reportreason: reason,
        message: comments,
        refchatid,
      })
      this.fetchMessages(chatid)
    },
    async commonGroups(chatid) {
      return await api(this.config).chat.commonGroups(chatid)
    },
    async reportNoGroup(chatid, reason, comment) {
      await api(this.config).chat.reportNoGroup(chatid, reason, comment)
    },
    // Chat review moderation actions (approve/reject/hold/release/redact).
    async _sendChatMT(data) {
      // 404 means the message was already acted on (race condition with another mod).
      // Treat it as success so the "Oh dear" page is not shown.
      try {
        await api(this.config).chat.sendMT(data)
      } catch (e) {
        if (e?.response?.status !== 404) throw e
      }
    },
    async approveChat(id) {
      await this._sendChatMT({ id, action: 'Approve' })
    },
    async approveAllFutureChat(id) {
      await this._sendChatMT({ id, action: 'ApproveAllFuture' })
    },
    async rejectChat(id) {
      await this._sendChatMT({ id, action: 'Reject' })
    },
    async holdChat(id) {
      await this._sendChatMT({ id, action: 'Hold' })

      // Patch the held message in place instead of making the caller reload the
      // whole review queue (Discourse #9879/1) - a full reload cleared/refetched
      // every message, resetting scroll to the top just to pick up one held
      // flag. Mirrors messageStore.hold()'s in-place update for pending posts.
      const authStore = useAuthStore()
      const me = authStore.user
      const existing = this.listByChatMessageId[id]
      if (existing && me) {
        this.listByChatMessageId[id] = {
          ...existing,
          held: {
            id: me.id,
            name: me.displayname,
            email: me.email,
            timestamp: new Date().toISOString(),
          },
        }
      }
    },
    async releaseChat(id) {
      await this._sendChatMT({ id, action: 'Release' })
    },
    async redactChat(id) {
      await this._sendChatMT({ id, action: 'Redact' })
    },
    async openChat(params) {
      let id = null
      let logIt = true

      try {
        const rsp = await api(this.config).chat.openChat(
          params,
          function (data) {
            if (data && data.ret === 4) {
              // Don't log errors for banned users.
              logIt = false
            } else if (
              data &&
              data.error === 403 &&
              params?.chattype === 'User2Mod' &&
              params?.userid
            ) {
              // Moderators may not start a chat with this member (a TrashNothing member
              // who didn't choose the community). Expected, so not an error; the caller
              // gets no id and says so.
              logIt = false
            } else {
              logIt = true
            }

            return logIt
          }
        )

        id = rsp.id
      } catch (e) {
        if (!logIt) {
          // Just pretend nothing happened.  This is better than showing the user an error, which will make them
          // try to find ways around the ban.
          console.log('Swallow exception')
        } else {
          console.log('Failed to open chat', e)
          throw e
        }
      }

      if (id) {
        await this.fetchChat(id)
      }

      return id
    },
    async openChatToMods(groupid, userid) {
      const id = await this.openChat({
        chattype: 'User2Mod',
        groupid,
        userid,
      })

      return id
    },
    async openChatToUser(params) {
      // We might have a type override.
      const data = {
        chattype: params.chattype ? params.chattype : 'User2User',
        groupid: params.groupid,
        userid: params.userid,
      }

      if ('updateRoster' in params) {
        data.updateRoster = params.updateRoster
      }

      const id = await this.openChat(data)

      return id
    },
    async hide(id) {
      await api(this.config).chat.hideChat(id)

      // Update local state immediately so UI reflects the change.
      if (this.listByChatId[id]) {
        this.listByChatId[id].status = 'Closed'
      }

      await this.fetchChats()
    },
    async unhide(id) {
      await api(this.config).chat.unHideChat(id)

      // Update local state immediately so UI reflects the change.
      if (this.listByChatId[id]) {
        this.listByChatId[id].status = 'Online'
      }

      await this.fetchChat(id)
      await this.fetchChats(null, false, id)
    },
    async block(id) {
      await api(this.config).chat.blockChat(id)
      await this.fetchChats()
    },
    async pollForChatUpdates() {
      const authStore = useAuthStore()

      const myid = authStore.user?.id
      if (myid) {
        // If we are looking at a specific chat then we want to make sure we don't lose it by polling
        let keepChat = null

        if (this.route?.path?.startsWith('/chats/')) {
          // Get id after /chats/
          keepChat = parseInt(this.route.path.substring(7))
        }

        const search = this.route?.query?.search || null

        // Don't want to log any errors to Sentry - they can happen due to timing windows.
        try {
          await this.fetchChats(search, false, keepChat)
        } catch (e) {
          console.log('Ignore fetch chat error during poll', e)
        }
      }

      if (chatPollTimer) clearTimeout(chatPollTimer)
      chatPollTimer = setTimeout(this.pollForChatUpdates, 30000)
    },
    async rsvp(id, roomid, value) {
      await api(this.config).chat.rsvp(id, roomid, value)
      await this.fetchChat(roomid)
    },
  },
  getters: {
    byChatId: (state) => {
      return (id) => state.listByChatId[id]
    },
    messagesById: (state) => {
      return (id) => (state.messages[id] ? state.messages[id] : [])
    },
    messageById: (state) => {
      return (id) => state.listByChatMessageId[id]
    },
    unreadCount: (state) => {
      const miscStore = useMiscStore() // MT
      if (miscStore.modtools) {
        return state.currentCountMT
      }
      // count chats with unseen messages
      let ret = 0
      const authStore = useAuthStore()
      const myid = authStore.user?.id

      // Scan listBychatId adding chat.unseen
      Object.keys(state.listByChatId).forEach((key) => {
        if (miscStore.modtools) {
          // TODO: Not now used, so remove
          const chat = state.listByChatId[key]
          // We count chats between mods, and chats between other members and mods.
          if (chat.chattype === 'Mod2Mod') {
            ret += chat.unseen
          } else if (chat.chattype === 'User2Mod' && chat.user1 !== myid) {
            ret += chat.unseen
          }
          // Otherwise we count chats between users, and our chats to mods.
        } else if (
          state.listByChatId[key].status !== 'Closed' &&
          state.listByChatId[key].status !== 'Blocked'
        ) {
          ret += state.listByChatId[key].unseen
        }
      })

      return ret
    },
    toUser: (state) => (id) => {
      // We look in listByChatId not list.  This is because we might fetch a chat that isn't in the ones returned by
      // list, and it would get removed from list by the next poll.  But it will stay in listByChatId.
      let ret = null

      for (const c in state.listByChatId) {
        if (
          state.listByChatId[c].chattype === 'User2User' &&
          state.listByChatId[c].otheruid === id
        ) {
          ret = state.listByChatId[c]
          break
        }
      }
      return ret
    },
  },
})
