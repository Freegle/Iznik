import { defineStore } from 'pinia'
import { SocialLogin } from '@capgo/capacitor-social-login'
import { LoginError, SignUpError } from '~/api/APIErrors'
import { isBannedFailure } from '~/api/bannedFailure'
import { asLockdownError, runLockdownAware } from '~/api/lockdownConflict'
import {
  abortAllPendingRequests,
  enterLogoutMode,
  exitLogoutMode,
} from '~/api/BaseAPI'
import { action as clientAction } from '~/composables/useClientLog'
import { FlowName, useFlowTelemetry } from '~/composables/useFlowTelemetry'
import {
  beginSettingsSave,
  changedFields,
  noteSettingsSave,
} from '~/composables/useSettingsTelemetry'
import { useComposeStore } from '~/stores/compose'
import { useChatDraftStore } from '~/stores/chatdraft'
import { useGroupStore } from '~/stores/group'
import api from '~/api'
import { useMobileStore } from '@/stores/mobile'
import { useMiscStore } from '~/stores/misc'
import { useDebugStore } from '~/stores/debug'
import { trackConversion } from '~/composables/useTrackConversion'
import {
  clearRestoredSession,
  restoreSessionFromDevice,
  saveSessionForRestore,
} from '~/composables/useSessionRestore'

// Why a member joins a group, as PUT /memberships accepts it from the member themselves
// (addedorigin.fromClient in iznik-server-go).
export const JOIN_ORIGINS = ['manual', 'posted', 'replied', 'signup']

// How many 100ms retries we give the Google script before accepting that it is
// not coming. Five seconds is well past a normal load, and stopping matters:
// privacy extensions block the script outright, and an unbounded retry keeps a
// timer and a console line going for the life of the page.
const DISABLE_AUTOSELECT_MAX_TRIES = 50

// A login that lands on an account created this recently is treated as the
// registration itself (social logins create the account server-side, so the
// client only finds out here).
const NEW_ACCOUNT_WINDOW_MS = 5 * 60 * 1000

export const useAuthStore = defineStore('auth', {
  persist: {
    storage: piniaPluginPersistedstate.localStorage(),
    // We don't persist much about the user, to avoid data getting 'stuck'.  All we need is enough to log us
    // in, and information about which users have been used on this device.
    pick: ['auth', 'userlist', 'signInProofs', 'loggedInEver', 'loginType'],
  },
  state: () => ({
    auth: {
      // For APIv2
      jwt: null,

      // For APIv2,
      persistent: null,
    },

    loginStateKnown: false,
    forceLogin: false,
    // When the session was last successfully fetched (ms epoch, not
    // persisted). Lets boot code skip redundant refetches on layout swaps.
    userFetchedAt: 0,
    user: null,
    groups: [],
    loggedInEver: false,
    userlist: [],
    // What the server gave this browser when each of those accounts was signed in, by user id. It
    // only accepts that the browser was signed in to an account if we send this back.
    signInProofs: {},
    loginType: null,
    // A page that needs somebody to sign in can say why here, and the sign-in box shows it. Not persisted.
    loginReason: null,
    loginCount: 0,
    work: {}, // ModTools: moderator work counts
    discourse: {}, // ModTools: Discourse integration
  }),
  actions: {
    init(config) {
      this.config = config
      this.$api = api(config)

      // Don't get auth info via cookies.  That would mean that we rendered the page in SSR logged in, which
      // sounds good, but we would then return the store to the client for hydration.  That would include the
      // auth section which might lead to us being logged in as the wrong user.
    },
    setAuth(jwt, persistent) {
      this.auth.jwt = jwt
      this.auth.persistent = persistent

      // Hand the long-lived token to Block Store so the user's next Android device picks the
      // session up (Play Zero-Tap restoration). Deliberately not awaited: this runs on every
      // session refresh and must not add latency to an API response. It never rejects.
      saveSessionForRestore(persistent)
    },
    // Called from the boot paths on a device we have not logged in on yet: Block Store may
    // hold the session transferred from the user's previous Android device, before anything
    // is in localStorage. Returns whether we adopted one.
    async adoptRestoredSession() {
      // Telemetry for the mod logout-wave investigation (Discourse #10072): the one
      // question a cold start must answer is which layer lost the session - localStorage
      // gone (WebView storage did not survive the update), Block Store empty/broken (the
      // R8-runtime question), or the server rejecting stored creds (implicit_logout,
      // logged in wipeAuth). One event per cold boot; joins in Loki via {source="client"}
      // + action_name='session_restore'.
      if (this.auth.jwt || this.auth.persistent) {
        // Client-only: bootSession also runs during SSR, and the client log
        // channel is a browser batch.
        if (import.meta.client) {
          clientAction('session_restore', { outcome: 'had_credentials' })
        }
        return false
      }

      const persistent = await restoreSessionFromDevice()

      if (!persistent) {
        if (import.meta.client) {
          clientAction('session_restore', { outcome: 'nothing_to_adopt' })
        }
        return false
      }

      // No JWT: the persistent token alone authenticates, and GET /session mints a fresh JWT.
      this.setAuth(null, persistent)
      clientAction('session_restore', { outcome: 'adopted_from_blockstore' })

      return true
    },
    // An implicit logout: the server has told us these credentials are invalid
    // (401 or an empty result on the authoritative /session check). Clear
    // everything an explicit logout clears, including the Block Store copy.
    // Leaving Block Store behind meant an Android device whose localStorage was
    // evicted could keep re-adopting the same dead token, 401 again, and loop
    // back to the login screen indefinitely.
    wipeAuth() {
      // The server rejected stored credentials - the third layer of the logout-wave
      // telemetry (see adoptRestoredSession). Logged BEFORE the wipe so the event
      // still carries the dying session's context in the batched client log.
      if (import.meta.client) {
        clientAction('implicit_logout', {})
      }
      this.setAuth(null, null)
      this.setUser(null)
      // Deliberately not awaited, like saveSessionForRestore in setAuth: it
      // never rejects, and the wipe must not add latency to error handling.
      clearRestoredSession()
    },
    setUser(value, signInProof = null) {
      if (value) {
        // Remember that we have successfully logged in at some point.
        this.loggedInEver = true
        this.user = value

        // Ensure we have a basic set of settings.
        if (!this.user.settings) {
          this.user.settings = {}
        }

        if (!this.user.settings.notifications) {
          this.user.settings.notifications = {
            email: true,
            emailmine: false,
            push: true,
            facebook: true,
            app: true,
            dailypostspush: true,
          }
        }

        const miscStore = useMiscStore()
        if (!this.user.source && miscStore.source) {
          // Record that this user came from this source.
          console.log('Logged in and no source - update', value)
          this.saveAndGet({ source: miscStore.source })
        }

        // Ensure we don't store any password (it shouldn't get persisted anyway, but let's be careful).
        delete this.user.password

        this.addRelatedUser(value.id, signInProof)

        if (this.forceLogin) {
          // We have logged in.
          this.forceLogin = false
        }

        // Resume a compose submit that was deferred until login (e.g. the
        // poster's email was already registered so we forced a login). This is
        // gated on being logged in, NOT on forceLogin — forceLogin is not
        // persisted, so after a page refresh mid-login only the persisted
        // pendingSubmit (and draft) survive, and we still resume from here.
        const composeStore = useComposeStore()
        if (composeStore.pendingSubmit) {
          composeStore
            .resumePendingSubmit()
            .catch((e) => console.log('Resume deferred submit failed', e))
        }
      } else {
        this.user = null
      }
    },
    async addRelatedUser(id, proof = null) {
      if (id) {
        // Keep track of which users we log in as. Guard against a non-array
        // value: userlist is persisted to localStorage, and state shape drift
        // (older app versions, or a serialization quirk) can rehydrate it as an
        // object rather than an array, which would make .includes() throw.
        if (!Array.isArray(this.userlist)) {
          this.userlist = []
        }

        const known = this.userlist.includes(id)
        const proofs = { ...this.signInProofs }

        if (!known) {
          if (this.userlist.length > 9) {
            delete proofs[this.userlist.pop()]
          }

          this.userlist.unshift(id)
        }

        const newlyProved = Boolean(proof) && !proofs[id]

        if (proof && proofs[id] !== proof) {
          proofs[id] = proof
        }

        this.signInProofs = proofs

        if (newlyProved) {
          const accounts = this.userlist
            .filter((user) => proofs[user])
            .map((user) => ({ id: user, proof: proofs[user] }))

          if (accounts.length > 1) {
            try {
              // Logged in as multiple users.  Let the server know.  This can fail, but we don't care.
              await this.$api.session.related(accounts)
            } catch (e) {}
          }
        }
      }
    },
    clearRelated() {
      this.userlist = []
      this.signInProofs = {}
    },
    disableGoogleAutoselect(attempt = 0) {
      // SSR / torn-down test environments have no window. A bare `window`
      // identifier throws ReferenceError (not undefined) in that case, which
      // surfaced as an "uncaught exception after test teardown" when a
      // setTimeout-scheduled retry fired after the jsdom env was destroyed.
      if (typeof window === 'undefined') return
      if (window.google?.accounts?.id) {
        try {
          console.log('Disable Google autoselect')
          window.google.accounts.id.disableAutoSelect()
        } catch (e) {
          console.log('Ignore Google autoselect error', e)
        }
        return
      }

      // Google may never arrive - the script is blocked outright by many
      // privacy extensions. Retrying without end left a 100ms timer writing a
      // line to the member's console for the life of the page, and in the unit
      // tests those logs outlive the test file and race the worker shutdown,
      // failing the run with "Closing rpc while onUserConsoleLog was pending"
      // even though every test passed. Give it five seconds, then stop.
      if (attempt >= DISABLE_AUTOSELECT_MAX_TRIES) {
        console.log(
          'Google never loaded, so stopping trying to disable autoselect'
        )
        return
      }

      console.log("Google not yet loaded so can't disable")

      // Arrow rather than a bare method reference: setTimeout passes no
      // arguments, so the attempt count would reset to 0 every time and never
      // reach the limit, and the method would be called with no `this`.
      setTimeout(() => this.disableGoogleAutoselect(attempt + 1), 100)
    },
    // Abort all in-flight API requests. Used before logout to prevent
    // stale responses from arriving with Set-Cookie headers that would
    // re-establish the session cookie after we've cleared it.
    abortPendingRequests() {
      abortAllPendingRequests()
    },
    async logout() {
      const mobileStore = useMobileStore()

      // Enter logout mode: abort all in-flight requests AND keep the
      // controller aborted so any NEW requests triggered by Vue
      // re-rendering are also immediately killed.  Without this there is
      // a race: DELETE /api/session deletes the DB row, but a group or
      // user fetch initiated by a reactive watcher uses the still-valid
      // JWT, arrives at the server after the session is deleted, and
      // gets 401 → Sentry error.
      enterLogoutMode()

      try {
        // From the app, the push token goes too, so this phone stops getting this member's
        // notifications. Their other devices are not touched.
        await this.$api.session.logout(
          mobileStore.isApp ? mobileStore.mobilePushId || null : null
        )
      } catch (e) {
        // The sign-out did not happen, so the app has to keep working: leave logout mode or every
        // later request is aborted until the page is reloaded.
        exitLogoutMode()
        throw e
      }

      if (!mobileStore.isApp) {
        this.disableGoogleAutoselect()
      }

      if (mobileStore.isApp) {
        try {
          console.log('Try Facebook logout')
          const runtimeConfig = useRuntimeConfig()
          await SocialLogin.initialize({
            facebook: {
              appId: runtimeConfig.public.FACEBOOK_APPID,
              clientToken: runtimeConfig.public.FACEBOOK_CLIENTID,
            },
          })
          await SocialLogin.logout({ provider: 'facebook' })
          console.log('Facebook logout OK')
        } catch (e) {
          console.log('Ignore Facebook logout error', e)
        }

        try {
          console.log('Try Google logout')
          const runtimeConfig = useRuntimeConfig()
          await SocialLogin.initialize({
            google: {
              webClientId: runtimeConfig.public.GOOGLE_CLIENT_ID, // the web client id for Android and Web
              iOSClientId: runtimeConfig.public.GOOGLE_IOS_CLIENT_ID, // for iOS
            },
          })
          await SocialLogin.logout({ provider: 'google' })
          console.log('Google logout OK')
        } catch (e) {
          console.log('Ignore Google logout error', e)
        }

        this.logoutPushId()
      }
      // Drop the transferable copy too, or a restore onto a new device would sign a user
      // back in after they deliberately signed out.
      await clearRestoredSession()

      // We are going to reset the store, but there are a few things we want to preserve.
      const loginCount = this.loginCount
      const config = this.config
      const api = this.$api
      const loggedInEver = this.loggedInEver
      this.$reset()
      this.loginCount = loginCount
      this.config = config
      this.loggedInEver = loggedInEver
      this.$api = api

      // Drop any login-gated compose submit: it belongs to the user who just logged
      // out, and the compose store is persisted separately, so it would otherwise
      // survive and auto-fire on the NEXT person's login on this device.
      useComposeStore().clearPendingSubmit()

      // Unsent chat text is persisted by chat id, which the next person to sign in here could share.
      useChatDraftStore().clearAll()

      // Restore normal request handling now that logout is complete.
      exitLogoutMode()
    },
    async forget() {
      await this.$api.session.forget()
      await this.logout()
    },
    async restore() {
      await this.$api.session.restore()
      await this.fetchUser()
    },
    async login(params) {
      try {
        // Tell the server if this is a ModTools login so it can auto-confirm
        // group affiliation for Owners.
        const miscStore = useMiscStore()
        if (miscStore.modtools) {
          params.modtools = true
        }

        const res = await this.$api.session.login(params, false)
        const { persistent, jwt } = res
        this.setAuth(jwt, persistent)
        await this.fetchUser()

        // Social logins create the account server-side on first use, so a
        // brand-new account here means this login WAS the registration.
        if (params.fblogin || params.googlelogin || params.applelogin) {
          const added = Date.parse(this.user?.added)

          if (added && Date.now() - added < NEW_ACCOUNT_WINDOW_MS) {
            trackConversion('Register with Website')
          }
        }
      } catch (e) {
        if (e instanceof LoginError) {
          throw e
        }

        if (e.response?.status) {
          throw new LoginError(
            e.response.status,
            e.response.data?.status || 'Login failed'
          )
        }

        throw e
      }

      this.loginCount++
    },
    async lostPassword(email) {
      let unknown = false
      let worked = false
      let providers = []

      try {
        const ret = await this.$api.session.lostPassword(email)
        // Only report success when the backend actually queued a reset email.
        // ret:0 = email queued. ret:1 = social-login-only account (returned as
        // HTTP 200 with socialSignin:true) — no reset email is sent, so we must
        // not claim one was.
        worked = ret?.ret === 0
        // Which provider(s) a social-login-only account signs in with, so the
        // page can send the member to that button.
        if (ret?.socialSignin) {
          providers =
            Array.isArray(ret.providers) && ret.providers.length
              ? ret.providers
              : ['Google', 'Facebook']
        }
      } catch (e) {
        if (e.response?.status === 404) {
          // Unknown email (ret:2): no email sent, so worked stays false.
          unknown = true
        } else {
          console.log('Lost password error', e)
        }
      }

      return { unknown, worked, providers }
    },
    async unsubscribe(email) {
      let unknown = false
      let worked = false

      try {
        const ret = await this.$api.session.unsubscribe(email)
        unknown = ret?.unknown === true
        worked = ret?.emailsent === true && !unknown
      } catch (e) {
        console.log('Unsubscribe error', e)
      }

      return { unknown, worked }
    },
    async signUp(params) {
      try {
        const res = await this.$api.user.signUp(params, false)
        const { jwt, persistent } = res

        this.forceLogin = false
        this.setAuth(jwt, persistent)
        await this.fetchUser()

        // Signup confirmed by the server - this is the conversion point.
        trackConversion('Register with Website')
      } catch (e) {
        console.log('exception', e?.response?.data)

        if (e instanceof SignUpError) {
          throw e
        }

        if (e.response?.status === 409) {
          throw new SignUpError(
            409,
            e.response.data?.message || 'That email is already in use'
          )
        }

        throw new SignUpError(
          e.response?.status,
          e.response?.data?.message || 'Registration failed'
        )
      }

      this.loginCount++
    },
    async fetchUser() {
      // We're so vain, we probably think this call is about us.
      let me = null
      let groups = null
      let signInProof = null
      let serverError = false

      // Use V2 API (Go backend) - GET /session returns {me, groups, work, discourse, ...}
      if (this.auth.jwt || this.auth.persistent) {
        try {
          // The installed app's own version (App.getInfo()), so support can see which app a member
          // runs: the server records it in users_builddates. Null on the website, so not sent there.
          const appversion = useMobileStore().appVersion
          const sessionData = await this.$api.session.fetchv2(
            {
              webversion: this.config.public.BUILD_DATE,
              ...(appversion ? { appversion } : {}),
            },
            false
          )

          if (sessionData?.ret === 123) {
            // Server kill switch: GET /session returns HTTP 200 with ret:123 when
            // this client build is older than app_min_webversion and is therefore
            // too old to function. The auth tokens are still valid, so we must NOT
            // clear them - doing so would silently log the user out and bounce them
            // to the login screen, which looks like a generic failure. Instead
            // surface a clear "app is out of date" message and stop here.
            useMiscStore().setAppOutOfDate(sessionData.status)
            this.loginStateKnown = true
            return this.user
          }

          if (sessionData && sessionData.me && sessionData.me.id) {
            me = sessionData.me

            // Attach emails to the user object for client code that accesses user.emails.
            me.emails = sessionData.emails || []

            groups = sessionData.groups || []
            signInProof = sessionData.signinproof || null

            // Fetch full group details for each membership. The session response
            // only returns membership-specific data (groupid, role, etc.) - group
            // details (name, type, region, bbox) come from the cached group store.
            if (groups.length > 0) {
              const groupStore = useGroupStore()

              // Deliberately not awaited: session resolution (and therefore
              // first paint, which the layouts gate on fetchUser) must not
              // wait for full group details - they fill in reactively.
              Promise.resolve(
                groupStore.fetchBatch(groups.map((g) => g.groupid))
              ).catch((e) => {
                console.log('Group batch fetch failed', e?.message)
              })
            }

            // Update JWT/persistent if returned (session refresh).
            if (sessionData.jwt) {
              this.setAuth(
                sessionData.jwt,
                sessionData.persistent || this.auth.persistent
              )
            }

            // ModTools work counts and Discourse stats.
            if (sessionData.work) {
              this.work = sessionData.work
            }
            if (sessionData.discourse) {
              this.discourse = sessionData.discourse
            }
          }
        } catch (e) {
          // 401/404 means our JWT is genuinely invalid, and nothing else clears it:
          // BaseAPI leaves auth alone on every 401, so it is wiped below when no
          // user came back.  Any other error (500, network timeout) is a server
          // problem — the JWT may still be valid so we must not wipe it.
          // A network failure has no status at all ("Too many retries, give
          // up" when the app resumes before its connection is back), and must
          // count as a server problem too, or a phone waking up logs out.
          const status = e?.response?.status
          if (status !== 401 && status !== 404) {
            serverError = true
          }
          console.log('Exception fetching user, status', status)
        }
      }

      if (me) {
        if (groups && groups.length) {
          this.groups = groups
        } else {
          // We asked for groups but got none, so we're not a member of any.
          this.groups = []
        }

        // Set the user, which will trigger various re-rendering if we were required to be logged in.
        this.setUser(me, signInProof)
        this.userFetchedAt = Date.now()

        await this.savePushId() // Tell server our mobile push notification id, if available

        const composeStore = useComposeStore()
        const email = composeStore.email

        if (me.email && email !== me.email) {
          // Save off our current email from the account for use in post composing.  Old values might be stuck
          // because persisted.
          composeStore.email = me.email
        }

        if (import.meta.client) {
          // The server holds marketing consent. The login box can only give it, and only when the
          // member saw the form and left the box ticked; withdrawing is done in Settings.
          const miscStore = useMiscStore()

          if (miscStore.marketingConsentTicked) {
            try {
              if (!me.marketingconsent) {
                await this.$api.session.save({ marketingconsent: true })
                me.marketingconsent = true
              }

              miscStore.setMarketingConsentTicked(false)
            } catch (e) {
              console.log('Failed to save marketing consent', e)
            }
          }
        }
      } else if (!serverError) {
        // No user returned and no server error — auth is genuinely invalid.
        this.wipeAuth()
      }

      this.loginStateKnown = true

      return this.user
    },
    async saveAboutMe(value) {
      const data = await this.$api.session.save({
        aboutme: value,
      })
      await this.fetchUser()
      return data
    },
    async saveEmail(email) {
      const data = await this.$api.session.save({ email })
      await this.fetchUser()
      return data
    },
    async saveMicrovolunteering(value) {
      const data = await this.$api.user.save({
        id: this.user?.id,
        trustlevel: value,
      })
      await this.fetchUser()
      return data
    },
    async unbounce(id) {
      await this.$api.user.unbounce(id)
      this.user.bouncing = 0
    },
    async unbounceMT(id) {
      // ModTools - unbounce for another user
      await this.$api.user.unbounce(id)
    },
    async saveAndGet(params) {
      // plans/active/2026-09-27-lockdown-switch.md section 10.5: display
      // name, about me and avatar changes are refused with a short message
      // while the "profile" surface is held. This is the single choke point
      // both go through, so it's the one place that needs to know about
      // that 409 - runLockdownAware turns it into a tagged, readable error
      // (api/lockdownConflict.js) instead of the raw response, and any
      // other failure propagates untouched.
      return await runLockdownAware(async () => {
        console.log('Save and get', params)

        // Flow telemetry (only has an effect while the settings page is open): which fields this
        // save changes, by name, and whether it worked.
        beginSettingsSave()
        const flow = useFlowTelemetry(FlowName.SETTINGS)
        const changed = changedFields(this.user, params)
        flow.submit()

        try {
          const saved = await this.$api.session.save(params)
          console.log('Saved')

          // A refused validation key comes back as HTTP 200 with a non-zero ret, which the API layer
          // does not treat as an error.
          if (params.key && saved?.ret) {
            throw new Error(saved.status || 'Validation key refused')
          }

          const user = await this.fetchUser()
          console.log('Fetched user', JSON.stringify(user))
          flow.submitResult(true, 200, null)
          noteSettingsSave(changed)
          return user
        } catch (e) {
          flow.submitResult(
            false,
            e?.response?.status ?? null,
            asLockdownError(e) ? 'lockdown' : 'error'
          )
          throw e
        }
      })
    },
    async setGroup(params, nofetch) {
      await this.$api.memberships.update(params)

      if (!nofetch) {
        await this.fetchUser()
      }
    },
    async leaveGroup(userid, groupid) {
      await this.$api.memberships.leaveGroup({
        userid,
        groupid,
      })
      await this.fetchUser()
      return this.user
    },
    // origin says why they are joining: one of JOIN_ORIGINS, the values the server accepts
    // from a member. Anything else is a caller's mistake, refused here rather than stored as a
    // wrong reason. manual is still sent for an API from before origin, which reads true as
    // manual and false as replied.
    async joinGroup(userid, groupid, origin) {
      if (!JOIN_ORIGINS.includes(origin)) {
        throw new Error(
          `joinGroup: origin must be one of ${JOIN_ORIGINS.join(', ')}, not ${origin}`
        )
      }

      try {
        await this.$api.memberships.joinGroup({
          userid,
          groupid,
          origin,
          manual: origin === 'manual',
        })
      } catch (e) {
        // A banned member's own join is refused server-side (403 "Failed - banned").
        // Swallow it silently: we don't reveal the ban to them, we just don't join.
        // Anything else is a real error and must propagate.
        if (isBannedFailure(e)) {
          return this.user
        }
        throw e
      }
      await this.fetchUser()
      return this.user
    },
    async savePushId() {
      const mobileStore = useMobileStore()
      let dbg = null
      try {
        dbg = useDebugStore()
      } catch (e) {}
      // Detailed instrumentation: we had iOS devices obtain an FCM token but no
      // FCMIOS row ever appear server-side. Log every guard decision, the
      // outgoing PATCH, and any thrown error (the save() call below was
      // previously un-try/catch'd, so on the un-awaited registration-listener
      // path a rejection was swallowed silently).
      dbg?.info('savePushId called', {
        userPresent: this.user !== null,
        userId: this.user?.id ?? null,
        mobilePushIdType: typeof mobileStore.mobilePushId,
        mobilePushIdLen:
          typeof mobileStore.mobilePushId === 'string'
            ? mobileStore.mobilePushId.length
            : 0,
        isiOS: mobileStore.isiOS,
        alreadyAccepted:
          mobileStore.acceptedMobilePushId === mobileStore.mobilePushId,
      })
      // Tell server our push notification id if logged in.
      //
      // We deliberately do NOT suppress on acceptedMobilePushId any more. The old
      // optimisation only sent the token to the server the first time it saw a
      // given token, then never again. That left no way to recover if the row
      // never persisted, or was later deleted server-side (e.g. a push send hit a
      // transiently-invalid token and pruned the subscription): the client kept
      // thinking it was registered and never re-asserted it. Re-sending on every
      // launch/resume is a cheap idempotent upsert (INSERT ... ON DUPLICATE KEY
      // UPDATE keyed on subscription) and makes registration self-healing — which
      // is also the behaviour reRegisterPush-on-resume was added to provide.
      if (
        this.user !== null &&
        typeof mobileStore.mobilePushId === 'string' &&
        mobileStore.mobilePushId.length > 0
      ) {
        const params = {
          notifications: {
            push: {
              type: mobileStore.isiOS ? 'FCMIOS' : 'FCMAndroid',
              subscription: mobileStore.mobilePushId,
              deviceuserinfo: mobileStore.deviceuserinfo,
            },
          },
        }
        dbg?.info('savePushId: sending PATCH /session', {
          type: params.notifications.push.type,
          subLen: params.notifications.push.subscription.length,
        })
        try {
          const resp = await this.$api.session.save(params)
          mobileStore.acceptedMobilePushId = mobileStore.mobilePushId
          dbg?.info('savePushId: saved OK', {
            resp:
              typeof resp === 'object'
                ? JSON.stringify(resp).slice(0, 200)
                : String(resp),
          })
          console.log('savePushId: saved OK', resp)
        } catch (e) {
          dbg?.info('savePushId: save FAILED', {
            error: e?.message ?? String(e),
          })
          console.log('savePushId: save FAILED', e)
        }
      } else {
        dbg?.info('savePushId: skipped — not logged in or no token')
      }
    },
    // The server forgot this phone's token for the member who signed out (logout sends it).
    // Zap acceptedMobilePushId so the token is sent again for whoever signs in next.
    logoutPushId() {
      const mobileStore = useMobileStore()
      mobileStore.acceptedMobilePushId = false
      console.log('logoutPushId')
    },
    async makeEmailPrimary(email) {
      await api(this.config).user.addEmail(this.user?.id, email, true)
      return await this.fetchUser()
    },
    async removeEmail(email) {
      if (this.user) {
        await api(this.config).user.removeEmail(this.user.id, email)
        await this.fetchUser()
      }
    },
    async merge(params) {
      // ModTools - merge two user accounts
      await api(this.config).user.merge(
        params.email1,
        params.email2,
        params.id1,
        params.id2,
        params.reason
      )
    },
  },
  getters: {
    member: (state) => (id) => {
      if (state.user) {
        for (const group of state.groups) {
          if (parseInt(group.groupid) === parseInt(id)) {
            return group.role
          }
        }
      }

      return false
    },
  },
})
