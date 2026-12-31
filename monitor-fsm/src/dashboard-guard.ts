// The dashboard listens on localhost only, and its page calls the API from the same origin.
// A write is accepted only when it is addressed to localhost and, if the browser names the page
// it came from, that page is the dashboard itself. Requests with no Origin (curl) are allowed.

export const JSON_HEADERS: Record<string, string> = { 'Content-Type': 'application/json' }

type Headers = { host?: string; origin?: string }

export function mayWrite(method: string | undefined, headers: Headers, port: number): boolean {
  if (method === 'GET' || method === 'HEAD') return true
  const local = [`localhost:${port}`, `127.0.0.1:${port}`]
  if (!headers.host || !local.includes(headers.host.toLowerCase())) return false
  if (headers.origin === undefined) return true
  return local.some(h => headers.origin!.toLowerCase() === `http://${h}`)
}
