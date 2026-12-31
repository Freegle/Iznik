import { describe, it, expect } from 'vitest'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { escapeHtml } from '~/modtools/composables/rippling/escape.js'

// Community names are typed by moderators. Leaflet tooltips and innerHTML treat a string
// as markup, so the explorer escapes every name before it goes into either.

describe('escapeHtml', () => {
  it('turns markup characters into entities', () => {
    expect(escapeHtml('<b>Town & "Country"</b>')).toBe(
      '&lt;b&gt;Town &amp; &quot;Country&quot;&lt;/b&gt;'
    )
  })

  it('leaves an ordinary name alone', () => {
    expect(escapeHtml('Freegle St Albans')).toBe('Freegle St Albans')
  })

  it('copes with a missing value', () => {
    expect(escapeHtml(undefined)).toBe('')
    expect(escapeHtml(null)).toBe('')
  })
})

describe('setupRipplingExplorer', () => {
  const src = readFileSync(
    resolve(
      __dirname,
      '../../../modtools/composables/rippling/setupRipplingExplorer.js'
    ),
    'utf8'
  )

  it('escapes every community name it puts into a tooltip, status or list', () => {
    // Collapse whitespace so a call that prettier splits over lines still reads as one.
    const flat = src.replace(/\s+/g, ' ')
    const uses = [...flat.matchAll(/\b(g\.name|f\.properties\.nameshort)\b/g)]
    // Names used as values, keys, tests or sort data are not markup.
    const markup = uses.filter((m) => {
      const before = flat.slice(Math.max(0, m.index - 20), m.index)
      const after = flat.slice(m.index, m.index + 20)
      return (
        !/(!|\.value = |name: )$/.test(before) &&
        !/^g\.name\.toLowerCase/.test(after)
      )
    })
    expect(markup.length).toBeGreaterThanOrEqual(5)
    for (const m of markup) {
      const before = flat.slice(Math.max(0, m.index - 40), m.index)
      expect(before).toMatch(/escapeHtml\( ?$/)
    }
  })
})
