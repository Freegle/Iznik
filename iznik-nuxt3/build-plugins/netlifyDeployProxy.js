import { existsSync, readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'

// Where a Netlify build loads its own assets from, and the _redirects rules that serve them.
//
// ModTools always, and the main site on deploy previews and branch deploys, load their assets from
// /netlify/<deploy host>/ on the page's own origin, rather than from the deploy's netlify.app
// address, which some strict browsers block as cross-origin. A proxy rule passes that path to the
// deploy. The rule is written at build time for this deploy's host alone, so the proxy reaches
// nothing else. The host is written out rather than taken from the path, because Netlify copies a
// placeholder's text into the target address as it is.

// <deploy id or branch>--<site name>.netlify.app, as Netlify sets DEPLOY_URL.
const DEPLOY_HOST =
  /^[a-z0-9]+(?:-[a-z0-9]+)*--[a-z0-9]+(?:-[a-z0-9]+)*\.netlify\.app$/

// The cdnURL for a deploy: /netlify/<host>, or '' (assets from the site root) if DEPLOY_URL is
// not set or is not a Netlify deploy address.
export function deployAssetBase(deployUrl) {
  if (!deployUrl) {
    return ''
  }

  let url

  try {
    url = new URL(deployUrl)
  } catch (e) {
    return ''
  }

  if (
    url.protocol !== 'https:' ||
    url.port ||
    url.username ||
    url.password ||
    (url.pathname !== '/' && url.pathname !== '') ||
    url.search ||
    url.hash ||
    !DEPLOY_HOST.test(url.hostname)
  ) {
    return ''
  }

  return '/netlify/' + url.hostname
}

// The rules a build with this cdnURL needs, first in _redirects. None if it does not load assets
// through /netlify/.
export function deployProxyRules(cdnURL) {
  const match = /^\/netlify\/([^/]+)$/.exec(cdnURL || '')

  if (!match || !DEPLOY_HOST.test(match[1])) {
    return []
  }

  const host = match[1]

  return [
    `/netlify/${host}/* https://${host}/:splat 200!`,
    // A tab still open on an earlier deploy asks for that deploy's chunks. Serve them from this
    // deploy: a chunk's name changes when its content does, so a name that is here is the same
    // file. A chunk that has changed is missing, and the page reloads (plugins/chunks.client.js).
    `/netlify/:deploy/_nuxt/* /_nuxt/:splat 200!`,
  ]
}

// Put the rules at the top of the built _redirects, where they take priority.
export function addDeployProxyRules(publicDir, cdnURL) {
  const rules = deployProxyRules(cdnURL)

  if (!rules.length) {
    return
  }

  const file = join(publicDir, '_redirects')
  const existing = existsSync(file) ? readFileSync(file, 'utf8') : ''
  const header = '# Assets of this deploy, added at build time.'

  writeFileSync(file, [header, ...rules, '', existing].join('\n'))
}

// The Nitro "compiled" hook. When pages are prerendered Nitro compiles twice: first a temporary server
// that renders them and publishes nothing, then the site, which is the one that needs the rules.
export function addRulesWhenCompiled(nitro) {
  if (nitro.options.preset === 'nitro-prerender') {
    return
  }

  addDeployProxyRules(
    nitro.options.output.publicDir,
    nitro.options.runtimeConfig.app.cdnURL
  )
}
