// The dashboard listens on localhost only, and its page calls the API from the same origin.
// Every request must be addressed to localhost, so a page on another host name that resolves to
// 127.0.0.1 cannot read the API. A write is also refused if the browser names a page it came
// from other than the dashboard itself. Requests with no Origin (curl) are allowed.

export const JSON_HEADERS: Record<string, string> = { 'Content-Type': 'application/json' }

type Headers = { host?: string; origin?: string }

export function mayWrite(method: string | undefined, headers: Headers, port: number): boolean {
  const local = [`localhost:${port}`, `127.0.0.1:${port}`]
  if (!headers.host || !local.includes(headers.host.toLowerCase())) return false
  if (method === 'GET' || method === 'HEAD') return true
  if (headers.origin === undefined) return true
  return local.some(h => headers.origin!.toLowerCase() === `http://${h}`)
}
