import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { gunzipSync } from 'node:zlib'
import { beforeAll, describe, expect, it, vi } from 'vitest'
import * as pm from 'protomaps-leaflet'
import { atZoom, mapStyle, roadClass, straighter } from '~/composables/mapStyle'

// Real tiles of our map: Chipping in Lancashire, northern Britain with Ireland, and Silverdale close up.
const tile = (z, x, y) => ({
  z,
  x,
  y,
  data: gunzipSync(
    readFileSync(
      join(__dirname, `../../e2e/assets/map-tile-${z}-${x}-${y}.mvt.gz`)
    )
  ),
})
const VILLAGE = tile(13, 4037, 2634)
const NORTH = tile(6, 31, 20)
const STREETS = tile(15, 16126, 10495)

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
    fillText: (text) => drawn.push(['text', text, state.fillStyle, state.font]),
  }
  return new Proxy(target, {
    get: (t, k) => (k in t ? t[k] : k in state ? state[k] : () => {}),
    set: (t, k, v) => {
      state[k] = v
      return true
    },
  })
}

// `part` is how many screen tiles across and down from the corner of the data to look.
async function draw(zoom, { z, x, y, data } = VILLAGE, part = [0, 0]) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => ({
      status: 200,
      arrayBuffer: async () =>
        data.buffer.slice(data.byteOffset, data.byteOffset + data.byteLength),
    }))
  )
  const { paintRules, labelRules } = mapStyle(pm)
  const [view] = pm
    .sourcesToViews({
      url: 'https://map.test/{z}/{x}/{y}.mvt',
      maxDataZoom: Math.max(z, 14),
    })
    .values()
  const by = 2 ** (zoom - z)
  const at = { z: zoom, x: x * by + part[0], y: y * by + part[1] }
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

  it('shows the countryside, main roads and cities when zoomed out', async () => {
    const far = await draw(7, NORTH)
    const of = (kind) => far.filter((d) => d[0] === kind).map((d) => d[1])
    expect(of('fill')).toContain('#add19e')
    // A motorway has a stronger colour from far off, where it has no edge to show it up.
    expect(of('stroke')).toContain('#e0738e')
    expect(of('stroke')).not.toContain('#e892a2')
    expect(of('text')).toEqual(expect.arrayContaining(['Leeds', 'Manchester']))
  })

  it('leaves reserves out from far off, where those at sea would be patches in the water', () => {
    const colours = (z, kind) =>
      mapStyle(pm)
        .paintRules.filter((rule) => rule.dataLayer === 'landuse')
        .filter((rule) => rule.filter(z, { props: { kind } })).length
    for (const kind of ['nature_reserve', 'national_park', 'protected_area']) {
      expect([kind, colours(7, kind), colours(8, kind)]).toEqual([kind, 0, 1])
    }
    expect(colours(7, 'residential')).toBe(1)
  })

  it('writes street names a little larger close up', async () => {
    const font = async (zoom) => {
      for (const across of [0, 1, 2, 3]) {
        for (const down of [0, 1, 2, 3]) {
          const drawn = await draw(zoom, VILLAGE, [across, down])
          const street = drawn.find(
            ([kind, text]) => kind === 'text' && /Road|Lane/.test(text)
          )
          if (street) return street[3]
        }
      }
    }
    expect(await font(15)).toContain('10px')
    expect(await font(16)).toContain('11px')
  })

  describe('close up', () => {
    // All of the tile, as a list of [what, text or colour, colour of the text].
    const everything = async (zoom) => {
      const across = [...Array(2 ** (zoom - 15)).keys()]
      const parts = across.flatMap((x) => across.map((y) => [x, y]))
      const drawn = await Promise.all(parts.map((p) => draw(zoom, STREETS, p)))
      return drawn.flat()
    }
    let at16, at17
    beforeAll(async () => {
      at16 = await everything(16)
      at17 = await everything(17)
    })
    const colourOf = (drawn, word) =>
      drawn.find((d) => d[0] === 'text' && d[1].includes(word))?.[2]
    const busStops = (drawn) =>
      drawn.filter((d) => d[0] === 'fill' && d[1] === '#0092da').length
    const numbers = (drawn) =>
      drawn.filter((d) => d[0] === 'text' && /^\d+[a-z]?$/i.test(d[1])).length

    it('shows shops, food and health in their own colours', () => {
      expect(colourOf(at17, 'Beach Garage')).toBe('#8a2f8a')
      expect(colourOf(at17, 'Cinnamon Spice')).toBe('#a05a10')
      expect(colourOf(at17, 'Pharmacy')).toBe('#bf0000')
    })

    it('shows bus stops and house numbers', () => {
      expect(busStops(at17)).toBeGreaterThan(0)
      expect(numbers(at17)).toBeGreaterThan(0)
    })

    it('has none of them from further away', () => {
      expect(colourOf(at16, 'Beach Garage')).toBeUndefined()
      expect(busStops(at16)).toBe(0)
      expect(numbers(at16)).toBe(0)
    })

    it('leaves the smallest shops until closer still', () => {
      const shown = (z, props) =>
        mapStyle(pm).labelRules.some(
          (r) =>
            r.dataLayer === 'pois' && z >= r.minzoom && r.filter(z, { props })
        )
      const butcher = { kind: 'butcher', name: 'FW Burrow', min_zoom: 17 }
      expect([17, 18].map((z) => shown(z, butcher))).toEqual([false, true])
      expect(shown(17, { ...butcher, min_zoom: 16 })).toBe(true)
      expect(shown(18, { ...butcher, name: undefined })).toBe(false)
      expect(shown(18, { ...butcher, kind: 'vacant' })).toBe(false)
    })

    it('does not take a house number for a building', () => {
      const { filter } = mapStyle(pm).paintRules.find(
        (r) => r.dataLayer === 'buildings'
      )
      expect(filter(17, { geomType: pm.GeomType.Polygon })).toBe(true)
      expect(filter(17, { geomType: pm.GeomType.Point })).toBe(false)
    })
  })

  it('names a street that bends a little, which the library would not', () => {
    // 6 degrees, and never more than 3 pixels from the straight line between the ends.
    const bend = [
      { x: 0, y: 0 },
      { x: 50, y: 0 },
      { x: 100, y: 5 },
    ]
    const layout = { zoom: 17, scratch: canvas(), overzoom: 0 }
    const street = {
      props: { kind: 'minor_road', kind_detail: 'residential', name: 'Low St' },
      bbox: { minX: 0, minY: 0, maxX: 100, maxY: 5 },
    }
    const { symbolizer } = mapStyle(pm).labelRules.find(
      (r) =>
        r.symbolizer instanceof pm.LineLabelSymbolizer && r.filter(17, street)
    )
    const theirs = pm.LineLabelSymbolizer.prototype.place
    expect(theirs.call(symbolizer, layout, [bend], street)).toBeUndefined()
    expect(symbolizer.place(layout, [bend], street)).toHaveLength(1)
  })

  it('brings in smaller cities, and then towns, as the map comes closer', () => {
    const places = mapStyle(pm).labelRules.filter(
      (r) => r.dataLayer === 'places'
    )
    const shown = (z, kind, rank) =>
      places.some(
        (r) =>
          z >= (r.minzoom ?? 0) &&
          r.filter(z, { props: { kind_detail: kind, population_rank: rank } })
      )
    expect([11, 12].map((rank) => shown(5, 'city', rank))).toEqual([
      false,
      true,
    ])
    expect([9, 10].map((rank) => shown(6, 'city', rank))).toEqual([false, true])
    expect([8, 9].map((rank) => shown(7, 'city', rank))).toEqual([false, true])
    expect(shown(8, 'city', undefined)).toBe(true)
    expect(shown(7, 'city', undefined)).toBe(false)
    expect([8, 9].map((z) => shown(z, 'town', 5))).toEqual([false, true])
    // Where two names want the same space, the larger place has it.
    const bySize = [{ population_rank: 7 }, {}, { population_rank: 12 }]
    expect(bySize.sort(places[0].sort).map((p) => p.population_rank)).toEqual([
      12,
      7,
      undefined,
    ])
  })

  it('shows countries at every zoom, and counties from closer in', () => {
    const { filter } = mapStyle(pm).paintRules.find(
      (r) => r.dataLayer === 'boundaries'
    )
    const shown = (z, kind) => filter(z, { props: { kind } })
    expect(shown(5, 'country')).toBe(true)
    expect(shown(8, 'county')).toBe(false)
    expect(shown(9, 'county')).toBe(true)
    expect(shown(12, 'region')).toBe(false)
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

describe('straighter', () => {
  const line = (...points) => points.map(([x, y]) => ({ x, y }))

  it('leaves out bends that are within the distance given', () => {
    const wavy = line([0, 0], [10, 2], [20, -2], [30, 1], [40, 0])
    expect(straighter(wavy, 3)).toEqual(line([0, 0], [40, 0]))
    expect(straighter(wavy, 1).length).toBeGreaterThan(2)
  })

  it('keeps a corner, and the ends', () => {
    const corner = line([0, 0], [20, 1], [40, 0], [41, 20], [40, 40])
    expect(straighter(corner, 3)).toEqual(line([0, 0], [40, 0], [40, 40]))
  })

  it('copes with a loop, which ends where it starts', () => {
    const loop = line([0, 0], [20, 0], [20, 20], [0, 20], [0, 0])
    expect(straighter(loop, 3)).toEqual(loop)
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
