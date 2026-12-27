import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { gunzipSync } from 'node:zlib'
import { beforeAll, describe, expect, it, vi } from 'vitest'
import * as pm from 'protomaps-leaflet'
import { atZoom, mapStyle, roadClass } from '~/composables/mapStyle'

// A real tile of our map: Chipping in Lancashire, zoom 13.
const TILE = { z: 13, x: 4037, y: 2634 }
const DATA = gunzipSync(
  readFileSync(join(__dirname, '../fixtures/map-tile-13-4037-2634.mvt.gz'))
)

// A canvas that writes down what it is asked to draw.
function canvas() {
  const drawn = []
  const state = { fillStyle: '', strokeStyle: '', lineWidth: 1, font: '' }
  const target = {
    drawn,
    measureText: (text) => ({
      width: text.length * 6,
      actualBoundingBoxAscent: 8,
      actualBoundingBoxDescent: 2,
    }),
    fill: () => drawn.push(['fill', state.fillStyle]),
    stroke: () => drawn.push(['stroke', state.strokeStyle, state.lineWidth]),
    fillText: (text) => drawn.push(['text', text, state.fillStyle]),
  }
  return new Proxy(target, {
    get: (t, k) => (k in t ? t[k] : k in state ? state[k] : () => {}),
    set: (t, k, v) => {
      state[k] = v
      return true
    },
  })
}

async function draw(zoom) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => ({
      status: 200,
      arrayBuffer: async () =>
        DATA.buffer.slice(DATA.byteOffset, DATA.byteOffset + DATA.byteLength),
    }))
  )
  const { paintRules, labelRules } = mapStyle(pm)
  const [view] = pm
    .sourcesToViews({
      url: 'https://map.test/{z}/{x}/{y}.mvt',
      maxDataZoom: 14,
    })
    .values()
  const by = 2 ** (zoom - TILE.z)
  const at = { z: zoom, x: TILE.x * by, y: TILE.y * by }
  const tiles = new Map([['', [await view.getDisplayTile(at)]]])
  const labels = new pm.Labelers(canvas(), labelRules, 16, () => {})
  labels.add(zoom, tiles)
  const ctx = canvas()
  pm.paint(
    ctx,
    zoom,
    tiles,
    labels.getIndex(zoom),
    paintRules,
    {
      minX: 256 * at.x,
      minY: 256 * at.y,
      maxX: 256 * (at.x + 2),
      maxY: 256 * (at.y + 2),
    },
    { x: 256 * at.x, y: 256 * at.y },
    false
  )
  vi.unstubAllGlobals()
  return ctx.drawn
}

describe('mapStyle', () => {
  let drawn
  beforeAll(async () => {
    drawn = await draw(14)
  })
  const has = (kind, what) => drawn.some((d) => d[0] === kind && d[1] === what)

  it('draws the land, woods, water and buildings of a real tile', () => {
    for (const colour of ['#f2efe9', '#add19e', '#aad3df', '#d5cbc3']) {
      expect(has('fill', colour) || has('stroke', colour), colour).toBe(true)
    }
  })

  it('draws each road over all the edges, so that junctions join up', () => {
    const strokes = drawn.filter((d) => d[0] === 'stroke').map((d) => d[1])
    const lastEdge = Math.max(
      strokes.lastIndexOf('#c4bfb8'),
      strokes.lastIndexOf('#a9a49e')
    )
    expect(lastEdge).toBeGreaterThan(-1)
    expect(strokes.lastIndexOf('#ffffff')).toBeGreaterThan(lastEdge)
  })

  it('names the village and a road', () => {
    const words = drawn.filter((d) => d[0] === 'text').map((d) => d[1])
    expect(words).toContain('Chipping')
    expect(words.some((w) => /Road|Lane/.test(w))).toBe(true)
  })

  it('never draws a line of no width in colour, which canvas would take as the last width used', () => {
    for (const [, colour, width] of drawn.filter((d) => d[0] === 'stroke')) {
      expect(width, colour).toBeGreaterThan(0)
    }
  })

  it('leaves out stations that are not there yet, and entrances', () => {
    const { labelRules } = mapStyle(pm)
    const station = labelRules.find(
      (r) =>
        r.dataLayer === 'pois' &&
        r.filter(13, { props: { kind: 'station', name: 'Leeds' } })
    )
    for (const name of [
      'HS2 - Leeds New Lane (Proposed)',
      'Leeds Station Sovereign Entrance',
    ]) {
      expect(
        station.filter(13, { props: { kind: 'station', name } }),
        name
      ).toBe(false)
    }
    expect(
      station.filter(13, { props: { kind: 'bus_stop', name: 'Leeds' } })
    ).toBe(false)
  })

  it('names shopping streets as it names other streets, but not footpaths', () => {
    const { labelRules } = mapStyle(pm)
    const named = (props) =>
      labelRules.some(
        (r) =>
          r.dataLayer === 'roads' &&
          r.symbolizer instanceof pm.LineLabelSymbolizer &&
          r.filter(16, { props })
      )
    expect(named({ kind: 'path', kind_detail: 'pedestrian' })).toBe(true)
    expect(named({ kind: 'minor_road', kind_detail: 'residential' })).toBe(true)
    expect(named({ kind: 'path', kind_detail: 'footway' })).toBe(false)
  })

  it('puts a road number on a plate, once in a while along the road', () => {
    const { labelRules } = mapStyle(pm)
    const road = (kind, detail, ref) => ({
      props: { kind, kind_detail: detail, ref },
    })
    const rule = labelRules.find(
      (r) =>
        r.filter(14, road('highway', 'motorway', 'M6')) &&
        r.dataLayer === 'roads'
    )
    expect(rule.filter(9, road('highway', 'motorway', 'M6'))).toBe(true)
    expect(rule.filter(11, road('major_road', 'primary', 'A59'))).toBe(false)
    expect(rule.filter(12, road('major_road', 'primary', 'A59'))).toBe(true)
    expect(rule.filter(14, road('minor_road', 'residential', 'C703'))).toBe(
      false
    )
    const ctx = canvas()
    const line = [
      { x: 0, y: 0 },
      { x: 50, y: 10 },
      { x: 90, y: 20 },
    ]
    const [plate] = rule.symbolizer.place(
      { zoom: 12, scratch: ctx },
      [[{ x: 1, y: 1 }], line],
      road('major_road', 'trunk_link', 'A59')
    )
    expect(plate.anchor).toEqual(line[1])
    expect(plate.deduplicationKey).toBe('A59')
    plate.draw(ctx)
    expect(ctx.drawn.map((d) => d[0])).toEqual(['fill', 'stroke', 'text'])
    expect(ctx.drawn[2][1]).toBe('A59')
  })
})

describe('roadClass', () => {
  it.each([
    [{ kind: 'highway', kind_detail: 'motorway_link' }, 'motorway'],
    [{ kind: 'major_road', kind_detail: 'trunk_link' }, 'trunk'],
    [{ kind: 'major_road', kind_detail: 'secondary' }, 'secondary'],
    [{ kind: 'major_road' }, 'tertiary'],
    [{ kind: 'minor_road', kind_detail: 'service' }, 'service'],
    [{ kind: 'minor_road', kind_detail: 'residential' }, 'minor_road'],
    [{ kind: 'path', kind_detail: 'footway' }, 'path'],
    [{ kind: 'path', kind_detail: 'pedestrian' }, 'pedestrian'],
    [{ kind: 'other', kind_detail: 'living_street' }, 'minor_road'],
  ])('%o is %s', (props, expected) => {
    expect(roadClass(props)).toBe(expected)
  })
})

describe('atZoom', () => {
  it('follows the line between the widths given, and stays level beyond them', () => {
    const widths = [1, 2, 4, 8, 11]
    expect([5, 8, 9, 12, 13, 17, 19].map((z) => atZoom(z, widths))).toEqual([
      1, 1, 1.5, 4, 6, 11, 11,
    ])
  })
})
