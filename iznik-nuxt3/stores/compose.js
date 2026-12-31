import { defineStore } from 'pinia'
import { action } from '~/composables/useClientLog'
import { FlowName, useFlowTelemetry } from '~/composables/useFlowTelemetry'
import {
  givePhotoCount,
  reportGivePosted,
} from '~/composables/useGivePhotoTelemetry'
import { useMessageStore } from '~/stores/message'
import api from '~/api'
import { useAuthStore } from '~/stores/auth'
import {
  isUnpostableItem,
  isNumericOnlyBody,
} from '~/composables/useItemValidation'

// Flow telemetry for a message type. Offers are the give flow, Wanteds the ask flow.
function flowForType(type) {
  if (type === 'Offer') return useFlowTelemetry(FlowName.GIVE)
  if (type === 'Wanted') return useFlowTelemetry(FlowName.ASK)
  return null
}

// A short code for a failed submit. Never the message text, which can echo what was typed.
function submitErrorCode(e) {
  const message = e?.message || ''
  if (message.includes('Unvalidated email')) return 'unvalidated_email'
  if (message.includes('Not allowed to post on this group'))
    return 'not_allowed'
  return 'error'
}

// Record a submit and its result on the flow of the message type, rethrowing any failure. The drafts
// being submitted are passed in because submitting marks them submitted and empties their photos, so
// the photo count of an OFFER is read first. A posted OFFER reports that count.
async function withSubmitTelemetry(type, fn, drafts = []) {
  const flow = flowForType(type)
  const photos = type === 'Offer' ? givePhotoCount(drafts) : 0
  flow?.submit()
  try {
    const result = await fn()
    flow?.submitResult(true, 200, null)
    if (type === 'Offer') reportGivePosted(photos)
    return result
  } catch (e) {
    flow?.submitResult(false, e?.response?.status ?? null, submitErrorCode(e))
    throw e
  }
}

// Templates for the synthetic Offer/Wanted entries the `all` getter returns when
// the user hasn't started composing one of each type yet. These are TEMPLATES —
// the getter must spread a fresh copy each time and never hand back (or mutate)
// these module-level objects, otherwise edits to one compose leak into the next.
const defaultOffer = {
  type: 'Offer',
  text: '',
  attachments: [],
}
const defaultWanted = {
  type: 'Wanted',
  text: '',
  attachments: [],
}

// The API takes the quantity as a whole number and rejects the whole request
// with a 400 if it is a decimal. The input rounds, but a draft saved in the
// browser before it did can still hold one (SR-UZFMH).
function wholeCount(value) {
  const n = Math.round(Number(value))
  return Number.isFinite(n) && n >= 1 ? n : 1
}

// How long a deferred (login-gated) submit stays valid. After this it is treated as
// abandoned and is NOT auto-posted on a later login — guards against a stale draft
// being silently submitted out of nowhere days later.
const PENDING_SUBMIT_TTL = 60 * 60 * 1000 // 1 hour

export const useComposeStore = defineStore('compose', {
  persist: {
    storage: piniaPluginPersistedstate.localStorage(),
    // Transient upload state must not survive a reload - see
    // sanitiseRestoredAttachments() for what goes wrong when it does.
    afterHydrate: (ctx) => {
      ctx.store.restoreMessagesAsArray()
      ctx.store.sanitiseRestoredAttachments()
    },
  },
  // We allow composing of multiple posts for the same location/email, so messages and attachments are indexed by
  // id.  The id is a client-only index; it becomes a real id once the items are posted.
  state: () => ({
    api: null,
    email: null,
    emailAt: null,
    postcode: null,
    group: null,
    messages: [],
    attachmentBump: 1,
    _progress: 1,
    max: 4,
    uploading: false,
    lastSubmitted: 0,
    // True while a submit (a normal freegleIt or a login-deferred resume) is in
    // flight. Guards against a second concurrent submit of the same drafts - e.g.
    // the user clicking "Freegle it!" while the detached resume-after-login submit
    // is still running - which would otherwise double-post. Reset in init() too, in
    // case a hard crash mid-submit persisted it truthy.
    submitting: false,
    // In-progress bulk "clearance" (pages/give/clearance.vue). Held here so it
    // survives a refresh via this store's localStorage persistence — a clearance
    // holds far more (many items + photos) than a normal post, so losing it hurts.
    clearanceDraft: null,
    // In-progress story (components/StoryAddModal.vue). Held here for the same
    // reason: if we have to interrupt them to log in, app.vue rebuilds the whole
    // app and the modal goes with it, so without this what they typed is gone.
    storyDraft: null,
    // A submit deferred until the user logs in. The whole store is persisted to
    // localStorage, so this (and the draft) survive a page refresh during the
    // forced-login flow and the submit resumes automatically afterwards.
    pendingSubmit: null,
  }),
  actions: {
    init(config) {
      this.config = config
      this.$api = api(config)
      // Never start a session mid-submit: clear a stale flag that a crash between
      // setting submitting=true and the finally could have persisted to localStorage.
      this.submitting = false
    },
    // Save / clear the in-progress clearance draft (persisted to localStorage).
    saveClearanceDraft(draft) {
      this.clearanceDraft = draft
    },
    clearClearanceDraft() {
      this.clearanceDraft = null
    },
    // Save / clear the in-progress story draft (persisted to localStorage).
    saveStoryDraft(draft) {
      this.storyDraft = draft
    },
    clearStoryDraft() {
      this.storyDraft = null
    },
    calculateSteps(type) {
      let steps = 0

      for (const id in this.messages) {
        const message = this.messages[id]

        if (message.type === type && !message.submitted) {
          if (message.id < 0) {
            // 1) Create draft 2) Submit
            steps += 2
          } else {
            // 1) Edit message 2) Convert to draft 3) Submit
            steps += 3
          }
        }
      }

      // Add an extra step to be used immediately to show we've started.
      this._progress = 1
      this.max = steps + 2
    },
    async createDraft(message, email) {
      if (!this.$api) {
        throw new Error('Compose store not initialized - $api is not available')
      }
      if (!this.postcode?.id) {
        throw new Error(
          'No postcode set - please go back and enter your postcode'
        )
      }

      const attids = []

      // Extract the server attachment id from message.attachments.
      if (message.attachments) {
        const hasRealPhoto = message.attachments.some(
          (a) =>
            a.id &&
            typeof a.id === 'number' &&
            !(a.externalmods && a.externalmods.ai)
        )

        for (const attachment of message.attachments) {
          // AI illustrations need to be included as real server-side attachments,
          // but are suppressed when the user has uploaded their own real photo.
          if (attachment.externalmods && attachment.externalmods.ai) {
            if (!hasRealPhoto) {
              if (typeof attachment.id === 'number') {
                // details.vue already called POST /image to get a real numeric id.
                // Use it directly — don't call image.post() again.
                attids.push(attachment.id)
              } else if (attachment.ouruid) {
                // Fallback: materialise the attachment now (e.g. POST /image failed
                // earlier, or an older client stored ouruid without a real id).
                try {
                  const result = await this.$api.image.post({
                    externaluid: attachment.ouruid,
                    externalmods: { ai: true },
                  })
                  if (result.id) {
                    attids.push(result.id)
                  }
                } catch (e) {
                  console.error(
                    'Failed to create AI illustration attachment:',
                    e
                  )
                }
              }
            }
            continue
          }
          // Only include attachments with numeric IDs (server-side attachments)
          if (attachment.id && typeof attachment.id === 'number') {
            attids.push(attachment.id)
          }
        }
      }

      const data = {
        collection: 'Draft',
        locationid: this.postcode.id,
        messagetype: message.type,
        item: message.item,
        textbody: message.description,
        availablenow: wholeCount(message.availablenow),
        attachments: attids,
        groupid: this.group,
        email,
      }

      // Bulk offer ("clearance"): a single post carrying many structured items.
      // The server creates the catalogue and derives availablenow from the total.
      if (message.bulkitems && message.bulkitems.length) {
        data.bulkitems = message.bulkitems
          .filter((i) => i.name && i.name.trim())
          .map((i) => ({
            name: i.name.trim(),
            quantity: parseInt(i.quantity, 10) || 1,
            condition: i.condition || 'Unknown',
            dimensions: i.dimensions || null,
            photourl: i.photourl || null,
            description: i.description || null,
            attachments: Array.isArray(i.attachments) ? i.attachments : [],
          }))
      }
      if (Array.isArray(message.bulkslots) && message.bulkslots.length) {
        data.bulkslots = message.bulkslots
      }
      if (message.accessinstructions) {
        data.accessinstructions = message.accessinstructions
      }

      if (data.bulkitems || data.bulkslots || data.accessinstructions) {
        console.log('[compose] createDraft PUT /message (bulk)', {
          bulkitemCount: data.bulkitems ? data.bulkitems.length : 0,
          bulkitems: data.bulkitems,
          bulkslots: data.bulkslots,
          attachments: data.attachments,
          hasAccess: !!data.accessinstructions,
        })
      }

      const ret = await this.$api.message.put(data)

      if (data.bulkitems) {
        console.log('[compose] createDraft <- response', {
          id: ret?.id,
          bulkcount: ret?.bulkcount,
          ret,
        })
      }

      // For unauthenticated users, Go creates a user and returns auth tokens.
      // Store them so the subsequent JoinAndPost call is authenticated.
      if (ret.jwt && ret.persistent) {
        const authStore = useAuthStore()
        authStore.setAuth(ret.jwt, ret.persistent)
      }

      this._progress++
      return ret.id
    },
    // Single-call submit: build the flat payload and post it in ONE request via
    // PUT /message/submit (create + attach + join + post). Attachments go inline
    // by externaluid (the tusd uid) — no fake/numeric attachment ids, no
    // separate POST /image, no draft round-trip. This is the simplified path that
    // replaces createDraft + submitDraft; the old two-step actions are kept for
    // edit/repost and backwards compatibility.
    async submitSingle(message, email, options = {}) {
      if (!this.$api) {
        throw new Error('Compose store not initialized - $api is not available')
      }
      if (!this.postcode?.id) {
        throw new Error(
          'No postcode set - please go back and enter your postcode'
        )
      }

      const all = message.attachments || []
      // Suppress the AI illustration when the user uploaded a real photo.
      const real = all.filter((a) => !(a.externalmods && a.externalmods.ai))
      const chosen = real.length ? real : all
      const attachments = chosen
        .map((a) => ({
          externaluid: a.ouruid || a.externaluid,
          externalmods: a.externalmods,
        }))
        .filter((a) => a.externaluid)

      const data = {
        type: message.type,
        item: message.item,
        textbody: message.description || '',
        groupid: this.group,
        locationid: this.postcode.id,
        availablenow: wholeCount(message.availablenow),
        email,
        attachments,
      }
      if (options.deadline) {
        // A deferral stored before login may hold a full datetime; the column is a DATE.
        data.deadline = String(options.deadline).substring(0, 10)
      }
      if (options.deliverypossible !== undefined) {
        data.deliverypossible = options.deliverypossible
      }
      if (options.ai_declined) {
        // Tell the server the user declined the AI illustration, so the
        // illustrations cron does not re-inject a cached AI image later.
        data.ai_declined = true
      }

      let ret
      try {
        ret = await this.$api.message.submit(
          data,
          (d) => d?.error !== 403 // 403 = posting prohibited/banned (mod choice, not a server error)
        )
      } catch (e) {
        // The web app can go live before the API that has PUT /message/submit. The
        // handler never answers 404, so a 404 means the route does not exist yet:
        // use the multi-step flow. Every other error surfaces unchanged.
        if (e?.response?.status === 404) {
          return await this.submitMultiStep(message, email, options)
        }
        throw e
      }

      // For unauthenticated users the server creates the account and returns
      // auth tokens — store them so the user is logged in afterwards.
      if (ret.jwt && ret.persistent) {
        const authStore = useAuthStore()
        authStore.setAuth(ret.jwt, ret.persistent)
      }

      return ret // { id, groupid, newuser?, newpassword? }
    },
    // Multi-step submit (draft, then join and post) for an API without
    // PUT /message/submit. Photos carried inline by uid are given server ids first,
    // because a draft takes attachment ids.
    async submitMultiStep(message, email, options = {}) {
      const attachments = []
      for (const a of message.attachments || []) {
        if (a.id && typeof a.id === 'number') {
          attachments.push(a)
        } else if (a.ouruid || a.externaluid) {
          const img = await this.$api.image.post({
            externaluid: a.ouruid || a.externaluid,
            externalmods: a.externalmods,
          })
          attachments.push({ ...a, id: img.id })
        }
      }

      const id = await this.createDraft({ ...message, attachments }, email)
      const submitOptions = { ...options }
      if (submitOptions.deadline) {
        submitOptions.deadline = String(submitOptions.deadline).substring(0, 10)
      }
      const { groupid, newuser, newpassword } = await this.submitDraft(
        id,
        email,
        submitOptions
      )
      return { id, groupid, newuser, newpassword }
    },
    // Defer a submit until the user has logged in — used when their email is
    // already registered so we must force a login first. Persisted (whole store
    // is), so it survives a page refresh mid-login.
    setPendingSubmit(message, email, options = {}) {
      // Stamp it so a stale deferral (user abandoned login, comes back much later)
      // is not silently auto-posted on some future unrelated login.
      this.pendingSubmit = { message, email, options, at: Date.now() }
    },
    clearPendingSubmit() {
      this.pendingSubmit = null
    },
    // Capture the post currently being composed (of the given type) so it can be
    // submitted automatically once the user has logged in. Called from the page
    // submit handlers just before they force a login. The whole store is
    // persisted, so this survives a refresh during the login flow.
    deferSubmit(type) {
      const message = this.messages.find(
        (m) => m && m.type === type && !m.submitted && !m.repostof
      )
      if (!message) {
        return
      }
      const options = {}
      if (message.deadline) {
        // messages.deadline is a DATE column, so send YYYY-MM-DD as the normal submit does.
        options.deadline = String(message.deadline).substring(0, 10)
      }
      if (message.deliveryPossible !== undefined) {
        options.deliverypossible = message.deliveryPossible
      }
      if (message.aiDeclined) {
        options.ai_declined = true
      }
      this.setPendingSubmit(message, this.email, options)
    },
    // Fire the deferred submit exactly once, after login completes. Called from
    // the auth store's setUser() when a forced login clears. On success we land
    // the user on My Posts, matching the normal freegleIt navigation.
    async resumePendingSubmit() {
      const pending = this.pendingSubmit
      if (!pending) {
        return null
      }
      // Drop the marker up front so a later, unrelated login can't replay it and so
      // it can never double-fire.
      this.pendingSubmit = null
      // Ignore a stale deferral: if the user abandoned the login and only logged in
      // much later (or logged in for some other reason entirely), don't auto-post an
      // old draft out of nowhere. The draft itself is left untouched.
      if (pending.at && Date.now() - pending.at > PENDING_SUBMIT_TTL) {
        return null
      }
      // A submit is already running (e.g. the user also clicked "Freegle it!" while
      // this deferred resume was firing). Never post the same draft twice.
      if (this.submitting) {
        return null
      }
      this.submitting = true
      try {
        const ret = await withSubmitTelemetry(
          pending.message?.type,
          () =>
            this.submitSingle(pending.message, pending.email, pending.options),
          [pending.message]
        )
        // Only reached on success (submitSingle throws otherwise — and we deliberately
        // do NOT clear the draft on failure, so the user can retry rather than lose it).
        // Clear just the submitted type so a parallel draft of the other type survives,
        // then land on My Posts.
        if (pending.message?.id !== undefined) {
          // deferSubmit captured one draft, so only that one is posted and only that one goes.
          // A draft's id is its position, which moves when prune() drops an older draft during
          // the login reload, so the draft is recognised by when it was saved where both say.
          // Drafts from an old store are all stamped in one pass and can share that time, so
          // the type and item must match as well.
          const posted = pending.message
          this.messages = this.messages.filter((m) => {
            if (!m || m.submitted) {
              return false
            }
            if (posted.savedAt && m.savedAt) {
              return (
                m.savedAt !== posted.savedAt ||
                m.type !== posted.type ||
                m.item !== posted.item
              )
            }
            return m.id !== posted.id
          })
        } else {
          this.clearMessagesOfType(pending.message?.type)
        }
        if (ret?.id) {
          navigateTo({ name: 'myposts' })
        }
        return ret
      } finally {
        this.submitting = false
      }
    },
    async submitDraft(id, email, options = {}) {
      console.log('Submit draft', id, email, options)
      const ret = await this.$api.message.joinAndPost(id, email, {
        deadline: options.deadline,
        deliverypossible: options.deliverypossible,
        logError: (data) => {
          // 403 is posting prohibited or banned, which is due to mod choice not a server error.
          console.log('Post failed', data)
          return data?.error !== 403
        },
      })
      console.log('[compose] submitDraft joinAndPost <- response', {
        id,
        bulkcount: ret?.bulkcount,
        ret,
      })

      // Fetch the submitted message - if we're on My Posts, for example, we want to update what we see.
      const messageStore = useMessageStore()
      messageStore.fetch(id, true)

      this._progress++
      return ret
    },
    markSubmitted(id, me) {
      this.setMessage(
        id,
        {
          id,
          submitted: true,
          item: null,
          description: null,
          availablenow: 1,
        },
        me
      )

      this.setAttachmentsForMessage(id, [])
    },
    async backToDraft(id) {
      console.log('Back to draft', id)
      const messageStore = useMessageStore()
      await messageStore.update({
        id,
        action: 'RejectToDraft',
      })

      this._progress++
    },
    async updateIt(
      id,
      locationid,
      messagetype,
      item,
      textbody,
      attachments,
      availablenow,
      groupid,
      accessinstructions = null
    ) {
      const data = {
        id,
        locationid,
        messagetype,
        item,
        textbody,
        attachments,
        groupid,
        availablenow: wholeCount(availablenow),
      }
      if (accessinstructions) {
        data.accessinstructions = accessinstructions
      }

      const messageStore = useMessageStore()
      await messageStore.patch(data)

      this._progress++
    },
    setEmail(email) {
      this.email = email
      this.emailAt = Date.now()
    },
    setPostcode(postcode) {
      // Want to make sure we don't store too much data.
      console.log('Set postcode', postcode?.name)
      if (!postcode) {
        // Cleared by the member.
        this.postcode = null
      } else if (postcode.groupsnear) {
        const pc = { ...postcode }

        pc.groupsnear = []

        for (const group of postcode.groupsnear) {
          pc.groupsnear.push({
            id: group.id,
            nameshort: group.nameshort,
            namedisplay: group.namedisplay,
            settings: {
              closed: group.settings?.closed,
            },
          })
        }

        this.postcode = pc
      }
    },
    add() {
      const id = this.messages.length
      this.ensureMessage(id)
      return id
    },
    ensureMessage(id) {
      if (!this.messages[id]) {
        this.messages[id] = {
          id,
        }
      }
    },
    setMessage(id, message, me) {
      message.savedAt = Date.now()
      message.savedBy = me ? me.id : null

      this.messages[id] = message
      console.log('Set message', id, message.id)

      if (message && message.submitted) {
        this.lastSubmitted = Math.max(
          this.lastSubmitted ? this.lastSubmitted : 0,
          message.id
        )
      }
    },
    setType(params) {
      const id = params.id
      this.ensureMessage(id)
      this.messages[id].type = params.type
      this.messages[id].savedAt = Date.now()
    },
    setItem(params) {
      const id = params.id
      this.ensureMessage(id)
      this.messages[id].item = params.item
      this.messages[id].savedAt = Date.now()
    },
    setAvailableNow(id, availablenow) {
      this.ensureMessage(id)
      this.messages[id].availablenow = availablenow
      this.messages[id].savedAt = Date.now()
    },
    setDeliveryPossible(id, deliveryPossible) {
      this.ensureMessage(id)
      this.messages[id].deliveryPossible = deliveryPossible
      this.messages[id].savedAt = Date.now()
    },
    setDeadline(id, deadline) {
      this.ensureMessage(id)
      this.messages[id].deadline = deadline
      this.messages[id].savedAt = Date.now()
    },
    setAiDeclined(id, declined) {
      this.ensureMessage(id)
      this.messages[id].aiDeclined = declined
      this.messages[id].savedAt = Date.now()
    },
    setDescription(params) {
      const id = params.id
      this.ensureMessage(id)
      this.messages[id].description = params.description
      this.messages[id].savedAt = Date.now()
    },
    addAttachment(params) {
      console.log('Add attachment', params, this.messages[params.id])
      this.ensureMessage(params.id)
      this.messages[params.id].attachments = this.messages[params.id]
        .attachments
        ? this.messages[params.id].attachments
        : []
      this.messages[params.id].attachments.push(params.attachment)
      this.attachmentBump++
    },
    setAttachmentsForMessage(id, attachments) {
      this.ensureMessage(id)
      this.messages[id].attachments = attachments
      this.attachmentBump++
    },
    // PhotoUploader puts a photo into attachments with uploading:true BEFORE
    // the upload finishes, and this store persists to localStorage - so an
    // upload interrupted by a reload or a navigation leaves uploading:true on
    // disk with nothing left running to clear it.  Nothing else ever resets
    // it, and the give flow hides Skip and the delete control and disables
    // Next while a photo is uploading, so the member was locked out of posting
    // on that device until they cleared site data (Discourse SR-B9W2Q).
    //
    // Reconcile on hydrate.  An attachment that never reached the server has
    // only a preview blob: URL, which died with the page that made it, so
    // there is nothing left to show and it goes.  One that did reach the
    // server is simply no longer uploading.
    // Local storage has held `messages` as a plain object - always {} in the cases
    // reported (Sentry NUXT3 "compose store messages is not an array", web and app,
    // November 2026) - where an array is meant. Every reader then failed: the
    // restore below threw "not iterable" on each page load and the drafts read as
    // none. Put it back as an array, keeping any draft stored under a numeric key
    // at that index, since a draft's id is its index.
    restoreMessagesAsArray() {
      const messages = this.messages
      if (Array.isArray(messages)) {
        return
      }
      const restored = []
      if (messages && typeof messages === 'object') {
        for (const [key, value] of Object.entries(messages)) {
          if (/^\d+$/.test(key) && value && typeof value === 'object') {
            restored[Number(key)] = value
          }
        }
      }
      this.messages = restored
    },
    sanitiseRestoredAttachments() {
      let changed = false
      let dropped = 0
      let cleared = 0
      let maxProgress = 0

      for (const message of this.messages) {
        if (!message?.attachments?.length) {
          continue
        }

        for (const attachment of message.attachments) {
          if (attachment?.uploading) {
            maxProgress = Math.max(maxProgress, attachment.progress ?? 0)
          }
        }

        const kept = message.attachments.filter((a) => !a?.uploading || a?.id)

        if (kept.length !== message.attachments.length) {
          dropped += message.attachments.length - kept.length
          message.attachments = kept
          changed = true
        }

        for (const attachment of kept) {
          if (attachment?.uploading) {
            attachment.uploading = false
            cleared++
            changed = true
          }
        }
      }

      if (changed) {
        this.attachmentBump++

        // Reaching here means a photo was left mid-upload on this device, which
        // is the state that used to lock people out of posting.  Cleaning it up
        // silently means we cannot tell whether that is now rare or routine, so
        // say so: `progress` tells us where it died, which distinguishes an
        // interrupted upload from one that finished and then hung waiting on a
        // reply (see composables/useFetchRetry.js).
        action('stranded photo cleaned up on restore', {
          event_type: 'photo_upload',
          photo_stage: 'stranded_restore_cleaned',
          dropped,
          cleared,
          max_progress: maxProgress,
        })
      }
    },
    removeAttachment(params) {
      console.log('Remove attachment', JSON.stringify(params))
      let newAtts = []

      this.ensureMessage(params.id)

      if (this.messages[params.id]?.attachments) {
        newAtts = this.messages[params.id].attachments.filter((obj) => {
          return parseInt(obj.id) !== parseInt(params.photoid)
        })
      }

      this.messages[params.id].attachments = newAtts
    },
    deleteMessage(id) {
      this.messages = this.messages.filter((m) => m.id !== id)
    },
    // Reset a message's content to empty while keeping its id and type - used by "Clear
    // and start over" so the compose form stays mounted (rather than vanishing when the
    // message is deleted) and the store-bound inputs clear reactively. See
    // useCompose.clearItem / Discourse 9915.
    clearMessage(id) {
      const idx = this.messages.findIndex((m) => m && m.id === id)
      if (idx !== -1) {
        this.messages[idx] = {
          id,
          type: this.messages[idx].type,
          savedAt: Date.now(),
        }
      }
    },
    async submit(params) {
      if (this.submitting) {
        // A submit is already running (typically the login-deferred resume fired
        // from setUser()). Firing a second one for the same not-yet-submitted
        // drafts would create a duplicate post, so bail out cleanly - the in-flight
        // submit will complete and navigate to My Posts on its own.
        return []
      }
      this.submitting = true
      try {
        return await withSubmitTelemetry(
          params.type,
          () => this._submitInner(params),
          Object.values(this.messages || {}).filter(
            (m) => m && m.type === params.type && !m.submitted
          )
        )
      } finally {
        this.submitting = false
      }
    },
    async _submitInner(params) {
      // This is the most important bit of code in the client :-).  We have our messages in the compose store.
      //
      // For messages we've just created, the server has a two stage process - create a draft and submit it, so that's
      // what we do.
      //
      // For messages which we are reposting, we need to edit them to pick up updated, convert them back into a draft,
      // and then submit them.
      const results = []
      const messages = this.messages
      console.log('Submit', JSON.parse(JSON.stringify(messages)), params.type)

      this.calculateSteps(params.type)

      // Before we do anything, give a spurious sense of progress.
      this._progress++

      for (const id in messages) {
        console.log('ID ', id)
        const message = messages[id]

        if (message.type === params.type && !message.submitted) {
          console.log(
            'Submit message',
            id,
            message.id,
            message.repostof,
            this.email,
            message,
            message.attachments
          )

          let result

          // Build options for submitDraft with deadline/delivery/aiDeclined if set
          const submitOptions = {}
          if (message.deadline) {
            // messages.deadline is a DATE column. Under strict sql_mode MySQL
            // rejects an ISO datetime outright and apiv2 doesn't surface the
            // error, so the deadline was silently lost (Discourse #9481).
            // The date input gives YYYY-MM-DD already; a repost draft may
            // carry a full ISO datetime from the API, so truncate.
            submitOptions.deadline = String(message.deadline).substring(0, 10)
          }
          if (message.deliveryPossible !== undefined) {
            submitOptions.deliverypossible = message.deliveryPossible
          }
          if (message.aiDeclined) {
            submitOptions.ai_declined = true
          }

          if (!message.repostof) {
            // A new post composed on the client. ONE call creates the message,
            // attaches the photos inline (by tusd externaluid), auto-joins
            // the group and posts it — no draft round-trip, no client-side
            // attachment ids, no separate image-link step. This is the heart of
            // the compose simplification.
            const ret = await this.submitSingle(
              message,
              this.email,
              submitOptions
            )
            this._progress++

            result = {
              id: ret.id,
              groupid: ret.groupid,
              newuser: ret.newuser,
              newpassword: ret.newpassword,
            }
          } else {
            // This is one of our existing messages which we are reposting.  We need to convert it back to a draft,
            // edit it (to update it from our client data), and then submit.
            const id = message.repostof
            await this.backToDraft(id)

            const attids = []

            if (message.attachments) {
              const hasRealPhoto = message.attachments.some(
                (a) =>
                  !(a.externalmods && a.externalmods.ai) &&
                  ((a.id && typeof a.id === 'number') ||
                    a.ouruid ||
                    a.externaluid)
              )

              for (const attachment of message.attachments) {
                const isAi =
                  attachment.externalmods && attachment.externalmods.ai
                // Suppress the AI illustration when a real photo is present.
                if (isAi && hasRealPhoto) {
                  continue
                }
                if (attachment.id && typeof attachment.id === 'number') {
                  attids.push(attachment.id)
                } else if (attachment.ouruid || attachment.externaluid) {
                  // Repost reuses the old PATCH-by-id path, but Phase-5 photos and
                  // AI illustrations are carried inline (externaluid, no numeric id).
                  // Materialise them now so the edit keeps them rather than dropping
                  // them silently.
                  try {
                    const result = await this.$api.image.post({
                      externaluid: attachment.ouruid || attachment.externaluid,
                      externalmods: attachment.externalmods,
                    })
                    if (result.id) {
                      attids.push(result.id)
                    }
                  } catch (e) {
                    console.error(
                      'Failed to materialise attachment for repost:',
                      e
                    )
                  }
                }
              }
            }

            await this.updateIt(
              id,
              this.postcode.id,
              message.type,
              message.item,
              message.description,
              attids,
              'availablenow' in message ? message.availablenow : 1,
              this.group,
              message.accessinstructions || null
            )

            const { groupid, newuser, newpassword } = await this.submitDraft(
              id,
              this.email,
              submitOptions
            )

            result = { id, groupid, newuser, newpassword }
          }

          console.log('Got result', result.id, result.groupid, result.newuser)
          results.push(result)

          const me = useAuthStore().user
          this.markSubmitted(parseInt(id), me)
        }
      }

      console.log('Done')
      // Clear only the type we just submitted, so a parallel draft of the other type
      // (e.g. a Wanted composed alongside this Offer) is not wiped.
      this.clearMessagesOfType(params.type)

      // We might have done this logged out.  By the time it has completed we will have an account, so we want to make
      // sure that the login page pops up rather than the signup page.
      useAuthStore().loggedInEver = true

      return results
    },
    prune() {
      if (this.messages && !Array.isArray(this.messages)) {
        // This is bad data.
        console.log('Bad compose messages, discard')
        this.messages = []
      }

      if (this.messages) {
        // Remove empty.
        this.messages = this.messages.filter((m) => m)

        // We want to clear any messages from our local store that are not fairly recent, otherwise we can confusingly
        // show an old message, which may then get edited to be a new one, leaving replies to the old message pointing
        // at the new one.  I'm looking at you, Craig.
        //
        // Also remove messages for other users.
        const myid = useAuthStore().user?.id

        this.messages = this.messages.filter((m) => {
          if (!m.savedAt) {
            // This can happen for legacy stores.
            m.savedAt = Date.now()
          } else if (Date.now() - m.savedAt > 7 * 24 * 60 * 60 * 1000) {
            return false
          }

          // A message saved by someone else is probably not ours.
          return !(m.savedBy && (!myid || m.savedBy !== myid))
        })
      }
    },
    clearMessages() {
      this.messages = []
    },
    // Clear the posts we just submitted of a given type, preserving a parallel
    // (non-submitted) draft of the other type. We drop both anything of this type
    // and anything already marked submitted — markSubmitted() strips the type off a
    // submitted message, so a type check alone would leave the submitted stub behind.
    // Falls back to clearing everything if no type is given.
    clearMessagesOfType(type) {
      if (!type) {
        this.messages = []
        return
      }
      this.messages = this.messages.filter(
        // Keep un-submitted drafts of a different type, and also keep an un-submitted
        // repost of this type: a login-deferred resume submits only the single
        // captured draft, so a parallel repost-in-progress of the same type must not
        // be silently wiped. (After a normal submit() every processed message - reposts
        // included - is already marked submitted, so this never leaves a stub behind.)
        (m) => m && !m.submitted && (m.type !== type || m.repostof)
      )
    },
  },
  getters: {
    message: (state) => (id) => {
      const m = state.messages[id]

      if (m) {
        m.id = id
      }

      return m
    },
    all: (state) => {
      const ret = []
      let gotOffer = false
      let gotWanted = false

      for (let id = 0; id < state.messages.length; id++) {
        const m = state.messages[id]

        if (m) {
          if (m.type === 'Offer') {
            gotOffer = true
          }

          if (m.type === 'Wanted') {
            gotWanted = true
          }

          m.id = id
          ret.push(m)
        }
      }

      // We want to ensure that we always return at least one offer or wanted.
      //
      // This can also happen, it seems, during the initial load before the Pinia
      // state has been restored.  We used to try to spot when the store didn't have the right messages and fix them
      // up, but because the state hadn't been restored we actually lost what was in there.
      // Fresh copies, flagged synthetic: they have no row in messages[] (callers
      // gate writes on composeStore.messages[m.id]) so they can never create the
      // sparse-array corruption the dual Offer/Wanted defaults used to cause.
      if (!gotOffer) {
        ret.push({ ...defaultOffer, id: ret.length, synthetic: true })
      }
      if (!gotWanted) {
        ret.push({ ...defaultWanted, id: ret.length, synthetic: true })
      }

      return ret
    },
    attachments: (state) => (id) => {
      return state.attachmentBump && state.messages[id]?.attachments
        ? state.messages[id].attachments
        : []
    },
    progress: (state) => {
      return (Math.min(state._progress, state.max - 1) * 100) / state.max
    },
    messageValid: (state) => (postType) => {
      // Is there at least one valid message of this type
      let valid = false

      if (state.messages?.length) {
        const messages = state.messages.filter((m) => {
          return m?.type === postType.value
        })

        valid = true

        for (const message of messages) {
          const atts = message.attachments ? message.attachments : []

          // Count only real (non-AI) photos - AI illustrations don't count as "having a photo"
          const realPhotos = atts.filter(
            (a) => !a.externalmods || a.externalmods.ai !== true
          )
          // A purely-numeric description ("24") is no more use than a blank one,
          // so it doesn't count as having a description.
          const desc = (message.description || '').trim()
          const hasDescription = desc !== '' && !isNumericOnlyBody(desc)
          const hasRealPhotos = realPhotos.length > 0

          // With no real photo the description must actually say something:
          // require at least 3 characters, so a bare "I"/"hi" no-photo post is
          // rejected (post 120808114 had a 1-char body "I"). A real photo carries
          // the post, so no description minimum applies then.
          const meaningfulDescription = hasDescription && desc.length >= 3

          // A message is valid if there is an item, the item isn't just a number
          // or a content-free catch-all ("anything"), and there is either a real
          // photo or a meaningful description. AI-only photos don't count as a
          // real photo, so they still require the 3-char-min description.
          if (
            !message.item ||
            !message.item.trim() ||
            isUnpostableItem(message.item) ||
            (!hasRealPhotos && !meaningfulDescription)
          ) {
            valid = false
          }
        }
      }

      return valid
    },
    postcodeValid: (state) => {
      return state.postcode?.name
    },
    noGroups: (state) => {
      return !state.postcode?.groupsnear?.length
    },
  },
})
