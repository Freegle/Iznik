import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount } from '@vue/test-utils'
import { reactive, nextTick } from 'vue'

import ForgotPage from '~/pages/forgot.vue'

const mockPush = vi.fn()
globalThis.__testUseRouter = () => ({ push: mockPush })
globalThis.useHead = () => {}

const EmailValidatorStub = {
  template: '<input class="email-input" @input="onInput" />',
  props: ['email', 'valid'],
  emits: ['update:email', 'update:valid'],
  methods: {
    onInput() {
      this.$emit('update:email', 'freegler@example.com')
      this.$emit('update:valid', true)
    },
  },
}

const SpinButtonStub = {
  template: '<button class="spin-button" @click="onClick"><slot /></button>',
  props: ['iconName', 'variant', 'size', 'label'],
  emits: ['handle'],
  methods: {
    onClick() {
      this.$emit('handle', () => {})
    },
  },
}

function mountPage() {
  return mount(ForgotPage, {
    global: {
      stubs: {
        EmailValidator: EmailValidatorStub,
        SpinButton: SpinButtonStub,
        ExternalLink: { template: '<a><slot /></a>', props: ['href'] },
        'b-alert': {
          template: '<div v-if="modelValue" class="alert"><slot /></div>',
          props: ['modelValue', 'variant'],
        },
        'b-row': { template: '<div><slot /></div>' },
        'b-button': {
          template:
            '<button class="b-button" @click="$emit(\'click\')"><slot /></button>',
          emits: ['click'],
        },
        'b-col': { template: '<div><slot /></div>' },
      },
    },
  })
}

describe('pages/forgot.vue', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    globalThis.__mockAuthStore = {
      user: null,
      lostPassword: vi.fn().mockResolvedValue({ worked: true, unknown: false }),
    }
  })

  it('redirects home immediately if already logged in', () => {
    globalThis.__mockAuthStore.user = { id: 1 }

    mountPage()

    expect(mockPush).toHaveBeenCalledWith('/')
  })

  it('goes home once the member signs in from the login box', async () => {
    globalThis.__mockAuthStore = reactive({
      user: null,
      lostPassword: vi.fn(),
    })

    mountPage()
    expect(mockPush).not.toHaveBeenCalled()

    globalThis.__mockAuthStore.user = { id: 1 }
    await nextTick()

    expect(mockPush).toHaveBeenCalledWith('/')
  })

  it('does not redirect a logged-out visitor', () => {
    mountPage()

    expect(mockPush).not.toHaveBeenCalled()
  })

  it('shows the "worked" alert once the email link is sent', async () => {
    const wrapper = mountPage()

    await wrapper.find('.email-input').trigger('input')
    await wrapper.find('.spin-button').trigger('click')
    await wrapper.vm.$nextTick()

    expect(globalThis.__mockAuthStore.lostPassword).toHaveBeenCalledWith(
      'freegler@example.com'
    )
    expect(wrapper.text()).toContain("We've sent you a link to log in")
  })

  it('shows the "unknown" alert when the address is not recognised', async () => {
    globalThis.__mockAuthStore.lostPassword = vi
      .fn()
      .mockResolvedValue({ worked: false, unknown: true })

    const wrapper = mountPage()

    await wrapper.find('.email-input').trigger('input')
    await wrapper.find('.spin-button').trigger('click')
    await wrapper.vm.$nextTick()

    expect(wrapper.text()).toContain("We don't know that email address")
  })

  it('tells a member who joined with Google to sign in with Google', async () => {
    // A Google-only account has no password to reset. The page must say so,
    // not show "Something went wrong".
    globalThis.__mockAuthStore.lostPassword = vi.fn().mockResolvedValue({
      worked: false,
      unknown: false,
      providers: ['Google'],
    })

    const wrapper = mountPage()

    await wrapper.find('.email-input').trigger('input')
    await wrapper.find('.spin-button').trigger('click')
    await wrapper.vm.$nextTick()

    expect(wrapper.text()).toContain('You joined Freegle with Google')
    expect(wrapper.text()).not.toContain('Something went wrong')
  })

  it('names Facebook for a member who joined with Facebook', async () => {
    globalThis.__mockAuthStore.lostPassword = vi.fn().mockResolvedValue({
      worked: false,
      unknown: false,
      providers: ['Facebook'],
    })

    const wrapper = mountPage()

    await wrapper.find('.email-input').trigger('input')
    await wrapper.find('.spin-button').trigger('click')
    await wrapper.vm.$nextTick()

    expect(wrapper.text()).toContain('You joined Freegle with Facebook')
  })

  it('opens the login box from the social sign-in message', async () => {
    globalThis.__mockAuthStore.lostPassword = vi.fn().mockResolvedValue({
      worked: false,
      unknown: false,
      providers: ['Google'],
    })

    const wrapper = mountPage()

    await wrapper.find('.email-input').trigger('input')
    await wrapper.find('.spin-button').trigger('click')
    await wrapper.vm.$nextTick()
    await wrapper.find('.b-button').trigger('click')

    expect(globalThis.__mockAuthStore.forceLogin).toBe(true)
    // The account exists, so the login box opens on sign in, not Join.
    expect(globalThis.__mockAuthStore.loggedInEver).toBe(true)
  })

  it('hides the mail button while the social sign-in message shows', async () => {
    globalThis.__mockAuthStore.lostPassword = vi.fn().mockResolvedValue({
      worked: false,
      unknown: false,
      providers: ['Google'],
    })

    const wrapper = mountPage()

    await wrapper.find('.email-input').trigger('input')
    await wrapper.find('.spin-button').trigger('click')
    await wrapper.vm.$nextTick()

    expect(wrapper.find('.spin-button').exists()).toBe(false)
  })

  it('clears the social sign-in message when the address changes', async () => {
    globalThis.__mockAuthStore.lostPassword = vi.fn().mockResolvedValue({
      worked: false,
      unknown: false,
      providers: ['Google'],
    })

    const wrapper = mountPage()

    await wrapper.find('.email-input').trigger('input')
    await wrapper.find('.spin-button').trigger('click')
    await wrapper.vm.$nextTick()
    expect(wrapper.text()).toContain('You joined Freegle with Google')

    wrapper
      .findComponent(EmailValidatorStub)
      .vm.$emit('update:email', 'other@example.com')
    await wrapper.vm.$nextTick()

    expect(wrapper.text()).not.toContain('You joined Freegle with Google')
    expect(wrapper.find('.spin-button').exists()).toBe(true)
  })

  it('clears the unknown-address message when the address changes', async () => {
    globalThis.__mockAuthStore.lostPassword = vi
      .fn()
      .mockResolvedValue({ worked: false, unknown: true })

    const wrapper = mountPage()

    await wrapper.find('.email-input').trigger('input')
    await wrapper.find('.spin-button').trigger('click')
    await wrapper.vm.$nextTick()
    expect(wrapper.text()).toContain("We don't know that email address")

    wrapper
      .findComponent(EmailValidatorStub)
      .vm.$emit('update:email', 'other@example.com')
    await wrapper.vm.$nextTick()

    expect(wrapper.text()).not.toContain("We don't know that email address")
  })

  it('ignores a reply for an address the member has since changed', async () => {
    let resolve
    globalThis.__mockAuthStore.lostPassword = vi.fn(
      () => new Promise((r) => (resolve = r))
    )

    const wrapper = mountPage()

    await wrapper.find('.email-input').trigger('input')
    await wrapper.find('.spin-button').trigger('click')
    wrapper
      .findComponent(EmailValidatorStub)
      .vm.$emit('update:email', 'other@example.com')
    await wrapper.vm.$nextTick()
    resolve({ worked: false, unknown: false, providers: ['Google'] })
    await new Promise((r) => setTimeout(r, 0))
    await wrapper.vm.$nextTick()

    expect(wrapper.text()).not.toContain('You joined Freegle with Google')
  })

  it('shows the generic error alert on any other failure', async () => {
    globalThis.__mockAuthStore.lostPassword = vi
      .fn()
      .mockResolvedValue({ worked: false, unknown: false })

    const wrapper = mountPage()

    await wrapper.find('.email-input').trigger('input')
    await wrapper.find('.spin-button').trigger('click')
    await wrapper.vm.$nextTick()

    expect(wrapper.text()).toContain('Something went wrong')
  })
})
