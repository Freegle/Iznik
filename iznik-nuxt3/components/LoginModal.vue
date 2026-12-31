<template>
  <b-modal
    v-if="!loggedIn"
    id="loginModal"
    ref="loginModal"
    v-model="showModal"
    :data-instance="instanceId"
    no-fade
    size="lg"
    no-trap
    :no-close-on-backdrop="forceLogin"
    :hide-header-close="forceLogin"
    :no-close-on-esc="forceLogin"
    hide-footer
    modal-class="verytop"
    scrollable
  >
    <template #title>
      <div class="signin-accent" />
      <div class="signin-header">
        <span class="signin-logo-wrap">
          <img src="/icons/favicon-32x32.png" class="signin-logo" />
        </span>
        <span class="signin-title">
          {{ signUp ? 'Join Freegle' : 'Welcome back' }}
        </span>
        <span class="signin-switch">
          <b-button
            v-if="signUp"
            variant="secondary"
            size="sm"
            class="test-already-a-freegler"
            @click.prevent="clickShowSignIn"
          >
            Log in
          </b-button>
          <b-button
            v-else
            variant="secondary"
            size="sm"
            @click.prevent="clickShowSignUp"
          >
            Join
          </b-button>
        </span>
      </div>
    </template>
    <p v-if="loginReason" class="text-center mb-2">
      {{ loginReason }}
    </p>
    <p v-if="loginType" class="text-center text-muted small mb-2">
      You usually use {{ loginType }}
    </p>
    <div class="signin-container">
      <div class="signin__section--social">
        <b-button
          v-if="facebookNeedsCookies"
          class="social-button social-button--facebook social-button--cookie-off"
          title="Turned off by your cookie choices"
          @click="openCookieChoices"
        >
          <b-img
            src="/signinbuttons/facebook-logo.png"
            class="social-button__image"
          />
          <span class="p-2 text--medium fw-bold">Continue with Facebook</span>
          <v-icon icon="lock" class="social-button__lock" />
        </b-button>
        <b-button
          v-else
          class="social-button social-button--facebook"
          :disabled="facebookDisabled"
          @click="loginFacebook"
        >
          <b-img
            src="/signinbuttons/facebook-logo.png"
            class="social-button__image"
          />
          <span class="p-2 text--medium fw-bold">Continue with Facebook</span>
        </b-button>
        <b-button
          v-if="isiOS"
          class="social-button social-button--apple"
          :disabled="appleDisabled"
          @click="loginAppleApp"
        >
          <b-img
            src="signinbuttons/Apple_logo_white.svg"
            class="social-button__image"
          />
          <span class="p-2 social-button__text fw-bold"
            >Sign in with Apple</span
          >
        </b-button>
        <b-button
          v-if="isApp"
          class="social-button social-button--google-app"
          @click="loginGoogleApp"
        >
          <b-img
            src="/signinbuttons/google-logo.svg"
            class="social-button__image"
          />
          <span class="p-2 text--medium fw-bold">Continue with Google</span>
        </b-button>
        <b-button
          v-else-if="googleNeedsCookies"
          class="social-button social-button--google-app social-button--cookie-off"
          title="Turned off by your cookie choices"
          @click="openCookieChoices"
        >
          <b-img
            src="/signinbuttons/google-logo.svg"
            class="social-button__image"
          />
          <span class="p-2 text--medium fw-bold">Continue with Google</span>
          <v-icon icon="lock" class="social-button__lock" />
        </b-button>
        <div
          v-if="!isApp"
          v-show="!googleNeedsCookies"
          id="googleLoginButton"
          ref="googleLoginButton"
          class="social-button social-button--google clickme"
        />
        <p v-if="cookieBlockedProviders" class="cookie-off-note">
          <v-icon icon="lock" class="me-1" />
          <span v-if="cookiesAnswered">
            {{ cookieBlockedProviders }} sign in
            {{ cookieBlockedProviders.includes(' and ') ? 'are' : 'is' }}
            turned off by your cookie choices.
            <a href="#" @click.prevent="openCookieChoices"
              >Change cookie settings</a
            >
          </span>
          <span v-else>
            To sign in with {{ cookieBlockedProviders }}, please respond to the
            cookie banner below.
          </span>
        </p>
        <notice-message v-if="socialblocked" variant="warning" class="mt-2">
          Social sign in blocked - check your ad blocker settings.
        </notice-message>
        <b-alert v-if="socialLoginError" variant="danger" :model-value="true">
          {{ socialLoginError }}
        </b-alert>
      </div>
      <div class="divider__wrapper">
        <span class="divider" />
        <span class="divider__text">OR</span>
        <span class="divider" />
      </div>
      <div class="signin__section--freegle">
        <b-form
          id="loginform"
          ref="form"
          action="/"
          autocomplete="on"
          method="post"
          @submit="loginNative"
        >
          <!-- Something is missing: above the boxes, because that is where we send them. On a
               small phone under the button is out of sight. -->
          <b-alert
            v-if="nativeLoginError && missingFields.length"
            variant="danger"
            :model-value="true"
            class="mb-2"
          >
            {{ nativeLoginError }}
          </b-alert>
          <b-form-group
            v-if="signUp"
            label="Your name"
            label-for="fullname"
            class="mb-2"
          >
            <b-form-input
              id="fullname"
              v-model="fullname"
              name="fullname"
              :class="{ 'border-danger': fullNameError }"
              autocomplete="name"
              placeholder="Your name"
            />
          </b-form-group>
          <EmailValidator
            v-model:email="email"
            v-model:valid="emailValid"
            size="md"
            :input-class="emailError ? 'border-danger' : ''"
          />
          <NoticeMessage v-if="referToGoogleButton" class="mb-2">
            Tip: Use <em>Continue with Google</em> above instead.
          </NoticeMessage>
          <NoticeMessage
            v-else-if="googleUnavailableForGmail"
            variant="warning"
            class="mb-2"
          >
            <span v-if="signUp">
              Google sign in isn't loading. You can join with a password
              instead, and still use Google later.
            </span>
            <span v-else>
              Google sign in isn't loading. Please reload the page, or try again
              in a few minutes. If it still doesn't work, contact
              <ExternalLink href="mailto:support@ilovefreegle.org"
                >support@ilovefreegle.org</ExternalLink
              >.
            </span>
          </NoticeMessage>
          <PasswordEntry
            v-model="password"
            :original-password="password"
            :error-border="passwordError"
            :placeholder="signUp ? 'Choose password' : 'Password'"
          />
          <b-button
            variant="primary"
            class="w-100 mt-2"
            type="submit"
            value="login"
          >
            {{ signUp ? 'Join Freegle!' : 'Log in' }}
          </b-button>
          <b-alert
            v-if="nativeLoginError && !missingFields.length"
            variant="danger"
            :model-value="true"
            class="mt-2 mb-0"
          >
            {{ nativeLoginError }}
          </b-alert>
        </b-form>
        <div v-if="!signUp" class="text-center mt-2">
          <a href="#" class="forgot-link" @click.prevent="forgot">
            Forgot password?
          </a>
        </div>
      </div>
    </div>
    <div class="signin-footer">
      <b-form-checkbox
        id="marketingConsent"
        v-model="marketingConsent"
        name="marketingConsent"
        class="small"
      >
        We'll keep in touch by email about what's happening and other ways to
        support Freegle.
      </b-form-checkbox>
      <p v-if="signUp" class="small text-muted mt-2 mb-0 text-center">
        Signing up accepts our
        <nuxt-link no-prefetch to="/terms" target="_blank">Terms</nuxt-link>
        and
        <nuxt-link no-prefetch to="/privacy" target="_blank"
          >Privacy Policy</nuxt-link
        >.
      </p>
      <p v-if="isModTools" class="small text-muted mt-1 mb-0 text-center">
        By logging in, you confirm your groups remain affiliated with Freegle.
      </p>
    </div>
  </b-modal>
</template>
<script setup>
import {
  ref,
  computed,
  watch,
  defineAsyncComponent,
  onBeforeUnmount,
  onMounted,
  nextTick,
} from 'vue'
import { storeToRefs } from 'pinia'
import * as Sentry from '@sentry/browser'
import { SocialLogin } from '@capgo/capacitor-social-login'
import { SignInWithApple } from '@capacitor-community/apple-sign-in'
import EmailValidator from './EmailValidator'
import { useRoute, useRouter } from '#imports'
import { LoginError, SignUpError } from '~/api/BaseAPI'
import { useRuntimeConfig } from '#app'
import { useAuthStore } from '~/stores/auth'
import { useMiscStore } from '~/stores/misc'
import { useMe } from '~/composables/useMe'
import Api from '~/api'
import { useMobileStore } from '@/stores/mobile' // APP
import { useLoginTelemetry } from '~/composables/useLoginTelemetry'
import { socialLoginOutcome } from '~/composables/useSocialLoginOutcome'
import {
  googleButtonFailureKind,
  inAppBrowser,
} from '~/composables/useGoogleButtonReport'
import { action } from '~/composables/useClientLog'
import { focusProblem } from '~/composables/useFocusProblem'

const ExternalLink = defineAsyncComponent(
  () => import('~/components/ExternalLink')
)
const NoticeMessage = defineAsyncComponent(
  () => import('~/components/NoticeMessage')
)
const PasswordEntry = defineAsyncComponent(
  () => import('~/components/PasswordEntry')
)

// Setup
const authStore = useAuthStore()
const miscStore = useMiscStore()
const runtimeConfig = useRuntimeConfig()
const route = useRoute()
const router = useRouter()
const { me, loggedIn } = useMe()
const mobileStore = useMobileStore()

const api = Api(runtimeConfig)

// Refs
// Shown on the modal root as data-instance. A test that finds a login modal
// still open can then say whether it is the copy it typed into or a newer one
// that replaced it.
const instanceId = ++instanceCounter
const bump = ref(Date.now())
const fullname = ref(null)
const email = ref(null)
const emailValid = ref(false)
const password = ref(null)
const marketingConsent = computed({
  get: () => !!miscStore.marketingConsentTicked,
  set: (value) => miscStore.setMarketingConsentTicked(value),
})
const isModTools = computed(() => miscStore.modtools)
// GET /session said this build is too old (ret:123). We have no user, but
// signing in again cannot fix that, and the login screen would hide the notice
// telling them to update. So the modal never opens while that is true.
const appOutOfDate = computed(() => miscStore.appOutOfDate)
const showModal = ref(false)
const pleaseShowModal = ref(false)
const showSignUp = ref(false)
const forceSignIn = ref(false)
const nativeLoginError = ref(null)
// The boxes left empty when the form was last refused, in the order they appear.
const missingFields = ref([])
const socialLoginError = ref(null)
const initialisedSocialLogin = ref(false)
const googleRenderFailed = ref(false)
// Our cookie tool holds back Google's sign-in script until a member allows
// Functional cookies, and Facebook's until they allow Advertisement cookies.
// Without that there is no button to draw, and the member needs telling why.
const googleNeedsCookies = ref(false)
const facebookNeedsCookies = ref(false)
const cookiesAnswered = ref(false)
const nativeBump = ref(1)
const timerElapsed = ref(false)
const buttonClicked = ref(false)
let bumpTimer = null
let googleRenderTimer = null
let googleDrawStarted = 0
let googleFailureReported = false
const form = ref(null)
const loginModal = ref(null)
const googleLoginButton = ref(null)

// Store refs
const { loggedInEver } = storeToRefs(authStore)
const { loginType, forceLogin, loginReason } = storeToRefs(authStore)

// Computed
const clientId = computed(() => {
  return runtimeConfig.public.GOOGLE_CLIENT_ID
})

const isApp = ref(mobileStore.isApp) // APP

const isiOS = ref(mobileStore.isiOS) // APP

const facebookDisabled = computed(() => {
  if (isApp.value) return false
  return (
    bump.value &&
    !facebookNeedsCookies.value &&
    typeof window.FB === 'undefined'
  )
})

const googleDisabled = computed(() => {
  return bump.value && googleRenderFailed.value && !googleNeedsCookies.value
})

const cookieBlockedProviders = computed(() => {
  if (isApp.value) return null
  const names = []
  if (googleNeedsCookies.value) names.push('Google')
  if (facebookNeedsCookies.value) names.push('Facebook')
  return names.length ? names.join(' and ') : null
})

const appleDisabled = computed(() => {
  // APP
  if (!isiOS.value) return true
  return parseFloat(mobileStore.osVersion) < 13
})

const socialblocked = computed(() => {
  const googleActuallyDisabled = isApp.value ? false : googleDisabled.value // APP
  const ret =
    bump.value &&
    initialisedSocialLogin.value &&
    (facebookDisabled.value || googleActuallyDisabled) &&
    timerElapsed.value
  return ret
})

const signUp = computed(() => {
  if (forceSignIn.value) {
    return false
  } else {
    // A page that says why somebody has to sign in is talking to a member, even in a new browser.
    return (!loggedInEver.value && !loginReason.value) || showSignUp.value
  }
})

const googleAddress = computed(() => {
  return Boolean(
    email.value?.toLowerCase().includes('gmail') ||
    email.value?.toLowerCase().includes('googlemail')
  )
})

// Only point at the Google button while there is a Google button to point at.
const referToGoogleButton = computed(() => {
  return (
    googleAddress.value &&
    !googleRenderFailed.value &&
    !googleNeedsCookies.value
  )
})

// A Google account may never have had a password, so "try the password box"
// is not an answer. Forgot password sets one.
const googleUnavailableForGmail = computed(() => {
  return (
    googleAddress.value && googleRenderFailed.value && !googleNeedsCookies.value
  )
})

const fullNameError = computed(() => {
  return nativeBump.value && buttonClicked.value && !fullname.value
})

const formFields = computed(() => {
  return [fullname.value, email.value, password.value, marketingConsent.value]
})

const emailError = computed(() => {
  return (
    nativeBump.value && buttonClicked.value && !email.value // Only show error if email is truly empty
  )
})

const passwordError = computed(() => {
  return nativeBump.value && buttonClicked.value && !password.value
})

// Lifecycle hooks
// The marketing consent box starts ticked the first time the form is shown. A member who then
// unticks it keeps it unticked. Only a shown form does this: a member who is already signed in
// never sees the box, so nothing is ticked for them.
watch(
  showModal,
  (shown) => {
    if (
      shown &&
      (miscStore.marketingConsentTicked === null ||
        miscStore.marketingConsentTicked === undefined)
    ) {
      miscStore.setMarketingConsentTicked(true)
    }
  },
  { immediate: true }
)

onMounted(() => {
  document.addEventListener('cookieyes_consent_update', onCookieConsentChanged)
})

// Methods

// A social sign-in that dies inside the provider SDK never reaches our API, so
// this is the only place it can be reported from. Without it the failure is
// visible to the member and to nobody else: Facebook login on the iOS app was
// dead for five days in August 2026 before a support ticket surfaced it.
function socialLoginFailed(provider, message, error, cancelled) {
  socialLoginError.value = message

  const outcome = cancelled
    ? 'cancelled'
    : socialLoginOutcome(error?.message ?? message)

  if (outcome === 'cancelled') {
    // The member changed their mind. Not a fault.
    return
  }

  let platform = 'web'

  if (isApp.value) {
    platform = isiOS.value ? 'ios-app' : 'android-app'
  }

  if (outcome === 'device') {
    // This phone cannot sign in with that provider, or this build is misconfigured. Count it in the
    // logs (a spike is the signal), and leave a breadcrumb so any event that follows has the context.
    Sentry.addBreadcrumb({
      category: 'social-login',
      level: 'warning',
      message: error?.message ?? message,
      data: { provider, platform },
    })
    action('social_login_device_unavailable', {
      provider,
      platform,
      reason: error?.message ?? message,
    })
    return
  }

  Sentry.captureException(error instanceof Error ? error : new Error(message), {
    tags: {
      social_login_provider: provider,
      social_login_platform: platform,
    },
    extra: { message },
  })
}

function tryLater(native) {
  if (native) {
    nativeLoginError.value = 'Something went wrong; please try later.'
  } else {
    socialLoginFailed(
      loginType.value || 'unknown',
      'Something went wrong; please try later.'
    )
  }
}

function bumpIt() {
  // Force reconsideration of social signin disabled.  Need to do that regularly in case the SDKs haven't loaded
  // by the time we open the modal.
  bump.value = Date.now()

  // And similarly naive signin.  This helps with some password managers which don't trigger events properly.
  nativeBump.value++

  if (showModal.value) {
    bumpTimer = setTimeout(bumpIt, 500)
  }
}

function show() {
  pleaseShowModal.value = true
  nativeLoginError.value = null
  socialLoginError.value = null
  buttonClicked.value = false

  setTimeout(() => {
    timerElapsed.value = true
  }, 3000)

  bumpIt()
}

function showLogin() {
  forceSignIn.value = true
  showSignUp.value = false
  show()
}

function hide() {
  pleaseShowModal.value = false
}

// The 'Register with Website' conversion event fires on confirmed signup
// success in stores/auth.js (signUp for email, login for social), not on
// button click.

function loginNative(e) {
  loginTelemetry.submit()

  if (signUp.value) {
    api.bandit.chosen({
      uid: 'signUpModal',
      variant: 'native',
    })
  }

  nativeLoginError.value = null
  missingFields.value = []
  socialLoginError.value = null
  buttonClicked.value = true
  e.preventDefault()
  e.stopPropagation()

  // Probably this is someone who is already a user and is trying to log in, but has cleared their cache
  // (so we've forgotten that they've previously signed in) and hasn't noticed that they need to switch.
  const confused = !fullname.value && email.value && password.value

  if (!confused && signUp.value) {
    if (!fullname.value || emailError.value || !password.value) {
      refuseIncomplete()
    } else {
      const details = {
        email: email.value,
        password: password.value,
        displayname: fullname.value,
      }

      // Signing up on a community's join page, where every logged-out Join lands: the account
      // is created on that community, so the membership records it as a signup.
      const joinGroupid = route.path.startsWith('/explore/join/')
        ? parseInt(route.params.id)
        : null

      if (joinGroupid) {
        details.groupid = joinGroupid
        details.origin = 'signup'
      }

      authStore
        .signUp(details)
        .then(async () => {
          loginType.value = 'email/password'

          // We are now logged in. Prompt the browser to remember the credentials.
          if (window.PasswordCredential) {
            try {
              const c = new window.PasswordCredential(e.target)
              navigator.credentials
                .store(c)
                .then(function () {
                  pleaseShowModal.value = false
                })
                .catch((err) => {
                  console.error('Failed to save credentials', err)
                  pleaseShowModal.value = false
                })
            } catch (e) {
              pleaseShowModal.value = false
            }
          } else {
            pleaseShowModal.value = false
          }

          // Pick up the new user
          await authStore.fetchUser()

          if (route.path === '/' || !route.path) {
            // We've signed up from the home page.  Send them to the explore page to find a group.
            router.push('/explore')
          }
        })
        .catch((e) => {
          console.log('Signup failed', e)
          if (e instanceof SignUpError) {
            console.log('Login error')
            nativeLoginError.value = e.status
          } else {
            throw e // let others bubble up
          }
        })
    }
  } else if (emailError.value || passwordError.value) {
    refuseIncomplete()
    // This whole arm is a race: it's only entered when a login is submitted
    // before the async email validation has come back, so whether a given
    // end-to-end run takes this branch at all - not just the
    // PasswordCredential lines inside it - depends on which of the two wins
    // on the day. That used to only swing the PasswordCredential lines
    // (harmless, already excluded below), but the ORM migration (PR #1230)
    // changed apiv2's response timing enough to also flip whether this arm
    // is entered at all in a Playwright run, tripping Coveralls' "coverage
    // decreased" check on a branch that changes nothing here - this arm and
    // the plain login() arm below both call authStore.login with identical
    // arguments. Widening the ignore to the whole arm, not just the
    // PasswordCredential lines - same treatment as SpinButton.vue's timer
    // line (PR #910). Excluded from V8/Playwright coverage only; vitest
    // (istanbul, which ignores v8 comments) still counts it.
    /* v8 ignore start */
  } else if (email.value && password.value && !emailValid.value) {
    // Email validation may still be in progress - attempt login anyway
    // If the email is invalid, the server will reject it
    console.log('Attempting login with potentially unvalidated email')
    authStore
      .login({
        email: email.value,
        password: password.value,
      })
      .then(() => {
        loginType.value = 'email/password'

        // We are now logged in. Prompt the browser to remember the credentials.
        if (window.PasswordCredential) {
          try {
            // We used to pass in the DOM element, but in Chrome 92 that causes a crash.
            const c = new window.PasswordCredential({
              id: email.value,
              password: password.value,
            })
            navigator.credentials
              .store(c)
              .then(function () {
                pleaseShowModal.value = false
              })
              .catch(function (e) {
                console.log('Failed to store credentials', e)
                pleaseShowModal.value = false
              })
          } catch (e) {
            console.log('Error setting up credential storage', e)
            pleaseShowModal.value = false
          }
        } else {
          pleaseShowModal.value = false
        }
      })
      .catch((e) => {
        console.log('Login error', e)
        if (e instanceof LoginError) {
          nativeLoginError.value = e.status
        } else {
          throw e // let others bubble up
        }
      })
    /* v8 ignore stop */
  } else {
    // Login
    authStore
      .login({
        email: email.value,
        password: password.value,
      })
      .then(() => {
        loginType.value = 'email/password'

        // We are now logged in. Prompt the browser to remember the credentials.
        if (window.PasswordCredential) {
          try {
            // We used to pass in the DOM element, but in Chrome 92 that causes a crash.
            const c = new window.PasswordCredential({
              id: email.value,
              password: password.value,
            })
            navigator.credentials
              .store(c)
              .then(function () {
                pleaseShowModal.value = false
              })
              .catch((err) => {
                console.error('Failed to save credentials', err)
                pleaseShowModal.value = false
              })
          } catch (e) {
            console.log('Failed to save credentials2', e)
            pleaseShowModal.value = false
          }
        } else {
          pleaseShowModal.value = false
        }
      })
      .catch((e) => {
        console.log('Login failed', e)
        if (e instanceof LoginError) {
          console.log('Login error')
          nativeLoginError.value = e.status
        } else {
          throw e // let others bubble up
        }
      })
  }
}

// Something is missing: say which boxes, and go to the first of them.
function refuseIncomplete() {
  const boxes = [
    signUp.value && !fullname.value && ['name', 'name', 'fullname'],
    !email.value && ['email', 'email address', 'email'],
    !password.value && ['password', 'password', 'password'],
  ].filter(Boolean)
  const words = boxes.map(([, label]) => label)

  missingFields.value = boxes.map(([field]) => field)
  nativeLoginError.value =
    'Please enter your ' +
    (words.length > 1
      ? words.slice(0, -1).join(', ') + ' and ' + words[words.length - 1]
      : words[0]) +
    '.'

  const root = form.value?.$el || form.value
  const [, , key] = boxes[0]
  focusProblem(root?.querySelector?.(`[name="${key}"], #${key}`))
}

async function loginFacebook() {
  loginTelemetry.submit()

  if (signUp.value) {
    await api.bandit.chosen({
      uid: 'signUpModal',
      variant: 'facebook',
    })
  }

  nativeLoginError.value = null
  socialLoginError.value = null

  // App: https://github.com/capacitor-community/facebook-login

  if (isApp.value) {
    // APP
    console.log('Facebook app start')

    try {
      const loginOptions = {
        provider: 'facebook',
        options: {
          permissions: [
            'email',
            // 'public_profile'
            // 'user_birthday',
            // 'user_photos',
            // 'user_gender',
          ],
        },
      }
      if (isiOS.value) loginOptions.options.limitedLogin = true
      const response = await SocialLogin.login(loginOptions)
      // console.log("Facebook response", response)
      let accessToken = false

      // A Limited Login session has no Graph access token, so the plugin sends
      // accessToken: null and the JWT in idToken. Facebook also forces limited
      // login whenever App Tracking Transparency is refused, whatever we asked
      // for, so believe the response rather than the platform. The flag we send
      // decides how the server verifies the token, so it has to describe the
      // token we actually read.
      let limitedLogin = isiOS.value
      if (response && response.result) {
        limitedLogin = response.result.isLimitedLogin ?? isiOS.value
        accessToken = limitedLogin
          ? response.result.idToken
          : response.result.accessToken?.token
      }
      if (accessToken) {
        // console.log("accessToken", accessToken)
        // Login successful.
        await authStore.login({
          fblogin: 1,
          fbaccesstoken: accessToken,
          fblimited: limitedLogin,
        })
        loginType.value = 'Facebook'
        // We are now logged in.
        self.pleaseShowModal = false
      } else {
        socialLoginFailed('facebook', 'Facebook app login failed')
      }
    } catch (e) {
      socialLoginFailed('facebook', 'Facebook app login error: ' + e.message, e)
    }
    return
  }

  try {
    let response = null
    const openedAt = Date.now()
    const promise = new Promise(function (resolve) {
      window.FB.login(
        function (ret) {
          response = ret
          resolve()
        },
        { scope: 'email' }
      )
    })

    await promise
    if (response.authResponse) {
      const accessToken = response.authResponse.accessToken

      await authStore.login({
        fblogin: 1,
        fbaccesstoken: accessToken,
      })
      loginType.value = 'Facebook'

      // We are now logged in.
      pleaseShowModal.value = false
    } else {
      // Facebook answers without a login when its window is closed or the member says no. Logged,
      // so that a rise in these can still be seen, but only reported when it came too quickly
      // for a person to have done it.
      const waited = Date.now() - openedAt
      action('facebook_login_not_completed', {
        status: response.status ?? null,
        waited_ms: waited,
      })
      socialLoginFailed(
        'facebook',
        "You haven't been logged in with Facebook. Please try again, or log in another way.",
        null,
        waited >= FACEBOOK_FASTEST_PERSON_MS
      )
    }
  } catch (e) {
    socialLoginFailed('facebook', 'Facebook login error: ' + e.message, e)
  }
}

function loginAppleApp() {
  loginTelemetry.submit()

  if (signUp.value) {
    api.bandit.chosen({
      uid: 'signUpModal',
      variant: 'apple',
    })
  }
  // https://github.com/capacitor-community/apple-sign-in
  socialLoginError.value = null
  try {
    console.log('loginAppleApp')
    const options = { scopes: 'email name' }

    SignInWithApple.authorize(options)
      .then(async (result) => {
        // Sign in using token at server
        if (result.response.identityToken) {
          // identityToken, user, etc
          await authStore.login({
            applecredentials: result.response,
            applelogin: true,
          })
          // We are now logged in.
          self.pleaseShowModal = false
        } else {
          socialLoginFailed('apple', 'No identityToken given')
        }
      })
      .catch((e) => {
        if (e.message.includes('1001')) {
          socialLoginFailed('apple', 'Apple login cancelled', e, true)
        } else {
          socialLoginFailed('apple', e.message, e)
        }
      })
  } catch (e) {
    console.log('Apple login error: ', e)
    socialLoginFailed('apple', 'Apple login error: ' + e.message, e)
  }
}

async function loginGoogleApp() {
  loginTelemetry.submit()

  // https://github.com/Cap-go/capacitor-social-login
  try {
    console.log('loginGoogleApp')
    const response = await SocialLogin.login({
      provider: 'google',
      options: {
        scopes: ['email'],
        forceRefreshToken: true, // Android: if you need refresh token
        forcePrompt: true, // iOS: Force account selection prompt
      },
    })
    // console.log(response)
    if (response.result && response.result.idToken) {
      await authStore.login({
        googlejwt: response.result.idToken,
        googlelogin: true,
      })
      // We are now logged in.
      console.log('Logged in')
      self.pleaseShowModal = false
    } else {
      socialLoginFailed('google', 'Google: no result.idToken found')
    }
  } catch (e) {
    console.log('Google login error: ', e)
    socialLoginFailed('google', 'Google login error: ' + e.message, e)
  }
}

async function handleGoogleCredentialsResponse(response) {
  console.log('Google login', !!response?.credential)
  if (response?.credential) {
    loginTelemetry.submit()
  }
  nativeLoginError.value = null
  socialLoginError.value = null
  if (response?.credential) {
    console.log('Signed in')

    if (signUp.value) {
      await api.bandit.chosen({
        uid: 'signUpModal',
        variant: 'google',
      })
    }

    try {
      await authStore.login({
        googlejwt: response.credential,
        googlelogin: true,
      })
      loginType.value = 'Google'

      // We are now logged in.
      console.log('Logged in')
      pleaseShowModal.value = false
    } catch (e) {
      socialLoginFailed('google', 'Google login failed: ' + e.message, e)
    }
  } else if (response?.error && response.error !== 'immediate_failed') {
    socialLoginFailed('google', 'Google login failed: ' + response.error)
  }
}

function clickShowSignUp(e) {
  showSignUp.value = true
  forceSignIn.value = false
  e.preventDefault()
  e.stopPropagation()
}

function clickShowSignIn(e) {
  showSignUp.value = false
  forceSignIn.value = true
  e.preventDefault()
  e.stopPropagation()

  api.bandit.chosen({
    uid: 'signUpModal',
    variant: 'signin',
  })
}

function forgot() {
  loginTelemetry.forgot()
  hide()
  forceLogin.value = false
  router.push('/forgot')
}

// Google draws this button itself, in the space we leave for it, and tells us
// nothing when it does not. In September 2026 a member's login screen had no
// Google button: the script never delivered one. The style on that space gives
// it a border and a minimum height, so an empty one is not blank. He saw a thin
// grey line, with a tip beside it telling him to use the button that was not
// there. Nothing retried, nothing warned him, and nothing reported it, so we
// heard about it only because he wrote in. Check the space afterwards, ask
// again a few times, and if it is still empty say so and report it. Measuring
// the width covers a button drawn too small as well as one never drawn.
const FACEBOOK_FASTEST_PERSON_MS = 1000
const GOOGLE_DRAW_ATTEMPTS = 4
const GOOGLE_DRAW_CHECK_MS = 1500
// For a first-time visitor we hold Google's script back until the browser is
// idle, so on that path it is normally still on its way when the modal opens.
const GOOGLE_WAIT_MS = 15000

function googleButtonDrawn() {
  const child = document.getElementById('googleLoginButton')?.firstElementChild
  return Boolean(child && child.getBoundingClientRect().width > 0)
}

// No cookie tool (the app, local development) means nothing holds them back.
function readCookieConsent() {
  const consent = window?.getCkyConsent?.()
  googleNeedsCookies.value = Boolean(consent && !consent.categories?.functional)
  facebookNeedsCookies.value = Boolean(
    consent && !consent.categories?.advertisement
  )
  cookiesAnswered.value = Boolean(consent?.isUserActionCompleted)
}

function openCookieChoices() {
  window?.revisitCkyConsent?.()
}

// Allowing the cookies releases the script, so draw Google's button again.
function onCookieConsentChanged() {
  const googleWasBlocked = googleNeedsCookies.value
  readCookieConsent()

  if (googleWasBlocked && !googleNeedsCookies.value && showModal.value) {
    googleRenderFailed.value = false
    googleDrawStarted = Date.now()
    drawGoogleButton(0)
  }
}

function reportGoogleButtonMissing(attempts) {
  if (googleFailureReported || googleNeedsCookies.value) {
    // Missing for want of cookie consent is expected, and the member is told why.
    return
  }

  googleFailureReported = true

  // Whatever went wrong is inside Google's own code, so record the few facts
  // that say which half of it failed. The member who reported this could not
  // be reproduced afterwards on any browser, connection speed or cache state
  // we could think of, and a report saying only "it happened again" would
  // leave the next one just as unanswerable.
  const facts = {
    scriptLoaded: Boolean(window?.google?.accounts?.id),
    containerPresent: Boolean(document.getElementById('googleLoginButton')),
    attempts,
    waitedMs: Date.now() - googleDrawStarted,
    signUp: signUp.value,
    // Where the container went: the modal itself, and whether there is more than one button.
    modalInPage: Boolean(document.getElementById('loginModal')),
    containerCount: document.querySelectorAll('#googleLoginButton').length,
    loggedIn: loggedIn.value,
    forceLogin: forceLogin.value,
    showModal: showModal.value,
    instanceId,
    inAppBrowser: inAppBrowser(window?.navigator?.userAgent),
  }
  const kind = googleButtonFailureKind(facts)

  if (kind === 'script_not_loaded') {
    action('google_button_script_not_loaded', facts)
    return
  }

  Sentry.captureException(new Error('Google sign-in button did not draw'), {
    tags: {
      social_login_provider: 'google',
      social_login_platform: 'web',
      google_button_failure: kind,
    },
    extra: facts,
  })
}

function drawGoogleButton(attempt) {
  const target = document.getElementById('googleLoginButton')
  const asked = Boolean(target && window?.google?.accounts?.id)

  if (asked) {
    // The space may hold a half-drawn button from the last attempt.
    target.innerHTML = ''
    window.google.accounts.id.renderButton(target, {
      theme: 'outline',
      size: 'large',
    })
  }

  clearTimeout(googleRenderTimer)
  googleRenderTimer = setTimeout(() => {
    if (!showModal.value || loggedIn.value) {
      // Closed while we were waiting, or logged in, which takes the whole modal off the page. A
      // hidden div measures zero, which is not the same as Google having failed.
      return
    }

    if (googleButtonDrawn()) {
      googleRenderFailed.value = false
      return
    }

    // Still waiting for Google's script is not a failed attempt, so it does
    // not count as one. Give up on it only once it is plainly not coming,
    // otherwise every slow first-time visitor would be reported as broken.
    const next = asked ? attempt + 1 : attempt
    const waitedTooLong = Date.now() - googleDrawStarted > GOOGLE_WAIT_MS

    if (next < GOOGLE_DRAW_ATTEMPTS && !waitedTooLong) {
      drawGoogleButton(next)
    } else {
      googleRenderFailed.value = true
      reportGoogleButtonMissing(next)
    }
  }, GOOGLE_DRAW_CHECK_MS)
}

function installGoogleSDK() {
  if (window?.google?.accounts?.id) {
    window.google.accounts.id.initialize({
      client_id: clientId.value,
      callback: handleGoogleCredentialsResponse,
    })
  } else {
    const prev = window.onGoogleLibraryLoad
    window.onGoogleLibraryLoad = function () {
      if (prev) prev()
      installGoogleSDK()
    }
  }

  readCookieConsent()

  // Either way, check we end up with a button. A script that never arrives
  // needs telling the member just as much as one that draws nothing.
  googleDrawStarted = Date.now()
  drawGoogleButton(0)
}

function installFacebookSDK() {
  if (typeof window.FB === 'undefined') {
    console.log('Need to install Facebook SDK')
    window.fbAsyncInit = function () {
      window.FB.init({
        appId: runtimeConfig.public.FACEBOOK_APPID,
        autoLogAppEvents: true,
        xfbml: true,
        version: 'v4.0',
      })
      window.FB.AppEvents.logPageView()

      // We need to have some special code for IE11 - see https://stackoverflow.com/questions/27176983/dispatchevent-not-working-in-ie11.
      let event

      if (typeof Event === 'function') {
        event = new Event('fb-sdk-ready')
      } else {
        event = document.createEvent('Event')
        event.initEvent('fb-sdk-ready', true, true)
      }
    }
    ;(function (d, s, id) {
      setTimeout(() => {
        try {
          const fjs = d.getElementsByTagName(s)[0]
          if (d.getElementById(id)) {
            return
          }

          const js = d.createElement(s)
          js.id = id
          js.src = '//connect.facebook.net/en_US/sdk.js'
          fjs.parentNode.insertBefore(js, fjs)
        } catch (e) {
          console.error('Failed to load Facebook SDK', e)
        }
      }, 1000)
    })(document, 'script', 'facebook-jssdk')

    console.log('Installed FB SDK, bump')
    bumpIt()
  } else {
    console.log('FB SDK already loaded')
  }
}

async function initializeAppSocialLogins() {
  console.log('APP: Set up SocialLogin for google and facebook')
  const initGoogleParams = {
    webClientId: clientId.value, // Use Web Client ID for all platforms
    iOSClientId: runtimeConfig.public.GOOGLE_IOS_CLIENT_ID, // for iOS
    iOSServerClientId: clientId.value, // the iOS server client id (required in mode offline)
    // mode: 'offline' // replaces grantOfflineAccess
  }
  /* if( isiOS.value) {
    initGoogleParams.iOSClientId = runtimeConfig.public.GOOGLE_IOS_CLIENT_ID // for iOS
    initGoogleParams.webClientId = clientId.value // Use Web Client ID for all platforms
    initGoogleParams.iOSServerClientId = clientId.value
  }
  else {
    initGoogleParams.webClientId = clientId.value // Use Web Client ID for all platforms
  } */
  await SocialLogin.initialize({
    google: initGoogleParams,
    facebook: {
      appId: runtimeConfig.public.FACEBOOK_APPID,
      clientToken: runtimeConfig.public.FACEBOOK_CLIENTID,
    },
  })
}

// Watchers
watch(
  showModal,
  (newVal) => {
    pleaseShowModal.value = newVal

    if (newVal) {
      if (isApp.value) {
        // APP
        initializeAppSocialLogins()
        return
      }
      if (!initialisedSocialLogin.value) {
        // We only use the Google and Facebook SDKs in login, so we can install them here in the modal.  This means we
        // don't load the scripts for every page.
        installFacebookSDK()
        initialisedSocialLogin.value = true
      }

      // Need to install Google every time to get the button rendered.
      installGoogleSDK()
    }
  },
  { immediate: true }
)

watch(
  [pleaseShowModal, forceLogin, appOutOfDate],
  ([please, force, outOfDate], old) => {
    if (old && force !== old[1]) {
      console.log('Force login changed to ' + force)
    }
    showModal.value = (please || force) && !outOfDate
  },
  { immediate: true }
)

watch(me, (newVal) => {
  // Need to do this when we log out to get the signin button rendered on the login modal.
  if (!newVal) {
    nextTick(() => {
      installGoogleSDK()
    })
  }
})

watch(formFields, () => {
  // reset form validation once any of the fields changes its value
  nativeLoginError.value = null
  buttonClicked.value = false
})

// Flow telemetry: the panes are steps and the modal's own refs say what happened.
const loginTelemetry = useLoginTelemetry({
  showModal,
  forceLogin,
  signUp,
  loggedIn,
  nativeLoginError,
  socialLoginError,
  missingFields,
})

const signUpChoicesShown = computed(() => {
  const choices = ['facebook', 'google', 'native', 'signin']

  if (isiOS.value) {
    choices.push('apple')
  }

  return choices
})

watch(
  signUp,
  (newVal) => {
    if (newVal) {
      // Only the choices that are on screen: Apple has a button on iOS only.
      for (const variant of signUpChoicesShown.value) {
        api.bandit.shown({
          uid: 'signUpModal',
          variant,
        })
      }
    }
  },
  { immediate: true }
)

// Lifecycle hooks
onBeforeUnmount(() => {
  document.removeEventListener(
    'cookieyes_consent_update',
    onCookieConsentChanged
  )

  if (bumpTimer) {
    clearTimeout(bumpTimer)
    bumpTimer = null
  }

  clearTimeout(googleRenderTimer)
  googleRenderTimer = null
})

// Expose methods to parent components
defineExpose({
  show,
  showLogin,
  hide,
  tryLater,
  showModal,
  email,
})
</script>
<script>
// Counts the copies of this modal made since the page loaded. It lives outside
// the setup script because that runs once per copy.
let instanceCounter = 0
</script>
<style scoped lang="scss">
@import 'bootstrap/scss/functions';
@import 'bootstrap/scss/variables';
@import 'bootstrap/scss/mixins/_breakpoints';
@import 'assets/css/_color-vars.scss';

$color-facebook: #4267b2;
$color-google: #4285f4;
$color-apple: #000000;

.signin-accent {
  position: absolute;
  top: -0.5rem;
  left: -1rem;
  right: -1rem;
  height: 4px;
  background: linear-gradient(
    90deg,
    $color-green--darker,
    $color-green-background
  );
}

.signin-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  width: 100%;
}

.signin-logo-wrap {
  flex: 0 0 3rem;
  min-width: 3rem;
}

.signin-switch {
  flex: 0 0 auto;
}

.signin-logo {
  width: 24px;
  height: 24px;
}

.signin-title {
  flex: 1;
  text-align: center;
  font-size: 1rem;
  font-weight: 600;
  line-height: 1.2;
  /* Wraps on a narrow phone: on one line it pushed the Log in button off the edge. */
  min-width: 0;

  @include media-breakpoint-up(sm) {
    font-size: 1.25rem;
  }
}

.signin-switch {
  font-size: 0.875rem;
  font-weight: normal;
  text-align: right;

  :deep(.btn) {
    font-weight: 600;
    border-width: 2px;
  }
}

.signin-container {
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
  padding: 0.25rem 0;

  /* Only use side-by-side layout on large screens */
  @include media-breakpoint-up(lg) {
    flex-direction: row;
    padding: 0.5rem 0;
  }
}

.signin__section--social,
.signin__section--freegle {
  flex: 1 1 50%;
  min-width: 0;
}

.signin__section--social {
  display: flex;
  flex-direction: column;
  align-items: center;
}

.section-label {
  font-size: 0.75rem;
  text-transform: uppercase;
  letter-spacing: 0.5px;
}

.social-button {
  display: flex;
  align-items: center;
  padding: 0;
  margin-bottom: 0.5rem;
  color: $color-white;
  border-radius: 4px; // Social sign-in brand guidelines require rectangular or minimal rounding
}

.social-button:disabled {
  opacity: 0.2;
}

.social-button__image {
  width: 40px;
  height: 40px;
  background-color: $color-white;
}

.social-button--facebook {
  width: 100%;
  border: 1px solid $color-facebook !important;
  background-color: $color-facebook !important;
  color: $color-white !important;
}

.social-button--apple {
  border: 1px solid $color-apple;
  background-color: $color-apple;
}

.social-button--apple .social-button__image {
  width: 40px;
  height: 40px;
  background-color: $color-black;
}

.social-button--google {
  border: 1px solid $color-gray--light;
  background-color: $color-white;
  min-height: 42px;
}

.social-button--google-app {
  border: 1px solid $color-gray--light;
  background-color: $color-white;
  color: var(--color-gray-700);
}

// Greyed rather than hidden, so the member can see what is missing. Clicking
// it opens the cookie choices that turned it off.
.social-button--cookie-off {
  position: relative;
  width: 100%;
  opacity: 0.45;
  filter: grayscale(1);

  &:hover {
    opacity: 0.6;
  }
}

.social-button__lock {
  margin-left: auto;
  margin-right: 0.75rem;
}

.cookie-off-note {
  font-size: 0.85rem;
  color: var(--color-gray-700);
  margin: 0 0 0.5rem;
}

:deep(.social-button--google > div) {
  width: 100%;
}

.divider__wrapper {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  margin: 0;

  /* Vertical divider only on large screens */
  @include media-breakpoint-up(lg) {
    flex-direction: column;
    margin: 0 0.5rem;
  }
}

.divider {
  flex: 1;
  height: 1px;
  background: $color-gray--light;

  /* Vertical divider only on large screens */
  @include media-breakpoint-up(lg) {
    width: 1px;
    height: auto;
    flex: 1;
  }
}

.divider__text {
  color: $color-gray--base;
  font-size: 0.75rem;
}

.signin-footer {
  border-top: 1px solid $color-gray--light;
  padding-top: 0.75rem;
  margin-top: 0.5rem;

  :deep(label) {
    font-weight: normal !important;
  }
}

:deep(.link a) {
  text-decoration: none !important;
}

:deep(.is-invalid label) {
  color: unset;
}
</style>

<style lang="scss">
.verytop .modal-content {
  position: relative;
  overflow-x: hidden;
}

.verytop .modal-header {
  padding: 0.5rem;
  position: relative;
}

.verytop .modal-title {
  width: 100%;
}

.forgot-link {
  font-size: 0.875rem;
  color: var(--color-link);
  text-decoration: none;

  &:hover {
    text-decoration: underline;
  }
}
</style>
