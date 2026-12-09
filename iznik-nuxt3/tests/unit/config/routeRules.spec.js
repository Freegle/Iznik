import { readFileSync, existsSync } from 'fs'
import { fileURLToPath } from 'url'
import { dirname, resolve } from 'path'
import { describe, it, expect } from 'vitest'

/**
 * A page given an `isr` route rule on its exact path breaks the Netlify build,
 * and nothing before that build shows it.
 *
 * With `isr`, the HTML of the page carries a link to its data file,
 * `<path>/_payload.js`. The Netlify build renders every page that a rendered
 * page links to, follows that link too, and asks for the data file. A rule
 * written as '/compare/**' covers '/compare/_payload.js'. A rule written as
 * '/child-safety' does not, so the request is treated as a page that does not
 * exist, answers 404, and the build stops with "Exiting due to prerender
 * errors". The site then stays on its last good build.
 *
 * The dev server, the containers and CircleCI all run with that rendering step
 * switched off (NUXT_NITRO_PRERENDER_ROUTES=false), so they pass. This reads
 * nuxt.config.ts instead: an `isr` rule for a page must use the `/**` form.
 */
const __dirname = dirname(fileURLToPath(import.meta.url))
const root = resolve(__dirname, '../../..')
const config = readFileSync(resolve(root, 'nuxt.config.ts'), 'utf-8')

// Every route rule that sets isr, whichever quotes it is written with and
// wherever isr comes among its settings: '/some/path': { ..., isr: ... }
function isrRules() {
  const rules = []
  const re = /['"]([^'"]+)['"]:\s*\{[^}]*\bisr\s*:/g
  let m
  while ((m = re.exec(config))) {
    rules.push(m[1])
  }
  return rules
}

// True when the path is drawn by a file in pages/, as opposed to a server
// route such as /sitemap.xml, which has no data file to be asked for.
function isPage(path) {
  return (
    existsSync(resolve(root, 'pages' + path + '.vue')) ||
    existsSync(resolve(root, 'pages' + path, 'index.vue'))
  )
}

describe('nuxt.config.ts route rules', () => {
  it('finds the isr rules it is meant to check', () => {
    const rules = isrRules()
    expect(rules).toContain('/compare/**')
    expect(rules).toContain('/child-safety/**')
  })

  it('gives no page an isr rule on its exact path', () => {
    const exact = isrRules().filter(
      (path) => !path.endsWith('/**') && isPage(path)
    )
    expect(exact).toEqual([])
  })
})
