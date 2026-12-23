import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import {
  isLocalStack,
  suppressException,
  suppressSentryEvent,
  thrownByThirdParty,
} from '~/composables/useSuppressException'

describe('suppressException', () => {
  let logSpy

  beforeEach(() => {
    logSpy = vi.spyOn(console, 'log').mockImplementation(() => {})
  })

  afterEach(() => {
    logSpy.mockRestore()
  })

  it('returns false for falsy input', () => {
    expect(suppressException(null)).toBe(false)
    expect(suppressException(undefined)).toBe(false)
    expect(suppressException(0)).toBe(false)
    expect(suppressException('')).toBe(false)
  })

  it('returns false for unrelated errors', () => {
    const err = new Error('Network request failed')
    expect(suppressException(err)).toBe(false)
    expect(logSpy).not.toHaveBeenCalled()
  })

  it('suppresses leaflet errors by message', () => {
    expect(suppressException({ message: 'leaflet exploded' })).toBe(true)
    expect(suppressException({ message: 'bad LatLng' })).toBe(true)
    expect(suppressException({ message: 'Map container not found' })).toBe(true)
  })

  it('suppresses leaflet errors by stack', () => {
    expect(suppressException({ stack: 'at leaflet.js:42' })).toBe(true)
    expect(suppressException({ stack: 'LMap.vue in stack' })).toBe(true)
    expect(suppressException({ stack: 'LMarker.vue in stack' })).toBe(true)
    expect(suppressException({ stack: 'call to layer' })).toBe(true)
  })

  it('logs leaflet suppression to console', () => {
    suppressException({ message: 'leaflet exploded' })
    expect(logSpy).toHaveBeenCalledWith('Leaflet in stack - ignore')
  })

  it.each(['chart element property', 'charts lib property'])(
    'suppresses the GChart %s error in Safari, whose stack leaves the message out',
    (what) => {
      const err = {
        message: `please, provide ${what}`,
        stack: 'b@capacitor://ilovefreegle.org/_nuxt/CDNVHZvd2.js:1:200',
      }
      expect(suppressException(err)).toBe(true)
    }
  )

  it('suppresses GChart errors via stack containing "chart element"', () => {
    expect(suppressException({ stack: 'GChart chart element render' })).toBe(
      true
    )
  })

  it('logs chart-element suppression to console', () => {
    suppressException({ stack: 'chart element broke' })
    expect(logSpy).toHaveBeenCalledWith(
      'suppressException chart element - ignore'
    )
  })

  it('does not blow up when message is missing but stack matches', () => {
    expect(suppressException({ stack: 'leaflet' })).toBe(true)
  })

  it('does not blow up when stack is missing but message matches', () => {
    expect(suppressException({ message: 'LatLng failure' })).toBe(true)
  })

  it('returns false when neither message nor stack matches known patterns', () => {
    expect(suppressException({ message: 'foo', stack: 'bar' })).toBe(false)
  })

  it('suppresses Freestar ftUtils.js null-document errors', () => {
    // Sentry issue NUXT3-CES (6579683231): 11k events from Freestar third-party JS.
    expect(
      suppressException({
        name: 'TypeError',
        message: "Cannot read properties of null (reading 'document')",
        stack:
          "TypeError: Cannot read properties of null (reading 'document')\n" +
          '    at Object.getPlacementPosition (https://a.pub.network/.../ftUtils.js:1:2345)',
      })
    ).toBe(true)
  })

  it('suppresses Freestar errors identified by getPlacementPosition in stack', () => {
    expect(
      suppressException({
        name: 'TypeError',
        message: "Cannot read properties of null (reading 'document')",
        stack: '    at getPlacementPosition (something.js:1:1)',
      })
    ).toBe(true)
  })

  it('suppresses Freestar ftUtils.js getInnerDimensions null errors (Firefox phrasing, NUXT3-D2H)', () => {
    // Sentry issue NUXT3-D2H (7372854976): 337 events / 119 users.
    // Firefox surfaces null-property TypeErrors as:
    //   "can't access property \"display\", t is null"
    // Culprit: getInnerDimensions(ftUtils) in /ftUtils.js.
    expect(
      suppressException({
        name: 'TypeError',
        message: 'can\'t access property "display", t is null',
        stack:
          'TypeError: can\'t access property "display", t is null\n' +
          '    at getInnerDimensions (https://a.pub.network/.../ftUtils.js:1:4567)',
      })
    ).toBe(true)
  })

  it('suppresses Freestar ftUtils.js getInnerDimensions null errors (Chrome phrasing, NUXT3-D2H)', () => {
    // Chrome phrasing of the same Freestar ftUtils.js getInnerDimensions crash.
    expect(
      suppressException({
        name: 'TypeError',
        message: "Cannot read properties of null (reading 'display')",
        stack:
          "TypeError: Cannot read properties of null (reading 'display')\n" +
          '    at Object.getInnerDimensions (https://a.pub.network/.../ftUtils.js:1:4567)',
      })
    ).toBe(true)
  })

  it('suppresses Freestar errors identified by getInnerDimensions alone in stack', () => {
    // If the filename has been stripped (e.g. due to SourceMap rewriting or
    // bundler renaming), the getInnerDimensions function name in the stack is
    // still a Freestar-specific signature.
    expect(
      suppressException({
        name: 'TypeError',
        message: 'can\'t access property "display", t is null',
        stack: '    at getInnerDimensions (something.js:1:1)',
      })
    ).toBe(true)
  })

  it('does not suppress unrelated null-document TypeErrors from our code', () => {
    expect(
      suppressException({
        name: 'TypeError',
        message: "Cannot read properties of null (reading 'document')",
        stack:
          '    at MyComponent.vue:42 (https://example.com/MyComponent.vue)',
      })
    ).toBe(false)
  })

  it('suppresses NotReadableError I/O read failures (NUXT3-D2P)', () => {
    // Sentry issue NUXT3-D2P (7372873858): 568 events / 357 users.
    // Mobile Safari/iOS file/camera read failures (permission denied,
    // iCloud Photo not downloaded, file picker cancelled, etc.).
    const err = new TypeError(
      'NotReadableError: The I/O read operation failed.'
    )
    expect(suppressException(err)).toBe(true)
  })

  it('suppresses NotReadableError when surfaced via toString only', () => {
    expect(
      suppressException({
        toString: () =>
          'TypeError: NotReadableError: The I/O read operation failed.',
      })
    ).toBe(true)
  })

  it('does not suppress unrelated NotReadableErrors', () => {
    // A bare NotReadableError without the I/O read phrase should still report,
    // since it may indicate a real bug elsewhere.
    expect(
      suppressException({
        name: 'NotReadableError',
        message: 'Could not start video source',
      })
    ).toBe(false)
  })

  it('does not suppress unrelated TypeErrors', () => {
    expect(
      suppressException({
        name: 'TypeError',
        message: "Cannot read properties of undefined (reading 'foo')",
      })
    ).toBe(false)
  })

  it('suppresses Leaflet Tooltip._updatePosition null-map errors (NUXT3-D7B)', () => {
    // Sentry issue NUXT3-D7B (7387861402) + duplicate 7375663927: 83 events /
    // 21 users. Firefox/Chrome raise this when a Leaflet Tooltip update fires
    // after the map has been torn down during Vue navigation/unmount. The
    // message is the telltale match; minified stacks may not retain "leaflet".
    expect(
      suppressException({
        name: 'TypeError',
        message:
          "Cannot read properties of null (reading 'latLngToLayerPoint')",
        stack:
          "TypeError: Cannot read properties of null (reading 'latLngToLayerPoint')\n" +
          '    at t._updatePosition (/_nuxt/entry.abc123.js:1:2345)',
      })
    ).toBe(true)
  })

  it('suppresses minified Leaflet errors identified by _updatePosition in stack', () => {
    // After Vite minification the module name "leaflet" may not survive in the
    // stack; _updatePosition is a Leaflet-internal signature.
    expect(
      suppressException({
        name: 'TypeError',
        message: 'null has no properties',
        stack: '    at _updatePosition (something.abc.js:1:1)',
      })
    ).toBe(true)
  })
})

describe('suppressSentryEvent', () => {
  const PAGE = 'https://www.ilovefreegle.org/message/123'
  const minified = (value, frames, type = 'Error') => ({
    exception: { values: [{ type, value, stacktrace: { frames } }] },
  })

  it('drops a minified error from a script the iOS Google app put in the page', () => {
    const frames = [
      { filename: '/message/123', abs_path: PAGE, function: 'Ei' },
      { filename: '/message/123', abs_path: PAGE },
    ]
    expect(suppressSentryEvent(minified('Ma', frames))).toBe(true)
    // Anything we would write says more than two letters.
    expect(suppressSentryEvent(minified('Max', frames))).toBe(false)
    expect(suppressSentryEvent(minified('Ma', frames, 'TypeError'))).toBe(false)
    expect(suppressSentryEvent(minified('Ma', []))).toBe(false)
  })

  it('keeps a minified error that passes through our own code', () => {
    const frames = [
      { filename: '/message/123', abs_path: PAGE },
      {
        filename: '/_nuxt/abc.js',
        abs_path: 'https://www.ilovefreegle.org/_nuxt/abc.js',
      },
    ]
    expect(suppressSentryEvent(minified('Ma', frames))).toBe(false)
  })

  it('drops an advert failing to resize its own frame, and only that', () => {
    const value = "Cannot read properties of null (reading 'document')"
    const ad = (fn, filename = '<anonymous>') =>
      minified(value, [{ filename, function: fn }], 'TypeError')
    expect(suppressSentryEvent(ad('CrossScreenBannerFormat._render'))).toBe(
      true
    )
    expect(suppressSentryEvent(ad('OurThing._render'))).toBe(false)
    expect(
      suppressSentryEvent(ad('CrossScreenBannerFormat._render', '/_nuxt/a.js'))
    ).toBe(false)
  })

  function overflow(frames) {
    return {
      exception: {
        values: [
          {
            type: 'RangeError',
            value: 'Maximum call stack size exceeded.',
            stacktrace: { frames },
          },
        ],
      },
    }
  }

  it('drops a stack overflow with no frame in our bundle (the ad stack)', () => {
    const page = 'https://www.ilovefreegle.org/explore/region/East%20Midlands'
    expect(
      suppressSentryEvent(
        overflow([
          { filename: page, function: null, lineno: 194, colno: 68 },
          { filename: page, function: 'yk', lineno: 230, colno: 69 },
          { filename: page, function: 'Ak', lineno: 230, colno: 415 },
        ])
      )
    ).toBe(true)
  })

  it('keeps a stack overflow that passes through our bundle', () => {
    expect(
      suppressSentryEvent(
        overflow([
          {
            filename: 'https://www.ilovefreegle.org/_nuxt/entry.abc123.js',
            function: 'recurse',
          },
          {
            filename: 'https://www.ilovefreegle.org/_nuxt/entry.abc123.js',
            function: 'recurse',
          },
        ])
      )
    ).toBe(false)
  })

  it('keeps a stack overflow in source-mapped code of ours', () => {
    expect(
      suppressSentryEvent(
        overflow([
          { filename: '/components/PostMap.vue', function: 'refit' },
          { filename: 'app:///_nuxt/composables/useMap.js', function: 'refit' },
        ])
      )
    ).toBe(false)
  })

  it('keeps a stack overflow that runs through a script file of any host', () => {
    expect(
      suppressSentryEvent(
        overflow([
          { filename: 'https://www.ilovefreegle.org/explore', function: 'yk' },
          { filename: 'https://cdn.example.com/lib.min.js', function: 'loop' },
        ])
      )
    ).toBe(false)
  })

  it('keeps a stack overflow with no frames at all', () => {
    expect(suppressSentryEvent(overflow([]))).toBe(false)
  })

  it('returns false for falsy input', () => {
    expect(suppressSentryEvent(null)).toBe(false)
    expect(suppressSentryEvent(undefined)).toBe(false)
    expect(suppressSentryEvent({})).toBe(false)
  })

  it('returns false when exception has no values', () => {
    expect(suppressSentryEvent({ exception: {} })).toBe(false)
    expect(suppressSentryEvent({ exception: { values: [] } })).toBe(false)
  })

  it('suppresses NUXT3-CES: ftUtils.js getPlacementPosition frame', () => {
    // Synthetic Sentry event matching the NUXT3-CES signature (issue 6579683231):
    // TypeError: Cannot read properties of null (reading 'document')
    //   at Object.getPlacementPosition (.../ftUtils.js)
    const event = {
      exception: {
        values: [
          {
            type: 'TypeError',
            value: "Cannot read properties of null (reading 'document')",
            stacktrace: {
              frames: [
                {
                  function: 'Object.getPlacementPosition',
                  filename: 'https://a.pub.network/freegle.org/ftUtils.js',
                  abs_path: 'https://a.pub.network/freegle.org/ftUtils.js',
                },
              ],
            },
          },
        ],
      },
    }
    expect(suppressSentryEvent(event)).toBe(true)
  })

  it('suppresses NUXT3-D2H: ftUtils.js getInnerDimensions frame', () => {
    const event = {
      exception: {
        values: [
          {
            type: 'TypeError',
            value: "Cannot read properties of null (reading 'display')",
            stacktrace: {
              frames: [
                {
                  function: 'getInnerDimensions',
                  filename: 'https://a.pub.network/freegle.org/ftUtils.js',
                },
              ],
            },
          },
        ],
      },
    }
    expect(suppressSentryEvent(event)).toBe(true)
  })

  it('matches when Freestar frame is not the top frame', () => {
    const event = {
      exception: {
        values: [
          {
            stacktrace: {
              frames: [
                { function: 'userCode', filename: '/app.js' },
                {
                  function: 'getPlacementPosition',
                  filename: '/ftUtils.js',
                },
                { function: 'innerWrapper', filename: '/lib.js' },
              ],
            },
          },
        ],
      },
    }
    expect(suppressSentryEvent(event)).toBe(true)
  })

  it('suppresses the TCF/consent frame-walk RangeError (HTMLIFrameElement.get, Sentry 7372856855)', () => {
    // The IAB-TCF __tcfapiLocator recurses up cross-origin iframes and overflows
    // the stack via HTMLIFrameElement.get - third-party ad/consent code, not ours.
    const event = {
      exception: {
        values: [
          {
            type: 'RangeError',
            value: 'Maximum call stack size exceeded.',
            stacktrace: {
              frames: [
                { function: 'HTMLIFrameElement.get', filename: '<anonymous>' },
              ],
            },
          },
        ],
      },
    }
    expect(suppressSentryEvent(event)).toBe(true)
  })

  it('suppresses the ad-bidder null.document handler (HTMLDocument.<anonymous>, Sentry 7377347048)', () => {
    // A Prebid SSP bidder's anonymous document handler reads .document on null.
    const event = {
      exception: {
        values: [
          {
            type: 'TypeError',
            value: "Cannot read properties of null (reading 'document')",
            stacktrace: {
              frames: [
                {
                  function: 'HTMLDocument.<anonymous>',
                  filename: '<anonymous>',
                },
              ],
            },
          },
        ],
      },
    }
    expect(suppressSentryEvent(event)).toBe(true)
  })

  it('does NOT suppress a real RangeError / null.document from our own source', () => {
    // Genuine infinite recursion or null-deref in our code source-maps to a real
    // file with a named function - it must still be reported, not masked.
    expect(
      suppressSentryEvent({
        exception: {
          values: [
            {
              type: 'RangeError',
              value: 'Maximum call stack size exceeded.',
              stacktrace: {
                frames: [
                  {
                    function: 'MyComponent.recurse',
                    filename: '/MyComponent.vue',
                  },
                ],
              },
            },
          ],
        },
      })
    ).toBe(false)
    expect(
      suppressSentryEvent({
        exception: {
          values: [
            {
              type: 'TypeError',
              value: "Cannot read properties of null (reading 'document')",
              stacktrace: {
                frames: [{ function: 'setup', filename: '/pages/browse.vue' }],
              },
            },
          ],
        },
      })
    ).toBe(false)
  })

  it('does not suppress ftUtils.js frames with unknown function names', () => {
    // Narrow match: a new bug in ftUtils.js with a different function should
    // still be reported so we notice it rather than masking it.
    const event = {
      exception: {
        values: [
          {
            stacktrace: {
              frames: [
                {
                  function: 'someNewFunction',
                  filename: 'https://a.pub.network/freegle.org/ftUtils.js',
                },
              ],
            },
          },
        ],
      },
    }
    expect(suppressSentryEvent(event)).toBe(false)
  })

  it('does not suppress getPlacementPosition in a non-ftUtils file', () => {
    // Narrow match: another script happening to define a function called
    // getPlacementPosition shouldn't be silently dropped.
    const event = {
      exception: {
        values: [
          {
            stacktrace: {
              frames: [
                {
                  function: 'getPlacementPosition',
                  filename: '/app/MyComponent.vue',
                },
              ],
            },
          },
        ],
      },
    }
    expect(suppressSentryEvent(event)).toBe(false)
  })

  it('does not suppress unrelated events', () => {
    const event = {
      exception: {
        values: [
          {
            type: 'TypeError',
            value: "Cannot read properties of null (reading 'foo')",
            stacktrace: {
              frames: [
                { function: 'myHandler', filename: '/app/MyComponent.vue' },
              ],
            },
          },
        ],
      },
    }
    expect(suppressSentryEvent(event)).toBe(false)
  })
})

describe('isLocalStack', () => {
  it.each([
    ['modtools-prod-local.localhost', 'http:'],
    ['freegle-prod-local.localhost', 'https:'],
    ['localhost', 'http:'],
    ['127.0.0.1', 'http:'],
  ])('treats %s over %s as a local stack', (hostname, protocol) => {
    expect(isLocalStack({ hostname, protocol })).toBe(true)
  })

  it.each([
    ['localhost', 'https:'],
    ['localhost', 'capacitor:'],
    ['www.ilovefreegle.org', 'https:'],
    ['modtools.org', 'https:'],
    ['ilovefreegle.org', 'https:'],
  ])(
    'treats %s over %s as live (the app and the sites)',
    (hostname, protocol) => {
      expect(isLocalStack({ hostname, protocol })).toBe(false)
    }
  )
})

describe('thrownByThirdParty', () => {
  function eventWithFrames(...filenames) {
    return {
      exception: {
        values: [
          {
            type: 'Error',
            value: 'pa',
            stacktrace: {
              frames: filenames.map((filename) => ({ filename })),
            },
          },
        ],
      },
    }
  }

  // Sentry "Error: pa": Sentry's own XHR wrapper (in our bundle) calls back
  // into Google's sign-in script, which throws.
  it('drops an error thrown inside Google sign-in under our bundled Sentry wrapper', () => {
    expect(
      thrownByThirdParty(
        eventWithFrames(
          'https://www.ilovefreegle.org/_nuxt/entry.abc123.js',
          'https://accounts.google.com/gsi/client',
          'https://accounts.google.com/gsi/client'
        )
      )
    ).toBe(true)
  })

  it.each([
    'https://btloader.com/tag',
    'https://cdn.btloader.com/tag',
    'https://imasdk.googleapis.com/js/sdkloader/ima3.js',
    'https://example-ads.net/score.min.js',
    'chrome-extension://abcdef/content.js',
    'safari-web-extension://abcdef/content.js',
    'iabjs://navigation_performance_logger_android',
  ])('drops an error thrown in %s', (filename) => {
    expect(thrownByThirdParty(eventWithFrames(filename))).toBe(true)
  })

  it('keeps an error thrown in our own code after passing through a vendor script', () => {
    expect(
      thrownByThirdParty(
        eventWithFrames(
          'https://accounts.google.com/gsi/client',
          'https://www.ilovefreegle.org/_nuxt/LoginModal.def456.js'
        )
      )
    ).toBe(false)
  })

  it('ignores anonymous frames when finding where it was thrown', () => {
    expect(
      thrownByThirdParty(
        eventWithFrames(
          'https://www.ilovefreegle.org/_nuxt/entry.abc123.js',
          '<anonymous>'
        )
      )
    ).toBe(false)
  })

  // Sentry lists causes first and the error itself last.
  it('keeps our own error that wraps a vendor error as its cause', () => {
    const vendorCause = eventWithFrames(
      'https://accounts.google.com/gsi/client'
    ).exception.values[0]
    const ours = eventWithFrames(
      'https://www.ilovefreegle.org/_nuxt/LoginModal.def456.js'
    ).exception.values[0]

    expect(
      thrownByThirdParty({ exception: { values: [vendorCause, ours] } })
    ).toBe(false)
    expect(
      thrownByThirdParty({ exception: { values: [ours, vendorCause] } })
    ).toBe(true)
  })

  it('keeps an event with no frames', () => {
    expect(thrownByThirdParty({ message: 'hello' })).toBe(false)
    expect(thrownByThirdParty(eventWithFrames())).toBe(false)
  })
})
