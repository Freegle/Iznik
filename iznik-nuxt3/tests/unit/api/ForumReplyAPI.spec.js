import { describe, it, expect, vi, beforeEach } from 'vitest'

vi.mock('~/stores/auth', () => ({
  useAuthStore: () => ({
    auth: { jwt: 'test-jwt', persistent: 'test-persistent' },
    user: { id: 123 },
  }),
}))

vi.mock('~/stores/misc', () => ({
  useMiscStore: () => ({
    modtools: false,
    api: vi.fn(),
    waitForOnline: vi.fn().mockResolvedValue(),
  }),
}))

vi.mock('~/stores/loggingContext', () => ({
  useLoggingContextStore: () => ({
    getHeaders: () => ({}),
  }),
}))

vi.mock('~/composables/useTrace', () => ({
  getTraceHeaders: () => ({}),
}))

vi.mock('@sentry/vue', () => ({
  captureMessage: vi.fn(),
}))

const mockFetch = vi.fn()
vi.mock('~/composables/useFetchRetry', () => ({
  fetchRetry: () => mockFetch,
}))

let ForumReplyAPI

describe('ForumReplyAPI', () => {
  beforeEach(async () => {
    vi.clearAllMocks()
    vi.resetModules()
    const mod = await import('~/api/ForumReplyAPI.js')
    ForumReplyAPI = mod.default
  })

  function createApi() {
    return new ForumReplyAPI({
      public: { APIv2: 'https://api.test.com' },
    })
  }

  it('fetches from GET /forumreply with the filter and paging', async () => {
    mockFetch.mockResolvedValue([200, { suggestions: [], pending: 0 }])

    const ret = await createApi().fetch({
      status: 'All',
      before: 40,
      limit: 50,
    })

    const url = mockFetch.mock.calls[0][0]
    expect(url).toContain('https://api.test.com/forumreply')
    expect(url).toContain('status=All')
    expect(url).toContain('before=40')
    expect(url).toContain('limit=50')
    expect(mockFetch.mock.calls[0][1].method).toBe('GET')
    expect(ret.pending).toBe(0)
  })

  it('counts with GET /forumreply?count=1', async () => {
    mockFetch.mockResolvedValue([200, { pending: 4 }])

    const ret = await createApi().count()

    expect(mockFetch.mock.calls[0][0]).toContain('count=1')
    expect(mockFetch.mock.calls[0][1].method).toBe('GET')
    expect(ret.pending).toBe(4)
  })

  it('sends with PATCH /forumreply, carrying the edited text, force and the new posts it covers', async () => {
    mockFetch.mockResolvedValue([200, { sent: true }])

    await createApi().send(7, 'Edited reply', true, 2)

    expect(mockFetch.mock.calls[0][0]).toContain('/forumreply')
    const init = mockFetch.mock.calls[0][1]
    expect(init.method).toBe('PATCH')
    expect(JSON.parse(init.body)).toMatchObject({
      id: 7,
      action: 'Send',
      text: 'Edited reply',
      force: true,
      newposts: 2,
    })
  })

  it('sends with force false unless asked', async () => {
    mockFetch.mockResolvedValue([200, { sent: true }])

    await createApi().send(7, 'Reply')

    const body = JSON.parse(mockFetch.mock.calls[0][1].body)
    expect(body.force).toBe(false)
    expect(body.newposts).toBe(0)
  })

  it('discards with PATCH /forumreply', async () => {
    mockFetch.mockResolvedValue([200, {}])

    await createApi().discard(9)

    const init = mockFetch.mock.calls[0][1]
    expect(init.method).toBe('PATCH')
    expect(JSON.parse(init.body)).toMatchObject({ id: 9, action: 'Discard' })
  })

  it('marks a fault as done with PATCH /forumreply', async () => {
    mockFetch.mockResolvedValue([200, { ret: 0, done: true }])
    await createApi().done(7)
    const [url, opts] = mockFetch.mock.calls[0]
    expect(url).toContain('/forumreply')
    expect(opts.method).toBe('PATCH')
    expect(JSON.parse(opts.body)).toMatchObject({ id: 7, action: 'Done' })
  })

  it('rejects on a 409 so the caller can handle it after the await', async () => {
    mockFetch.mockResolvedValue([409, { ret: 409, status: 'Already sent' }])

    await expect(createApi().send(7, 'x')).rejects.toThrow()
  })

  it('answers a fault with PATCH Reply', async () => {
    mockFetch.mockResolvedValue([200, { ret: 0, sent: true }])
    await createApi().reply(7, 'It is fixed.', true, 2)
    const [url, options] = mockFetch.mock.calls[0]
    expect(url).toContain('/forumreply')
    expect(options.method).toBe('PATCH')
    expect(JSON.parse(options.body)).toMatchObject({
      id: 7,
      action: 'Reply',
      text: 'It is fixed.',
      force: true,
      newposts: 2,
    })
  })
})
