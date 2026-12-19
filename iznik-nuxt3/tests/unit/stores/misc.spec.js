import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'

describe('misc store', () => {
  let useMiscStore

  beforeEach(async () => {
    vi.clearAllMocks()
    vi.restoreAllMocks()
    setActivePinia(createPinia())
    const mod = await import('~/stores/misc')
    useMiscStore = mod.useMiscStore
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  describe('initial state', () => {
    it('starts with correct defaults', () => {
      const store = useMiscStore()
      expect(store.time).toBeNull()
      expect(store.breakpoint).toBeNull()
      expect(store.isLandscape).toBe(false)
      expect(store.fullscreenModalOpen).toBe(false)
      expect(store.vals).toEqual({})
      expect(store.somethingWentWrong).toBe(false)
      expect(store.errorDetails).toBeNull()
      expect(store.appOutOfDate).toBe(false)
      expect(store.appOutOfDateMessage).toBe('')
      expect(store.needToReload).toBe(false)
      expect(store.visible).toBe(true)
      expect(store.apiCount).toBe(0)
      expect(store.online).toBe(true)
      expect(store.modtools).toBe(false)
      expect(store.marketingConsentTicked).toBe(null)
      expect(store.source).toBeNull()
    })
  })

  describe('init', () => {
    it('sets config', () => {
      const store = useMiscStore()
      store.init({ public: { APIv2: 'http://test' } })
      expect(store.config).toEqual({ public: { APIv2: 'http://test' } })
    })
  })

  describe('set/get key-value', () => {
    it('stores and retrieves values by key', () => {
      const store = useMiscStore()
      store.set({ key: 'foo', value: 'bar' })
      expect(store.get('foo')).toBe('bar')
    })

    it('overwrites existing key', () => {
      const store = useMiscStore()
      store.set({ key: 'foo', value: 'bar' })
      store.set({ key: 'foo', value: 'baz' })
      expect(store.get('foo')).toBe('baz')
    })

    it('returns undefined for missing key', () => {
      const store = useMiscStore()
      expect(store.get('nonexistent')).toBeUndefined()
    })
  })

  describe('simple setters', () => {
    it('setTime sets current date', () => {
      const store = useMiscStore()
      store.setTime()
      expect(store.time).toBeInstanceOf(Date)
    })

    it('setBreakpoint sets breakpoint', () => {
      const store = useMiscStore()
      store.setBreakpoint('md')
      expect(store.breakpoint).toBe('md')
    })

    it('setLandscape sets isLandscape', () => {
      const store = useMiscStore()
      store.setLandscape(true)
      expect(store.isLandscape).toBe(true)
    })

    it('setFullscreenModalOpen sets flag', () => {
      const store = useMiscStore()
      store.setFullscreenModalOpen(true)
      expect(store.fullscreenModalOpen).toBe(true)
    })

    it('setSource sets source', () => {
      const store = useMiscStore()
      store.setSource('google')
      expect(store.source).toBe('google')
    })

    it('setMarketingConsentTicked sets value', () => {
      const store = useMiscStore()
      store.setMarketingConsentTicked(true)
      expect(store.marketingConsentTicked).toBe(true)
    })
  })

  describe('setErrorDetails / clearError', () => {
    it('sets error state from Error object', () => {
      const store = useMiscStore()
      const err = new Error('Something broke')
      err.cause = 'network'

      store.setErrorDetails(err)

      expect(store.somethingWentWrong).toBe(true)
      expect(store.errorDetails.message).toBe('Something broke')
      expect(store.errorDetails.name).toBe('Error')
      expect(store.errorDetails.cause).toBe('network')
      expect(store.errorDetails.stack).toBeTruthy()
      expect(store.errorDetails.timestamp).toBeTruthy()
    })

    it('keeps the reason the server gave for an API error', () => {
      const store = useMiscStore()
      const err = new Error('API Error PUT /merge -> status: 403')
      err.response = {
        status: 403,
        data: { message: 'Ask Support to merge these two.' },
      }

      store.setErrorDetails(err)

      expect(store.errorDetails.serverMessage).toBe(
        'Ask Support to merge these two.'
      )
      expect(store.errorDetails.message).toBe(
        'API Error PUT /merge -> status: 403'
      )
    })

    it('does not show the message from a server fault', () => {
      const store = useMiscStore()
      const err = new Error('API Error GET /x -> status: 500')
      err.response = {
        status: 500,
        data: { message: 'Error 1213: Deadlock found' },
      }

      store.setErrorDetails(err)

      expect(store.errorDetails.serverMessage).toBeNull()
    })

    it('has no server reason when the response carries none', () => {
      const store = useMiscStore()
      const err = new Error('API Error GET /x -> status: 403')
      err.response = { status: 403, data: { message: '  ' } }

      store.setErrorDetails(err)

      expect(store.errorDetails.serverMessage).toBeNull()
    })

    it('handles null/undefined error gracefully', () => {
      const store = useMiscStore()
      store.setErrorDetails(null)

      expect(store.somethingWentWrong).toBe(true)
      expect(store.errorDetails.message).toBe('Unknown error')
      expect(store.errorDetails.stack).toBeNull()
      expect(store.errorDetails.name).toBe('Error')
      expect(store.errorDetails.cause).toBeNull()
    })

    it('clearError resets error state', () => {
      const store = useMiscStore()
      store.setErrorDetails(new Error('test'))
      store.clearError()

      expect(store.somethingWentWrong).toBe(false)
      expect(store.errorDetails).toBeNull()
    })
  })

  describe('setAppOutOfDate', () => {
    it('sets appOutOfDate flag and stores the server message', () => {
      const store = useMiscStore()
      store.setAppOutOfDate(
        'App is out of date - please upgrade or use the website'
      )

      expect(store.appOutOfDate).toBe(true)
      expect(store.appOutOfDateMessage).toBe(
        'App is out of date - please upgrade or use the website'
      )
    })

    it('falls back to an empty message when none is supplied', () => {
      const store = useMiscStore()
      store.setAppOutOfDate()

      expect(store.appOutOfDate).toBe(true)
      expect(store.appOutOfDateMessage).toBe('')
    })
  })

  describe('api counter', () => {
    it('increments api count', () => {
      const store = useMiscStore()
      store.api(1)
      store.api(1)
      expect(store.apiCount).toBe(2)
    })

    it('decrements api count', () => {
      const store = useMiscStore()
      store.api(1)
      store.api(1)
      store.api(-1)
      expect(store.apiCount).toBe(1)
    })

    it('clamps negative count to zero and logs error', () => {
      const store = useMiscStore()
      const errorSpy = vi.spyOn(console, 'error').mockImplementation(() => {})
      const traceSpy = vi.spyOn(console, 'trace').mockImplementation(() => {})

      store.api(-1)

      expect(store.apiCount).toBe(0)
      expect(errorSpy).toHaveBeenCalledWith('API count went negative')
      expect(traceSpy).toHaveBeenCalled()
    })
  })

  describe('fetchWithTimeout', () => {
    it('returns response when fetch succeeds within timeout', async () => {
      const store = useMiscStore()
      store.init({ public: { APIv2: 'http://test' } })

      const mockResponse = { status: 200 }
      vi.stubGlobal('fetch', vi.fn().mockResolvedValue(mockResponse))

      const result = await store.fetchWithTimeout(
        'http://test/online',
        null,
        5000
      )
      expect(result).toBe(mockResponse)
    })

    it('throws timeout error when fetch exceeds timeout', async () => {
      vi.useFakeTimers()
      const store = useMiscStore()
      store.init({ public: { APIv2: 'http://test' } })

      const logSpy = vi.spyOn(console, 'log').mockImplementation(() => {})

      vi.stubGlobal(
        'fetch',
        vi.fn().mockImplementation(
          (url, options) =>
            new Promise((resolve, reject) => {
              options.signal.addEventListener('abort', () => {
                reject(new DOMException('Aborted', 'AbortError'))
              })
            })
        )
      )

      const promise = store.fetchWithTimeout('http://test/online', null, 5000)
      vi.advanceTimersByTime(5000)

      await expect(promise).rejects.toThrow('timeout')
      logSpy.mockRestore()
    })

    it('rethrows non-timeout fetch errors', async () => {
      const store = useMiscStore()
      store.init({ public: { APIv2: 'http://test' } })

      vi.stubGlobal(
        'fetch',
        vi.fn().mockRejectedValue(new Error('Network error'))
      )

      await expect(
        store.fetchWithTimeout('http://test/online', null, 5000)
      ).rejects.toThrow('Network error')
    })
  })

  describe('checkOnline', () => {
    it('sets online=true when API returns 200', async () => {
      vi.useFakeTimers()
      const store = useMiscStore()
      store.init({ public: { APIv2: 'http://test' } })
      store.online = false

      const logSpy = vi.spyOn(console, 'log').mockImplementation(() => {})

      vi.stubGlobal(
        'fetch',
        vi.fn().mockResolvedValue({
          status: 200,
          json: () => Promise.resolve({ online: true }),
        })
      )

      await store.checkOnline()

      expect(store.online).toBe(true)
      expect(logSpy).toHaveBeenCalledWith('Back online')
      logSpy.mockRestore()
    })

    it('sets online=false when API returns non-200', async () => {
      vi.useFakeTimers()
      const store = useMiscStore()
      store.init({ public: { APIv2: 'http://test' } })
      store.online = true

      const logSpy = vi.spyOn(console, 'log').mockImplementation(() => {})

      vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ status: 500 }))

      await store.checkOnline()

      expect(store.online).toBe(false)
      logSpy.mockRestore()
    })

    it('sets online=false on fetch error', async () => {
      vi.useFakeTimers()
      const store = useMiscStore()
      store.init({ public: { APIv2: 'http://test' } })
      store.online = true

      const logSpy = vi.spyOn(console, 'log').mockImplementation(() => {})

      vi.stubGlobal(
        'fetch',
        vi.fn().mockRejectedValue(new Error('Network error'))
      )

      await store.checkOnline()

      expect(store.online).toBe(false)
      expect(logSpy).toHaveBeenCalledWith('Gone offline', expect.any(Error))
      logSpy.mockRestore()
    })

    it('skips check when not visible', async () => {
      vi.useFakeTimers()
      const store = useMiscStore()
      store.init({ public: { APIv2: 'http://test' } })
      store.visible = false

      const mockFetch = vi.fn()
      vi.stubGlobal('fetch', mockFetch)

      await store.checkOnline()

      expect(mockFetch).not.toHaveBeenCalled()
    })

    it('schedules next check via setTimeout', async () => {
      vi.useFakeTimers()
      const store = useMiscStore()
      store.init({ public: { APIv2: 'http://test' } })
      store.visible = false

      vi.stubGlobal('fetch', vi.fn())

      await store.checkOnline()

      expect(store.onlineTimer).toBeTruthy()
    })
  })

  describe('startOnlineCheck', () => {
    it('starts online check when no timer exists', () => {
      vi.useFakeTimers()
      const store = useMiscStore()
      store.init({ public: { APIv2: 'http://test' } })
      store.visible = false

      vi.stubGlobal('fetch', vi.fn())

      store.startOnlineCheck()

      expect(store.onlineTimer).toBeTruthy()
    })

    it('does not restart if timer already exists', () => {
      vi.useFakeTimers()
      const store = useMiscStore()
      store.init({ public: { APIv2: 'http://test' } })
      store.onlineTimer = 12345

      vi.stubGlobal('fetch', vi.fn())

      store.startOnlineCheck()

      // Timer should remain unchanged
      expect(store.onlineTimer).toBe(12345)
    })
  })

  describe('waitForOnline', () => {
    it('returns immediately when already online', () => {
      const store = useMiscStore()
      store.online = true

      const result = store.waitForOnline()
      expect(result).toBeUndefined()
    })

    it('resolves when online becomes true', async () => {
      vi.useFakeTimers()
      const store = useMiscStore()
      store.online = false

      const promise = store.waitForOnline()

      // First tick — still offline
      vi.advanceTimersByTime(1000)

      // Go online
      store.online = true
      vi.advanceTimersByTime(1000)

      await promise
    })

    // Every API request awaits this before fetching, and useFetchRetry's
    // retryOn() awaits it again before deciding whether to make another
    // attempt.  It used to poll every second for ever with no timeout and no
    // reject, so a member who went offline at the wrong moment left a caller
    // awaiting a promise that could never settle.  That is how a give-flow
    // photo got stranded at uploading:true / 100% for good: the server had
    // accepted the image (200) but PhotoUploader's `await imageStore.post()`
    // never returned, so nothing ever cleared the flag, and compose persisted
    // it.  Give up instead - the caller then gets a normal failure it already
    // knows how to handle.
    it('gives up rather than polling for ever when we stay offline', async () => {
      vi.useFakeTimers()
      const store = useMiscStore()
      store.online = false

      let settled = false
      Promise.resolve(store.waitForOnline()).then(
        () => {
          settled = true
        },
        () => {
          settled = true
        }
      )

      await vi.advanceTimersByTimeAsync(5 * 60 * 1000)

      expect(settled).toBe(true)
    })
  })

  describe('fetchLatestMessage', () => {
    it('returns data from API', async () => {
      const store = useMiscStore()
      store.init({ public: { APIv2: 'http://test' } })

      vi.stubGlobal(
        'fetch',
        vi.fn().mockResolvedValue({
          json: () => Promise.resolve({ ret: 0, time: '2026-04-13' }),
        })
      )

      const result = await store.fetchLatestMessage()
      expect(result).toEqual({ ret: 0, time: '2026-04-13' })
    })

    it('returns error object on failure', async () => {
      const store = useMiscStore()
      store.init({ public: { APIv2: 'http://test' } })

      const logSpy = vi.spyOn(console, 'log').mockImplementation(() => {})

      vi.stubGlobal(
        'fetch',
        vi.fn().mockRejectedValue(new Error('Network error'))
      )

      const result = await store.fetchLatestMessage()
      expect(result).toEqual({ ret: 1, status: 'Error' })
      logSpy.mockRestore()
    })
  })
})
