import { withoutLoginKey } from '~/composables/initialSearch'

// A page rendered on request carries the address it was rendered for, and the router starts from
// that address in the browser. The login key of an emailed link is left out of it. The first head
// script has already taken the key out of the address bar, and the router would put it back.
export default defineNuxtPlugin((nuxtApp) => {
  nuxtApp.payload.path = withoutLoginKey(nuxtApp.payload.path)
})
