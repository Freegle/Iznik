import { mount } from '@vue/test-utils'
import { InjectionKeys } from '@vue-leaflet/vue-leaflet'
import { expect, it, vi } from 'vitest'
import MapBackground from '~/components/MapBackground.vue'

const mapBackground = vi.hoisted(() => vi.fn())
vi.mock('~/composables/useMapLayer', () => ({ mapBackground }))

it('puts the map on the l-map it is in, and takes it away with it', () => {
  const addLayer = vi.fn()
  const removeLayer = vi.fn()
  const takeAway = vi.fn()
  mapBackground.mockReturnValue(takeAway)
  const wrapper = mount(MapBackground, {
    global: {
      provide: {
        [InjectionKeys.AddLayerInjection]: addLayer,
        [InjectionKeys.RemoveLayerInjection]: removeLayer,
      },
    },
  })
  const [{ add, remove }] = mapBackground.mock.calls[0]
  add('layer')
  expect(addLayer).toHaveBeenCalledWith({ leafletObject: 'layer' })
  remove('layer')
  expect(removeLayer).toHaveBeenCalledWith({ leafletObject: 'layer' })
  expect(takeAway).not.toHaveBeenCalled()
  wrapper.unmount()
  expect(takeAway).toHaveBeenCalledTimes(1)
})
