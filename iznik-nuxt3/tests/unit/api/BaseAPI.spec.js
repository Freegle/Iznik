import { describe, it, expect, vi, beforeEach } from 'vitest'
import { APIError } from '~/api/APIErrors'
import { resetSessionCap } from '~/composables/useApiFailurePolicy'

const mockSetAuth = vi.fn()
const mockSetUser = vi.fn()
const mockWipeAuth = vi.fn()
const mockApiCounter = vi.fn()
const mockWaitForOnline = vi.fn().mockResolvedValue()
const mockCaptureMessage = vi.fn()

// The store LOOKUPS are spies so tests can assert $requestv2 captures each
// store exactly once, synchronously — calling useXStore() again on a
// continuation tick (catch/finally) throws server-side during Netlify
// prerender, where there is no active pinia any more.
const { mockUseAuthStore, mockUseMiscStore } = vi.hoisted(() => ({
  mockUseAuthStore: vi.fn(),
  mockUseMiscStore: vi.fn(),
}))

vi.mock('~/stores/auth', () => ({
  useAuthStore: (...args) => mockUseAuthStore(...args),
}))

const mockMiscStore = {
  modtools: false,
  online: true,
  api: mockApiCounter,
  waitForOnline: mockWaitForOnline,
}

vi.mock('~/stores/misc', () => ({
  useMiscStore: (...args) => mockUseMiscStore(...args),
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
  captureMessage: mockCaptureMessage,
}))

const mockWarn = vi.fn()
const mockNoteApiRequestStarted = vi.fn()
const mockLiveFlowInstance = vi.fn(() => null)
vi.mock('~/composables/useClientLog', () => ({
  warn: (...args) => mockWarn(...args),
  noteApiRequestStarted: (...args) => mockNoteApiRequestStarted(...args),
}))
vi.mock('~/composables/useFlowTelemetry', () => ({
  getLiveFlowInstanceId: () => mockLiveFlowInstance(),
}))

// Mock fetchRetry to return a function that uses our mock fetch
const mockFetch = vi.fn()
vi.mock('~/composables/useFetchRetry', () => ({
  fetchRetry: () => mockFetch,
}))

let BaseAPI

describe('BaseAPI', () => {
  beforeEach(async () => {
    vi.clearAllMocks()
    resetSessionCap()
    mockMiscStore.online = true
    mockUseAuthStore.mockImplementation(() => ({
      auth: { jwt: 'test-jwt', persistent: 'test-persistent' },
      user: { id: 123 },
      setAuth: mockSetAuth,
      setUser: mockSetUser,
      wipeAuth: mockWipeAuth,
    }))
    mockUseMiscStore.mockImplementation(() => mockMiscStore)

    // Dynamic import after mocks are set up
    const mod = await import('~/api/BaseAPI.js')
    BaseAPI = mod.default
  })

  function createApi() {
    return new BaseAPI({
      public: { APIv2: 'https://api.test.com' },
    })
  }

  describe('401 handling', () => {
    it('throws APIError on 401 without logging to Sentry', async () => {
      mockFetch.mockResolvedValue([401, {}])

      const api = createApi()

      await expect(api.$requestv2('GET', '/test', {})).rejects.toThrow(APIError)

      expect(mockCaptureMessage).not.toHaveBeenCalled()
    })

    it('does not clear auth state on a 401 from a non-session endpoint (Discourse #9893)', async () => {
      // A 401 from a background/secondary call (chat poll, notification count,
      // ModTools work-count refresh, newsfeed, etc.) does not prove the whole
      // session is dead - only GET/PATCH/DELETE /session, the authoritative
      // login check, does. Wiping auth here caused moderators to be bounced
      // to the login screen from a single transient 401 on any one of the
      // many background requests ModTools fires.
      mockFetch.mockResolvedValue([401, {}])

      const api = createApi()

      try {
        await api.$requestv2('GET', '/test', {})
      } catch (e) {
        // expected
      }

      expect(mockSetAuth).not.toHaveBeenCalled()
      expect(mockSetUser).not.toHaveBeenCalled()
    })

    it('includes status 401 in thrown APIError', async () => {
      mockFetch.mockResolvedValue([401, { message: 'Unauthorized' }])

      const api = createApi()

      try {
        await api.$requestv2('POST', '/message', { data: {} })
        expect.fail('Should have thrown')
      } catch (e) {
        expect(e).toBeInstanceOf(APIError)
        expect(e.response.status).toBe(401)
        expect(e.message).toContain('401')
      }
    })

    it('logs a 500 to Sentry', async () => {
      mockFetch.mockResolvedValue([500, { error: 'Server error' }])

      const api = createApi()

      try {
        await api.$requestv2('GET', '/test', {})
      } catch (e) {
        // expected
      }

      expect(mockCaptureMessage).toHaveBeenCalled()
    })

    it('names the endpoint without its query string, so failures group in Sentry', async () => {
      mockFetch.mockResolvedValue([500, { error: 'Server error' }])

      const api = createApi()

      try {
        await api.$requestv2('GET', '/lockdown', { query: { x: 1 } })
      } catch (e) {
        // expected
      }

      const title = mockCaptureMessage.mock.calls[0][0]
      expect(title).toMatch(/^API2 request failed \/lockdown returned HTTP 500/)
      expect(title).not.toContain('?')
    })

    it('names ids as :id and fingerprints by method, path and status', async () => {
      mockFetch.mockResolvedValue([500, {}])

      const api = createApi()

      for (const id of [11, 22]) {
        try {
          await api.$requestv2('GET', '/user/' + id + '/applied', {})
        } catch (e) {
          // expected
        }
      }

      const [title, options] = mockCaptureMessage.mock.calls[0]
      expect(title).toBe(
        'API2 request failed /user/:id/applied returned HTTP 500'
      )
      expect(options.fingerprint).toEqual([
        'api-error',
        'GET',
        '/user/:id/applied',
        '500',
      ])
      expect(mockCaptureMessage.mock.calls[1][1].fingerprint).toEqual(
        options.fingerprint
      )
    })

    it.each([401, 403, 404, 409, 429])(
      'does not send a %i to Sentry, and writes it to the client log',
      async (status) => {
        mockFetch.mockResolvedValue([status, {}])

        const api = createApi()

        await expect(
          api.$requestv2('GET', '/group/123', { query: { x: 1 } })
        ).rejects.toThrow(APIError)

        expect(mockCaptureMessage).not.toHaveBeenCalled()
        expect(mockWarn).toHaveBeenCalledWith(
          'API failure not sent to Sentry',
          expect.objectContaining({
            event_type: 'api_failure_dropped',
            api_status: status,
            api_method: 'GET',
            api_path: '/group/:id',
          })
        )
      }
    )

    it('sends a gateway timeout as the api-unreachable issue', async () => {
      mockFetch.mockResolvedValue([504, {}])

      const api = createApi()

      await expect(api.$requestv2('GET', '/dashboard', {})).rejects.toThrow()

      expect(mockCaptureMessage).toHaveBeenCalledWith(
        'API unreachable',
        expect.objectContaining({
          level: 'warning',
          fingerprint: ['api-unreachable'],
          tags: expect.objectContaining({
            api_path: '/dashboard',
            http_status: '504',
          }),
        })
      )
    })

    it('does not send a 500 when the caller says it handles the failure', async () => {
      mockFetch.mockResolvedValue([500, {}])

      const api = createApi()

      await expect(api.$requestv2('GET', '/x', {}, false)).rejects.toThrow()

      expect(mockCaptureMessage).not.toHaveBeenCalled()
      expect(mockWarn).toHaveBeenCalledWith(
        'API failure not sent to Sentry',
        expect.objectContaining({ reason: 'caller_handles' })
      )
    })

    it('stops sending one fingerprint after ten events in a session', async () => {
      resetSessionCap()
      mockFetch.mockResolvedValue([500, {}])

      const api = createApi()

      for (let i = 0; i < 15; i++) {
        try {
          await api.$requestv2('GET', '/loop', {})
        } catch (e) {
          // expected
        }
      }

      expect(mockCaptureMessage).toHaveBeenCalledTimes(10)
      expect(mockWarn).toHaveBeenCalledWith(
        'API failure not sent to Sentry',
        expect.objectContaining({ reason: 'session_cap' })
      )
    })

    it('marks the thrown error with what was done, so it is not reported twice', async () => {
      mockFetch.mockResolvedValue([500, {}])

      const api = createApi()
      const sent = await api.$requestv2('GET', '/a', {}).catch((e) => e)
      expect(sent.failureHandled).toBe(true)
      expect(sent.sentryReported).toBe(true)

      mockFetch.mockResolvedValue([404, {}])
      const dropped = await api.$requestv2('GET', '/a', {}).catch((e) => e)
      expect(dropped.failureHandled).toBe(true)
      expect(dropped.sentryReported).toBe(false)
    })
  })

  describe('session tokens', () => {
    it("sends them without adding them to the caller's headers or to the error", async () => {
      mockFetch.mockResolvedValue([500, {}])

      const api = createApi()
      const config = { headers: { 'Content-Type': 'application/json' } }
      const err = await api.$requestv2('POST', '/a', config).catch((e) => e)

      const sent = mockFetch.mock.calls.at(-1)[1].headers
      expect(sent.Authorization).toBe('"test-jwt"')
      expect(sent.Authorization2).toBe('"test-persistent"')
      expect(config.headers).toEqual({ 'Content-Type': 'application/json' })
      expect(JSON.stringify(err.request)).not.toContain('test-jwt')
      expect(JSON.stringify(err.request)).not.toContain('test-persistent')
    })

    it('leaves out a token the caller put in its own headers', async () => {
      mockFetch.mockResolvedValue([500, {}])

      const api = createApi()
      const err = await api.$postv2('/a', { x: 1 }).catch((e) => e)

      expect(JSON.stringify(err.request)).not.toContain('test-persistent')
      expect(err.request.path).toContain('/a')
    })
  })

  describe('UX telemetry', () => {
    beforeEach(() => {
      mockLiveFlowInstance.mockReturnValue(null)
      mockFetch.mockResolvedValue([200, { ret: 0 }])
    })

    it('counts each request started', async () => {
      const api = createApi()
      await api.$requestv2('GET', '/a', {})
      await api.$requestv2('GET', '/b', {})
      expect(mockNoteApiRequestStarted).toHaveBeenCalledTimes(2)
    })

    it('sends X-Freegle-Flow-Instance while a flow instance is live', async () => {
      mockLiveFlowInstance.mockReturnValue(
        '0b1c2d3e-aaaa-4bbb-8ccc-123456789abc'
      )
      const api = createApi()
      await api.$requestv2('GET', '/a', {})
      const headers = mockFetch.mock.calls.at(-1)[1].headers
      expect(headers['X-Freegle-Flow-Instance']).toBe(
        '0b1c2d3e-aaaa-4bbb-8ccc-123456789abc'
      )
    })

    it('sends no flow header when no instance is live', async () => {
      const api = createApi()
      await api.$requestv2('GET', '/a', {})
      const headers = mockFetch.mock.calls.at(-1)[1].headers
      expect(headers).not.toHaveProperty('X-Freegle-Flow-Instance')
    })
  })

  describe('successful responses', () => {
    it('returns data on 200', async () => {
      mockFetch.mockResolvedValue([200, { ret: 0, items: [1, 2, 3] }])

      const api = createApi()
      const result = await api.$requestv2('GET', '/test', {})

      expect(result).toEqual({ ret: 0, items: [1, 2, 3] })
      expect(mockCaptureMessage).not.toHaveBeenCalled()
    })
  })

  describe('network errors (no HTTP response)', () => {
    it('logs network failure to Sentry when online (likely server issue)', async () => {
      mockMiscStore.online = true
      mockFetch.mockRejectedValue(new Error('Too many retries, give up'))

      const api = createApi()

      try {
        await api.$requestv2('POST', '/message', { data: {} })
      } catch (e) {
        // expected to throw
      }

      expect(mockCaptureMessage).toHaveBeenCalledWith(
        'API unreachable',
        expect.objectContaining({
          level: 'warning',
          fingerprint: ['api-unreachable'],
          tags: expect.objectContaining({
            error_type: 'network',
            api_method: 'POST',
            api_path: '/message',
          }),
        })
      )
    })

    it('names the endpoint without its query string or ids on a network failure', async () => {
      mockMiscStore.online = true
      mockFetch.mockRejectedValue(new Error('Too many retries, give up'))

      const api = createApi()

      try {
        await api.$requestv2('GET', '/lockdown', { query: { x: 1 } })
      } catch (e) {
        // expected to throw
      }

      expect(mockCaptureMessage).toHaveBeenCalledWith(
        'API unreachable',
        expect.objectContaining({
          tags: expect.objectContaining({ api_path: '/lockdown' }),
        })
      )
    })

    it('does not log to Sentry when offline (user network problem)', async () => {
      mockMiscStore.online = false
      mockFetch.mockRejectedValue(new Error('Too many retries, give up'))

      const api = createApi()

      try {
        await api.$requestv2('POST', '/message', { data: {} })
      } catch (e) {
        // expected to throw
      }

      expect(mockCaptureMessage).not.toHaveBeenCalled()
    })

    it('does not log to Sentry when page is unloading', async () => {
      mockMiscStore.online = true
      mockFetch.mockRejectedValue(new Error('Unloading, no retry'))

      const api = createApi()

      try {
        await api.$requestv2('POST', '/message', { data: {} })
      } catch (e) {
        // expected to throw
      }

      expect(mockCaptureMessage).not.toHaveBeenCalled()
    })
  })

  describe('SSR prerender safety (store refs captured once)', () => {
    // During Netlify prerender there is no active pinia on continuation
    // ticks, so a second useXStore() lookup in catch/finally throws — the
    // finally-block variant 500'd otherwise-successful prerendered pages.
    // Guard the fix: exactly one lookup per store per request, on success
    // AND error paths, with the api() counter balanced via the captured ref.
    it('looks each store up exactly once on a successful request', async () => {
      mockFetch.mockResolvedValue([200, { ok: true }])

      const api = createApi()
      await api.$requestv2('GET', '/test', {})

      expect(mockUseAuthStore).toHaveBeenCalledTimes(1)
      expect(mockUseMiscStore).toHaveBeenCalledTimes(1)
      expect(mockApiCounter).toHaveBeenCalledWith(1)
      expect(mockApiCounter).toHaveBeenCalledWith(-1)
    })

    it('looks each store up exactly once when the fetch rejects', async () => {
      mockFetch.mockRejectedValue(new Error('network down'))

      const api = createApi()
      await expect(api.$requestv2('GET', '/test', {})).rejects.toThrow()

      // The catch block's online check and the finally block's api(-1) must
      // reuse the captured references, not call useMiscStore() again.
      expect(mockUseAuthStore).toHaveBeenCalledTimes(1)
      expect(mockUseMiscStore).toHaveBeenCalledTimes(1)
      expect(mockApiCounter).toHaveBeenCalledWith(1)
      expect(mockApiCounter).toHaveBeenCalledWith(-1)
    })

    it('rejects cleanly when the store lookup itself throws (no active pinia)', async () => {
      mockUseAuthStore.mockImplementation(() => {
        throw new Error(
          '[🍍]: "getActivePinia()" was called but there was no active Pinia.'
        )
      })

      const api = createApi()
      // Must reject via normal error handling — not crash in finally (the
      // pre-fix behaviour re-called useMiscStore() there) and not leave the
      // api() counter unbalanced: neither api(1) nor api(-1) ran.
      await expect(api.$requestv2('GET', '/test', {})).rejects.toThrow()

      expect(mockApiCounter).not.toHaveBeenCalled()
    })
  })

  // One path here deliberately returns a promise that never settles, to keep
  // expected noise (logout aborts) out of Sentry.  That is
  // fine only while nothing is waiting on the result.  When something is, the
  // caller's await hangs for the life of the page with no success and no catch,
  // and any state it was going to clear stays set - which is how a give-flow
  // photo stayed at uploading:true and locked a member out of posting.  We
  // cannot tell from here whether anyone is waiting, so log it: the point is
  // that a silent hang leaves no trace at all to investigate.
  describe('requests abandoned without settling', () => {
    it('records an aborted request, and still does not settle', async () => {
      mockFetch.mockRejectedValue(new Error('The user aborted a request.'))

      const api = createApi()

      let settled = false
      api.$requestv2('POST', '/image', {}).then(
        () => {
          settled = true
        },
        () => {
          settled = true
        }
      )

      await vi.waitFor(() => expect(mockWarn).toHaveBeenCalled(), {
        timeout: 2000,
      })

      expect(mockWarn.mock.calls[0][0]).toContain('abandoned')
      expect(mockWarn.mock.calls[0][1]).toMatchObject({
        event_type: 'api_abandoned',
        reason: 'aborted',
        api_method: 'POST',
      })
      expect(settled).toBe(false)
      expect(mockCaptureMessage).not.toHaveBeenCalled()
    })
  })

  describe('paths stay on the API', () => {
    function apiAt(base) {
      return new BaseAPI({ public: { APIv2: base } })
    }

    it.each([
      ['a parent segment', '/authority/../../e/d/i/x'],
      ['an encoded parent segment', '/authority/%2e%2e/%2E%2e/e/d/i/x'],
      ['a current segment', '/authority/./5'],
      ['a backslash', '/authority/..\\..\\e/d/i/x'],
      ['a query of its own', '/authority/5?url=aGk='],
      ['a fragment', '/authority/5#x'],
      ['no leading slash', '@elsewhere.example/x'],
      ['a second host', '//elsewhere.example/x'],
      ['an empty path', ''],
    ])('refuses %s without sending anything', async (_label, path) => {
      mockFetch.mockResolvedValue([200, { ret: 0 }])

      await expect(
        apiAt('https://api.test.com/apiv2').$getv2(path)
      ).rejects.toThrow(/API path refused/)

      expect(mockFetch).not.toHaveBeenCalled()
    })

    it('refuses a path that is not a string', async () => {
      await expect(
        apiAt('https://api.test.com/apiv2').$getv2(undefined)
      ).rejects.toThrow(/API path refused/)
      expect(mockFetch).not.toHaveBeenCalled()
    })

    it('sends an ordinary path under the API address', async () => {
      mockFetch.mockResolvedValue([200, { ret: 0 }])

      await apiAt('https://api.test.com/apiv2').$getv2('/authority/5')

      expect(mockFetch.mock.calls[0][0]).toMatch(
        /^https:\/\/api\.test\.com\/apiv2\/authority\/5\?loggedInAs=123&requestid=\d+$/
      )
    })

    it('encodes config.query and puts it first in the query string', async () => {
      mockFetch.mockResolvedValue([200, { ret: 0 }])

      await apiAt('https://api.test.com/apiv2').$getv2(
        '/location/typeahead',
        { extra: 'x' },
        true,
        { query: { q: 'a b&c=d?#' } }
      )

      const url = mockFetch.mock.calls[0][0]
      expect(url).toMatch(
        /^https:\/\/api\.test\.com\/apiv2\/location\/typeahead\?q=a\+b%26c%3Dd%3F%23&loggedInAs=123&requestid=\d+&extra=x$/
      )
      expect(mockFetch.mock.calls[0][1]).not.toHaveProperty('query')
    })

    it('passes config.query on a POST too', async () => {
      mockFetch.mockResolvedValue([200, { ret: 0 }])

      await apiAt('https://api.test.com/apiv2').$postv2(
        '/newsfeed',
        { id: 7 },
        true,
        { query: { bump: 7 } }
      )

      expect(mockFetch.mock.calls[0][0]).toMatch(
        /\/apiv2\/newsfeed\?bump=7&loggedInAs=123&requestid=\d+$/
      )
    })

    it('does not follow a redirect', async () => {
      mockFetch.mockResolvedValue([200, { ret: 0 }])

      await apiAt('https://api.test.com/apiv2').$getv2('/authority/5')

      expect(mockFetch.mock.calls[0][1].redirect).toBe('manual')
    })

    it('reports a refused redirect as an error, not as the API being unreachable', async () => {
      const redirect = new Error('API answered with a redirect, refused')
      redirect.name = 'RedirectError'
      redirect.response = { status: 0, type: 'opaqueredirect' }
      mockFetch.mockRejectedValue(redirect)

      await expect(
        apiAt('https://api.test.com/apiv2').$getv2('/authority/5')
      ).rejects.toBeInstanceOf(APIError)

      expect(mockCaptureMessage).toHaveBeenCalledTimes(1)
      expect(mockCaptureMessage).toHaveBeenCalledWith(
        'API2 request redirected /authority/:id',
        expect.objectContaining({ level: 'error' })
      )
    })
  })
})
