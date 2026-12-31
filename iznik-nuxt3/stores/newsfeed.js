import { defineStore } from 'pinia'
import { nextTick } from 'vue'
import api from '~/api'
import { useAuthStore } from '~/stores/auth'

export const useNewsfeedStore = defineStore('newsfeed', {
  state: () => ({
    // This is a barebones list of items in order.
    feed: [],

    // This is the list of full items we've fetched.
    list: {},

    // Max seen
    maxSeen: 0,

    // Count of interesting items
    count: 0,

    // Most recently used distance.
    lastDistance: 0,

    // Whether the last feed fetch asked for every area's newsletter posts
    // (ChitChat moderators only).
    lastAllNewsletters: false,

    // Track what was seen before visiting ChitChat page (for "you're up to date" divider).
    seenBeforeVisit: null,

    // Whether we're in delayed seen mode (don't auto-mark as seen).
    delayedSeenMode: false,

    // Timer ID for delayed seen marking.
    delayedSeenTimer: null,
    // Whether this visit's baseline has been set from a server seenwatermark.
    // First-write-wins per visit; reset by snapshotSeenBeforeVisit().
    watermarkCaptured: false,
  }),
  actions: {
    init(config) {
      this.config = config
      this.maxSeen = 0
      this.fetching = {}
    },
    reset() {
      const init = this.config
      this.$reset()
      this.config = init
    },
    async fetchCount(distance, log = true) {
      this.lastDistance = distance
      distance = distance || 'anywhere'
      const ret = await api(this.config).news.count(
        distance,
        log,
        useAuthStore().user?.settings?.newsfeedMinutes
      )
      this.count = ret?.count || 0
      return this.count
    },
    addItems(items, fromRecursion) {
      // The server stamps its per-user seen watermark on the top-level item of
      // GET /newsfeed/<id>. The FIRST one to arrive this visit becomes the
      // "new since your last visit" baseline - before the auto-seen POST below
      // can advance the server watermark past it. Recursed calls (nested
      // replies) never capture: the field is only meaningful on the top level.
      if (!fromRecursion && !this.watermarkCaptured) {
        for (const item of items) {
          if (typeof item.seenwatermark === 'number') {
            this.seenBeforeVisit = item.seenwatermark
            this.watermarkCaptured = true
            break
          }
        }
      }

      const prevMax = this.maxSeen

      items.forEach((item) => {
        if (item.id > this.maxSeen) {
          this.maxSeen = item.id
        }

        this.list[item.id] = item

        if (item.replies?.length) {
          item.replies.forEach((reply) => {
            if (typeof reply === 'object') {
              this.addItems([reply], true)
            }
          })
        }
      })

      // Now that they are in store convert all the replies into just ids.  This avoids some reactivity issues.
      items.forEach((item) => {
        if (item.replies?.length) {
          item.replies = item.replies.map((reply) => {
            if (typeof reply === 'object') {
              return reply.id
            } else return reply
          })
        } else {
          item.replies = []
        }
      })

      // Only auto-mark as seen if not in delayed mode.
      if (this.maxSeen > prevMax && !this.delayedSeenMode) {
        api(this.config)
          .news.seen(this.maxSeen)
          .then(() => {
            this.fetchCount(this.lastDistance, false)
          })
      }
    },
    snapshotSeenBeforeVisit() {
      // Capture what was seen before visiting the page.
      // This is used to show the "you're up to date" divider and per-reply
      // "New" pills. The session maxSeen is only a fallback baseline: the
      // first server seenwatermark to arrive (see addItems) overwrites it,
      // which is what makes "new since your last visit" survive a fresh page
      // load, where maxSeen starts at 0.
      this.seenBeforeVisit = this.maxSeen
      this.delayedSeenMode = true
      this.watermarkCaptured = false
    },
    ensureSeenBaselineForThreadView() {
      // Thread and deep-link views need delayed-seen protection like the feed,
      // but must NOT re-snapshot when the session already has a baseline: on a
      // feed-to-thread navigation the store holds every fetched id, so a fresh
      // snapshot from maxSeen would wipe the New pills the reader came to see.
      this.delayedSeenMode = true

      if (this.seenBeforeVisit === null) {
        this.seenBeforeVisit = this.maxSeen
        this.watermarkCaptured = false
      }
    },
    startDelayedSeen(delayMs = 30000) {
      // Start a timer to mark items as seen after delay.
      if (this.delayedSeenTimer) {
        clearTimeout(this.delayedSeenTimer)
      }

      this.delayedSeenTimer = setTimeout(() => {
        this.markAllSeen()
      }, delayMs)
    },
    // Clear the count without needing to have loaded the items. markAllSeen below can
    // only raise the watermark as far as the highest item this session happens to have
    // fetched, which is why a member with a backlog had to scroll weeks back to shift it.
    async markAllRead() {
      if (this.delayedSeenTimer) {
        clearTimeout(this.delayedSeenTimer)
        this.delayedSeenTimer = null
      }

      this.delayedSeenMode = false

      await api(this.config).news.seenAll()
      this.count = 0
    },

    markAllSeen() {
      // Mark all items as seen and update the count.
      if (this.delayedSeenTimer) {
        clearTimeout(this.delayedSeenTimer)
        this.delayedSeenTimer = null
      }

      this.delayedSeenMode = false

      if (this.maxSeen > 0) {
        api(this.config)
          .news.seen(this.maxSeen)
          .then(() => {
            this.fetchCount(this.lastDistance, false)
          })
      }
    },
    cancelDelayedSeen() {
      // Cancel the delayed seen timer (e.g., when leaving the page).
      if (this.delayedSeenTimer) {
        clearTimeout(this.delayedSeenTimer)
        this.delayedSeenTimer = null
      }

      this.delayedSeenMode = false
      this.seenBeforeVisit = null
    },
    // allNewsletters defaults to whatever was last asked for so that a refetch
    // triggered by something else - posting, for instance - doesn't silently
    // drop a moderator out of the review view.
    async fetchFeed(distance, allNewsletters = this.lastAllNewsletters) {
      this.lastDistance = distance
      this.lastAllNewsletters = allNewsletters
      distance = distance || 'anywhere'
      this.feed = await api(this.config).news.fetch(
        null,
        distance,
        undefined,
        undefined,
        allNewsletters ? 'all' : undefined,
        useAuthStore().user?.settings?.newsfeedMinutes
      )
      return this.feed
    },
    async fetch(id, force, lovelist) {
      try {
        if (!this.list[id] || force) {
          if (!this.fetching[id]) {
            this.fetching[id] = api(this.config).news.fetch(
              id,
              null,
              lovelist,
              false
            )
          }

          const ret = await this.fetching[id]
          await nextTick()
          this.fetching[id] = null

          if (ret?.id) {
            this.list[id] = ret

            this.addItems([ret])
          }
        } else if (this.list[id]) {
          // We have it in the store, but we should kick off a fetch anyway to update it.
          if (!this.fetching[id]) {
            this.fetching[id] = api(this.config)
              .news.fetch(id, null, lovelist, false)
              .then((ret) => {
                this.fetching[id] = null
                if (ret?.id) {
                  this.list[id] = ret

                  this.addItems([ret])
                }
              })
          }
        }
      } catch (e) {
        console.log('Fetch of newsfeed failed', id, e)
      }

      return this.list[id]
    },
    async love(id, threadhead) {
      await api(this.config).news.love(id)
      await this.fetch(threadhead, true)
    },
    async unlove(id, threadhead) {
      await api(this.config).news.unlove(id)
      await this.fetch(threadhead, true)
    },
    async send(message, replyto, threadhead, imageid) {
      if (message) {
        // Removing the enter on the end can prevent some duplicates.
        message = message.trim()
      }

      const id = await api(this.config).news.send({
        message,
        replyto,
        threadhead,
        imageid,
      })

      if (!threadhead) {
        await this.fetchFeed()
      } else {
        await this.fetch(threadhead, true)

        // Read-your-own-writes guarantee: the refetch above can miss the reply
        // we just posted (replica lag on a degraded cluster, caches). The
        // poster must ALWAYS see their own reply immediately, so if it is not
        // in the store after the refetch, add an optimistic copy - a later
        // fetch of the real row simply overwrites it by id.
        if (id && replyto && !this.list[id]) {
          const me = useAuthStore(this.config).user
          this.addItems([
            {
              id,
              userid: me?.id,
              displayname: me?.displayname,
              profile: me?.profile,
              message,
              replyto,
              threadhead,
              type: 'Message',
              timestamp: new Date().toISOString(),
              replies: [],
              loves: 0,
              optimistic: true,
            },
          ])

          const parent = this.list[replyto]
          if (parent && !parent.replies.includes(id)) {
            parent.replies.push(id)
          }
        }
      }

      return id
    },
    async edit(id, message, threadhead) {
      await api(this.config).news.edit(id, message)
      await this.fetch(threadhead, true)
    },
    async delete(id, threadhead) {
      await api(this.config).news.del(id)

      if (id !== threadhead) {
        await this.fetch(threadhead, true)
      } else {
        delete this.list[id]
        this.feed = this.feed.filter((item) => item.id !== id)
      }
    },
    async unfollow(id) {
      await api(this.config).news.unfollow(id)
    },
    async unhide(id) {
      await api(this.config).news.unhide(id)
      await this.fetch(id, true)
    },
    async putBack(id) {
      await api(this.config).news.putBack(id)
      await this.fetch(id, true)
    },
    async hide(id) {
      await api(this.config).news.hide(id)
      await this.fetch(id, true)
    },
    async convertToStory(id) {
      await api(this.config).news.convertToStory(id)
    },
    async referTo(id, type) {
      await api(this.config).news.referto(id, type)
      await this.fetch(id, true)
    },
    // Whether this post repeats one of the poster's own live OFFER/WANTEDs.
    // ChitChat moderators only; returns null for anyone else (the server 403s)
    // so a member never learns anything about the poster's other posts.
    async duplicate(id) {
      try {
        const ret = await api(this.config).news.duplicate(id)
        return ret?.duplicate ?? null
      } catch (e) {
        return null
      }
    },
    // Turn a ChitChat post into a real OFFER/WANTED belonging to the person who
    // posted it. ChitChat moderators only.
    //
    // Deliberately drives the same two calls a member's own compose does —
    // create the draft, then join-and-post — with ?onbehalfof= naming the
    // member. Reimplementing posting here would skip the group, spatial,
    // indexing and embedding work those routes do, and produce posts that look
    // right but behave oddly. The server derives the member's location and
    // group; we never send the moderator's.
    //
    // Errors propagate so the modal can say so rather than appearing to work.
    async convertToPost(id, { type, item, body, userid }) {
      const messageApi = api(this.config).message

      const draft = await messageApi.put({
        messagetype: type,
        item,
        textbody: body,
        collection: 'Draft',
        onbehalfof: userid,
      })

      const msgid = draft?.id

      if (!msgid) {
        throw new Error("Sorry, we couldn't create that post.")
      }

      await messageApi.joinAndPost(msgid, null, { onbehalfof: userid })

      // Tell the member on the thread, and point them at My Posts.
      await api(this.config).news.convertedToPost(id, msgid)
      await this.fetch(id, true)

      return msgid
    },
    async report(id, reason) {
      await api(this.config).news.report(id, reason)
    },
  },
  getters: {
    byId: (state) => (id) => {
      return state.list[id]
    },
    tagusers(state) {
      let ret = []
      const userids = {}

      for (const id in state.list) {
        const item = state.list[id]

        if (item?.userid && item?.displayname) {
          if (!userids[item.userid]) {
            userids[item.userid] = true
            ret.push({
              id: item.userid,
              displayname: item.displayname,
            })
          }
        }

        if (item?.replies?.length) {
          for (const reply of item.replies) {
            if (reply.userid && reply.displayname) {
              if (!userids[reply.userid]) {
                userids[reply.userid] = true
                ret.push({
                  id: reply.userid,
                  displayname: reply.displayname,
                })
              }
            }
          }
        }
      }

      ret = ret.sort((a, b) => {
        return a.displayname
          .toLowerCase()
          .localeCompare(b.displayname.toLowerCase())
      })

      return ret
    },
  },
})
