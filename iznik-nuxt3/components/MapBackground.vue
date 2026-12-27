<script>
// The map itself, to go inside an l-map with whatever is shown on it. See composables/useMapLayer.js.
import { inject, onBeforeUnmount, onMounted } from 'vue'
import { InjectionKeys } from '@vue-leaflet/vue-leaflet'
import { mapBackground } from '~/composables/useMapLayer'

export default {
  setup() {
    const addLayer = inject(InjectionKeys.AddLayerInjection)
    const removeLayer = inject(InjectionKeys.RemoveLayerInjection)
    let takeAway = null

    onMounted(() => {
      takeAway = mapBackground({
        add: (layer) => addLayer({ leafletObject: layer }),
        remove: (layer) => removeLayer({ leafletObject: layer }),
      })
    })
    onBeforeUnmount(() => takeAway?.())

    // Nothing of its own on the page: Leaflet does the drawing.
    return () => null
  },
}
</script>
