import { defineNuxtPlugin, reloadNuxtApp } from '#app'
import { useMiscStore } from '~/stores/misc'
import { isDoneWithout } from '~/composables/optionalCode'

// On Netlify, we link to the permanently available version of the site, and so we shouldn't have issues with
// chunk files no longer existing.  So this plugin is for other environments.
//
// Nuxt reloads on route errors now.  But if you use async components, which we do, you could still have bad
// behaviour where you get stuck after a JS error.  So we reload on any chunk error.
//
// This is for the case where your old chunks have gone, e.g. you've deployed a new release.
//
// A piece that the page can do without is left to whoever asked for it (composables/optionalCode.js).
export default defineNuxtPlugin({
  setup(nuxtApp) {
    nuxtApp.hook('app:chunkError', async (error) => {
      // Whoever asked for it hears of this just after we do.
      await new Promise((resolve) => setTimeout(resolve))

      if (isDoneWithout(error?.error)) {
        console.log('Chunk error in code that we can do without')
      } else if (!useMiscStore().unloading) {
        console.log(
          'Caught chunk error in ' +
            window?.location?.pathname +
            ', will reload: ' +
            JSON.stringify(error)
        )

        // Flag as reloading to suppress errors.
        useMiscStore().unloading = true

        reloadNuxtApp({
          path: window?.location?.pathname ? window.location.pathname : '/',
          persistState: true,
        })
      } else {
        console.log('Ignore chunk error during reload')
      }
    })
  },
})
