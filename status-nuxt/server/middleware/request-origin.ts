import { refusal } from '../utils/requestOrigin'

export default defineEventHandler((event) => {
  if (!event.path.startsWith('/api/')) return

  const reason = refusal(event.node.req.headers)
  if (reason) {
    throw createError({ statusCode: 403, message: `Refused: ${reason}` })
  }
})
