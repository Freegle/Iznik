import { redactSecrets } from '../../composables/redactSecrets'

// The address without its login key: Netlify keeps these lines.
export default defineEventHandler((event) => {
  console.log(
    event.node.req.method + ' request: ' + redactSecrets(event.node.req.url)
  )
})
