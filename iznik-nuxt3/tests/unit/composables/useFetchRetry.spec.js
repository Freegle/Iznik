import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { fetchRetry } from '~/composables/useFetchRetry'
import { useMiscStore } from '~/stores/misc'

vi.mock('~/stores/misc')

describe('useFetchRetry', () => {
  let mockFetch
  let miscStore

  beforeEach(() => {
    vi.clearAllMocks()

    miscStore = {
      waitForOnline: vi.fn().mockResolvedValue(undefined),
      unloading: false,
    }
    useMiscStore.mockReturnValue(miscStore)

    mockFetch = vi.fn()
  })

  afterEach(() => {
    vi.clearAllTimers()
  })

  describe('successful responses', () => {
    it('should resolve with status and data on 200 response', async () => {
      const responseData = { success: true }
      mockFetch.mockResolvedValueOnce({
        status: 200,
        json: vi.fn().mockResolvedValueOnce(responseData),
      })

      const retryFetch = fetchRetry(mockFetch)
      const result = await retryFetch('http://test.com')

      expect(result).toEqual([200, responseData])
      expect(mockFetch).toHaveBeenCalledTimes(1)
    })

    it('should handle 204 No Content without parsing JSON', async () => {
      mockFetch.mockResolvedValueOnce({
        status: 204,
        json: vi.fn().mockRejectedValueOnce(new Error('No content')),
      })

      const retryFetch = fetchRetry(mockFetch)
      const result = await retryFetch('http://test.com')

      expect(result).toEqual([204, null])
      expect(mockFetch).toHaveBeenCalledTimes(1)
    })

    it('should handle various 2xx status codes', async () => {
      const responseData = { id: 123 }
      mockFetch.mockResolvedValueOnce({
        status: 201,
        json: vi.fn().mockResolvedValueOnce(responseData),
      })

      const retryFetch = fetchRetry(mockFetch)
      const result = await retryFetch('http://test.com')

      expect(result).toEqual([201, responseData])
    })
  })

  describe('error handling', () => {
    it('should reject on AbortError without retry', async () => {
      const abortError = new Error('Aborted')
      abortError.name = 'AbortError'
      mockFetch.mockRejectedValueOnce(abortError)

      vi.useFakeTimers()
      const retryFetch = fetchRetry(mockFetch)
      const promise = retryFetch('http://test.com')

      await expect(promise).rejects.toEqual(abortError)
      expect(mockFetch).toHaveBeenCalledTimes(1)
      vi.useRealTimers()
    })

    it('should reject on 404 Not Found without retry', async () => {
      mockFetch.mockResolvedValueOnce({
        status: 404,
        statusText: 'Not Found',
        json: vi.fn().mockResolvedValueOnce({ error: 'Not found' }),
      })

      vi.useFakeTimers()
      const retryFetch = fetchRetry(mockFetch)
      const promise = retryFetch('http://test.com')

      await expect(promise).rejects.toMatchObject({
        message: 'Request failed with 404',
      })
      expect(mockFetch).toHaveBeenCalledTimes(1)
      vi.useRealTimers()
    })

    it('should include response data in FetchError for 4xx errors', async () => {
      const errorData = { message: 'Bad request', code: 'INVALID_INPUT' }
      mockFetch.mockResolvedValueOnce({
        status: 400,
        statusText: 'Bad Request',
        json: vi.fn().mockResolvedValueOnce(errorData),
      })

      vi.useFakeTimers()
      const retryFetch = fetchRetry(mockFetch)
      const promise = retryFetch('http://test.com')

      const error = await promise.catch((e) => e)
      expect(error.data).toEqual(errorData)
      vi.useRealTimers()
    })
  })

  describe('retry logic', () => {
    it('should retry on network error and eventually succeed', async () => {
      const responseData = { success: true }

      // First two calls fail with network error, third succeeds
      mockFetch
        .mockRejectedValueOnce(new Error('Network error'))
        .mockRejectedValueOnce(new Error('Network error'))
        .mockResolvedValueOnce({
          status: 200,
          json: vi.fn().mockResolvedValueOnce(responseData),
        })

      vi.useFakeTimers()
      const retryFetch = fetchRetry(mockFetch)
      const promise = retryFetch('http://test.com')

      // Advance through retry delays (1000ms for attempt 1, 2000ms for attempt 2)
      await vi.advanceTimersByTimeAsync(3000)

      const result = await promise
      expect(result).toEqual([200, responseData])
      expect(mockFetch).toHaveBeenCalledTimes(3)
      vi.useRealTimers()
    })

    it('should retry on 500 Internal Server Error', async () => {
      const responseData = { success: true }

      mockFetch
        .mockResolvedValueOnce({
          status: 500,
          statusText: 'Internal Server Error',
        })
        .mockResolvedValueOnce({
          status: 200,
          json: vi.fn().mockResolvedValueOnce(responseData),
        })

      vi.useFakeTimers()
      const retryFetch = fetchRetry(mockFetch)
      const promise = retryFetch('http://test.com')

      await vi.advanceTimersByTimeAsync(1000) // First retry delay

      const result = await promise
      expect(result).toEqual([200, responseData])
      expect(mockFetch).toHaveBeenCalledTimes(2)
      vi.useRealTimers()
    })

    it('should retry a 504 Gateway Timeout once, after a 10s delay', async () => {
      const responseData = { success: true }

      mockFetch
        .mockResolvedValueOnce({
          status: 504,
          statusText: 'Gateway Timeout',
        })
        .mockResolvedValueOnce({
          status: 200,
          json: vi.fn().mockResolvedValueOnce(responseData),
        })

      vi.useFakeTimers()
      const retryFetch = fetchRetry(mockFetch)
      const promise = retryFetch('http://test.com')

      // The 504 backoff is 10s, much longer than the usual attempt * 1000ms.
      await vi.advanceTimersByTimeAsync(9000)
      expect(mockFetch).toHaveBeenCalledTimes(1)
      await vi.advanceTimersByTimeAsync(1000)

      const result = await promise
      expect(result).toEqual([200, responseData])
      expect(mockFetch).toHaveBeenCalledTimes(2)
      vi.useRealTimers()
    })

    it('should give up after a second 504 rather than stacking more retries', async () => {
      mockFetch.mockResolvedValue({
        status: 504,
        statusText: 'Gateway Timeout',
        json: vi.fn().mockRejectedValue(new Error('no body')),
      })

      vi.useFakeTimers()
      const retryFetch = fetchRetry(mockFetch)
      const promise = retryFetch('http://test.com')
      promise.catch(() => {}) // Avoid unhandled rejection noise before we assert.

      await vi.advanceTimersByTimeAsync(30000)

      await expect(promise).rejects.toThrow('Request failed with 504')
      expect(mockFetch).toHaveBeenCalledTimes(2)
      vi.useRealTimers()
    })

    it('should retry a 429 with backoff and succeed once the burst clears', async () => {
      const responseData = { success: true }

      mockFetch
        .mockResolvedValueOnce({
          status: 429,
          statusText: 'Too Many Requests',
        })
        .mockResolvedValueOnce({
          status: 200,
          json: vi.fn().mockResolvedValueOnce(responseData),
        })

      vi.useFakeTimers()
      const retryFetch = fetchRetry(mockFetch)
      const promise = retryFetch('http://test.com')

      // The 429 backoff is 2000 * (attempt + 1) = 2s on the first retry.
      await vi.advanceTimersByTimeAsync(1500)
      expect(mockFetch).toHaveBeenCalledTimes(1)
      await vi.advanceTimersByTimeAsync(500)

      const result = await promise
      expect(result).toEqual([200, responseData])
      expect(mockFetch).toHaveBeenCalledTimes(2)
      vi.useRealTimers()
    })

    it('should honour Retry-After on a 429', async () => {
      const responseData = { success: true }

      mockFetch
        .mockResolvedValueOnce({
          status: 429,
          statusText: 'Too Many Requests',
          headers: { get: vi.fn().mockReturnValue('5') },
        })
        .mockResolvedValueOnce({
          status: 200,
          json: vi.fn().mockResolvedValueOnce(responseData),
        })

      vi.useFakeTimers()
      const retryFetch = fetchRetry(mockFetch)
      const promise = retryFetch('http://test.com')

      await vi.advanceTimersByTimeAsync(4000)
      expect(mockFetch).toHaveBeenCalledTimes(1)
      await vi.advanceTimersByTimeAsync(1000)

      const result = await promise
      expect(result).toEqual([200, responseData])
      expect(mockFetch).toHaveBeenCalledTimes(2)
      vi.useRealTimers()
    })

    it('should reject a persistent 429 via the overall attempt cap', async () => {
      mockFetch.mockResolvedValue({
        status: 429,
        statusText: 'Too Many Requests',
        json: vi.fn().mockRejectedValue(new Error('no body')),
      })

      vi.useFakeTimers()
      const retryFetch = fetchRetry(mockFetch)
      const promise = retryFetch('http://test.com')
      promise.catch(() => {}) // Avoid unhandled rejection noise before we assert.

      // Backoff is 2000 * (attempt + 1); 10 retries total ~= 110s.
      await vi.advanceTimersByTimeAsync(150000)

      await expect(promise).rejects.toThrow('Too many retries, give up')
      expect(mockFetch).toHaveBeenCalledTimes(11)
      vi.useRealTimers()
    })

    it('should retry on "load failed" error message', async () => {
      const responseData = { success: true }

      mockFetch
        .mockResolvedValueOnce({
          status: 0,
          statusText: 'Load Failed',
        })
        .mockResolvedValueOnce({
          status: 200,
          json: vi.fn().mockResolvedValueOnce(responseData),
        })

      vi.useFakeTimers()
      const retryFetch = fetchRetry(mockFetch)
      const promise = retryFetch('http://test.com')

      await vi.advanceTimersByTimeAsync(1000)

      const result = await promise
      expect(result).toEqual([200, responseData])
      expect(mockFetch).toHaveBeenCalledTimes(2)
      vi.useRealTimers()
    })

    it('should retry on "failed to fetch" error message', async () => {
      const responseData = { success: true }
      const failedToFetchError = new Error('Failed to fetch')

      mockFetch
        .mockRejectedValueOnce(failedToFetchError)
        .mockResolvedValueOnce({
          status: 200,
          json: vi.fn().mockResolvedValueOnce(responseData),
        })

      vi.useFakeTimers()
      const retryFetch = fetchRetry(mockFetch)
      const promise = retryFetch('http://test.com')

      await vi.advanceTimersByTimeAsync(1000)

      const result = await promise
      expect(result).toEqual([200, responseData])
      expect(mockFetch).toHaveBeenCalledTimes(2)
      vi.useRealTimers()
    })

    it('should retry on 200 response with no data', async () => {
      const responseData = { success: true }

      mockFetch
        .mockResolvedValueOnce({
          status: 200,
          json: vi.fn().mockResolvedValueOnce(null),
        })
        .mockResolvedValueOnce({
          status: 200,
          json: vi.fn().mockResolvedValueOnce(responseData),
        })

      vi.useFakeTimers()
      const retryFetch = fetchRetry(mockFetch)
      const promise = retryFetch('http://test.com')

      await vi.advanceTimersByTimeAsync(1000)

      const result = await promise
      expect(result).toEqual([200, responseData])
      expect(mockFetch).toHaveBeenCalledTimes(2)
      vi.useRealTimers()
    })

    it('should retry on JSON parse error with 2xx status', async () => {
      const responseData = { success: true }

      mockFetch
        .mockResolvedValueOnce({
          status: 200,
          json: vi.fn().mockRejectedValueOnce(new Error('Invalid JSON')),
        })
        .mockResolvedValueOnce({
          status: 200,
          json: vi.fn().mockResolvedValueOnce(responseData),
        })

      vi.useFakeTimers()
      const retryFetch = fetchRetry(mockFetch)
      const promise = retryFetch('http://test.com')

      await vi.advanceTimersByTimeAsync(1000)

      const result = await promise
      expect(result).toEqual([200, responseData])
      expect(mockFetch).toHaveBeenCalledTimes(2)
      vi.useRealTimers()
    })

    it('should call waitForOnline before retrying', async () => {
      const responseData = { success: true }

      mockFetch
        .mockRejectedValueOnce(new Error('Network error'))
        .mockResolvedValueOnce({
          status: 200,
          json: vi.fn().mockResolvedValueOnce(responseData),
        })

      vi.useFakeTimers()
      const retryFetch = fetchRetry(mockFetch)
      const promise = retryFetch('http://test.com')

      await vi.advanceTimersByTimeAsync(1000)
      await promise

      expect(miscStore.waitForOnline).toHaveBeenCalled()
      vi.useRealTimers()
    })
  })

  describe('max retries', () => {
    it('should reject after 10 retries', async () => {
      mockFetch.mockRejectedValue(new Error('Network error'))

      vi.useFakeTimers()
      const retryFetch = fetchRetry(mockFetch)
      const promise = retryFetch('http://test.com')
      // Attach catch before advancing to prevent unhandled rejection during timer advance
      const errorPromise = promise.catch((e) => e)

      // Advance through all 10 retry delays (0+1000+2000+...+9000 = 45000ms; 55000ms is safe)
      await vi.advanceTimersByTimeAsync(55000)

      const error = await errorPromise
      expect(error.message).toBe('Too many retries, give up')
      expect(mockFetch).toHaveBeenCalledTimes(11) // Initial + 10 retries
      vi.useRealTimers()
    })
  })

  describe('unloading state', () => {
    it('should not retry when unloading', async () => {
      mockFetch.mockRejectedValueOnce(new Error('Network error'))
      miscStore.unloading = true

      vi.useFakeTimers()
      const retryFetch = fetchRetry(mockFetch)
      const promise = retryFetch('http://test.com')

      vi.advanceTimersByTime(1000)

      const error = await promise.catch((e) => e)
      expect(error.message).toBe('Unloading, no retry')
      expect(mockFetch).toHaveBeenCalledTimes(1)
      vi.useRealTimers()
    })
  })

  describe('retry delay calculation', () => {
    it('should use exponential delay: attempt * 1000', async () => {
      const responseData = { success: true }

      mockFetch
        .mockRejectedValueOnce(new Error('Network error'))
        .mockRejectedValueOnce(new Error('Network error'))
        .mockResolvedValueOnce({
          status: 200,
          json: vi.fn().mockResolvedValueOnce(responseData),
        })

      vi.useFakeTimers()
      const retryFetch = fetchRetry(mockFetch)
      const promise = retryFetch('http://test.com')

      // First retry at 1000ms
      await vi.advanceTimersByTimeAsync(1000)
      // Second retry at 2000ms
      await vi.advanceTimersByTimeAsync(2000)

      const result = await promise
      expect(result).toEqual([200, responseData])
      expect(mockFetch).toHaveBeenCalledTimes(3)
      vi.useRealTimers()
    })
  })

  describe('request parameters', () => {
    it('should pass input and init to underlying fetch', async () => {
      mockFetch.mockResolvedValueOnce({
        status: 200,
        json: vi.fn().mockResolvedValueOnce({ data: 'test' }),
      })

      const retryFetch = fetchRetry(mockFetch)
      const init = {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
      }
      await retryFetch('http://test.com/api', init)

      expect(mockFetch).toHaveBeenCalledWith('http://test.com/api', init)
    })
  })

  describe('SSR safety', () => {
    // The retry decision callback runs on a later tick, where server-side
    // (especially Netlify prerender) there is no active pinia any more:
    // useMiscStore() itself throws, the wrapper promise never settles, and
    // the throw surfaces as an unhandledRejection (seen as 12 rejections per
    // Netlify build). The store access must therefore stay gated behind
    // import.meta.client. This can't be asserted behaviourally here because
    // the vitest import-meta pre-transform compiles import.meta.client to
    // `true` in composables, so we assert the source shape instead (same
    // pattern as tests/unit/config/modernPolyfills.spec.js).
    it('only touches the misc store behind an import.meta.client gate', async () => {
      const { readFileSync } = await import('fs')
      const { fileURLToPath } = await import('url')
      const { dirname, resolve } = await import('path')
      const src = readFileSync(
        resolve(
          dirname(fileURLToPath(import.meta.url)),
          '../../../composables/useFetchRetry.js'
        ),
        'utf-8'
      )
      const gate = src.indexOf('if (import.meta.client)')
      const storeCall = src.indexOf('useMiscStore()')
      expect(gate).toBeGreaterThan(-1)
      expect(storeCall).toBeGreaterThan(gate)
    })
  })

  // retryOn() used to await waitForOnline() as its very first act, before it
  // had even looked at what came back.  A member whose connection dropped in
  // the moment between sending a request and its reply arriving therefore had
  // a perfectly good response thrown away: the online check never resolved, so
  // the success branch was never reached and the promise never settled.
  //
  // Live case (2026-08-10, user 3512849): POST /apiv2/image returned 200 with
  // image id 45508630, the app flipped offline, and PhotoUploader's
  // `await imageStore.post()` never returned.  The photo stayed uploading:true
  // at 100%, compose persisted it, and because the give flow gates Next on
  // anyUploading she could not post at all until the app's storage was
  // cleared.  Waiting for the connection is only meaningful before we make
  // another attempt, never before reading a reply we already hold.
  describe('redirects', () => {
    it('refuses a redirect the browser did not follow, without retrying', async () => {
      mockFetch.mockResolvedValue({
        type: 'opaqueredirect',
        status: 0,
        json: vi.fn(),
      })

      await expect(
        fetchRetry(mockFetch)('http://test.com')
      ).rejects.toMatchObject({
        name: 'RedirectError',
      })
      expect(mockFetch).toHaveBeenCalledTimes(1)
      expect(miscStore.waitForOnline).not.toHaveBeenCalled()
    })

    it('refuses a 3xx answer seen during server rendering, without retrying', async () => {
      mockFetch.mockResolvedValue({ type: 'basic', status: 302, json: vi.fn() })

      await expect(
        fetchRetry(mockFetch)('http://test.com')
      ).rejects.toMatchObject({
        name: 'RedirectError',
      })
      expect(mockFetch).toHaveBeenCalledTimes(1)
    })
  })

  describe('connection loss while a response is in flight', () => {
    it('delivers a response that has already arrived even if the connection check never resolves', async () => {
      miscStore.waitForOnline = vi.fn(() => new Promise(() => {}))

      mockFetch.mockResolvedValueOnce({
        status: 200,
        json: vi.fn().mockResolvedValueOnce({ id: 45508630 }),
      })

      const retryFetch = fetchRetry(mockFetch)

      let settled = null
      retryFetch('http://test.com/image').then(
        (r) => {
          settled = r
        },
        (e) => {
          settled = e
        }
      )

      await vi.waitFor(() => expect(settled).not.toBeNull(), { timeout: 2000 })

      expect(settled).toEqual([200, { id: 45508630 }])
    })

    it('reports a client error that has already arrived even if the connection check never resolves', async () => {
      miscStore.waitForOnline = vi.fn(() => new Promise(() => {}))

      mockFetch.mockResolvedValueOnce({
        status: 404,
        json: vi.fn().mockResolvedValueOnce({ error: 'nope' }),
      })

      const retryFetch = fetchRetry(mockFetch)

      let settled = null
      retryFetch('http://test.com/image').then(
        () => {
          settled = 'resolved'
        },
        (e) => {
          settled = e
        }
      )

      await vi.waitFor(() => expect(settled).not.toBeNull(), { timeout: 2000 })

      expect(settled).toBeInstanceOf(Error)
      expect(settled).not.toBe('resolved')
    })

    it('still waits for the connection before making another attempt', async () => {
      let releaseOnline
      const onlineGate = new Promise((resolve) => {
        releaseOnline = resolve
      })
      miscStore.waitForOnline = vi.fn(() => onlineGate)

      mockFetch
        .mockRejectedValueOnce(new Error('Failed to fetch'))
        .mockResolvedValueOnce({
          status: 200,
          json: vi.fn().mockResolvedValueOnce({ ok: true }),
        })

      const retryFetch = fetchRetry(mockFetch)

      let settled = null
      retryFetch('http://test.com/image').then((r) => {
        settled = r
      })

      // First attempt failed, so we are about to retry - and must not until we
      // believe we have a connection again.
      await vi.waitFor(
        () => expect(miscStore.waitForOnline).toHaveBeenCalled(),
        { timeout: 2000 }
      )
      expect(mockFetch).toHaveBeenCalledTimes(1)
      expect(settled).toBeNull()

      releaseOnline()

      await vi.waitFor(() => expect(settled).not.toBeNull(), { timeout: 5000 })
      expect(settled).toEqual([200, { ok: true }])
    })
  })

  describe('creating requests', () => {
    // PUT /message/submit creates and posts a message in one call. The server has no way to
    // recognise a repeat, so if it committed the post and the reply was lost, a retry would make a
    // second post. The rule: a create is sent once and fails to the caller; the only retry is a 429,
    // where the server cannot have acted.
    const CREATE_URL = 'http://test.com/apiv2/message/submit'
    const createInit = {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: '{}',
    }

    it('sends a message create once and rejects when the reply is lost', async () => {
      mockFetch
        .mockRejectedValueOnce(new TypeError('Failed to fetch'))
        .mockResolvedValueOnce({
          status: 200,
          json: vi.fn().mockResolvedValueOnce({ id: 1 }),
        })

      vi.useFakeTimers()
      const retryFetch = fetchRetry(mockFetch)
      const promise = retryFetch(CREATE_URL, createInit)
      const outcome = promise.then(
        () => 'resolved',
        () => 'rejected'
      )

      await vi.advanceTimersByTimeAsync(30000)
      vi.useRealTimers()

      expect(await outcome).toBe('rejected')
      expect(mockFetch).toHaveBeenCalledTimes(1)
    })

    it('sends a message create once and rejects on a server error', async () => {
      mockFetch.mockResolvedValue({ status: 502, statusText: 'Bad Gateway' })

      vi.useFakeTimers()
      const retryFetch = fetchRetry(mockFetch)
      const outcome = retryFetch(CREATE_URL, createInit).then(
        () => 'resolved',
        () => 'rejected'
      )

      await vi.advanceTimersByTimeAsync(30000)
      vi.useRealTimers()

      expect(await outcome).toBe('rejected')
      expect(mockFetch).toHaveBeenCalledTimes(1)
    })

    it('retries a message create when it was rate limited, as the server did nothing', async () => {
      mockFetch
        .mockResolvedValueOnce({ status: 429, statusText: 'Too Many Requests' })
        .mockResolvedValueOnce({
          status: 200,
          json: vi.fn().mockResolvedValueOnce({ id: 1 }),
        })

      vi.useFakeTimers()
      const retryFetch = fetchRetry(mockFetch)
      const promise = retryFetch(CREATE_URL, createInit)
      await vi.advanceTimersByTimeAsync(2500)
      vi.useRealTimers()

      expect(await promise).toEqual([200, { id: 1 }])
      expect(mockFetch).toHaveBeenCalledTimes(2)
    })

    it('still retries a lost reply on a request that is not a create', async () => {
      mockFetch
        .mockRejectedValueOnce(new TypeError('Failed to fetch'))
        .mockResolvedValueOnce({
          status: 200,
          json: vi.fn().mockResolvedValueOnce({ ok: true }),
        })

      vi.useFakeTimers()
      const retryFetch = fetchRetry(mockFetch)
      const promise = retryFetch('http://test.com/apiv2/message/42', {
        method: 'GET',
      })
      await vi.advanceTimersByTimeAsync(5000)
      vi.useRealTimers()

      expect(await promise).toEqual([200, { ok: true }])
      expect(mockFetch).toHaveBeenCalledTimes(2)
    })
  })
})
