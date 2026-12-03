import { describe, it, expect } from 'vitest'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { createRequire } from 'node:module'

const require = createRequire(import.meta.url)
const CoverageReport = require('monocart-coverage-reports')
const {
  coverageSourcePath,
  coverageSourceFilter,
} = require('../e2e/coverage-source-path.js')

const MAIN_DIST = 'freegle-prod-local.localhost/_nuxt/m.js'
const MODTOOLS_DIST = 'modtools-prod-local.localhost/_nuxt/t.js'

describe('coverageSourcePath', () => {
  it('reports sources ModTools owns at their real repo path', () => {
    expect(
      coverageSourcePath('components/ModAdmin.vue', {
        url: '../../../components/ModAdmin.vue',
        distFile: MODTOOLS_DIST,
      })
    ).toBe('modtools/components/ModAdmin.vue')
  })

  it('keeps main-tree layer files bundled into the ModTools build', () => {
    expect(
      coverageSourcePath('components/ChatMessage.vue', {
        url: '../../../../components/ChatMessage.vue',
        distFile: MODTOOLS_DIST,
      })
    ).toBe('components/ChatMessage.vue')
  })

  it('leaves the main app and istanbul-stage calls alone', () => {
    expect(
      coverageSourcePath('layouts/default.vue', {
        url: '../../../layouts/default.vue',
        distFile: MAIN_DIST,
      })
    ).toBe('layouts/default.vue')
    expect(coverageSourcePath('layouts/default.vue', { data: {} })).toBe(
      'layouts/default.vue'
    )
  })
})

// A same-named file in both apps used to be decided by whichever coverage
// monocart handled last, i.e. by test worker finishing order.
describe('same-named file in both apps', () => {
  const mainSrc = 'a1\na2\na3\n'
  const modSrc = 'b1\nb2\nb3\nb4\nb5\nb6\n'

  const entry = (
    url,
    srcText,
    hitLines,
    sourceFile = '../../../layouts/default.vue'
  ) => {
    const lines = srcText.trim().split('\n')
    const code = lines.map((_, i) => `f${i}();`).join('\n')
    const map = {
      version: 3,
      file: 'x.js',
      sources: [sourceFile],
      sourcesContent: [srcText],
      names: [],
      mappings: lines.map((_, i) => (i ? 'AACA' : 'AAAA')).join(';'),
    }
    // Built in two pieces so vite does not take this line for a real map comment.
    const mapComment = '//# sourceMapping' + 'URL=data:application/json;base64,'
    const source = `${code}\n${mapComment}${Buffer.from(
      JSON.stringify(map)
    ).toString('base64')}`
    const ranges = [{ startOffset: 0, endOffset: source.length, count: 1 }]
    let offset = 0
    lines.forEach((_, i) => {
      const len = `f${i}();`.length
      if (!hitLines.includes(i)) {
        ranges.push({ startOffset: offset, endOffset: offset + len, count: 0 })
      }
      offset += len + 1
    })
    return {
      url,
      source,
      functions: [{ functionName: '', isBlockCoverage: true, ranges }],
    }
  }

  const lcovFor = async (modtoolsFirst) => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'mcr-'))
    const mcr = new CoverageReport({
      name: 'test',
      outputDir: dir,
      reports: ['lcovonly'],
      lcov: true,
      sourcePath: coverageSourcePath,
      sourceFilter: (p) => p.includes('.vue'),
    })
    const main = entry(`http://${MAIN_DIST}`, mainSrc, [0, 1, 2])
    const mod = entry(`http://${MODTOOLS_DIST}`, modSrc, [0])
    for (const e of modtoolsFirst ? [mod, main] : [main, mod]) {
      await mcr.add([e])
    }
    await mcr.generate()
    const lcov = fs.readFileSync(path.join(dir, 'lcov.info'), 'utf8')
    fs.rmSync(dir, { recursive: true, force: true })
    return lcov
  }

  const perFile = (lcov) =>
    Object.fromEntries(
      lcov
        .split('end_of_record')
        .filter((r) => r.includes('SF:'))
        .map((r) => [
          /SF:(.*)/.exec(r)[1],
          `${/LF:(\d+)/.exec(r)[1]}/${/LH:(\d+)/.exec(r)[1]}`,
        ])
    )

  it('counts main-site and ModTools composables through the real filter', async () => {
    // monocart names each source (coverageSourcePath) before it filters it, so the filter must
    // keep composables/x.js from the main site and modtools/composables/y.js from ModTools.
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'mcr-'))
    const mcr = new CoverageReport({
      name: 'test',
      outputDir: dir,
      reports: ['lcovonly'],
      lcov: true,
      sourcePath: coverageSourcePath,
      sourceFilter: coverageSourceFilter,
    })
    await mcr.add([
      entry(
        `http://${MAIN_DIST}`,
        mainSrc,
        [0],
        '../../../composables/useThing.js'
      ),
      entry(
        `http://${MODTOOLS_DIST}`,
        modSrc,
        [0],
        '../../../composables/useModThing.js'
      ),
      entry(`http://${MAIN_DIST}`, mainSrc, [0], '../../../stores/mobile.js'),
    ])
    await mcr.generate()
    const lcov = fs.readFileSync(path.join(dir, 'lcov.info'), 'utf8')
    fs.rmSync(dir, { recursive: true, force: true })
    const files = Object.keys(perFile(lcov))

    expect(files).toContain('composables/useThing.js')
    expect(files).toContain('modtools/composables/useModThing.js')
    expect(files).not.toContain('stores/mobile.js')
  })

  it('reports both files, the same whichever app finished first', async () => {
    const a = perFile(await lcovFor(false))
    const b = perFile(await lcovFor(true))

    expect(a).toEqual(b)
    expect(a).toEqual({
      'layouts/default.vue': '3/3',
      'modtools/layouts/default.vue': '6/1',
    })
  })
})

describe('coverageSourceFilter', () => {
  it('keeps main-site composables and stores, reported without a leading folder', () => {
    // These were left out when the filter matched only "/composables/" and "/stores/".
    expect(coverageSourceFilter('composables/useSuccessfulPosts.js')).toBe(true)
    expect(coverageSourceFilter('stores/message.js')).toBe(true)
  })

  it('keeps ModTools sources and every Vue file', () => {
    expect(coverageSourceFilter('modtools/composables/useModMe.js')).toBe(true)
    expect(coverageSourceFilter('modtools/stores/modconfig.js')).toBe(true)
    expect(coverageSourceFilter('components/MessageList.vue')).toBe(true)
    expect(coverageSourceFilter('app.vue')).toBe(true)
  })

  it('leaves out other code and the files excluded on purpose', () => {
    expect(coverageSourceFilter('node_modules/vue/dist/vue.js')).toBe(false)
    expect(coverageSourceFilter('plugins/sentry.client.js')).toBe(false)
    expect(coverageSourceFilter('mystores/x.js')).toBe(false)
    expect(coverageSourceFilter('composables/useSuppressException.js')).toBe(
      false
    )
    expect(coverageSourceFilter('components/ChatMobileNavbar.vue')).toBe(false)
    expect(coverageSourceFilter('composables/useUppyRetryCoalesce.js')).toBe(
      false
    )
    expect(coverageSourceFilter('composables/useHaptics.js')).toBe(false)
    expect(coverageSourceFilter('pages/give/mobile/photos.vue')).toBe(false)
    expect(coverageSourceFilter('components/GeneratedAvatar.vue')).toBe(false)
    expect(coverageSourceFilter('components/' + 'a'.repeat(300) + '.vue')).toBe(
      false
    )
  })

  it('leaves out the app-only store and session restore', () => {
    expect(coverageSourceFilter('stores/mobile.js')).toBe(false)
    expect(coverageSourceFilter('composables/useSessionRestore.js')).toBe(false)
    expect(coverageSourceFilter('stores/message.js')).toBe(true)
  })
})
