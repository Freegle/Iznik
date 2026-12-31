import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { reactive } from 'vue'

import MarketingOptOutPage from '~/pages/marketing-optout.vue'

// The opt-out link in a Newsletter ADMIN lands here. The page tells the member they will get no
// more newsletter or fundraising mail, so it must withdraw marketing consent as well as turning
// off the setting older senders check.

const mockRoute = reactive({
  query: { u: '42', k: 'key' },
  path: '/marketing-optout',
  fullPath: '/marketing-optout',
})

vi.mock('#imports', async () => {
  const actual = await vi.importActual('#imports')
  return {
    ...actual,
    useRoute: () => mockRoute,
  }
})

const authState = vi.hoisted(() => ({
  loginStateKnown: true,
  user: { id: 42 },
  saveAndGet: vi.fn(),
}))

vi.mock('~/stores/auth', () => ({
  useAuthStore: () => authState,
}))

function mountPage() {
  return mount(MarketingOptOutPage, {
    global: {
      stubs: {
        'client-only': { template: '<div><slot /></div>' },
        'b-row': { template: '<div><slot /></div>' },
        'b-col': { template: '<div><slot /></div>' },
        'b-spinner': { template: '<span />' },
      },
    },
  })
}

describe('marketing-optout page', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    authState.loginStateKnown = true
    authState.user = { id: 42 }
    authState.saveAndGet.mockResolvedValue({})
  })

  it('withdraws marketing consent for the member the link was for', async () => {
    const wrapper = mountPage()
    await flushPromises()

    expect(authState.saveAndGet).toHaveBeenCalledWith({
      relevantallowed: false,
      marketingconsent: false,
    })
    expect(wrapper.text()).toContain("You've been opted out")
  })

  it('works when the key is only in the query the page was opened with', async () => {
    // The head script takes the key out of the address before the router reads it.
    mockRoute.query = { u: '42' }
    window.__initSearch = '?u=42&k=key'
    try {
      const wrapper = mountPage()
      await flushPromises()

      expect(authState.saveAndGet).toHaveBeenCalledWith({
        relevantallowed: false,
        marketingconsent: false,
      })
      expect(wrapper.text()).toContain("You've been opted out")
    } finally {
      mockRoute.query = { u: '42', k: 'key' }
      delete window.__initSearch
    }
  })

  it('still succeeds on a reload, after the key has left the address', async () => {
    mockRoute.query = { u: '42' }
    window.__initSearch = '?u=42'
    try {
      const wrapper = mountPage()
      await flushPromises()
      expect(wrapper.text()).toContain("You've been opted out")
    } finally {
      mockRoute.query = { u: '42', k: 'key' }
      delete window.__initSearch
    }
  })

  it('fails on a reload when someone else is signed in', async () => {
    mockRoute.query = { u: '42' }
    window.__initSearch = '?u=42'
    authState.user = { id: 7 }
    try {
      const wrapper = mountPage()
      await flushPromises()
      expect(authState.saveAndGet).not.toHaveBeenCalled()
      expect(wrapper.text()).toContain('Opt-out failed')
    } finally {
      mockRoute.query = { u: '42', k: 'key' }
      delete window.__initSearch
    }
  })

  it('changes nothing when someone else is logged in', async () => {
    authState.user = { id: 7 }
    const wrapper = mountPage()
    await flushPromises()

    expect(authState.saveAndGet).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('Opt-out failed')
  })
  it('points to the email settings, with no error, when the link names nobody', async () => {
    // A moderator's test copy of a Newsletter ADMIN links here with no member in it.
    mockRoute.query = {}
    window.__initSearch = ''
    try {
      const wrapper = mountPage()
      await flushPromises()
      expect(authState.saveAndGet).not.toHaveBeenCalled()
      expect(wrapper.text()).not.toContain('Opt-out failed')
      expect(wrapper.text()).toContain('email settings')
    } finally {
      mockRoute.query = { u: '42', k: 'key' }
      delete window.__initSearch
    }
  })
})
