import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative } from 'node:path'
import { describe, it, expect } from 'vitest'

// bootstrap-vue-next's BAlert shows only while its model value is true. A bare `show`
// attribute (the bootstrap-vue 2 way) does nothing, so the alert never appears and there is
// no warning. The Related Members card lost its "why these two" note and its refusal message
// this way (SR-45GNT), and the data export page its progress messages. Unit tests stub
// b-alert, so they cannot catch it; this scan can.
const ROOT = join(__dirname, '..', '..')
const SCAN = ['components', 'layouts', 'modtools', 'pages']
const SKIP = new Set(['node_modules', '.nuxt', '.output', 'dist', 'tests'])

function vueFiles(dir) {
  const out = []
  for (const name of readdirSync(dir)) {
    if (SKIP.has(name)) continue
    const path = join(dir, name)
    if (statSync(path).isDirectory()) out.push(...vueFiles(path))
    else if (name.endsWith('.vue')) out.push(path)
  }
  return out
}

describe('b-alert visibility', () => {
  it('no b-alert relies on a bare show attribute', () => {
    const offenders = []

    for (const dir of SCAN) {
      for (const file of vueFiles(join(ROOT, dir))) {
        const text = readFileSync(file, 'utf8')
        // Attribute values are skipped whole, so a '>' inside one (an arrow function) does
        // not end the tag early.
        for (const m of text.matchAll(
          /<b-alert\b((?:[^>"']|"[^"]*"|'[^']*')*)>/g
        )) {
          const attrs = m[1]
          if (
            /(^|\s)(:|v-bind:)?show(?=[\s=]|$)/.test(attrs) &&
            !/model-value|v-model/.test(attrs)
          ) {
            const line = text.slice(0, m.index).split('\n').length
            offenders.push(`${relative(ROOT, file)}:${line}`)
          }
        }
      }
    }

    expect(
      offenders,
      'use :model-value="true" (or v-model) instead of show'
    ).toEqual([])
  })
})
