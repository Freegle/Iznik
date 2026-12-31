import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { ref } from 'vue'

import ConfirmMailPage from '~/pages/settings/confirmmail/[key].vue'
import { emailedLink } from '~/composables/emailedLinkSignIn'
import { keysSent } from '~/composables/confirmEmailKey'

// The link in the verification email lands here. The page has to show the outcome
// (Verification Succeeded or Verification Failed) to the logged-in member, and the resend
// box in the failure modal starts with their current address.

const mockPush = vi.fn()
globalThis.__testUseRouter = () => ({ push: mockPush })
globalThis.__testUseRoute = () => ({
  params: { key: 'made-up-key' },
  query: {},
  path: '/settings/confirmmail/made-up-key',
  fullPath: '/settings/confirmmail/made-up-key',
})
globalThis.useHead = () => {}

vi.mock('~/composables/useBuildHead', () => ({
  buildHead: () => ({}),
}))

const meState = vi.hoisted(() => ({
  emails: undefined,
  signedOut: false,
  me: null,
}))

vi.mock('~/composables/useMe', () => ({
  useMe: () => {
    meState.me = ref(
      meState.signedOut
        ? null
        : { id: 1, email: 'freegler@example.com', emails: meState.emails }
    )
    return { me: meState.me }
  },
}))

function mountPage() {
  return mount(ConfirmMailPage, {
    global: {
      stubs: {
        // The page loads ExternalLink lazily; a stub keeps that import from still being in
        // flight when the test ends.
        ExternalLink: { template: '<a><slot /></a>', props: ['href'] },
        'client-only': { template: '<div><slot /></div>' },
        'b-row': { template: '<div><slot /></div>' },
        'b-col': { template: '<div><slot /></div>' },
        'b-modal': {
          template:
            '<div v-if="modelValue" class="modal"><h5 class="modal-title">{{ title }}</h5><slot /><slot name="footer" /></div>',
          props: ['modelValue', 'title'],
        },
        'b-form-input': {
          template:
            '<input class="resend-email" :value="modelValue" @input="$emit(\'update:modelValue\', $event.target.value)" />',
          props: ['modelValue', 'placeholder'],
        },
      },
    },
  })
}

describe('pages/settings/confirmmail/[key].vue', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    meState.emails = undefined
    meState.signedOut = false
    emailedLink.pending = false
    keysSent.clear()
    globalThis.__mockAuthStore = {
      user: { id: 1, email: 'freegler@example.com' },
      saveAndGet: vi.fn().mockResolvedValue({}),
      saveEmail: vi.fn().mockResolvedValue({ ret: 0 }),
      fetchUser: vi.fn().mockResolvedValue(null),
    }
  })

  it('confirms the key and shows the Verification Succeeded modal', async () => {
    const wrapper = mountPage()
    await flushPromises()

    expect(globalThis.__mockAuthStore.saveAndGet).toHaveBeenCalledWith({
      key: 'made-up-key',
    })
    expect(wrapper.text()).toContain('Verification Succeeded')
    expect(wrapper.text()).not.toContain('Verification Failed')
  })

  it('shows the Verification Failed modal with the resend box prefilled when the key is refused', async () => {
    globalThis.__mockAuthStore.saveAndGet = vi
      .fn()
      .mockRejectedValue(new Error('bad key'))

    const wrapper = mountPage()
    await flushPromises()

    // The lazily loaded support link must have rendered before the test ends.
    await vi.dynamicImportSettled()
    await flushPromises()
    expect(wrapper.find('.modal a').text()).toContain(
      'support@ilovefreegle.org'
    )

    expect(wrapper.text()).toContain('Verification Failed')
    expect(wrapper.text()).not.toContain('Verification Succeeded')
    expect(wrapper.find('.resend-email').element.value).toBe(
      'freegler@example.com'
    )
  })

  it('says the address is already confirmed when the link is clicked again', async () => {
    // Confirming spends the key, so a second click is refused. None of the member's addresses is
    // waiting for confirmation, so the link was used already.
    globalThis.__mockAuthStore.saveAndGet = vi
      .fn()
      .mockRejectedValue(new Error('Validation key refused'))
    globalThis.__mockAuthStore.fetchUser = vi.fn().mockResolvedValue({
      id: 1,
      emails: [
        {
          email: 'freegler@example.com',
          preferred: true,
          validated: '2026-11-28T10:00:00Z',
        },
      ],
    })

    const wrapper = mountPage()
    await flushPromises()

    expect(wrapper.text()).toContain('all confirmed')
    expect(wrapper.text()).not.toContain('Verification Failed')
  })

  it('still says verification failed when one of their addresses is waiting for confirmation', async () => {
    globalThis.__mockAuthStore.saveAndGet = vi
      .fn()
      .mockRejectedValue(new Error('Validation key refused'))
    globalThis.__mockAuthStore.fetchUser = vi.fn().mockResolvedValue({
      id: 1,
      emails: [
        {
          email: 'freegler@example.com',
          preferred: true,
          validated: '2026-11-28T10:00:00Z',
        },
        { email: 'new@example.com', preferred: false, validated: null },
      ],
    })

    const wrapper = mountPage()
    await flushPromises()

    expect(wrapper.text()).toContain('Verification Failed')
    expect(wrapper.text()).not.toContain('all confirmed')
  })

  it('uses the addresses it already has rather than fetching the member again', async () => {
    // A fetch on the failure path is a second request that could itself fail. The member is already
    // loaded with their addresses, so those are used.
    meState.emails = [
      {
        email: 'freegler@example.com',
        preferred: true,
        validated: '2026-11-28T10:00:00Z',
      },
    ]
    globalThis.__mockAuthStore.saveAndGet = vi
      .fn()
      .mockRejectedValue(new Error('Validation key refused'))

    const wrapper = mountPage()
    await flushPromises()

    expect(globalThis.__mockAuthStore.fetchUser).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('all confirmed')
  })
  it('shows why a link that is out of date was refused, and not that all is well', async () => {
    // The server answers 403 for a link that exists but can no longer be used. The address was not
    // added, even though none of the member's addresses is waiting.
    meState.emails = [
      {
        email: 'freegler@example.com',
        preferred: true,
        validated: '2026-11-28T10:00:00Z',
      },
    ]
    const refused = new Error('Request failed with status code 403')
    refused.response = {
      status: 403,
      data: { message: 'This link is out of date. Please add it again.' },
    }
    globalThis.__mockAuthStore.saveAndGet = vi.fn().mockRejectedValue(refused)

    const wrapper = mountPage()
    await flushPromises()

    expect(wrapper.text()).toContain('Verification Failed')
    expect(wrapper.text()).toContain(
      'This link is out of date. Please add it again.'
    )
    expect(wrapper.text()).not.toContain('Verification Succeeded')
    expect(wrapper.text()).not.toContain('all confirmed')
  })

  it('asks somebody who is not signed in to sign in, then confirms straight away', async () => {
    meState.signedOut = true
    globalThis.__mockAuthStore.user = null

    const wrapper = mountPage()
    await flushPromises()

    // Nothing is tried until they sign in, and the sign-in box says why, without naming anybody.
    expect(globalThis.__mockAuthStore.saveAndGet).not.toHaveBeenCalled()
    expect(globalThis.__mockAuthStore.loginReason).toBe(
      'To confirm this email address, sign in to the account you added it to.'
    )
    expect(wrapper.text()).not.toContain('Verification Failed')

    // They sign in: the address is confirmed without opening the email again.
    meState.me.value = { id: 1, email: 'freegler@example.com' }
    await flushPromises()

    expect(globalThis.__mockAuthStore.saveAndGet).toHaveBeenCalledTimes(1)
    expect(globalThis.__mockAuthStore.saveAndGet).toHaveBeenCalledWith({
      key: 'made-up-key',
    })
    expect(globalThis.__mockAuthStore.loginReason).toBe(null)
    expect(wrapper.text()).toContain('Verification Succeeded')
  })

  it('sends the key once when signing in draws the page again, and the new page says it worked', async () => {
    // The key works once. A second go is refused, and this member has another address waiting.
    globalThis.__mockAuthStore.saveAndGet = vi
      .fn()
      .mockResolvedValueOnce({})
      .mockRejectedValue({ response: { status: 400 } })
    meState.emails = [{ email: 'other@example.com', validated: null }]
    meState.signedOut = true
    const first = mountPage()
    await flushPromises()

    meState.me.value = { id: 1, email: 'freegler@example.com' }
    await flushPromises()
    first.unmount()

    meState.signedOut = false
    const second = mountPage()
    await flushPromises()

    expect(globalThis.__mockAuthStore.saveAndGet).toHaveBeenCalledTimes(1)
    expect(second.text()).toContain("we've verified your email address")
    expect(second.text()).not.toContain('Verification Failed')
  })

  it('tells somebody signed in to a different account what to do, not an error', async () => {
    const refused = new Error('Request failed with status code 403')
    refused.response = {
      status: 403,
      data: {
        message:
          "A different Freegle account asked for this link. If that account is yours too, sign in to it and click the link again. If it isn't, you can ignore the email.",
      },
    }
    globalThis.__mockAuthStore.saveAndGet = vi.fn().mockRejectedValue(refused)

    const wrapper = mountPage()
    await flushPromises()

    expect(wrapper.text()).toContain('A different Freegle account asked')
    expect(wrapper.find('.resend-email').exists()).toBe(false)
  })
  it('confirms again as the account they switch to from an older emailed link', async () => {
    const refused = new Error('Request failed with status code 403')
    refused.response = {
      status: 403,
      data: { message: 'A different Freegle account asked for this link.' },
    }
    globalThis.__mockAuthStore.saveAndGet = vi
      .fn()
      .mockRejectedValueOnce(refused)
      .mockResolvedValueOnce({})

    const wrapper = mountPage()
    await flushPromises()
    expect(wrapper.text()).toContain('A different Freegle account asked')

    // They sign in to the account the link was for.
    meState.me.value = { id: 2, email: 'other@example.com' }
    await flushPromises()

    expect(globalThis.__mockAuthStore.saveAndGet).toHaveBeenCalledTimes(2)
    expect(wrapper.text()).toContain('Verification Succeeded')
    expect(wrapper.text()).not.toContain('A different Freegle account asked')
  })

  it('waits while an older emailed link is still signing in', async () => {
    emailedLink.pending = true
    meState.signedOut = true

    const wrapper = mountPage()
    await flushPromises()

    // Neither the sign-in box nor a try as whoever happens to be signed in yet.
    expect(globalThis.__mockAuthStore.saveAndGet).not.toHaveBeenCalled()
    expect(globalThis.__mockAuthStore.loginReason).toBeUndefined()

    meState.me.value = { id: 2, email: 'other@example.com' }
    emailedLink.pending = false
    await flushPromises()

    expect(globalThis.__mockAuthStore.saveAndGet).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).toContain('Verification Succeeded')
  })
})
