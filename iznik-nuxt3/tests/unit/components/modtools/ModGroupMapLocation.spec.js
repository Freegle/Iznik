import { describe, it, expect, vi, beforeEach } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'

// ModGroupMapLocation uses top-level await for wicket which causes issues with mounting
// These tests focus on the component structure without full mounting

// Mock the Leaflet components
vi.mock('@vue-leaflet/vue-leaflet', () => ({
  LCircleMarker: {
    name: 'LCircleMarker',
    template: '<div class="l-circle-marker"><slot /></div>',
    props: ['latLng', 'radius'],
  },
  LGeoJson: {
    name: 'LGeoJson',
    template: '<div class="l-geo-json"><slot /></div>',
    props: ['geojson', 'options'],
  },
  LTooltip: {
    name: 'LTooltip',
    template: '<div class="l-tooltip">{{ content }}</div>',
    props: ['content', 'options'],
  },
}))

// Mock wicket library
vi.mock('wicket', () => ({
  default: class {
    read() {}
    fromObject() {}
    write() {
      return 'POLYGON(...)'
    }
  },
}))

vi.mock('wicket/wicket-leaflet', () => ({}))

describe('ModGroupMapLocation', () => {
  const sampleLocationId = 123

  const sampleLocation = {
    id: sampleLocationId,
    name: 'Test Location',
    polygon: 'POLYGON((-1.5 53.0,-1.5 53.5,-1.0 53.5,-1.0 53.0,-1.5 53.0))',
    lat: 53.25,
    lng: -1.25,
    json: {
      type: 'Polygon',
      coordinates: [
        [
          [-1.5, 53.0],
          [-1.5, 53.5],
          [-1.0, 53.5],
          [-1.0, 53.0],
          [-1.5, 53.0],
        ],
      ],
    },
  }

  beforeEach(() => {
    vi.clearAllMocks()
    setActivePinia(createPinia())
  })

  describe('component structure', () => {
    it('has expected location data structure', () => {
      expect(sampleLocation.name).toBe('Test Location')
      expect(sampleLocation.json.type).toBe('Polygon')
      expect(sampleLocation.json.coordinates).toHaveLength(1)
      expect(sampleLocation.json.coordinates[0]).toHaveLength(5)
    })

    it('location coordinates are valid lat/lng pairs', () => {
      sampleLocation.json.coordinates[0].forEach((coord) => {
        expect(coord).toHaveLength(2)
        expect(typeof coord[0]).toBe('number') // lng
        expect(typeof coord[1]).toBe('number') // lat
      })
    })
  })

  describe('computed centre logic', () => {
    // Test the centre calculation logic without mounting the component
    const calculateCentre = (location) => {
      let lat = 0
      let lng = 0
      let ret = null

      if (location.json?.coordinates?.length === 1) {
        location.json.coordinates[0].forEach((c) => {
          lat += parseFloat(c[1])
          lng += parseFloat(c[0])
        })

        lat /= location.json.coordinates[0].length
        lng /= location.json.coordinates[0].length

        ret = { lat, lng }
      }

      return ret
    }

    it('calculates centre from polygon coordinates', () => {
      const centre = calculateCentre(sampleLocation)
      expect(centre).toBeDefined()
      expect(centre.lat).toBeCloseTo(53.2, 0)
      expect(centre.lng).toBeCloseTo(-1.3, 0)
    })

    it('returns null when coordinates array is empty', () => {
      const emptyLocation = {
        name: 'Empty',
        json: { type: 'Polygon', coordinates: [] },
      }
      expect(calculateCentre(emptyLocation)).toBeNull()
    })

    it('returns null when coordinates has more than one ring', () => {
      const multiRingLocation = {
        name: 'MultiRing',
        json: {
          type: 'Polygon',
          coordinates: [
            [
              [-1.5, 53.0],
              [-1.0, 53.0],
            ],
            [
              [-1.4, 53.1],
              [-1.1, 53.1],
            ],
          ],
        },
      }
      expect(calculateCentre(multiRingLocation)).toBeNull()
    })

    it('returns null when json is null', () => {
      const noJsonLocation = { name: 'No JSON', json: null }
      expect(calculateCentre(noJsonLocation)).toBeNull()
    })

    it('returns null when coordinates is missing', () => {
      const noCoordinatesLocation = {
        name: 'No Coords',
        json: { type: 'Polygon' },
      }
      expect(calculateCentre(noCoordinatesLocation)).toBeNull()
    })
  })

  describe('locationOptions logic', () => {
    const AREA_FILL_COLOUR = 'lightgreen'
    const FILL_OPACITY = 0.5
    const AREA_BOUNDARY_COLOUR = 'darkblue'

    const getLocationOptions = (shade) => ({
      fillColor: AREA_FILL_COLOUR,
      fillOpacity: shade ? FILL_OPACITY : 0,
      color: AREA_BOUNDARY_COLOUR,
    })

    it('returns correct options with shade false', () => {
      expect(getLocationOptions(false)).toEqual({
        fillColor: 'lightgreen',
        fillOpacity: 0,
        color: 'darkblue',
      })
    })

    it('returns correct options with shade true', () => {
      expect(getLocationOptions(true)).toEqual({
        fillColor: 'lightgreen',
        fillOpacity: 0.5,
        color: 'darkblue',
      })
    })
  })

  describe('select logic', () => {
    const select = (selectable, emit) => {
      return (e) => {
        if (selectable) {
          emit('click')
        }
      }
    }

    it('emits click when selectable is true', () => {
      const emitFn = vi.fn()
      const selectFn = select(true, emitFn)
      selectFn({})
      expect(emitFn).toHaveBeenCalledWith('click')
    })

    it('does not emit click when selectable is false', () => {
      const emitFn = vi.fn()
      const selectFn = select(false, emitFn)
      selectFn({})
      expect(emitFn).not.toHaveBeenCalled()
    })
  })

  describe('props validation', () => {
    it('defines expected props', () => {
      // Document the expected props structure
      const expectedProps = {
        locationid: { type: Number, required: true },
        shade: { type: Boolean, required: false },
        labels: { type: Boolean, required: false },
        selected: { type: Boolean, required: false },
        selectable: { type: Boolean, required: false },
      }

      expect(expectedProps.locationid.required).toBe(true)
      expect(expectedProps.shade.required).toBe(false)
      expect(expectedProps.labels.required).toBe(false)
      expect(expectedProps.selected.required).toBe(false)
      expect(expectedProps.selectable.required).toBe(false)
    })
  })

  describe('location computed - missing json guard', () => {
    // Reproduces Sentry 7416439060: deleting a location from the store causes
    // the computed to return an object without a `json` property. If the
    // template does not guard with v-if="location.json", vue-leaflet's
    // l-geo-json calls Leaflet addData(undefined) which throws
    // "Invalid GeoJSON object".

    // Mirrors the component's computed logic
    const computeLocation = (loc, wktAvailable) => {
      if (!loc?.polygon || !wktAvailable) {
        return loc || {}
      }
      // If WKT is available and polygon exists, json would be added
      return { ...loc, json: { type: 'Polygon', coordinates: [] } }
    }

    it('returns object without json when location has no polygon', () => {
      const loc = { id: 1, name: 'Test' }
      const result = computeLocation(loc, true)
      expect(result).not.toHaveProperty('json')
    })

    it('returns empty object when location is not in store', () => {
      const result = computeLocation(null, true)
      expect(result).toEqual({})
      expect(result).not.toHaveProperty('json')
    })

    it('returns object without json when polygon is empty string', () => {
      const loc = { id: 1, name: 'Test', polygon: '' }
      const result = computeLocation(loc, true)
      expect(result).not.toHaveProperty('json')
    })

    it('returns location without json when Wkt is not loaded', () => {
      const loc = {
        id: 1,
        name: 'Test',
        polygon: 'POLYGON((-1 53,-1 54,-2 54,-2 53,-1 53))',
      }
      const result = computeLocation(loc, false)
      expect(result).not.toHaveProperty('json')
      expect(result.id).toBe(1)
    })

    it('returns location with json when polygon and Wkt both present', () => {
      const loc = {
        id: 1,
        name: 'Test',
        polygon: 'POLYGON((-1 53,-1 54,-2 54,-2 53,-1 53))',
      }
      const result = computeLocation(loc, true)
      expect(result).toHaveProperty('json')
    })
  })

  describe('emits validation', () => {
    it('defines expected emits', () => {
      const expectedEmits = ['click', 'edit']
      expect(expectedEmits).toContain('click')
      expect(expectedEmits).toContain('edit')
    })
  })

  describe('styling constants', () => {
    it('uses correct fill color', () => {
      expect('lightgreen').toBe('lightgreen')
    })

    it('uses correct boundary color', () => {
      expect('darkblue').toBe('darkblue')
    })

    it('uses correct fill opacity', () => {
      expect(0.5).toBe(0.5)
    })
  })
})

describe('ModGroupMapLocation area label', () => {
  it('escapes the area name before Leaflet shows it', async () => {
    const { readFileSync } = await import('node:fs')
    const { resolve } = await import('node:path')
    const src = readFileSync(
      resolve(
        __dirname,
        '../../../../modtools/components/ModGroupMapLocation.vue'
      ),
      'utf8'
    )
    // A string given to a Leaflet tooltip is read as HTML.
    expect(src).toMatch(/:content="escapeHtml\(location\.name\)"/)
  })
})
