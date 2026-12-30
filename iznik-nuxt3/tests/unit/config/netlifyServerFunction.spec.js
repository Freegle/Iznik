// @vitest-environment node
import { existsSync, mkdirSync, mkdtempSync, readFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { describe, it, expect, vi, beforeAll, afterEach } from 'vitest'
import { createNitro } from 'nitropack/core'
import { deployProxyRules } from '~/build-plugins/netlifyDeployProxy'

// Most pages on Netlify are answered by a server function, which the last step of Nitro's Netlify
// preset writes. Without it the build still passes, and every one of those pages is a 404. So this
// runs that last step, with the real preset and our own nuxt.config.
const DEPLOY = 'deploy-preview-1--example.netlify.app'

async function publish(cdnURL) {
  const { default: config } = await import('../../../nuxt.config')
  const rootDir = mkdtempSync(join(tmpdir(), 'netlify-publish-'))
  // As Nuxt makes its Nitro. The date decides which version of the preset is used.
  const nitro = await createNitro(
    {
      ...config.nitro,
      rootDir,
      srcDir: rootDir,
      preset: 'netlify',
      logLevel: 0,
      runtimeConfig: { app: { cdnURL } },
    },
    { compatibilityDate: config.compatibilityDate }
  )
  await config.hooks['nitro:init']?.(nitro)

  mkdirSync(nitro.options.output.serverDir, { recursive: true })
  mkdirSync(nitro.options.output.publicDir, { recursive: true })
  await nitro.hooks.callHook('compiled', nitro)
  await nitro.close()

  const redirects = join(nitro.options.output.publicDir, '_redirects')

  return {
    serverFunction: join(nitro.options.output.serverDir, 'server.mjs'),
    redirects: existsSync(redirects) ? readFileSync(redirects, 'utf8') : '',
  }
}

describe('what a Netlify build publishes', () => {
  beforeAll(() => {
    vi.stubGlobal('defineNuxtConfig', (config) => config)
  })

  afterEach(() => {
    vi.resetModules()
  })

  it('has the server function on a preview, and the rules for its own files first', async () => {
    const cdnURL = `/netlify/${DEPLOY}`
    const { serverFunction, redirects } = await publish(cdnURL)

    expect(existsSync(serverFunction)).toBe(true)
    expect(readFileSync(serverFunction, 'utf8')).toContain('path: "/*"')
    expect(redirects.split('\n').slice(1, 3)).toEqual(deployProxyRules(cdnURL))
  })

  it('has the server function on the live site, and no such rules', async () => {
    const { serverFunction, redirects } = await publish(
      'https://www.ilovefreegle.org'
    )

    expect(existsSync(serverFunction)).toBe(true)
    expect(redirects).not.toContain('/netlify/')
  })
})
