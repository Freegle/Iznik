import { describe, it, expect, vi, beforeEach } from 'vitest'
import MessageAPI from '~/api/MessageAPI'
import UserAPI from '~/api/UserAPI'

// Text a member or moderator typed goes into these paths, so each must reach the API under the
// path check rather than being refused before the request.

vi.mock('~/stores/auth', () => ({
  useAuthStore: () => ({
    auth: { jwt: 'j', persistent: 'p' },
    user: { id: 1 },
  }),
}))
vi.mock('~/stores/misc', () => ({
  useMiscStore: () => ({
    modtools: false,
    online: true,
    api: vi.fn(),
    waitForOnline: vi.fn().mockResolvedValue(),
  }),
}))
vi.mock('~/stores/loggingContext', () => ({
  useLoggingContextStore: () => ({ getHeaders: () => ({}) }),
}))
vi.mock('~/composables/useTrace', () => ({ getTraceHeaders: () => ({}) }))
vi.mock('@sentry/vue', () => ({ captureMessage: vi.fn() }))

const { mockFetch } = vi.hoisted(() => ({ mockFetch: vi.fn() }))
vi.mock('~/composables/useFetchRetry', () => ({
  fetchRetry: () => mockFetch,
}))

const config = { public: { APIv2: 'https://api.test.com/apiv2' } }

function pathSent() {
  return mockFetch.mock.calls[0][0]
    .replace('https://api.test.com/apiv2', '')
    .split('?')[0]
}

describe('text in API paths', () => {
  beforeEach(() => {
    mockFetch.mockReset()
    mockFetch.mockResolvedValue([200, { exists: true }])
  })

  it('looks up an ordinary address as it is', async () => {
    await new UserAPI(config).fetchByEmail('jo.bloggs+fridge@example.com')

    expect(pathSent()).toBe('/user/byemail/jo.bloggs+fridge@example.com')
  })

  it('encodes the characters an address may hold that a path may not', async () => {
    await new UserAPI(config).fetchByEmail('a#b?c%d/e\\f@example.com')

    expect(pathSent()).toBe('/user/byemail/a%23b%3Fc%25d%2Fe%5Cf@example.com')
  })

  it('sends an ordinary search', async () => {
    mockFetch.mockResolvedValue([200, [{ id: 1 }]])

    const ret = await new MessageAPI(config).search({ search: 'sofa bed' })

    expect(pathSent()).toBe('/message/search/sofa%20bed')
    expect(ret).toEqual([{ id: 1 }])
  })

  it.each(['.', '..'])(
    'finds nothing for a search of "%s" without a request',
    async (search) => {
      const ret = await new MessageAPI(config).search({ search })

      expect(ret).toEqual([])
      expect(mockFetch).not.toHaveBeenCalled()
    }
  )
})
