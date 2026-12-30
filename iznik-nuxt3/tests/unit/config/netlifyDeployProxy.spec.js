import { existsSync, mkdtempSync, readFileSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { describe, it, expect } from 'vitest'
import {
  addDeployProxyRules,
  addRulesWhenCompiled,
  deployAssetBase,
  deployProxyRules,
} from '~/build-plugins/netlifyDeployProxy'

// ModTools, and the main site's previews, load their assets through /netlify/<deploy host>/ on
// their own origin. The proxy rule for that is added at build time for the deploy's own host.
const ROOT = join(__dirname, '..', '..', '..')
const RULE_FILES = ['public/_redirects', 'modtools/public/_redirects']
const DEPLOY = '6a02ea1234567890abcdef12--modtools-org.netlify.app'

function rulesOf(text) {
  return text
    .split('\n')
    .map((line) => line.trim().split(/\s+/))
    .filter((parts) => parts.length >= 2 && !parts[0].startsWith('#'))
    .map(([from, to, status]) => ({ from, to, status }))
}

describe('Netlify deploy asset proxy', () => {
  describe('the build hook', () => {
    const nitro = (preset, publicDir) => ({
      options: {
        preset,
        output: { publicDir },
        runtimeConfig: { app: { cdnURL: `/netlify/${DEPLOY}` } },
      },
    })

    it('adds the rules to the site that is published', () => {
      const dir = mkdtempSync(join(tmpdir(), 'netlify-hook-'))
      writeFileSync(join(dir, '_redirects'), '/old /new 301\n')

      addRulesWhenCompiled(nitro('netlify', dir))

      const rules = rulesOf(readFileSync(join(dir, '_redirects'), 'utf8'))
      expect(rules[0].from).toBe(`/netlify/${DEPLOY}/*`)
      expect(rules[rules.length - 1].from).toBe('/old')
    })

    // Nitro first compiles a temporary server that renders the prerendered pages. It has these
    // hooks too, and a public folder that is never made.
    it('leaves the prerendering server alone', () => {
      const missing = join(tmpdir(), 'netlify-hook-missing', 'public')

      expect(() =>
        addRulesWhenCompiled(nitro('nitro-prerender', missing))
      ).not.toThrow()
      expect(existsSync(missing)).toBe(false)
    })

    it('fails the build if the published folder is not there', () => {
      const missing = join(tmpdir(), 'netlify-hook-missing', 'dist')

      expect(() => addRulesWhenCompiled(nitro('netlify', missing))).toThrow()
    })
  })

  describe.each(RULE_FILES)('%s', (file) => {
    const rules = rulesOf(readFileSync(join(ROOT, file), 'utf8'))

    it('has no proxy whose target host comes from the request', () => {
      for (const { to } of rules) {
        expect(to).not.toMatch(/^(https?:)?\/\/[^/]*:/)
      }
    })

    it('leaves /netlify/ to the rules written at build time', () => {
      expect(rules.filter(({ from }) => from.startsWith('/netlify'))).toEqual(
        []
      )
    })
  })

  describe('deployAssetBase', () => {
    it.each([
      ['https://' + DEPLOY, '/netlify/' + DEPLOY],
      ['https://' + DEPLOY + '/', '/netlify/' + DEPLOY],
      [
        'https://5b243e66dd6a547b4fee73ae--golden-caramel-d2c3a7.netlify.app',
        '/netlify/5b243e66dd6a547b4fee73ae--golden-caramel-d2c3a7.netlify.app',
      ],
      [
        'https://feature-x--golden-caramel-d2c3a7.netlify.app',
        '/netlify/feature-x--golden-caramel-d2c3a7.netlify.app',
      ],
    ])('uses the deploy host of %s', (url, base) => {
      expect(deployAssetBase(url)).toBe(base)
    })

    it.each([
      undefined,
      '',
      'not a url',
      'http://' + DEPLOY,
      'https://modtools-org.netlify.app',
      'https://www.example.com',
      'https://' + DEPLOY + '.example.com',
      'https://' + DEPLOY + ':8443',
      'https://user@' + DEPLOY,
      'https://' + DEPLOY + '/path',
      'https://' + DEPLOY + '/?x=1',
    ])('loads assets from the site root for %s', (url) => {
      expect(deployAssetBase(url)).toBe('')
    })
  })

  describe('deployProxyRules', () => {
    it('proxies the deploy host only, then serves older deploys their chunks from here', () => {
      expect(deployProxyRules('/netlify/' + DEPLOY)).toEqual([
        `/netlify/${DEPLOY}/* https://${DEPLOY}/:splat 200!`,
        '/netlify/:deploy/_nuxt/* /_nuxt/:splat 200!',
      ])
    })

    it.each([
      '',
      undefined,
      'https://www.ilovefreegle.org',
      '/netlify/www.example.com',
      '/netlify/' + DEPLOY + '/x',
    ])('adds nothing for %s', (cdnURL) => {
      expect(deployProxyRules(cdnURL)).toEqual([])
    })

    it('no rule sends a request to a host taken from the path', () => {
      for (const rule of deployProxyRules('/netlify/' + DEPLOY)) {
        const [, to] = rule.split(' ')
        expect(
          to.startsWith('https://' + DEPLOY + '/') || /^\/[^/]/.test(to)
        ).toBe(true)
      }
    })
  })

  describe('addDeployProxyRules', () => {
    it('puts the rules first and keeps the rest of the file', () => {
      const dir = mkdtempSync(join(tmpdir(), 'redirects-'))
      writeFileSync(
        join(dir, '_redirects'),
        '/api* https://api.example.com/:splat 200!\n'
      )

      addDeployProxyRules(dir, '/netlify/' + DEPLOY)

      const rules = rulesOf(readFileSync(join(dir, '_redirects'), 'utf8'))
      expect(rules.map(({ from }) => from)).toEqual([
        `/netlify/${DEPLOY}/*`,
        '/netlify/:deploy/_nuxt/*',
        '/api*',
      ])
    })

    it('leaves the file alone for a production build that loads from its own domain', () => {
      const dir = mkdtempSync(join(tmpdir(), 'redirects-'))
      writeFileSync(join(dir, '_redirects'), '/a /b 301!\n')

      addDeployProxyRules(dir, 'https://www.ilovefreegle.org')

      expect(readFileSync(join(dir, '_redirects'), 'utf8')).toBe('/a /b 301!\n')
    })
  })

  it.each(['nuxt.config.ts', 'modtools/nuxt.config.ts'])(
    '%s takes its /netlify/ asset address from deployAssetBase',
    (file) => {
      const config = readFileSync(join(ROOT, file), 'utf8')
      expect(config).toContain('deployAssetBase(process.env.DEPLOY_URL)')
      expect(config).not.toMatch(/'\/netlify\/'\s*\+/)
    }
  )

  it('the build writes the rules into the published _redirects', () => {
    const config = readFileSync(join(ROOT, 'nuxt.config.ts'), 'utf8')
    expect(config).toMatch(/hooks: \{[^}]*compiled: addRulesWhenCompiled,/)
  })
})
