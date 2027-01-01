import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative } from 'node:path'
import { flushPromises } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const { captureMessage, getClient } = vi.hoisted(() => ({
  captureMessage: vi.fn(),
  getClient: vi.fn(),
}))
vi.mock('@sentry/vue', () => ({ captureMessage, getClient }))
// `tileloadstart` is the map asking for a tile, and `tileload` is the library saying that it has drawn one.
let paint = async () => {}
const leafletLayer = vi.fn((options) => {
  const heard = {}
  return {
    drawn: true,
    options,
    on: (event, listener) => (heard[event] = listener),
    fire: (event) => heard[event]?.(),
    renderTile: (...tile) => paint(...tile),
  }
})
vi.mock('protomaps-leaflet', () => ({ leafletLayer }))
const STYLE = vi.hoisted(() => ({
  mapStyle: () => ({
    paintRules: ['p'],
    labelRules: ['l'],
    backgroundColor: 'blue',
  }),
}))
vi.mock('~/composables/mapStyle', () => STYLE)
const { fetchOptional } = vi.hoisted(() => ({
  fetchOptional: vi.fn((load) => load()),
}))
vi.mock('~/composables/optionalCode', () => ({ fetchOptional }))

const ADDRESS = 'https://tiles.test/map/current.json'
const PICTURES = 'https://tiles.test/tile/{z}/{x}/{y}.png'
const json = (body, ok = true) => ({
  ok,
  status: ok ? 200 : 404,
  json: async () => body,
})
const tile = (status = 200) => ({
  ok: status < 400,
  status,
  arrayBuffer: async () => 'data',
})
// The map server: what it says about the map, and what it gives when asked for a tile.
const server = (says, gives = () => tile()) =>
  vi.fn(async (url) => (url === ADDRESS ? says() : gives(url)))

describe('mapBackground', () => {
  let config, mapBackground, on
  const show = () => {
    const map = []
    const stop = mapBackground({
      add: (layer) => map.push(layer),
      remove: (layer) => map.splice(map.indexOf(layer), 1),
    })
    return { map, stop }
  }

  beforeEach(async () => {
    vi.resetModules()
    leafletLayer.mockClear()
    captureMessage.mockClear()
    fetchOptional.mockClear()
    getClient.mockReturnValue({})
    paint = async () => {}
    config = { OSM_MAP: ADDRESS, OSM_TILE: PICTURES }
    globalThis.__testRuntimeConfig = () => ({ public: config })
    vi.stubGlobal('useRuntimeConfig', () => ({ public: config }))
    window.L = { tileLayer: vi.fn((url, options) => ({ url, options })) }
    ;({ mapBackground } = await import('~/composables/useMapLayer'))
    on = () => json({ map: 'uk-20261227' })
  })
  afterEach(() => {
    delete globalThis.__testRuntimeConfig
    vi.doMock('~/composables/mapStyle', () => STYLE)
    vi.unstubAllGlobals()
    vi.useRealTimers()
  })

  it('draws the map that the map server names, from the same place', async () => {
    vi.stubGlobal(
      'fetch',
      server(() => json({ map: 'uk-20261227', maxzoom: 13 }))
    )
    const { map } = show()
    await flushPromises()
    expect(map).toHaveLength(1)
    const { options } = map[0]
    expect(options.maxDataZoom).toBe(13)
    expect(options.attribution).toContain('OpenStreetMap')
    expect(options.paintRules).toEqual(['p'])
    expect(await options.url.getZxy(9, 8, 7)).toEqual({ data: 'data' })
    expect(fetch.mock.calls.at(-1)[0]).toBe(
      'https://tiles.test/map/uk-20261227/9/8/7.mvt'
    )
  })

  it('asks once for all the maps in a page view', async () => {
    vi.stubGlobal('fetch', server(on))
    show()
    show()
    await flushPromises()
    show()
    await flushPromises()
    expect(fetch).toHaveBeenCalledTimes(1)
    expect(leafletLayer).toHaveBeenCalledTimes(3)
    expect(leafletLayer.mock.calls[0][0].maxDataZoom).toBe(14)
  })

  it('asks again after five minutes, for an app that stays open', async () => {
    vi.useFakeTimers()
    let says = on
    vi.stubGlobal(
      'fetch',
      server(() => says())
    )
    show()
    await flushPromises()
    says = () => json({})
    vi.advanceTimersByTime(4 * 60 * 1000)
    const soon = show()
    await flushPromises()
    expect(soon.map[0].drawn).toBe(true)
    vi.advanceTimersByTime(2 * 60 * 1000)
    const later = show()
    await flushPromises()
    expect(later.map.map((l) => l.url)).toEqual([PICTURES])
  })

  it('credits both of the sources it draws from', async () => {
    vi.stubGlobal('fetch', server(on))
    const { map } = show()
    await flushPromises()
    expect(map[0].options.attribution).toMatch(/OpenStreetMap.*ESA/)
  })

  it('puts the pictures in its place when its file has been replaced, and draws the next map', async () => {
    let gives = () => tile()
    vi.stubGlobal(
      'fetch',
      server(on, () => gives())
    )
    const { map } = show()
    await flushPromises()
    const { getZxy } = map[0].options.url
    await getZxy(9, 1, 1)
    gives = () => tile(404)
    await expect(getZxy(9, 1, 2)).rejects.toThrow('404')
    await expect(getZxy(9, 1, 3)).rejects.toThrow('404')
    expect(map.map((l) => l.url)).toEqual([PICTURES])
    expect(window.L.tileLayer).toHaveBeenCalledTimes(1)
    const next = show()
    await flushPromises()
    expect(next.map[0].drawn).toBe(true)
  })

  it.each([
    [3.5, 2],
    [1.5, 1.5],
    [undefined, 1],
  ])(
    'on a screen %s times as sharp, draws %s times as sharp',
    async (screen, drawn) => {
      vi.stubGlobal('fetch', server(on))
      vi.stubGlobal('devicePixelRatio', screen)
      const { map } = show()
      await flushPromises()
      expect(map[0].options.devicePixelRatio).toBe(drawn)
    }
  )

  it.each([
    ['switched off', () => json({})],
    ['not there', () => json('<html>', false)],
    ['naming somewhere else', () => json({ map: '../../elsewhere.test/x' })],
    [
      'not JSON',
      () => ({
        ok: true,
        json: async () => {
          throw new SyntaxError('x')
        },
      }),
    ],
    [
      'out of reach',
      () => {
        throw new TypeError('Failed to fetch')
      },
    ],
  ])('uses the pictures when the answer is %s', async (_, says) => {
    vi.useFakeTimers()
    vi.stubGlobal('fetch', server(says))
    const { map } = show()
    await vi.advanceTimersByTimeAsync(1000)
    expect(map.map((l) => l.url)).toEqual([PICTURES])
    expect(leafletLayer).not.toHaveBeenCalled()
  })

  it.each([
    ['the answer', () => new Promise(() => {}), {}],
    [
      'the drawing code',
      () => json({ map: 'uk-20261227' }),
      new Promise(() => {}),
    ],
  ])('waits no more than three seconds for %s', async (_, says, style) => {
    vi.useFakeTimers()
    vi.doMock('~/composables/mapStyle', () => style)
    vi.resetModules()
    ;({ mapBackground } = await import('~/composables/useMapLayer'))
    vi.stubGlobal('fetch', server(says))
    const { map } = show()
    await vi.advanceTimersByTimeAsync(2900)
    expect(map).toEqual([])
    await vi.advanceTimersByTimeAsync(200)
    expect(map.map((l) => l.url)).toEqual([PICTURES])
  })

  it('shows the pictures at once, and asks nobody, when there is no address', () => {
    config.OSM_MAP = ''
    vi.stubGlobal('fetch', vi.fn())
    expect(show().map.map((l) => l.url)).toEqual([PICTURES])
    expect(fetch).not.toHaveBeenCalled()
  })

  it('puts the pictures in its place when there is no data, on this map and the next', async () => {
    vi.useFakeTimers()
    vi.stubGlobal(
      'fetch',
      server(on, () => tile(502))
    )
    const { map } = show()
    await flushPromises()
    const { getZxy } = map[0].options.url
    const tiles = Promise.allSettled([getZxy(9, 1, 1), getZxy(9, 1, 2)])
    await vi.advanceTimersByTimeAsync(1000)
    expect((await tiles).map((t) => t.reason.message)).toEqual([
      'Map data: HTTP 502',
      'Map data: HTTP 502',
    ])
    expect(map.map((l) => l.url)).toEqual([PICTURES])
    const next = show()
    await flushPromises()
    expect(next.map.map((l) => l.url)).toEqual([PICTURES])
  })

  it('keeps the drawn map when one tile fails later, is stopped, or lies beyond the edge', async () => {
    let gives = () => {
      throw new DOMException('stopped', 'AbortError')
    }
    vi.stubGlobal(
      'fetch',
      server(on, () => gives())
    )
    const { map } = show()
    await flushPromises()
    const [layer] = map
    const { getZxy } = layer.options.url
    await expect(getZxy(9, 1, 1)).rejects.toThrow('stopped')
    gives = () => tile(204)
    expect(await getZxy(9, 1, 1)).toBe(undefined)
    gives = () => tile(502)
    await expect(getZxy(9, 1, 2)).rejects.toThrow('502')
    expect(map).toEqual([layer])
  })

  // What Sentry was told, as [what went wrong, the rest].
  const told = () =>
    captureMessage.mock.calls.map(([message, rest]) => [
      message.replace('Drawn map did not load: ', ''),
      rest,
    ])

  it.each([
    [
      'the map server answered with an error',
      () => json('<html>', false),
      'HTTP 404',
    ],
    [
      'the map server named a map we do not understand',
      () => json({ map: '../../elsewhere.test/x' }),
      '../../elsewhere.test/x',
    ],
    [
      'the map server did not answer with JSON',
      () => ({
        ok: true,
        json: async () => {
          throw new SyntaxError('Unexpected token')
        },
      }),
      'Unexpected token',
    ],
    [
      'no answer from the map server',
      () => {
        throw new TypeError('Failed to fetch')
      },
      'Failed to fetch',
    ],
  ])('tells Sentry once when %s', async (fault, says, detail) => {
    vi.useFakeTimers()
    vi.stubGlobal('fetch', server(says))
    const first = show()
    show()
    await vi.advanceTimersByTimeAsync(1000)
    show()
    await vi.advanceTimersByTimeAsync(1000)
    expect(first.map.map((l) => l.url)).toEqual([PICTURES])
    expect(told()).toEqual([
      [
        fault,
        {
          level: 'error',
          fingerprint: ['drawn-map', fault],
          tags: { map_fault: fault },
          extra: { detail, address: ADDRESS },
        },
      ],
    ])
  })

  it.each([
    ['the map server', () => new Promise(() => {}), {}],
    [
      'the drawing code',
      () => json({ map: 'uk-20261227' }),
      new Promise(() => {}),
    ],
  ])(
    'tells Sentry when it is still waiting for %s',
    async (what, says, style) => {
      vi.useFakeTimers()
      vi.doMock('~/composables/mapStyle', () => style)
      vi.resetModules()
      ;({ mapBackground } = await import('~/composables/useMapLayer'))
      vi.stubGlobal('fetch', server(says))
      show()
      await vi.advanceTimersByTimeAsync(3100)
      expect(told().map(([fault, { extra }]) => [fault, extra.detail])).toEqual(
        [['it took more than 3 seconds', `waiting for ${what}`]]
      )
    }
  )

  it('tells Sentry when the drawing code cannot be had', async () => {
    vi.doMock('~/composables/mapStyle', () => {
      throw new TypeError('no such file')
    })
    vi.resetModules()
    ;({ mapBackground } = await import('~/composables/useMapLayer'))
    vi.stubGlobal('fetch', server(on))
    const { map } = show()
    await flushPromises()
    await vi.waitFor(() => expect(map).toHaveLength(1))
    expect(map[0].url).toBe(PICTURES)
    expect(told().map(([fault]) => fault)).toEqual([
      'the drawing code did not load',
    ])
    // Otherwise the site would reload the page, in case of a new release. Both pieces, as both can be missing.
    expect(fetchOptional).toHaveBeenCalledTimes(2)
  })

  it('fetches the drawing code while it asks the map server, and not afterwards', () => {
    vi.stubGlobal(
      'fetch',
      server(() => new Promise(() => {}))
    )
    show()
    expect(fetch).toHaveBeenCalledTimes(1)
    expect(fetchOptional).toHaveBeenCalledTimes(2)
  })

  it('does not mind that the drawing code cannot be had when the drawn map is switched off', async () => {
    vi.doMock('~/composables/mapStyle', () => {
      throw new TypeError('no such file')
    })
    vi.resetModules()
    ;({ mapBackground } = await import('~/composables/useMapLayer'))
    vi.stubGlobal(
      'fetch',
      server(() => json({}))
    )
    const { map } = show()
    await vi.waitFor(() => expect(map).toHaveLength(1))
    await flushPromises()
    expect(map[0].url).toBe(PICTURES)
    expect(captureMessage).not.toHaveBeenCalled()
  })

  it('tells Sentry, and shows the pictures, when the drawing code fails', async () => {
    vi.stubGlobal('fetch', server(on))
    leafletLayer.mockImplementationOnce(() => {
      throw new Error('no canvas')
    })
    const { map } = show()
    await flushPromises()
    expect(map.map((l) => l.url)).toEqual([PICTURES])
    expect(told().map(([fault, { extra }]) => [fault, extra.detail])).toEqual([
      ['the drawing code failed', 'no canvas'],
    ])
  })

  it.each([
    ['HTTP 502', () => tile(502)],
    [
      'Failed to fetch',
      () => {
        throw new TypeError('Failed to fetch')
      },
    ],
  ])('tells Sentry once when there is no data: %s', async (detail, gives) => {
    vi.useFakeTimers()
    vi.stubGlobal('fetch', server(on, gives))
    const maps = [show(), show()]
    await flushPromises()
    const tiles = Promise.allSettled(
      maps.map(({ map }) => map[0].options.url.getZxy(9, 1, 1))
    )
    await vi.advanceTimersByTimeAsync(1000)
    await tiles
    expect(told().map(([fault, { extra }]) => [fault, extra.detail])).toEqual([
      ['there was no map data', detail],
    ])
  })

  it('tells Sentry, and shows the pictures, when data comes but nothing is drawn', async () => {
    vi.useFakeTimers()
    vi.stubGlobal('fetch', server(on))
    const { map } = show()
    await vi.advanceTimersByTimeAsync(0)
    await map[0].options.url.getZxy(9, 1, 1)
    await vi.advanceTimersByTimeAsync(9000)
    expect(map[0].drawn).toBe(true)
    await vi.advanceTimersByTimeAsync(1100)
    expect(map.map((l) => l.url)).toEqual([PICTURES])
    expect(told().map(([fault]) => fault)).toEqual([
      'the map data came but nothing was drawn',
    ])
  })

  it('keeps what it has to tell until Sentry starts, which waits for the cookie banner', async () => {
    vi.useFakeTimers()
    getClient.mockReturnValue(undefined)
    vi.stubGlobal(
      'fetch',
      server(() => json('<html>', false))
    )
    const { map } = show()
    await vi.advanceTimersByTimeAsync(30000)
    expect(map.map((l) => l.url)).toEqual([PICTURES])
    expect(captureMessage).not.toHaveBeenCalled()
    getClient.mockReturnValue({})
    await vi.advanceTimersByTimeAsync(5000)
    expect(told().map(([fault]) => fault)).toEqual([
      'the map server answered with an error',
    ])
  })

  it('gives up waiting for Sentry after ten minutes', async () => {
    vi.useFakeTimers()
    getClient.mockReturnValue(undefined)
    vi.stubGlobal(
      'fetch',
      server(() => json('<html>', false))
    )
    show()
    await vi.advanceTimersByTimeAsync(11 * 60 * 1000)
    expect(vi.getTimerCount()).toBe(0)
  })

  // A map that has its data and has drawn nothing yet.
  const undrawn = async () => {
    vi.useFakeTimers()
    vi.stubGlobal('fetch', server(on))
    const { map } = show()
    await vi.advanceTimersByTimeAsync(0)
    await map[0].options.url.getZxy(9, 1, 1)
    return map
  }

  it('waits for somebody who keeps zooming, which stops each piece before it is drawn', async () => {
    const map = await undrawn()
    for (let i = 0; i < 6; i++) {
      await vi.advanceTimersByTimeAsync(5000)
      map[0].fire('tileloadstart')
    }
    expect(map[0].drawn).toBe(true)
    expect(captureMessage).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(10000)
    expect(map.map((l) => l.url)).toEqual([PICTURES])
    expect(captureMessage).toHaveBeenCalledTimes(1)
  })

  it('does not count the time when the page is hidden, or the phone asleep', async () => {
    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true)
    const map = await undrawn()
    await vi.advanceTimersByTimeAsync(60000)
    hidden.mockReturnValue(false)
    vi.setSystemTime(Date.now() + 3600000)
    await vi.advanceTimersByTimeAsync(10000)
    expect(map[0].drawn).toBe(true)
    expect(captureMessage).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(10000)
    expect(map.map((l) => l.url)).toEqual([PICTURES])
    expect(captureMessage).toHaveBeenCalledTimes(1)
    hidden.mockRestore()
  })

  it('keeps the drawn map when the first request fails once, as when a phone changes network', async () => {
    vi.useFakeTimers()
    let times = 0
    vi.stubGlobal(
      'fetch',
      server(on, () => {
        if (!times++) throw new TypeError('Failed to fetch')
        return tile()
      })
    )
    const { map } = show()
    await vi.advanceTimersByTimeAsync(0)
    const data = map[0].options.url.getZxy(9, 1, 1)
    await vi.advanceTimersByTimeAsync(1000)
    expect(await data).toEqual({ data: 'data' })
    expect(map[0].drawn).toBe(true)
    expect(captureMessage).not.toHaveBeenCalled()
  })

  it('draws the map when its first question gets no answer once, as when a phone has just woken', async () => {
    vi.useFakeTimers()
    let times = 0
    vi.stubGlobal(
      'fetch',
      server(() => {
        if (!times++) throw new TypeError('Failed to fetch')
        return on()
      })
    )
    const { map } = show()
    await vi.advanceTimersByTimeAsync(1000)
    expect(map[0].drawn).toBe(true)
    expect(captureMessage).not.toHaveBeenCalled()
  })

  // A tile whose data takes this long to arrive after the answer has started.
  const slowTile = (ms, arrives = async () => 'data') => ({
    ...tile(),
    arrayBuffer: () =>
      new Promise((resolve) => setTimeout(resolve, ms)).then(arrives),
  })

  it('gives a slow connection time to fetch the data before it expects a drawing', async () => {
    vi.useFakeTimers()
    vi.stubGlobal(
      'fetch',
      server(on, () => slowTile(15000))
    )
    const { map } = show()
    await vi.advanceTimersByTimeAsync(0)
    const data = map[0].options.url.getZxy(9, 1, 1)
    await vi.advanceTimersByTimeAsync(15000)
    expect(await data).toEqual({ data: 'data' })
    await vi.advanceTimersByTimeAsync(9000)
    expect(map[0].drawn).toBe(true)
    expect(captureMessage).not.toHaveBeenCalled()
  })

  it('tells Sentry, and shows the pictures, when the data is asked for and never comes', async () => {
    vi.useFakeTimers()
    vi.stubGlobal(
      'fetch',
      server(on, () => new Promise(() => {}))
    )
    const { map } = show()
    await vi.advanceTimersByTimeAsync(0)
    map[0].options.url.getZxy(9, 1, 1)
    map[0].fire('tileloadstart')
    await vi.advanceTimersByTimeAsync(19000)
    expect(map[0].drawn).toBe(true)
    await vi.advanceTimersByTimeAsync(1100)
    expect(map.map((l) => l.url)).toEqual([PICTURES])
    expect(told().map(([fault, { extra }]) => [fault, extra.detail])).toEqual([
      ['there was no map data', 'none in 20 seconds'],
    ])
  })

  it('asks for the first data again when the connection drops half way through it', async () => {
    vi.useFakeTimers()
    let times = 0
    vi.stubGlobal(
      'fetch',
      server(on, () =>
        slowTile(100, async () => {
          if (!times++) throw new TypeError('network error')
          return 'data'
        })
      )
    )
    const { map } = show()
    await vi.advanceTimersByTimeAsync(0)
    const data = map[0].options.url.getZxy(9, 1, 1)
    await vi.advanceTimersByTimeAsync(1200)
    expect(await data).toEqual({ data: 'data' })
    expect(map[0].drawn).toBe(true)
    expect(captureMessage).not.toHaveBeenCalled()
  })

  it('tells Sentry nothing while nobody is looking at the page, and tells it when somebody does', async () => {
    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true)
    vi.stubGlobal(
      'fetch',
      server(() => json('<html>', false))
    )
    const { map } = show()
    await flushPromises()
    expect(map.map((l) => l.url)).toEqual([PICTURES])
    expect(captureMessage).not.toHaveBeenCalled()
    hidden.mockRestore()
    show()
    await flushPromises()
    expect(captureMessage).toHaveBeenCalledTimes(1)
  })

  it('tells Sentry of an error while drawing, and shows the pictures if nothing was drawn before it', async () => {
    const map = await undrawn()
    paint = async () => {
      throw new Error('bad shape')
    }
    await map[0].renderTile()
    expect(map.map((l) => l.url)).toEqual([PICTURES])
    expect(told().map(([fault, { extra }]) => [fault, extra.detail])).toEqual([
      ['the drawing code failed', 'bad shape'],
    ])
  })

  it('keeps a map that is partly drawn when a later piece has an error, and tells Sentry', async () => {
    const map = await undrawn()
    const [layer] = map
    layer.fire('tileload')
    paint = async () => {
      throw new Error('bad shape')
    }
    await layer.renderTile()
    await layer.renderTile()
    expect(map).toEqual([layer])
    expect(told().map(([fault]) => fault)).toEqual(['the drawing code failed'])
  })

  it.each([
    ['hidden', () => vi.spyOn(document, 'hidden', 'get').mockReturnValue(true)],
    [
      'opened by a search engine',
      () =>
        vi
          .spyOn(navigator, 'userAgent', 'get')
          .mockReturnValue('Mozilla/5.0 (compatible; Examplebot/2.1)'),
    ],
  ])('tells Sentry nothing when the page is %s', async (_, arrange) => {
    const arranged = arrange()
    vi.useFakeTimers()
    vi.stubGlobal(
      'fetch',
      server(() => new Promise(() => {}))
    )
    const { map } = show()
    await vi.advanceTimersByTimeAsync(3100)
    expect(map.map((l) => l.url)).toEqual([PICTURES])
    expect(captureMessage).not.toHaveBeenCalled()
    arranged.mockRestore()
  })

  it('tells Sentry nothing when the map is drawn', async () => {
    vi.useFakeTimers()
    vi.stubGlobal('fetch', server(on))
    const { map } = show()
    await vi.advanceTimersByTimeAsync(0)
    const [layer] = map
    await layer.options.url.getZxy(9, 1, 1)
    layer.fire('tileload')
    await vi.advanceTimersByTimeAsync(60000)
    expect(map).toEqual([layer])
    expect(captureMessage).not.toHaveBeenCalled()
  })

  it('tells Sentry nothing when the drawn map is switched off', async () => {
    vi.stubGlobal(
      'fetch',
      server(() => json({}))
    )
    const { map } = show()
    await flushPromises()
    expect(map.map((l) => l.url)).toEqual([PICTURES])
    expect(captureMessage).not.toHaveBeenCalled()
  })

  it('tells Sentry nothing when the device is offline', async () => {
    vi.useFakeTimers()
    vi.stubGlobal('navigator', { onLine: false })
    vi.stubGlobal(
      'fetch',
      server(() => {
        throw new TypeError('Failed to fetch')
      })
    )
    const { map } = show()
    await vi.advanceTimersByTimeAsync(1000)
    expect(map.map((l) => l.url)).toEqual([PICTURES])
    expect(captureMessage).not.toHaveBeenCalled()
  })

  it('tells Sentry nothing about a map that has gone, or whose file was replaced while it was open', async () => {
    vi.useFakeTimers()
    let gives = () => tile()
    vi.stubGlobal(
      'fetch',
      server(on, () => gives())
    )
    const left = show()
    const open = show()
    await vi.advanceTimersByTimeAsync(0)
    await left.map[0].options.url.getZxy(9, 1, 1)
    left.stop()
    await open.map[0].options.url.getZxy(9, 1, 1)
    open.map[0].fire('tileload')
    gives = () => tile(404)
    await expect(open.map[0].options.url.getZxy(9, 1, 2)).rejects.toThrow('404')
    await vi.advanceTimersByTimeAsync(20000)
    expect(open.map.map((l) => l.url)).toEqual([PICTURES])
    expect(captureMessage).not.toHaveBeenCalled()
  })

  it('still draws the next map after one that was left before it was drawn', async () => {
    vi.useFakeTimers()
    vi.stubGlobal('fetch', server(on))
    const left = show()
    await vi.advanceTimersByTimeAsync(0)
    await left.map[0].options.url.getZxy(9, 1, 1)
    left.stop()
    await vi.advanceTimersByTimeAsync(20000)
    const next = show()
    await vi.advanceTimersByTimeAsync(0)
    expect(next.map[0].drawn).toBe(true)
    expect(captureMessage).not.toHaveBeenCalled()
  })

  it('tells Sentry nothing when the phone was asleep while it waited', async () => {
    vi.useFakeTimers()
    vi.stubGlobal(
      'fetch',
      server(() => new Promise(() => {}))
    )
    const { map } = show()
    // The clock moves on while nothing runs, as it does when a phone sleeps.
    vi.setSystemTime(Date.now() + 60000)
    await vi.advanceTimersByTimeAsync(3100)
    expect(map.map((l) => l.url)).toEqual([PICTURES])
    expect(captureMessage).not.toHaveBeenCalled()
  })

  it('takes the map away again, and adds nothing to one that has gone', async () => {
    vi.stubGlobal('fetch', server(on))
    const early = show()
    early.stop()
    const late = show()
    await flushPromises()
    expect(early.map).toEqual([])
    expect(late.map).toHaveLength(1)
    late.stop()
    expect(late.map).toEqual([])
  })
})

// A map with its own l-tile-layer would keep needing the tile server, and nobody would notice until it had gone.
describe('every map', () => {
  const ROOT = join(__dirname, '../../..')
  const files = (dir) =>
    readdirSync(dir).flatMap((name) => {
      const path = join(dir, name)
      if (['node_modules', '.nuxt', '.output', 'dist', 'tests'].includes(name))
        return []
      if (statSync(path).isDirectory()) return files(path)
      return /\.(vue|js)$/.test(name) ? [path] : []
    })

  it('takes its background from mapBackground', () => {
    const own = ['components', 'composables', 'modtools', 'pages']
      .flatMap((d) => files(join(ROOT, d)))
      .filter((f) =>
        /<l-tile-layer|\.tileLayer\(|osmtile\(/.test(readFileSync(f, 'utf8'))
      )
      .map((f) => relative(ROOT, f))
    expect([...new Set(own)].sort()).toEqual([
      'composables/useMap.js',
      'composables/useMapLayer.js',
    ])
  })
})
