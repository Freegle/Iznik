// How our own map looks when the browser draws it: close to the OpenStreetMap map that people are used to.
//
// The data is laid out as Protomaps lays it out (https://docs.protomaps.com/basemaps/layers): each feature has a kind and
// usually a kind_detail. Rules are drawn in the order they are listed. Labels are placed in the order they
// are listed too, and one that would touch a label already placed is left out, so the first matter most.

const LAND = '#f2efe9'
const WATER = '#aad3df'
const RAIL = '#7d7a78'

// What the country looks like from far off, before single fields and woods are drawn.
const COUNTRY = {
  forest: '#d3e2c5',
  grassland: '#ebeee0',
  scrub: '#e8ebd8',
  farmland: '#f1f0e4',
  barren: '#ebe8df',
  urban_area: '#dfdbd7',
}

// From far off these say little, and a reserve at sea would be a pale patch in the water.
const RESERVES = ['nature_reserve', 'national_park', 'protected_area']

// Broad areas first, then what lies inside them.
const AREAS = [
  {
    residential: '#e3e0dd',
    farmland: '#eef0d5',
    industrial: '#ebdbe8',
    commercial: '#f2dad9',
    retail: '#fbd9d4',
    railway: '#ebdbe8',
    military: '#f3e3dd',
    aerodrome: '#e9e7e2',
    nature_reserve: '#e6eed6',
    national_park: '#e6eed6',
    protected_area: '#e6eed6',
    meadow: '#dcecc0',
    farmyard: '#efdcc0',
  },
  {
    park: '#cdf0cf',
    garden: '#cdf0cf',
    recreation_ground: '#dffce2',
    playground: '#dffce2',
    grass: '#d5ecbd',
    village_green: '#d5ecbd',
    allotments: '#cde2c0',
    golf_course: '#def6c0',
    zoo: '#cdf0cf',
    cemetery: '#b5d0b9',
    school: '#fbfadf',
    college: '#fbfadf',
    university: '#fbfadf',
    hospital: '#fbfadf',
    pedestrian: '#e4e2ea',
    platform: '#cccccc',
    sand: '#f5e9c6',
    beach: '#fff1ba',
    pier: LAND,
  },
  {
    wood: '#add19e',
    forest: '#add19e',
    scrub: '#c8d7ab',
    wetland: '#cfe3d4',
    bare_rock: '#e6e1db',
    pitch: '#aae0cb',
    stadium: '#dffce2',
  },
]

// colour, edge, the colour seen from far off, and the width in pixels at zooms 8, 10, 12, 14 and 17. In the order they are drawn.
const ROADS = [
  {
    is: ['path'],
    colour: '#eda79d',
    dash: [4, 2],
    from: 14,
    widths: [0, 0, 0, 0.6, 1.4],
  },
  {
    is: ['other'],
    colour: '#ffffff',
    edge: '#cfcac4',
    from: 13,
    widths: [0, 0, 0, 1.6, 6],
  },
  {
    is: ['service'],
    colour: '#ffffff',
    edge: '#cfcac4',
    from: 14,
    widths: [0, 0, 0, 1.6, 6],
  },
  {
    // Shopping streets and squares with no cars.
    is: ['pedestrian'],
    colour: '#dddde8',
    edge: '#b3b0bd',
    from: 13,
    widths: [0, 0, 0, 2.4, 10],
  },
  {
    is: ['minor_road'],
    colour: '#ffffff',
    edge: '#c4bfb8',
    from: 12,
    widths: [0, 0, 0.8, 2.4, 11],
  },
  {
    is: ['tertiary'],
    colour: '#ffffff',
    edge: '#a9a49e',
    from: 11,
    widths: [0, 0.6, 1.6, 4.5, 13],
  },
  {
    is: ['secondary'],
    colour: '#f7fabf',
    edge: '#a5ad5a',
    far: '#d3d68b',
    from: 9,
    widths: [0.5, 1, 2.6, 5.5, 14],
  },
  {
    is: ['primary'],
    colour: '#fcd6a4',
    edge: '#c79a4e',
    far: '#eebd7a',
    from: 8,
    widths: [0.7, 1.5, 3.2, 6, 15],
  },
  {
    is: ['trunk'],
    colour: '#f9b29c',
    edge: '#d0714f',
    far: '#eb9a80',
    from: 6,
    widths: [0.9, 1.8, 3.6, 6.5, 16],
  },
  {
    is: ['motorway'],
    colour: '#e892a2',
    edge: '#cf4f74',
    far: '#e0738e',
    from: 5,
    widths: [1.1, 2.2, 4, 7, 17],
  },
]

// Shops and other places with a name, which are a dot and the name once the map is this close. Shops are purple,
// as is anything not listed.
const CLOSE_UP = 17
const FOOD_AND_CULTURE = [
  'arts_centre',
  'bar',
  'biergarten',
  'cafe',
  'cinema',
  'community_centre',
  'fast_food',
  'food_court',
  'ice_cream',
  'library',
  'pub',
  'restaurant',
  'theatre',
]
const HEALTH = [
  'chemist',
  'clinic',
  'dentist',
  'doctors',
  'hospital',
  'pharmacy',
  'veterinary',
]
// Shown in some other way, or no help in finding an address.
const NOT_IN_CLOSE_UP = [
  'administrative',
  'bus_stop',
  'crossing',
  'elevator',
  'entrance',
  'forest',
  'golf_course',
  'nature_reserve',
  'park',
  'parking_entrance',
  'station',
  'stop',
  'tree',
  'vacant',
  'wood',
]

const placeColour = ({ kind }) =>
  HEALTH.includes(kind)
    ? '#bf0000'
    : FOOD_AND_CULTURE.includes(kind)
      ? '#a05a10'
      : '#8a2f8a'

const ZOOMS = [8, 10, 12, 14, 17]
const FONT = 'system-ui, "Noto Sans", Roboto, Arial, sans-serif'

// The value at zoom z, on the straight line between those given for ZOOMS.
export function atZoom(z, values) {
  if (z <= ZOOMS[0]) return values[0]
  for (let i = 1; i < ZOOMS.length; i++) {
    if (z <= ZOOMS[i]) {
      const part = (z - ZOOMS[i - 1]) / (ZOOMS[i] - ZOOMS[i - 1])
      return values[i - 1] + part * (values[i] - values[i - 1])
    }
  }
  return values.at(-1)
}

// Which of ROADS a road is. Slip roads go with the road they serve.
export function roadClass({ kind, kind_detail: detail }) {
  if (kind === 'highway') return 'motorway'
  if (kind === 'major_road') return (detail ?? 'tertiary').replace('_link', '')
  if (kind === 'minor_road') return detail === 'service' ? 'service' : kind
  if (detail === 'pedestrian') return detail
  if (detail === 'living_street') return 'minor_road'
  return kind
}

// A line with fewer bends that is never more than `off` pixels from this one.
export function straighter(line, off) {
  if (line.length < 3) return line
  const a = line[0]
  const b = line.at(-1)
  const length = Math.hypot(b.x - a.x, b.y - a.y)
  let furthest = 0
  let at = 0
  for (let i = 1; i < line.length - 1; i++) {
    const { x, y } = line[i]
    const distance = length
      ? Math.abs((b.x - a.x) * (y - a.y) - (b.y - a.y) * (x - a.x)) / length
      : Math.hypot(x - a.x, y - a.y)
    if (distance > furthest) {
      furthest = distance
      at = i
    }
  }
  return furthest > off
    ? [
        ...straighter(line.slice(0, at + 1), off),
        ...straighter(line.slice(at), off).slice(1),
      ]
    : [a, b]
}

// A road's number on a plate, in the middle of its longest stretch.
class RoadNumber {
  place(layout, lines, feature) {
    const text = feature.props.ref
    const line = lines.reduce((a, b) => (b.length > a.length ? b : a))
    const { x, y } = line[line.length >> 1]
    const style = PLATES[roadClass(feature.props)]
    const font = `600 10px ${FONT}`
    layout.scratch.font = font
    const half = layout.scratch.measureText(text).width / 2 + 3

    return [
      {
        anchor: line[line.length >> 1],
        bboxes: [
          { minX: x - half - 2, minY: y - 9, maxX: x + half + 2, maxY: y + 9 },
        ],
        deduplicationKey: text,
        deduplicationDistance: 700,
        draw: (ctx) => {
          ctx.globalAlpha = 1
          ctx.fillStyle = style.plate
          ctx.strokeStyle = style.edge
          ctx.lineWidth = 0.8
          ctx.beginPath()
          ctx.rect(-half, -7, half * 2, 14)
          ctx.fill()
          ctx.stroke()
          ctx.font = font
          ctx.fillStyle = style.text
          ctx.fillText(text, 3 - half, 3.5)
        },
      },
    ]
  }
}

const PLATES = {
  motorway: { from: 9, plate: '#e9d3d9', edge: '#cf4f74', text: '#7d1c3a' },
  trunk: { from: 11, plate: '#f6dcd2', edge: '#d0714f', text: '#7c2a0c' },
  primary: { from: 12, plate: '#fbe7cb', edge: '#c79a4e', text: '#5c3d05' },
  secondary: { from: 13, plate: '#f4f6cf', edge: '#a5ad5a', text: '#4b5108' },
}

/** The rules for protomaps-leaflet, which is passed in so that it is only fetched when a map is shown. */
export function mapStyle(pm) {
  const roads = (classes) => (z, f) => classes.includes(roadClass(f.props))
  const railway = (z, f) =>
    f.props.kind === 'rail' &&
    !['subway', 'yard'].includes(f.props.kind_detail) &&
    !f.props.is_tunnel
  const area = (kinds) => ({
    dataLayer: 'landuse',
    symbolizer: new pm.PolygonSymbolizer({
      fill: (z, f) => kinds[f?.props.kind] ?? LAND,
    }),
    filter: (z, f) =>
      f.props.kind in kinds && (z >= 8 || !RESERVES.includes(f.props.kind)),
  })

  const paintRules = [
    {
      dataLayer: 'earth',
      symbolizer: new pm.PolygonSymbolizer({ fill: LAND }),
    },
    {
      dataLayer: 'landcover',
      symbolizer: new pm.PolygonSymbolizer({
        fill: (z, f) => COUNTRY[f?.props.kind] ?? LAND,
      }),
    },
    ...AREAS.map(area),
    {
      dataLayer: 'water',
      symbolizer: new pm.PolygonSymbolizer({ fill: WATER }),
      filter: (z, f) => f.geomType === pm.GeomType.Polygon,
    },
    {
      dataLayer: 'water',
      minzoom: 8,
      symbolizer: new pm.LineSymbolizer({
        color: WATER,
        width: (z, f) =>
          atZoom(
            z,
            ['river', 'canal'].includes(f?.props.kind)
              ? [0.6, 1.2, 2.4, 4, 9]
              : [0, 0.4, 0.8, 1.4, 3]
          ),
      }),
      filter: (z, f) => f.geomType === pm.GeomType.Line,
    },
    {
      dataLayer: 'buildings',
      minzoom: 13,
      symbolizer: new pm.PolygonSymbolizer({
        fill: '#d5cbc3',
        opacity: (z) => (z < 14 ? 0.5 : 0.85),
      }),
      // The points among them are house numbers.
      filter: (z, f) => f.geomType === pm.GeomType.Polygon,
    },
    // Edges, then the roads over them, so that junctions join up.
    ...ROADS.filter((r) => r.edge).map((r) => ({
      dataLayer: 'roads',
      minzoom: Math.max(r.from, 11),
      symbolizer: new pm.LineSymbolizer({
        color: r.edge,
        width: (z) => atZoom(z, r.widths) + (z < 13 ? 1 : 1.6),
        lineCap: 'butt',
        lineJoin: 'round',
      }),
      filter: roads(r.is),
    })),
    {
      dataLayer: 'roads',
      minzoom: 9,
      symbolizer: new pm.LineSymbolizer({
        color: RAIL,
        width: (z) => atZoom(z, [0.6, 0.8, 1.6, 2.4, 3]),
      }),
      filter: railway,
    },
    {
      dataLayer: 'roads',
      minzoom: 12,
      symbolizer: new pm.LineSymbolizer({
        color: '#ffffff',
        width: (z) => atZoom(z, [0, 0, 0.8, 1.2, 1.6]),
        dash: [6, 6],
      }),
      filter: railway,
    },
    ...ROADS.map((r) => ({
      dataLayer: 'roads',
      minzoom: r.from,
      symbolizer: new pm.LineSymbolizer({
        // Until the edges are drawn a pale road would not show, so it has the colour of its edge.
        color: (z) => (z < 11 && r.edge ? (r.far ?? r.edge) : r.colour),
        width: (z) => atZoom(z, r.widths),
        lineCap: r.dash ? 'butt' : 'round',
        lineJoin: 'round',
        dash: r.dash,
      }),
      filter: roads(r.is),
    })),
    {
      dataLayer: 'boundaries',
      symbolizer: new pm.LineSymbolizer({
        color: '#b9a0b9',
        width: 1,
        dash: [6, 3, 2, 3],
      }),
      filter: (z, f) =>
        f.props.kind === 'country' || (z > 8 && f.props.kind === 'county'),
    },
  ]

  return { paintRules, labelRules: labels(pm), backgroundColor: WATER }
}

function labels(pm) {
  const NAME = ['name:en', 'name']
  // The library writes a name only where the road does not bend by 4 degrees, which would leave out many streets.
  class RoadName extends pm.LineLabelSymbolizer {
    place(layout, lines, feature) {
      const straight = lines.map((line) => straighter(line, 3))
      return super.place(layout, straight, feature)
    }
  }
  const place = (size, options = {}) =>
    new pm.CenteredTextSymbolizer({
      labelProps: NAME,
      fill: '#333333',
      stroke: 'rgba(255, 255, 255, 0.8)',
      width: 2.5,
      lineHeight: 1.2,
      font: (z, f) =>
        `${options.weight ?? 400} ${typeof size === 'function' ? size(z, f) : size}px ${FONT}`,
      ...options,
    })
  const places = (kinds, minzoom, symbolizer, extra = {}) => ({
    dataLayer: 'places',
    minzoom,
    symbolizer,
    filter: (z, f) =>
      kinds.includes(f.props.kind_detail) &&
      (extra.shown ? extra.shown(z, f) : true),
    sort: (a, b) => (b.population_rank ?? 0) - (a.population_rank ?? 0),
    ...(extra.maxzoom ? { maxzoom: extra.maxzoom } : {}),
  })
  const along = (kinds, minzoom, size) => ({
    dataLayer: 'roads',
    minzoom,
    symbolizer: new RoadName({
      labelProps: NAME,
      fill: '#333333',
      stroke: 'rgba(255, 255, 255, 0.85)',
      width: 2.5,
      font: (z) => `400 ${z < 16 ? size : size + 1}px ${FONT}`,
      position: pm.LineLabelPlacement.Center,
      repeatDistance: 250,
    }),
    filter: (z, f) => kinds.includes(roadClass(f.props)),
  })

  return [
    places(
      ['city'],
      5,
      place(
        (z, f) =>
          (z < 8 ? 10 : 13) + ((f?.props.population_rank ?? 0) > 10 ? 2 : 0),
        { fill: '#222222' }
      ),
      {
        // Only the largest when the whole country is in view.
        shown: (z, f) =>
          (f.props.population_rank ?? 0) >=
          (z < 6 ? 12 : z < 7 ? 10 : z < 8 ? 9 : 0),
      }
    ),
    places(['town'], 9, place(12)),
    {
      dataLayer: 'pois',
      minzoom: 13,
      symbolizer: new pm.GroupSymbolizer([
        new pm.CircleSymbolizer({
          radius: 3,
          fill: '#5a6fb0',
          stroke: '#ffffff',
          width: 1,
        }),
        new pm.OffsetTextSymbolizer({
          labelProps: NAME,
          fill: '#46589a',
          stroke: 'rgba(255, 255, 255, 0.85)',
          width: 2.5,
          offsetX: 6,
          offsetY: 6,
          font: `600 10px ${FONT}`,
        }),
      ]),
      filter: (z, f) =>
        f.props.kind === 'station' &&
        !/proposed|entrance|exit|\(/i.test(f.props.name ?? ''),
    },
    places(['village', 'suburb'], 12, place(12)),
    {
      dataLayer: 'roads',
      minzoom: 9,
      symbolizer: new RoadNumber(),
      filter: (z, f) =>
        Boolean(f.props.ref) &&
        f.props.ref.length < 9 &&
        roadClass(f.props) in PLATES &&
        z >= PLATES[roadClass(f.props)].from,
    },
    places(['quarter', 'hamlet'], 13, place(11, { fill: '#555555' })),
    along(['trunk', 'primary', 'secondary', 'tertiary'], 14, 10),
    along(['minor_road', 'pedestrian'], 15, 10),
    places(['neighbourhood', 'locality'], 14, place(11, { fill: '#6b6b6b' })),
    {
      dataLayer: 'water',
      minzoom: 11,
      symbolizer: new pm.CenteredTextSymbolizer({
        labelProps: NAME,
        fill: '#4a7d92',
        stroke: 'rgba(255, 255, 255, 0.6)',
        width: 1.5,
        font: `italic 400 11px ${FONT}`,
      }),
      filter: (z, f) =>
        f.geomType === pm.GeomType.Point &&
        ['lake', 'water', 'reservoir', 'sea', 'bay', 'strait'].includes(
          f.props.kind
        ),
    },
    {
      dataLayer: 'water',
      minzoom: 13,
      symbolizer: new pm.LineLabelSymbolizer({
        labelProps: NAME,
        fill: '#4a7d92',
        stroke: 'rgba(255, 255, 255, 0.6)',
        width: 1.5,
        font: `italic 400 10px ${FONT}`,
        position: pm.LineLabelPlacement.Center,
        repeatDistance: 500,
      }),
      filter: (z, f) => ['river', 'canal'].includes(f.props.kind),
    },
    {
      dataLayer: 'pois',
      minzoom: 14,
      symbolizer: new pm.CenteredTextSymbolizer({
        labelProps: NAME,
        fill: '#3d7a45',
        stroke: 'rgba(255, 255, 255, 0.7)',
        width: 2,
        font: `400 10px ${FONT}`,
      }),
      filter: (z, f) =>
        ['park', 'wood', 'forest', 'golf_course', 'nature_reserve'].includes(
          f.props.kind
        ),
    },
    {
      dataLayer: 'pois',
      minzoom: CLOSE_UP,
      symbolizer: new pm.CircleSymbolizer({
        radius: 3.5,
        fill: '#0092da',
        stroke: '#ffffff',
        width: 1,
      }),
      filter: (z, f) => f.props.kind === 'bus_stop',
    },
    {
      dataLayer: 'pois',
      minzoom: CLOSE_UP,
      symbolizer: new pm.GroupSymbolizer([
        new pm.CircleSymbolizer({
          radius: 2.5,
          fill: (z, f) => placeColour(f?.props ?? {}),
          stroke: '#ffffff',
          width: 1,
        }),
        new pm.OffsetTextSymbolizer({
          labelProps: ['name'],
          fill: (z, f) => placeColour(f?.props ?? {}),
          stroke: 'rgba(255, 255, 255, 0.85)',
          width: 2.5,
          lineHeight: 1.2,
          offsetX: 5,
          offsetY: 5,
          font: `400 10px ${FONT}`,
        }),
      ]),
      // The smallest wait until the map is closer still.
      filter: (z, f) =>
        Boolean(f.props.name) &&
        z > (f.props.min_zoom ?? 0) &&
        !NOT_IN_CLOSE_UP.includes(f.props.kind),
      // Where two want the same space, the better known has it.
      sort: (a, b) => (a.min_zoom ?? 99) - (b.min_zoom ?? 99),
    },
    {
      dataLayer: 'buildings',
      minzoom: CLOSE_UP,
      symbolizer: new pm.CenteredTextSymbolizer({
        labelProps: ['addr_housenumber'],
        fill: '#6b6257',
        stroke: 'rgba(255, 255, 255, 0.8)',
        width: 1,
        font: `400 9px ${FONT}`,
      }),
      filter: (z, f) => Boolean(f.props.addr_housenumber),
    },
  ]
}
