import { describe, it, expect } from 'vitest'
import {
  scrubSentryEvent,
  scrubSentryBreadcrumb,
} from '~/composables/sentryScrub'

const KEY = '0123456789abcdef0123456789abcdef'

describe('scrubSentryEvent', () => {
  it('hides the login key in the page address and keeps the rest', () => {
    const out = scrubSentryEvent({
      request: {
        url: `https://www.example.com/give?u=1&k=${KEY}&src=digest&utm_source=mail`,
      },
    })
    expect(out.request.url).toBe(
      'https://www.example.com/give?u=1&k=[redacted]&src=digest&utm_source=mail'
    )
  })

  it('hides secrets in breadcrumbs, spans and error data', () => {
    const event = {
      breadcrumbs: [
        {
          category: 'navigation',
          data: { from: '/', to: `/chats?u=1&k=${KEY}` },
        },
        {
          category: 'console',
          message: 'Registration API response: [object Object]',
          data: { arguments: [{ id: 5, password: 'hunter2', jwt: KEY }] },
        },
      ],
      spans: [
        {
          description: `GET https://spatial.example.com/v1/catchment?groupid=1&jwt=${KEY}`,
          data: { url: `https://spatial.example.com/v1/x?jwt=${KEY}` },
        },
      ],
      contexts: {
        APIError: {
          request: {
            path: '/message',
            headers: {
              Authorization: `"${KEY}"`,
              Authorization2: `{"id":1,"series":2,"token":"${KEY}"}`,
              'Content-Type': 'application/json',
            },
          },
        },
      },
      extra: { credential: KEY, api_key: 'apisecret1', apikey: 'apisecret2' },
    }
    const out = scrubSentryEvent(event)
    const text = JSON.stringify(out)
    expect(text).not.toContain(KEY)
    expect(text).not.toContain('hunter2')
    expect(text).not.toContain('apisecret')
    expect(text).toContain('u=1')
    expect(text).toContain('groupid=1')
    expect(out.contexts.APIError.request.headers['Content-Type']).toBe(
      'application/json'
    )
    expect(out.breadcrumbs[1].data.arguments[0].id).toBe(5)
  })

  it('leaves an event with nothing secret as it was', () => {
    const event = {
      message: 'Something broke',
      request: { url: 'https://www.example.com/browse?src=x' },
      tags: { trace_id: 'abc' },
    }
    expect(scrubSentryEvent(event)).toEqual(event)
  })
})

describe('scrubSentryBreadcrumb', () => {
  it('does not change the objects the page logged', () => {
    const logged = { id: 5, password: 'hunter2' }
    const crumb = {
      category: 'console',
      message: 'Got result',
      data: { arguments: ['Got result', logged] },
    }
    const out = scrubSentryBreadcrumb(crumb)
    expect(JSON.stringify(out)).not.toContain('hunter2')
    expect(logged.password).toBe('hunter2')
  })

  it('hides the key in a deep link the app logged', () => {
    const out = scrubSentryBreadcrumb({
      category: 'console',
      message: `appUrlOpen https://www.ilovefreegle.org/one-click-unsubscribe/42/${KEY}`,
    })
    expect(out.message).not.toContain(KEY)
    expect(out.message).toContain('/one-click-unsubscribe/42/')
  })

  it('hides the key in a fetch breadcrumb', () => {
    const out = scrubSentryBreadcrumb({
      category: 'fetch',
      data: {
        url: `https://spatial.example.com/v1/x?jwt=${KEY}`,
        status_code: 200,
      },
    })
    expect(out.data.url).not.toContain(KEY)
    expect(out.data.status_code).toBe(200)
  })

  it('keeps a logged error readable', () => {
    const err = new Error(`API Error GET /x?jwt=${KEY}`)
    const out = scrubSentryBreadcrumb({
      category: 'console',
      data: { arguments: [err] },
    })
    expect(out.data.arguments[0].message).toBe(
      'API Error GET /x?jwt=[redacted]'
    )
  })

  it('survives a loop in the logged data', () => {
    const a = { name: 'a' }
    a.self = a
    const out = scrubSentryBreadcrumb({ data: { arguments: [a] } })
    expect(out.data.arguments[0].name).toBe('a')
  })
})
