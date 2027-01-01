import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { shallowMount, flushPromises } from '@vue/test-utils'
import { ref, defineComponent } from 'vue'
import LoginModal from '~/components/LoginModal.vue'
import { SocialLogin } from '@capgo/capacitor-social-login'
import { action } from '~/composables/useClientLog'
import * as Sentry from '@sentry/browser'
import { LoginError, SignUpError } from '~/api/APIErrors'

// Mock defineAsyncComponent to return proper Vue components
vi.mock('vue', async (importOriginal) => {
  const actual = await importOriginal()
  return {
    ...actual,
    defineAsyncComponent: () =>
      defineComponent({
        name: 'MockedAsyncComponent',
        template: '<div class="mocked-async-component"><slot /></div>',
      }),
  }
})

// Use vi.hoisted to ensure variables are available during mock factory execution
const {
  mockLogin,
  mockSignUp,
  mockFetchUser,
  mockLoggedInEver,
  mockLoginType,
  mockLoginReason,
  mockForceLogin,
  mockMarketingConsentTicked,
  mockSetMarketingConsentTicked,
  mockModtools,
  mockAppOutOfDate,
  mockIsApp,
  mockIsiOS,
  mockOsVersion,
  mockMe,
  mockLoggedIn,
  mockRouterPush,
  mockBandit,
  mockLoginTele,
  mockRoute,
} = vi.hoisted(() => {
  return {
    mockLogin: vi.fn().mockResolvedValue(),
    mockSignUp: vi.fn().mockResolvedValue(),
    mockFetchUser: vi.fn().mockResolvedValue(),
    mockLoggedInEver: { value: false },
    mockLoginType: { value: null },
    mockLoginReason: { value: null },
    mockForceLogin: { value: false },
    mockMarketingConsentTicked: { value: false },
    mockSetMarketingConsentTicked: vi.fn(),
    mockModtools: { value: false },
    mockAppOutOfDate: { value: false },
    mockIsApp: { value: false },
    mockIsiOS: { value: false },
    mockOsVersion: { value: '16.0' },
    mockMe: { value: null },
    mockLoggedIn: { value: false },
    mockRouterPush: vi.fn(),
    mockBandit: { chosen: vi.fn(), shown: vi.fn() },
    mockLoginTele: { submit: vi.fn(), forgot: vi.fn(), used: vi.fn() },
    mockRoute: { path: '/', params: {} },
  }
})

vi.mock('~/composables/useClientLog', () => ({ action: vi.fn() }))
vi.mock('~/composables/useLoginTelemetry', () => ({
  useLoginTelemetry: (refs) => {
    mockLoginTele.used(refs)
    return mockLoginTele
  },
}))

// Mock stores with getter syntax for reactive values
vi.mock('~/stores/auth', () => ({
  useAuthStore: () => ({
    login: mockLogin,
    signUp: mockSignUp,
    fetchUser: mockFetchUser,
    get loggedInEver() {
      return mockLoggedInEver.value
    },
    set loggedInEver(val) {
      mockLoggedInEver.value = val
    },
    get loginType() {
      return mockLoginType.value
    },
    get loginReason() {
      return mockLoginReason.value
    },
    set loginType(val) {
      mockLoginType.value = val
    },
    get forceLogin() {
      return mockForceLogin.value
    },
    set forceLogin(val) {
      mockForceLogin.value = val
    },
  }),
}))

vi.mock('~/stores/misc', () => ({
  useMiscStore: () => ({
    get marketingConsentTicked() {
      return mockMarketingConsentTicked.value
    },
    setMarketingConsentTicked: mockSetMarketingConsentTicked,
    get modtools() {
      return mockModtools.value
    },
    get appOutOfDate() {
      return mockAppOutOfDate.value
    },
  }),
}))

vi.mock('~/stores/mobile', () => ({
  useMobileStore: () => ({
    get isApp() {
      return mockIsApp.value
    },
    get isiOS() {
      return mockIsiOS.value
    },
    get osVersion() {
      return mockOsVersion.value
    },
  }),
}))

// Mock useMe composable
vi.mock('~/composables/useMe', () => ({
  useMe: () => ({
    get me() {
      return ref(mockMe.value)
    },
    get loggedIn() {
      return mockLoggedIn.live || ref(mockLoggedIn.value)
    },
  }),
}))

// Mock pinia storeToRefs - must include defineStore for store files
vi.mock('pinia', async (importOriginal) => {
  const actual = await importOriginal()
  const { ref } = require('vue')
  return {
    ...actual,
    storeToRefs: (store) => ({
      loggedInEver: ref(store.loggedInEver),
      loginType: ref(store.loginType),
      loginReason: ref(store.loginReason),
      forceLogin: ref(store.forceLogin),
    }),
  }
})

// Mock vue-router
vi.hoisted(() => {
  vi.resetModules()
})

vi.mock('#imports', async () => {
  const actual = await vi.importActual('#imports')
  return {
    ...actual,
    useRoute: () => ({
      params: mockRoute.params,
      query: {},
      path: mockRoute.path,
      name: 'index',
      fullPath: mockRoute.path,
      matched: [],
      redirectedFrom: undefined,
      meta: {},
    }),
    useRouter: () => ({
      push: mockRouterPush,
    }),
    useRuntimeConfig: () => ({
      public: {
        GOOGLE_CLIENT_ID: 'test-google-client-id',
        GOOGLE_IOS_CLIENT_ID: 'test-ios-client-id',
        FACEBOOK_APPID: 'test-facebook-appid',
        FACEBOOK_CLIENTID: 'test-facebook-clientid',
      },
    }),
  }
})

// #app aliases to the same file as #imports in vitest.config — share the mock
vi.mock('#app', async () => {
  const actual = await vi.importActual('#imports')
  return {
    ...actual,
    useRuntimeConfig: () => ({
      public: {
        GOOGLE_CLIENT_ID: 'test-google-client-id',
        GOOGLE_IOS_CLIENT_ID: 'test-ios-client-id',
        FACEBOOK_APPID: 'test-facebook-appid',
        FACEBOOK_CLIENTID: 'test-facebook-clientid',
      },
    }),
  }
})

globalThis.__testUseRoute = () => ({
  params: mockRoute.params,
  query: {},
  path: mockRoute.path,
  name: 'index',
  fullPath: mockRoute.path,
  matched: [],
  redirectedFrom: undefined,
  meta: {},
})
globalThis.__testUseRouter = () => ({
  push: mockRouterPush,
})

// Mock API
vi.mock('~/api', () => ({
  default: () => ({
    bandit: mockBandit,
  }),
}))

// Mock Capacitor social login
vi.mock('@capgo/capacitor-social-login', () => ({
  SocialLogin: {
    initialize: vi.fn(),
    login: vi.fn(),
  },
}))

vi.mock('@sentry/browser', () => ({
  captureException: vi.fn(),
  captureMessage: vi.fn(),
  addBreadcrumb: vi.fn(),
}))

// Mock Apple sign in
vi.mock('@capacitor-community/apple-sign-in', () => ({
  SignInWithApple: {
    authorize: vi.fn(),
  },
}))

describe('LoginModal', () => {
  let wrapper = null

  beforeEach(() => {
    vi.clearAllMocks()

    // Reset mock data
    mockLogin.mockResolvedValue()
    mockSignUp.mockResolvedValue()
    mockFetchUser.mockResolvedValue()
    mockLoggedInEver.value = false
    mockLoginType.value = null
    mockLoginReason.value = null
    mockForceLogin.value = false
    mockMarketingConsentTicked.value = false
    mockAppOutOfDate.value = false
    mockIsApp.value = false
    mockIsiOS.value = false
    mockMe.value = null
    mockLoggedIn.value = false
    mockRouterPush.mockReset()
    mockRoute.path = '/'
    mockRoute.params = {}

    // Mock window objects for social login
    global.window.FB = {
      login: vi.fn(),
      init: vi.fn(),
      AppEvents: { logPageView: vi.fn() },
    }
    global.window.google = {
      accounts: {
        id: {
          initialize: vi.fn(),
          renderButton: vi.fn(),
          disableAutoSelect: vi.fn(),
        },
      },
    }
    global.window.PasswordCredential = null
  })

  afterEach(() => {
    if (wrapper) {
      wrapper.unmount()
      wrapper = null
    }
  })

  function createWrapper(props = {}) {
    wrapper = shallowMount(LoginModal, {
      props,
      attachTo: document.body,
      global: {
        stubs: {
          ExternalLink: {
            template: '<a :href="href"><slot /></a>',
            props: ['href'],
          },
          'b-modal': {
            template: `
              <div v-if="modelValue" class="b-modal" :id="id">
                <slot name="title" />
                <slot />
              </div>
            `,
            props: [
              'id',
              'modelValue',
              'noFade',
              'size',
              'noTrap',
              'noCloseOnBackdrop',
              'hideHeaderClose',
              'noCloseOnEsc',
              'hideFooter',
              'modalClass',
              'scrollable',
            ],
          },
          'b-button': {
            template:
              '<button :class="[variant, $attrs.class]" :disabled="disabled" @click="$emit(\'click\', $event)"><slot /></button>',
            props: ['variant', 'size', 'type', 'value', 'disabled'],
            emits: ['click'],
          },
          'b-img': {
            template: '<img :src="src" />',
            props: ['src'],
          },
          'b-form': {
            template:
              '<form @submit="$emit(\'submit\', $event)"><slot /></form>',
            props: ['id', 'action', 'autocomplete', 'method'],
            emits: ['submit'],
          },
          'b-form-group': {
            template:
              '<div class="form-group"><label>{{ label }}</label><slot /></div>',
            props: ['label', 'labelFor'],
          },
          'b-form-input': {
            template:
              '<input :value="modelValue" :placeholder="placeholder" :type="type" :name="name" :class="$attrs.class" @input="$emit(\'update:modelValue\', $event.target.value)" />',
            props: [
              'modelValue',
              'placeholder',
              'name',
              'autocomplete',
              'id',
              'type',
            ],
            emits: ['update:modelValue'],
          },
          'b-form-checkbox': {
            template:
              '<label><input type="checkbox" :checked="modelValue" @change="$emit(\'update:modelValue\', $event.target.checked)" /><slot /></label>',
            props: ['modelValue', 'name', 'id'],
            emits: ['update:modelValue'],
          },
          'b-alert': {
            template:
              '<div v-if="modelValue" class="alert" :class="variant"><slot /></div>',
            props: ['variant', 'modelValue'],
          },
          'nuxt-link': {
            template: '<a :href="to"><slot /></a>',
            props: ['to', 'noPrefetch', 'target'],
          },
          'notice-message': {
            template:
              '<div class="notice-message" :class="variant"><slot /></div>',
            props: ['variant'],
          },
          EmailValidator: {
            template:
              '<input :value="email" class="email-validator" @input="$emit(\'update:email\', $event.target.value); $emit(\'update:valid\', true)" />',
            props: ['email', 'valid', 'size', 'inputClass'],
            emits: ['update:email', 'update:valid'],
          },
          NoticeMessage: {
            template: '<div class="notice-message"><slot /></div>',
          },
          PasswordEntry: {
            template:
              '<input type="password" :value="modelValue" :placeholder="placeholder" class="password-entry" @input="$emit(\'update:modelValue\', $event.target.value)" />',
            props: [
              'modelValue',
              'originalPassword',
              'errorBorder',
              'placeholder',
            ],
            emits: ['update:modelValue'],
          },
        },
        config: {
          globalProperties: {
            gtm: {
              enabled: () => false,
              trackEvent: vi.fn(),
            },
          },
        },
      },
    })
    return wrapper
  }

  describe('rendering', () => {
    it('renders modal when not logged in and forceLogin is true', async () => {
      mockLoggedIn.value = false
      mockForceLogin.value = true
      const wrapper = createWrapper()
      await flushPromises()
      expect(wrapper.find('.b-modal').exists()).toBe(true)
    })

    it('numbers each copy of the modal on its root as data-instance', async () => {
      mockLoggedIn.value = false
      mockForceLogin.value = true
      const first = createWrapper()
      await flushPromises()
      const firstId = Number(first.find('.b-modal').attributes('data-instance'))
      first.unmount()

      const second = createWrapper()
      await flushPromises()
      const secondId = Number(
        second.find('.b-modal').attributes('data-instance')
      )

      expect(firstId).toBeGreaterThan(0)
      expect(secondId).toBe(firstId + 1)
    })

    it('hides modal when forceLogin is false', async () => {
      mockLoggedIn.value = false
      mockForceLogin.value = false
      const wrapper = createWrapper()
      await flushPromises()
      expect(wrapper.find('.b-modal').exists()).toBe(false)
    })

    it('shows sign up title when user has never logged in', async () => {
      mockLoggedInEver.value = false
      mockForceLogin.value = true
      const wrapper = createWrapper()
      await flushPromises()
      expect(wrapper.text()).toContain('Join Freegle')
    })

    it('shows welcome back title when user has logged in before', async () => {
      mockLoggedInEver.value = true
      mockForceLogin.value = true
      const wrapper = createWrapper()
      await flushPromises()
      expect(wrapper.text()).toContain('Welcome back')
    })

    it('displays Facebook login button', async () => {
      mockForceLogin.value = true
      const wrapper = createWrapper()
      await flushPromises()
      const fbButton = wrapper.find('.social-button--facebook')
      expect(fbButton.exists()).toBe(true)
      expect(fbButton.text()).toContain('Continue with Facebook')
    })

    it('displays login form with email and password fields', async () => {
      mockForceLogin.value = true
      const wrapper = createWrapper()
      await flushPromises()
      expect(wrapper.find('.email-validator').exists()).toBe(true)
      expect(wrapper.find('.password-entry').exists()).toBe(true)
    })

    it('shows marketing consent checkbox', async () => {
      mockForceLogin.value = true
      const wrapper = createWrapper()
      await flushPromises()
      expect(wrapper.text()).toContain("We'll keep in touch by email")
    })
  })

  describe('sign up mode', () => {
    beforeEach(() => {
      mockLoggedInEver.value = false
      mockForceLogin.value = true
    })

    it('shows name field in sign up mode', async () => {
      const wrapper = createWrapper()
      await flushPromises()
      expect(wrapper.find('input[name="fullname"]').exists()).toBe(true)
    })

    it('shows "Join Freegle!" button text in sign up mode', async () => {
      const wrapper = createWrapper()
      await flushPromises()
      const submitButton = wrapper
        .findAll('button')
        .find((b) => b.text() === 'Join Freegle!')
      expect(submitButton).toBeTruthy()
    })

    it('shows terms and privacy links in sign up mode', async () => {
      const wrapper = createWrapper()
      await flushPromises()
      expect(wrapper.text()).toContain('Terms')
      expect(wrapper.text()).toContain('Privacy Policy')
    })

    it('records shown only for the sign up choices that are rendered', async () => {
      createWrapper()
      await flushPromises()
      const shown = mockBandit.shown.mock.calls.map((c) => c[0].variant)
      expect(shown.sort()).toEqual(['facebook', 'google', 'native', 'signin'])
      for (const c of mockBandit.shown.mock.calls) {
        expect(c[0].uid).toBe('signUpModal')
      }
    })

    it('also records Apple as shown on iOS, where its button renders', async () => {
      mockIsiOS.value = true
      const w = createWrapper()
      await flushPromises()
      expect(w.find('.social-button--apple').exists()).toBe(true)
      const shown = mockBandit.shown.mock.calls.map((c) => c[0].variant)
      expect(shown.sort()).toEqual([
        'apple',
        'facebook',
        'google',
        'native',
        'signin',
      ])
    })

    it('shows Log in button to switch to sign in mode', async () => {
      const wrapper = createWrapper()
      await flushPromises()
      const switchButton = wrapper.find('.test-already-a-freegler')
      expect(switchButton.exists()).toBe(true)
      expect(switchButton.text()).toBe('Log in')
    })
  })

  describe('sign in mode', () => {
    beforeEach(() => {
      mockLoggedInEver.value = true
      mockForceLogin.value = true
    })

    it('hides name field in sign in mode', async () => {
      const wrapper = createWrapper()
      await flushPromises()
      expect(wrapper.find('input[name="fullname"]').exists()).toBe(false)
    })

    it('shows "Log in" button text in sign in mode', async () => {
      const wrapper = createWrapper()
      await flushPromises()
      // Look for the Log in button that is the submit button (with primary class)
      const submitButton = wrapper
        .findAll('button.primary')
        .find((b) => b.text() === 'Log in')
      expect(submitButton).toBeTruthy()
    })

    it('shows forgot password link in sign in mode', async () => {
      const wrapper = createWrapper()
      await flushPromises()
      expect(wrapper.text()).toContain('Forgot password?')
    })

    it('shows Join button to switch to sign up mode', async () => {
      const wrapper = createWrapper()
      await flushPromises()
      const joinButton = wrapper
        .findAll('button')
        .find((b) => b.text() === 'Join')
      expect(joinButton).toBeTruthy()
    })
  })

  describe('mode switching', () => {
    it('switches from sign up to sign in when Log in clicked', async () => {
      mockLoggedInEver.value = false
      mockForceLogin.value = true
      const wrapper = createWrapper()
      await flushPromises()

      expect(wrapper.text()).toContain('Join Freegle')

      const loginButton = wrapper.find('.test-already-a-freegler')
      await loginButton.trigger('click')
      await flushPromises()

      expect(wrapper.text()).toContain('Welcome back')
    })

    it('switches from sign in to sign up when Join clicked', async () => {
      mockLoggedInEver.value = true
      mockForceLogin.value = true
      const wrapper = createWrapper()
      await flushPromises()

      expect(wrapper.text()).toContain('Welcome back')

      const joinButton = wrapper
        .findAll('button')
        .find((b) => b.text() === 'Join')
      await joinButton.trigger('click')
      await flushPromises()

      expect(wrapper.text()).toContain('Join Freegle')
    })
  })

  describe('native login', () => {
    beforeEach(() => {
      mockLoggedInEver.value = true
      mockForceLogin.value = true
    })

    it('gives login telemetry the modal refs it watches', async () => {
      createWrapper()
      await flushPromises()
      const refs = mockLoginTele.used.mock.calls[0][0]
      expect(Object.keys(refs).sort()).toEqual([
        'forceLogin',
        'loggedIn',
        'missingFields',
        'nativeLoginError',
        'showModal',
        'signUp',
        'socialLoginError',
      ])
    })

    it('records a submit for native login', async () => {
      const wrapper = createWrapper()
      await flushPromises()
      await wrapper.find('form').trigger('submit', {
        preventDefault: vi.fn(),
        stopPropagation: vi.fn(),
      })
      expect(mockLoginTele.submit).toHaveBeenCalledTimes(1)
    })

    it('records a submit for Facebook login', async () => {
      const wrapper = createWrapper()
      await flushPromises()
      await wrapper.find('.social-button--facebook').trigger('click')
      expect(mockLoginTele.submit).toHaveBeenCalledTimes(1)
    })

    it('calls authStore.login with email and password', async () => {
      const wrapper = createWrapper()
      await flushPromises()

      const emailInput = wrapper.find('.email-validator')
      const passwordInput = wrapper.find('.password-entry')

      await emailInput.setValue('test@example.com')
      await passwordInput.setValue('password123')
      await flushPromises()

      const form = wrapper.find('form')
      await form.trigger('submit', {
        preventDefault: vi.fn(),
        stopPropagation: vi.fn(),
      })
      await flushPromises()

      expect(mockLogin).toHaveBeenCalledWith({
        email: 'test@example.com',
        password: 'password123',
      })
    })

    it('shows error when login fails', async () => {
      mockLogin.mockRejectedValue(new LoginError(400, 'Invalid credentials'))
      const wrapper = createWrapper()
      await flushPromises()

      const emailInput = wrapper.find('.email-validator')
      const passwordInput = wrapper.find('.password-entry')

      await emailInput.setValue('test@example.com')
      await passwordInput.setValue('wrongpassword')
      await flushPromises()

      const form = wrapper.find('form')
      await form.trigger('submit', {
        preventDefault: vi.fn(),
        stopPropagation: vi.fn(),
      })
      await flushPromises()

      expect(wrapper.find('.alert').exists()).toBe(true)
      expect(wrapper.text()).toContain('Invalid credentials')
    })

    it('shows form error when email is empty', async () => {
      const wrapper = createWrapper()
      await flushPromises()

      const passwordInput = wrapper.find('.password-entry')
      await passwordInput.setValue('password123')
      await flushPromises()

      const form = wrapper.find('form')
      await form.trigger('submit', {
        preventDefault: vi.fn(),
        stopPropagation: vi.fn(),
      })
      await flushPromises()

      expect(wrapper.find('.alert').exists()).toBe(true)
      expect(wrapper.text()).toContain('Please enter your email address.')
    })

    it('shows form error when password is empty', async () => {
      const wrapper = createWrapper()
      await flushPromises()

      const emailInput = wrapper.find('.email-validator')
      await emailInput.setValue('test@example.com')
      await flushPromises()

      const form = wrapper.find('form')
      await form.trigger('submit', {
        preventDefault: vi.fn(),
        stopPropagation: vi.fn(),
      })
      await flushPromises()

      expect(wrapper.find('.alert').exists()).toBe(true)
      expect(wrapper.text()).toContain('Please enter your password.')
    })
  })

  describe('native sign up', () => {
    beforeEach(() => {
      mockLoggedInEver.value = false
      mockForceLogin.value = true
    })

    it('lists every empty box in one message', async () => {
      const wrapper = createWrapper()
      await flushPromises()
      await wrapper.find('form').trigger('submit')
      await flushPromises()
      expect(wrapper.text()).toContain(
        'Please enter your name, email address and password.'
      )
      expect(mockSignUp).not.toHaveBeenCalled()

      // Above the first box, which is where the form goes.
      const html = wrapper.find('form').html()
      const message = html.indexOf('Please enter your name')
      expect(message).toBeGreaterThan(-1)
      expect(message).toBeLessThan(html.indexOf('name="fullname"'))
    })

    it('calls authStore.signUp with displayname, email and password', async () => {
      const wrapper = createWrapper()
      await flushPromises()

      const nameInput = wrapper.find('input[name="fullname"]')
      const emailInput = wrapper.find('.email-validator')
      const passwordInput = wrapper.find('.password-entry')

      await nameInput.setValue('Test User')
      await emailInput.setValue('test@example.com')
      await passwordInput.setValue('password123')
      await flushPromises()

      const form = wrapper.find('form')
      await form.trigger('submit', {
        preventDefault: vi.fn(),
        stopPropagation: vi.fn(),
      })
      await flushPromises()

      // The wire key must be "displayname" - PutUser's UserPutRequest
      // (iznik-server-go/user/user.go) only reads json:"displayname". Sending
      // "fullname" here left every native signup with an empty stored name,
      // silently falling back to an invented name (see
      // tests/e2e/test-profile-page.spec.js).
      expect(mockSignUp).toHaveBeenCalledWith({
        displayname: 'Test User',
        email: 'test@example.com',
        password: 'password123',
      })
    })

    it('signs up on the community when on its join page', async () => {
      // Every logged-out Join lands on /explore/join/<id>, so the account is created on that
      // community with added_origin signup (PutUser's groupid and origin).
      mockRoute.path = '/explore/join/123'
      mockRoute.params = { id: '123' }
      const wrapper = createWrapper()
      await flushPromises()

      await wrapper.find('input[name="fullname"]').setValue('Test User')
      await wrapper.find('.email-validator').setValue('test@example.com')
      await wrapper.find('.password-entry').setValue('password123')
      await flushPromises()

      await wrapper.find('form').trigger('submit', {
        preventDefault: vi.fn(),
        stopPropagation: vi.fn(),
      })
      await flushPromises()

      expect(mockSignUp).toHaveBeenCalledWith({
        displayname: 'Test User',
        email: 'test@example.com',
        password: 'password123',
        groupid: 123,
        origin: 'signup',
      })
    })

    it('shows error when sign up fails', async () => {
      mockSignUp.mockRejectedValue(new SignUpError(409, 'Email already exists'))
      const wrapper = createWrapper()
      await flushPromises()

      const nameInput = wrapper.find('input[name="fullname"]')
      const emailInput = wrapper.find('.email-validator')
      const passwordInput = wrapper.find('.password-entry')

      await nameInput.setValue('Test User')
      await emailInput.setValue('existing@example.com')
      await passwordInput.setValue('password123')
      await flushPromises()

      const form = wrapper.find('form')
      await form.trigger('submit', {
        preventDefault: vi.fn(),
        stopPropagation: vi.fn(),
      })
      await flushPromises()

      expect(wrapper.find('.alert').exists()).toBe(true)
      expect(wrapper.text()).toContain('Email already exists')
    })

    it('attempts login when name is missing (confused user case)', async () => {
      const wrapper = createWrapper()
      await flushPromises()

      const emailInput = wrapper.find('.email-validator')
      const passwordInput = wrapper.find('.password-entry')

      await emailInput.setValue('test@example.com')
      await passwordInput.setValue('password123')
      await flushPromises()

      const form = wrapper.find('form')
      await form.trigger('submit', {
        preventDefault: vi.fn(),
        stopPropagation: vi.fn(),
      })
      await flushPromises()

      // When name is missing but email/password present, it tries login instead (confused user case)
      expect(mockLogin).toHaveBeenCalled()
    })
  })

  describe('social login buttons', () => {
    beforeEach(() => {
      mockForceLogin.value = true
    })

    it('shows Facebook button', async () => {
      const wrapper = createWrapper()
      await flushPromises()
      const fbButton = wrapper.find('.social-button--facebook')
      expect(fbButton.exists()).toBe(true)
    })

    it('shows Google button placeholder for web', async () => {
      const wrapper = createWrapper()
      await flushPromises()
      expect(wrapper.find('.social-button--google').exists()).toBe(true)
    })

    it('shows Apple button only on iOS app', async () => {
      mockIsApp.value = true
      mockIsiOS.value = true
      mockOsVersion.value = '16.0'
      const wrapper = createWrapper()
      await flushPromises()
      const appleButton = wrapper.find('.social-button--apple')
      expect(appleButton.exists()).toBe(true)
    })

    it('hides Apple button on non-iOS', async () => {
      mockIsApp.value = true
      mockIsiOS.value = false
      const wrapper = createWrapper()
      await flushPromises()
      const appleButton = wrapper.find('.social-button--apple')
      expect(appleButton.exists()).toBe(false)
    })

    it('shows Google app button on app', async () => {
      mockIsApp.value = true
      const wrapper = createWrapper()
      await flushPromises()
      const googleButton = wrapper.find('.social-button--google-app')
      expect(googleButton.exists()).toBe(true)
    })
  })

  describe('checking that Google drew its button', () => {
    beforeEach(() => {
      vi.useFakeTimers()
      Sentry.captureException.mockClear()
      mockLoggedInEver.value = true
      mockForceLogin.value = true
      mockLoggedIn.live = ref(false)
    })

    afterEach(() => {
      mockLoggedIn.live = null
      vi.useRealTimers()
    })

    const waitOutTheChecks = () => vi.advanceTimersByTimeAsync(20000)

    it('reports a button that never drew', async () => {
      createWrapper()
      await waitOutTheChecks()
      expect(Sentry.captureException).toHaveBeenCalledTimes(1)
    })

    it('reports nothing once they have logged in another way, which removes the button', async () => {
      createWrapper()
      await vi.advanceTimersByTimeAsync(1000)
      mockLoggedIn.live.value = true
      await waitOutTheChecks()
      expect(Sentry.captureException).not.toHaveBeenCalled()
    })
  })

  describe('Facebook login on the web', () => {
    beforeEach(() => {
      vi.useFakeTimers()
      Sentry.captureException.mockClear()
      mockLoggedInEver.value = true
      mockForceLogin.value = true
    })

    afterEach(() => vi.useRealTimers())

    async function facebookAnswersAfter(ms) {
      window.FB.login = vi.fn((cb) =>
        setTimeout(() => cb({ authResponse: null, status: 'unknown' }), ms)
      )
      const wrapper = createWrapper()
      await flushPromises()
      await wrapper.find('.social-button--facebook').trigger('click')
      await vi.advanceTimersByTimeAsync(ms)
      await flushPromises()
      expect(wrapper.text()).toContain(
        "You haven't been logged in with Facebook"
      )
    }

    const facebookReports = () =>
      Sentry.captureException.mock.calls.filter(([e]) =>
        e.message.includes('Facebook')
      )

    it('does not report a member closing the Facebook window as a fault', async () => {
      await facebookAnswersAfter(3000)
      expect(facebookReports()).toHaveLength(0)
    })

    it('still reports Facebook refusing before anyone could have closed it', async () => {
      await facebookAnswersAfter(50)
      expect(facebookReports()).toHaveLength(1)
    })
  })

  describe('Facebook login in the app', () => {
    beforeEach(() => {
      mockForceLogin.value = true
      mockIsApp.value = true
    })

    async function clickFacebook() {
      const wrapper = createWrapper()
      await flushPromises()
      await wrapper.find('.social-button--facebook').trigger('click')
      await flushPromises()
      return wrapper
    }

    it('sends the JWT for an iOS Limited Login, which carries no access token', async () => {
      // Limited Login has no Graph access token: the plugin sends
      // accessToken: null. Reading .token off it threw, and the login died in
      // the app without ever reaching our API.
      mockIsiOS.value = true
      SocialLogin.login.mockResolvedValue({
        provider: 'facebook',
        result: {
          accessToken: null,
          idToken: 'limited-login-jwt',
          isLimitedLogin: true,
        },
      })

      const wrapper = await clickFacebook()

      expect(mockLogin).toHaveBeenCalledWith({
        fblogin: 1,
        fbaccesstoken: 'limited-login-jwt',
        fblimited: true,
      })
      expect(wrapper.vm.socialLoginError).toBe(null)
    })

    it('sends the Graph token for a full login', async () => {
      mockIsiOS.value = false
      SocialLogin.login.mockResolvedValue({
        provider: 'facebook',
        result: {
          accessToken: { token: 'graph-access-token' },
          idToken: '',
          isLimitedLogin: false,
        },
      })

      const wrapper = await clickFacebook()

      expect(mockLogin).toHaveBeenCalledWith({
        fblogin: 1,
        fbaccesstoken: 'graph-access-token',
        fblimited: false,
      })
      expect(wrapper.vm.socialLoginError).toBe(null)
    })

    it('believes the response over the platform when Facebook forces limited login', async () => {
      // Facebook downgrades to limited login whenever App Tracking
      // Transparency is refused, whatever we asked for. The flag we send tells
      // the server how to verify the token, so it has to match what we read.
      mockIsiOS.value = false
      SocialLogin.login.mockResolvedValue({
        provider: 'facebook',
        result: {
          accessToken: null,
          idToken: 'forced-limited-jwt',
          isLimitedLogin: true,
        },
      })

      await clickFacebook()

      expect(mockLogin).toHaveBeenCalledWith({
        fblogin: 1,
        fbaccesstoken: 'forced-limited-jwt',
        fblimited: true,
      })
    })

    it('reports a failure to Sentry, because it never reaches our API', async () => {
      mockIsiOS.value = true
      SocialLogin.login.mockRejectedValue(new Error('plugin exploded'))

      const wrapper = await clickFacebook()

      expect(mockLogin).not.toHaveBeenCalled()
      expect(wrapper.vm.socialLoginError).toBe(
        'Facebook app login error: plugin exploded'
      )
      expect(Sentry.captureException).toHaveBeenCalledWith(
        expect.any(Error),
        expect.objectContaining({
          tags: expect.objectContaining({
            social_login_provider: 'facebook',
            social_login_platform: 'ios-app',
          }),
        })
      )
    })

    it.each([
      'Login cancelled',
      'Google Sign-In cancelled by user',
      'The user canceled the sign-in flow.',
    ])('does not report a member backing out: %s', async (message) => {
      mockIsiOS.value = true
      SocialLogin.login.mockRejectedValue(new Error(message))

      await clickFacebook()

      expect(Sentry.captureException).not.toHaveBeenCalled()
      expect(action).not.toHaveBeenCalled()
    })

    it('counts a phone with no Apple ID or Google account in the logs, with a breadcrumb, not as an error', async () => {
      mockIsiOS.value = true
      SocialLogin.login.mockRejectedValue(new Error('No credentials available'))

      await clickFacebook()

      expect(Sentry.captureException).not.toHaveBeenCalled()
      expect(Sentry.addBreadcrumb).toHaveBeenCalledWith(
        expect.objectContaining({
          category: 'social-login',
          data: { provider: 'facebook', platform: 'ios-app' },
        })
      )
      expect(action).toHaveBeenCalledWith(
        'social_login_device_unavailable',
        expect.objectContaining({
          provider: 'facebook',
          platform: 'ios-app',
        })
      )
    })

    it('still reports a request that was cancelled, which is not the member backing out', async () => {
      mockIsiOS.value = true
      SocialLogin.login.mockRejectedValue(
        new Error('The request was cancelled')
      )

      await clickFacebook()

      expect(Sentry.captureException).toHaveBeenCalled()
    })

    it('reports a login that returns no token at all', async () => {
      mockIsiOS.value = true
      SocialLogin.login.mockResolvedValue({ provider: 'facebook', result: {} })

      const wrapper = await clickFacebook()

      expect(mockLogin).not.toHaveBeenCalled()
      expect(wrapper.vm.socialLoginError).toBe('Facebook app login failed')
      expect(Sentry.captureException).toHaveBeenCalled()
    })
  })

  describe('forgot password', () => {
    beforeEach(() => {
      mockLoggedInEver.value = true
      mockForceLogin.value = true
    })

    it('tells login telemetry the member went to forgot password', async () => {
      const wrapper = createWrapper()
      await flushPromises()
      await wrapper
        .findAll('a')
        .find((a) => a.text().includes('Forgot password'))
        .trigger('click')
      expect(mockLoginTele.forgot).toHaveBeenCalledTimes(1)
    })

    it('navigates to /forgot when forgot password clicked', async () => {
      const wrapper = createWrapper()
      await flushPromises()

      const forgotLink = wrapper
        .findAll('a')
        .find((a) => a.text().includes('Forgot password'))
      await forgotLink.trigger('click')
      await flushPromises()

      expect(mockRouterPush).toHaveBeenCalledWith('/forgot')
    })
  })

  describe('force login behavior', () => {
    it('shows modal when forceLogin is true', async () => {
      mockForceLogin.value = true
      const wrapper = createWrapper()
      await flushPromises()
      expect(wrapper.find('.b-modal').exists()).toBe(true)
    })

    it('hides modal when forceLogin is false', async () => {
      mockForceLogin.value = false
      const wrapper = createWrapper()
      await flushPromises()
      expect(wrapper.find('.b-modal').exists()).toBe(false)
    })

    it('stays hidden when the server says the app is out of date', async () => {
      // ret:123 from GET /session leaves us with no user. Signing in again
      // cannot help, so the out-of-date notice must not be covered by login.
      mockAppOutOfDate.value = true
      mockForceLogin.value = true
      const wrapper = createWrapper()
      await flushPromises()
      expect(wrapper.find('.b-modal').exists()).toBe(false)
    })

    it('stays hidden when asked to show while the app is out of date', async () => {
      mockAppOutOfDate.value = true
      const wrapper = createWrapper()
      wrapper.vm.show()
      await flushPromises()
      expect(wrapper.find('.b-modal').exists()).toBe(false)
    })
  })

  describe('gmail tip', () => {
    beforeEach(() => {
      mockForceLogin.value = true
    })

    it('shows tip when gmail email entered', async () => {
      const wrapper = createWrapper()
      await flushPromises()

      const emailInput = wrapper.find('.email-validator')
      await emailInput.setValue('user@gmail.com')
      await flushPromises()

      expect(wrapper.text()).toContain('Continue with Google')
    })

    it('shows tip when googlemail email entered', async () => {
      const wrapper = createWrapper()
      await flushPromises()

      const emailInput = wrapper.find('.email-validator')
      await emailInput.setValue('user@googlemail.com')
      await flushPromises()

      expect(wrapper.text()).toContain('Continue with Google')
    })
  })

  describe('why sign-in is needed', () => {
    it('shows the reason a page gives', async () => {
      mockLoginReason.value =
        'To confirm this email address, sign in to the account you added it to.'
      mockForceLogin.value = true
      const wrapper = createWrapper()
      await flushPromises()
      expect(wrapper.text()).toContain(
        'To confirm this email address, sign in to the account you added it to.'
      )
    })

    it('opens on signing in, not joining, even in a new browser', async () => {
      mockLoggedInEver.value = false
      mockLoginReason.value = 'Sign in to the account you added it to.'
      mockForceLogin.value = true
      const wrapper = createWrapper()
      await flushPromises()
      expect(wrapper.text()).toContain('Welcome back')
      expect(wrapper.text()).not.toContain('Join Freegle')
      expect(wrapper.find('#fullname').exists()).toBe(false)
    })
  })

  describe('login type display', () => {
    it('shows login type hint when available', async () => {
      mockLoginType.value = 'Facebook'
      mockForceLogin.value = true
      const wrapper = createWrapper()
      await flushPromises()
      expect(wrapper.text()).toContain('You usually use Facebook')
    })

    it('hides login type hint when not available', async () => {
      mockLoginType.value = null
      mockForceLogin.value = true
      const wrapper = createWrapper()
      await flushPromises()
      expect(wrapper.text()).not.toContain('You usually use')
    })

    it('shows email/password hint for native login type', async () => {
      mockLoginType.value = 'email/password'
      mockForceLogin.value = true
      const wrapper = createWrapper()
      await flushPromises()
      expect(wrapper.text()).toContain('You usually use email/password')
    })
  })

  describe('exposed methods', () => {
    it('exposes show method', async () => {
      const wrapper = createWrapper()
      await flushPromises()
      expect(typeof wrapper.vm.show).toBe('function')
    })

    it('exposes hide method', async () => {
      const wrapper = createWrapper()
      await flushPromises()
      expect(typeof wrapper.vm.hide).toBe('function')
    })

    it('exposes tryLater method', async () => {
      const wrapper = createWrapper()
      await flushPromises()
      expect(typeof wrapper.vm.tryLater).toBe('function')
    })

    it('tryLater sets native error message', async () => {
      const wrapper = createWrapper()
      await flushPromises()
      wrapper.vm.tryLater(true)
      expect(wrapper.vm.nativeLoginError).toBe(
        'Something went wrong; please try later.'
      )
    })

    it('tryLater sets social error message', async () => {
      const wrapper = createWrapper()
      await flushPromises()
      wrapper.vm.tryLater(false)
      expect(wrapper.vm.socialLoginError).toBe(
        'Something went wrong; please try later.'
      )
    })
  })

  describe('marketing consent', () => {
    beforeEach(() => {
      mockForceLogin.value = true
    })

    it('displays marketing consent checkbox', async () => {
      const wrapper = createWrapper()
      await flushPromises()
      expect(wrapper.find('input[type="checkbox"]').exists()).toBe(true)
    })

    it('reflects what the store holds', async () => {
      mockMarketingConsentTicked.value = true
      const wrapper = createWrapper()
      await flushPromises()
      expect(wrapper.find('input[type="checkbox"]').element.checked).toBe(true)
    })

    it('records an untick, which the next user fetch then leaves alone', async () => {
      mockMarketingConsentTicked.value = true
      const wrapper = createWrapper()
      await flushPromises()
      await wrapper.find('input[type="checkbox"]').setValue(false)
      expect(mockSetMarketingConsentTicked).toHaveBeenCalledWith(false)
    })

    it('records a tick for the next user fetch to save', async () => {
      const wrapper = createWrapper()
      await flushPromises()
      await wrapper.find('input[type="checkbox"]').setValue(true)
      expect(mockSetMarketingConsentTicked).toHaveBeenCalledWith(true)
    })
  })

  describe('modal visibility', () => {
    it('modal is hidden when logged in', async () => {
      mockLoggedIn.value = true
      mockForceLogin.value = true
      const wrapper = createWrapper()
      await flushPromises()
      // The v-if="!loggedIn" should hide the modal
      expect(wrapper.find('.b-modal').exists()).toBe(false)
    })
  })

  describe('component initialization', () => {
    it('ticks the marketing consent box the first time the form is shown', async () => {
      mockMarketingConsentTicked.value = null
      mockForceLogin.value = true
      createWrapper()
      await flushPromises()
      expect(mockSetMarketingConsentTicked).toHaveBeenCalledWith(true)
    })

    it('ticks nothing while the form is not shown', async () => {
      mockMarketingConsentTicked.value = null
      mockForceLogin.value = false
      createWrapper()
      await flushPromises()
      expect(mockSetMarketingConsentTicked).not.toHaveBeenCalled()
    })

    it('leaves a box the member has unticked alone when the form is shown again', async () => {
      mockMarketingConsentTicked.value = false
      mockForceLogin.value = true
      createWrapper()
      await flushPromises()
      expect(mockSetMarketingConsentTicked).not.toHaveBeenCalled()
    })
  })

  describe('OR divider', () => {
    it('shows OR divider between social and native login', async () => {
      mockForceLogin.value = true
      const wrapper = createWrapper()
      await flushPromises()
      expect(wrapper.text()).toContain('OR')
    })
  })

  describe('ModTools affiliation disclaimer', () => {
    it('does not show affiliation disclaimer on Freegle site', async () => {
      mockModtools.value = false
      mockForceLogin.value = true
      const wrapper = createWrapper()
      await flushPromises()
      expect(wrapper.text()).not.toContain('affiliated with Freegle')
    })

    it('shows affiliation disclaimer on ModTools', async () => {
      mockModtools.value = true
      mockForceLogin.value = true
      const wrapper = createWrapper()
      await flushPromises()
      expect(wrapper.text()).toContain('affiliated with Freegle')
    })
  })
  // Google draws this button itself, inside our empty div. When that draw
  // fails the div stays empty, and until September 2026 nothing noticed: a
  // member saw a gap where the button should be, plus a tip telling them to
  // use the button that wasn't there, and support only heard about it because
  // he wrote in.
  describe('Google sign-in button that fails to appear', () => {
    beforeEach(() => {
      vi.useFakeTimers()
      mockLoggedInEver.value = true
      mockForceLogin.value = true
    })

    afterEach(() => {
      vi.useRealTimers()
    })

    function renderButtonThatWorks() {
      global.window.google.accounts.id.renderButton = vi.fn((el) => {
        const child = document.createElement('div')
        child.getBoundingClientRect = () => ({ width: 180, height: 40 })
        el.appendChild(child)
      })
    }

    async function openWithGmail() {
      const wrapper = createWrapper()
      await vi.advanceTimersByTimeAsync(0)
      await wrapper.find('.email-validator').setValue('someone@gmail.com')
      await vi.advanceTimersByTimeAsync(0)
      return wrapper
    }

    it('retries the draw before giving up', async () => {
      await openWithGmail()
      const calls =
        global.window.google.accounts.id.renderButton.mock.calls.length

      await vi.advanceTimersByTimeAsync(10000)

      expect(
        global.window.google.accounts.id.renderButton.mock.calls.length
      ).toBeGreaterThan(calls)
    })

    it('tells a Gmail member how to get in instead of pointing at a button that is not there', async () => {
      const wrapper = await openWithGmail()

      await vi.advanceTimersByTimeAsync(10000)

      expect(wrapper.text()).toContain("Google sign in isn't loading")
      expect(wrapper.text()).not.toContain('above instead')
    })

    it('does not send a member who joined with Google to Forgot password', async () => {
      // Forgot password turns a Google-only account back to the Google button,
      // so pointing there from here would go round in a circle.
      const wrapper = await openWithGmail()

      await vi.advanceTimersByTimeAsync(10000)

      expect(wrapper.text()).toContain('reload the page')
      expect(wrapper.text()).toContain('support@ilovefreegle.org')
      expect(wrapper.text()).not.toContain('If you have never set a password')
    })

    it('reports the failure, so it does not need a support ticket to find', async () => {
      await openWithGmail()

      await vi.advanceTimersByTimeAsync(10000)

      const reported = Sentry.captureException.mock.calls.find(
        (c) => c[1]?.tags?.social_login_provider === 'google'
      )
      expect(reported).toBeTruthy()
    })

    it("waits, without complaining, while Google's script is on its way", async () => {
      // A first-time visitor gets that script held back until the browser is
      // idle, so it is often still coming when the modal opens.
      delete global.window.google
      const wrapper = await openWithGmail()

      await vi.advanceTimersByTimeAsync(10000)

      expect(wrapper.text()).not.toContain("Google sign in isn't loading")
      expect(
        Sentry.captureException.mock.calls.find(
          (c) => c[1]?.tags?.social_login_provider === 'google'
        )
      ).toBeFalsy()
    })

    it('gives up once the script is plainly not coming', async () => {
      delete global.window.google
      const wrapper = await openWithGmail()

      await vi.advanceTimersByTimeAsync(20000)

      expect(wrapper.text()).toContain("Google sign in isn't loading")
    })

    it('does not send a new member to Forgot password, which sign up has not got', async () => {
      mockLoggedInEver.value = false
      const wrapper = await openWithGmail()

      await vi.advanceTimersByTimeAsync(20000)

      expect(wrapper.text()).toContain("Google sign in isn't loading")
      expect(wrapper.text()).not.toContain('Forgot password')
    })

    it('stops, without reporting, when the member closes the modal', async () => {
      // A forced login cannot be dismissed, so open this one the ordinary way.
      mockForceLogin.value = false
      const wrapper = createWrapper()
      await vi.advanceTimersByTimeAsync(0)
      wrapper.vm.show()
      await vi.advanceTimersByTimeAsync(0)
      await wrapper.find('.email-validator').setValue('someone@gmail.com')
      await vi.advanceTimersByTimeAsync(0)

      wrapper.vm.hide()
      await vi.advanceTimersByTimeAsync(10000)

      expect(
        Sentry.captureException.mock.calls.find(
          (c) => c[1]?.tags?.social_login_provider === 'google'
        )
      ).toBeFalsy()
    })

    it('keeps the tip when the button does appear', async () => {
      renderButtonThatWorks()
      const wrapper = await openWithGmail()

      await vi.advanceTimersByTimeAsync(10000)

      expect(wrapper.text()).toContain('above instead')
      expect(wrapper.text()).not.toContain("Google sign in isn't loading")
      // A redraw wipes the div first, so a button that worked must be left alone.
      expect(
        global.window.google.accounts.id.renderButton
      ).toHaveBeenCalledTimes(1)
    })
  })

  // Our cookie tool holds Google's sign-in script back until a member allows
  // Functional cookies, and Facebook's until they allow Advertisement cookies.
  // The Google button then never drew, with nothing to say why (September
  // 2026, measured on the live site).
  describe('sign in buttons turned off by cookie choices', () => {
    function consent(categories, answered) {
      global.window.getCkyConsent = () => ({
        categories: { necessary: true, ...categories },
        isUserActionCompleted: answered,
      })
    }

    beforeEach(() => {
      vi.useFakeTimers()
      mockLoggedInEver.value = true
      mockForceLogin.value = true
      delete global.window.google
      delete global.window.FB
      global.window.revisitCkyConsent = vi.fn()
    })

    afterEach(() => {
      vi.useRealTimers()
      delete global.window.getCkyConsent
      delete global.window.revisitCkyConsent
    })

    it('asks a member who has not answered the banner to answer it', async () => {
      consent({ functional: false, advertisement: false }, false)
      const w = createWrapper()
      await vi.advanceTimersByTimeAsync(0)

      expect(w.text()).toContain(
        'To sign in with Google and Facebook, please respond to the cookie banner below.'
      )
      expect(w.findAll('.social-button--cookie-off')).toHaveLength(2)
    })

    it('tells a member who said no why, and offers to change it', async () => {
      consent({ functional: false, advertisement: true }, true)
      const w = createWrapper()
      await vi.advanceTimersByTimeAsync(0)

      expect(w.text()).toContain(
        'Google sign in is turned off by your cookie choices.'
      )
      expect(w.text()).not.toContain('Facebook sign in is turned off')
      await w.find('.cookie-off-note a').trigger('click')
      expect(global.window.revisitCkyConsent).toHaveBeenCalled()
    })

    it('opens the cookie choices from the greyed button', async () => {
      consent({ functional: false, advertisement: false }, true)
      const w = createWrapper()
      await vi.advanceTimersByTimeAsync(0)

      expect(w.text()).toContain(
        'Google and Facebook sign in are turned off by your cookie choices.'
      )
      await w.find('.social-button--cookie-off').trigger('click')
      expect(global.window.revisitCkyConsent).toHaveBeenCalled()
    })

    it('does not report a button missing for want of consent', async () => {
      consent({ functional: false, advertisement: false }, false)
      const w = createWrapper()
      await vi.advanceTimersByTimeAsync(20000)

      expect(w.text()).not.toContain("Google sign in isn't loading")
      expect(
        Sentry.captureException.mock.calls.find(
          (c) => c[1]?.tags?.social_login_provider === 'google'
        )
      ).toBeFalsy()
    })

    it('draws the Google button once the member allows the cookies', async () => {
      consent({ functional: false, advertisement: false }, false)
      const w = createWrapper()
      await vi.advanceTimersByTimeAsync(0)

      consent({ functional: true, advertisement: false }, true)
      global.window.google = {
        accounts: { id: { initialize: vi.fn(), renderButton: vi.fn() } },
      }
      document.dispatchEvent(new Event('cookieyes_consent_update'))
      await vi.advanceTimersByTimeAsync(0)

      expect(global.window.google.accounts.id.renderButton).toHaveBeenCalled()
      expect(w.text()).not.toContain('Google and Facebook')
      expect(w.text()).toContain('Facebook sign in is turned off')
    })

    it('shows nothing extra when there is no cookie tool', async () => {
      const w = createWrapper()
      await vi.advanceTimersByTimeAsync(0)

      expect(w.find('.cookie-off-note').exists()).toBe(false)
      expect(w.find('.social-button--cookie-off').exists()).toBe(false)
    })
  })

  // "You usually use X" was written at the moment a login was attempted, not
  // when one worked, so a member who tried the password form because the
  // Google button was missing was then told that password was what he usually
  // used. He wrote in to say it was wrong; he was right.
  describe('which login method we say they usually use', () => {
    beforeEach(() => {
      mockLoggedInEver.value = true
      mockForceLogin.value = true
    })

    it('is not changed by an attempt that fails validation', async () => {
      mockLoginType.value = 'Google'
      const wrapper = createWrapper()
      await flushPromises()

      await wrapper.find('.email-validator').setValue('someone@gmail.com')
      await flushPromises()
      await wrapper.find('form').trigger('submit', {
        preventDefault: vi.fn(),
        stopPropagation: vi.fn(),
      })
      await flushPromises()

      expect(wrapper.text()).toContain('Please enter your password.')
      expect(wrapper.vm.loginType).toBe('Google')
    })

    it('is not changed by a login the server rejects', async () => {
      mockLoginType.value = 'Google'
      mockLogin.mockRejectedValue(new LoginError(400, 'Invalid credentials'))
      const wrapper = createWrapper()
      await flushPromises()

      await wrapper.find('.email-validator').setValue('someone@gmail.com')
      await wrapper.find('.password-entry').setValue('wrongpassword')
      await flushPromises()
      await wrapper.find('form').trigger('submit', {
        preventDefault: vi.fn(),
        stopPropagation: vi.fn(),
      })
      await flushPromises()

      expect(wrapper.vm.loginType).toBe('Google')
    })

    it('records email/password once the login works', async () => {
      mockLoginType.value = null
      const wrapper = createWrapper()
      await flushPromises()

      await wrapper.find('.email-validator').setValue('someone@gmail.com')
      await wrapper.find('.password-entry').setValue('rightpassword')
      await flushPromises()
      await wrapper.find('form').trigger('submit', {
        preventDefault: vi.fn(),
        stopPropagation: vi.fn(),
      })
      await flushPromises()

      expect(wrapper.vm.loginType).toBe('email/password')
    })
  })
})
