// @vitest-environment node
import { execFileSync, spawnSync } from 'node:child_process'
import {
  mkdirSync,
  mkdtempSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { afterAll, beforeAll, describe, expect, it } from 'vitest'

// Netlify asks the `ignore` command whether to build: it skips the build when the command succeeds. ModTools is
// built from the code it shares with the website, so a change there has to reach ModTools too.
const config = readFileSync(
  join(__dirname, '../../../modtools/netlify.toml'),
  'utf8'
)
// Without one, Netlify only looks at the site's own folder.
const ignore =
  config.match(/^ignore = "(.*)"\r?$/m)?.[1] ??
  'git diff --quiet $CACHED_COMMIT_REF $COMMIT_REF -- .'

describe('whether Netlify builds ModTools', () => {
  let repo
  const git = (...args) =>
    execFileSync(
      'git',
      ['-c', 'user.name=Test', '-c', 'user.email=test@example.com', ...args],
      { cwd: repo, encoding: 'utf8' }
    ).trim()
  const commit = (file) => {
    mkdirSync(join(repo, dirname(file)), { recursive: true })
    writeFileSync(join(repo, file), `${Math.random()}`)
    git('add', '.')
    git('commit', '-q', '-m', file)
    return git('rev-parse', 'HEAD')
  }
  // As Netlify runs it: from ModTools' own folder.
  const builds = (from, to) => {
    const { status } = spawnSync('bash', ['-c', ignore], {
      cwd: join(repo, 'iznik-nuxt3/modtools'),
      env: { ...process.env, CACHED_COMMIT_REF: from, COMMIT_REF: to },
    })
    return status !== 0
  }

  let last
  beforeAll(() => {
    repo = mkdtempSync(join(tmpdir(), 'modtools-build-'))
    git('init', '-q')
    last = commit('iznik-nuxt3/modtools/app.vue')
  })
  afterAll(() => rmSync(repo, { recursive: true, force: true }))

  it.each([
    ['its own code', 'iznik-nuxt3/modtools/pages/index.vue', true],
    ['code it shares', 'iznik-nuxt3/stores/group.js', true],
    ['a library patch', 'iznik-nuxt3/patches/leaflet+1.9.4.patch', true],
    ['the Go API', 'iznik-server-go/main.go', false],
    ['the documentation', 'docs/README.md', false],
  ])('when %s has changed', (_, file, expected) => {
    const now = commit(file)
    expect(builds(last, now)).toBe(expected)
    last = now
  })

  it('when several changes have come since the last build', () => {
    commit('iznik-nuxt3/components/PostMap.vue')
    const now = commit('iznik-server-go/main.go')
    expect(builds(last, now)).toBe(true)
    last = now
  })

  it('when there is no cache, as Netlify then gives the same commit twice', () => {
    expect(builds(last, last)).toBe(true)
  })

  it('when the last build was of a commit that is not here', () => {
    expect(builds('0123456789abcdef0123456789abcdef01234567', last)).toBe(true)
  })
})
