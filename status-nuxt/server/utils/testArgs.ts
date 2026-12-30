/** A piece of text from a request, or '' when it is missing. Throws when it is not usable. */
export function textParam(value: unknown, name: string): string {
  if (value === undefined || value === null || value === '') return ''
  if (typeof value !== 'string' || value.length > 500 || /[\x00-\x1f]/.test(value)) {
    throw new Error(`${name} must be one line of text, up to 500 characters`)
  }
  if (value.startsWith('-')) {
    throw new Error(`${name} may not start with a dash`)
  }
  return value
}

/**
 * Arguments for `sh` that run a fixed command with `args` after it, stderr joined to stdout. The
 * shell receives args as data, so nothing in them is run, whatever quotes they hold. Never build
 * the command from request text.
 */
export function argsScript(command: string, args: string[]): string[] {
  return ['-c', `${command} "$@" 2>&1`, 'sh', ...args]
}
