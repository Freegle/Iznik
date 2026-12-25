import { test } from 'node:test'
import assert from 'node:assert/strict'
import { existsSync, lstatSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, symlinkSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { syncCode } from '../src/kb/code.mjs'
import { loadConfig } from '../src/config.mjs'

function setup() {
  const stateDir = mkdtempSync(join(tmpdir(), 'frontline-code-'))
  const cfg = loadConfig({ FRONTLINE_STATE_DIR: stateDir, FRONTLINE_CODE_PATHS: 'docs,src' })
  return { stateDir, cfg }
}

/**
 * A runner that pretends to be git and tar: archive writes a marker file, and extract
 * builds the tree the test wants, including a symlink.
 */
function fakeRun({ failOn, tree = { 'docs/a.md': 'one', 'src/b.js': 'two' } } = {}) {
  const calls = []
  const run = async (file, args) => {
    calls.push([file, ...args])
    if (failOn && args.includes(failOn)) throw new Error(`${failOn} failed`)
    if (file === 'git' && args.includes('clone')) mkdirSync(args.at(-1), { recursive: true }), writeFileSync(join(args.at(-1), 'HEAD'), 'ref')
    if (file === 'git' && args.includes('archive')) writeFileSync(args[args.indexOf('-o') + 1], 'tar')
    if (file === 'tar') {
      const into = args[args.indexOf('-C') + 1]
      for (const [p, body] of Object.entries(tree)) {
        mkdirSync(join(into, p, '..'), { recursive: true })
        writeFileSync(join(into, p), body)
      }
      symlinkSync('/etc/passwd', join(into, 'docs/link'))
      mkdirSync(join(into, 'src/deep'), { recursive: true })
      symlinkSync('../../..', join(into, 'src/deep/up'))
    }
    return ''
  }
  return { calls, run }
}

test('the first sync clones, archives only the named paths, extracts, and removes the links', async () => {
  const { cfg, stateDir } = setup()
  const { calls, run } = fakeRun()
  const out = await syncCode(cfg, { run })
  assert.equal(out.ok, true)
  assert.equal(out.links, 2)
  assert.deepEqual(calls[0], ['git', 'clone', '--depth', '1', '--bare', cfg.codeRepo, join(stateDir, 'code.git')])
  const archive = calls[1]
  assert.deepEqual(archive.slice(0, 3), ['git', '--git-dir', join(stateDir, 'code.git')])
  assert.ok(archive.includes('archive') && archive.includes('--format=tar') && archive.includes('HEAD'))
  // Files are exported as they are in the repository, not with this machine's line endings.
  assert.ok(archive.indexOf('core.autocrlf=false') > 0 && archive.indexOf('core.autocrlf=false') < archive.indexOf('archive'))
  assert.deepEqual(archive.slice(-3), ['--', 'docs', 'src'])
  assert.equal(calls[2][0], 'tar')
  assert.equal(readFileSync(join(cfg.codeDir, 'docs/a.md'), 'utf8'), 'one')
  assert.equal(existsSync(join(cfg.codeDir, 'docs/link')), false)
  assert.equal(existsSync(join(cfg.codeDir, 'src/deep/up')), false)
})

test('later syncs fetch and archive what was fetched', async () => {
  const { cfg } = setup()
  await syncCode(cfg, { run: fakeRun().run })
  const { calls, run } = fakeRun({ tree: { 'docs/a.md': 'newer' } })
  assert.equal((await syncCode(cfg, { run })).ok, true)
  assert.deepEqual(calls[0].slice(0, 2), ['git', '--git-dir'])
  assert.ok(calls[0].includes('fetch') && calls[0].includes('--depth') && calls[0].includes('HEAD'))
  assert.ok(calls[1].includes('FETCH_HEAD'))
  assert.equal(readFileSync(join(cfg.codeDir, 'docs/a.md'), 'utf8'), 'newer')
  assert.equal(existsSync(join(cfg.codeDir, 'src/b.js')), false, 'the old tree is replaced, not merged')
})

test('a failed sync leaves the old tree, reports the error and leaves no temporary files', async () => {
  const { cfg } = setup()
  await syncCode(cfg, { run: fakeRun().run })
  for (const failOn of ['fetch', 'archive', '-xf']) {
    const out = await syncCode(cfg, { run: fakeRun({ failOn }).run })
    assert.equal(out.ok, false, failOn)
    assert.match(out.error, /failed/)
    assert.equal(readFileSync(join(cfg.codeDir, 'docs/a.md'), 'utf8'), 'one', failOn)
  }
  const around = readdirSync(join(cfg.codeDir, '..'))
  assert.deepEqual(around.filter((n) => n.includes('.new') || n.includes('.old')), [])
})

test('every command is a fixed argument list run without a shell', async () => {
  const { cfg } = setup()
  const { calls, run } = fakeRun()
  await syncCode({ ...cfg, codeRepo: 'https://x.test/r.git; rm -rf /' }, { run })
  for (const c of calls) assert.ok(['git', 'tar'].includes(c[0]), c[0])
  assert.equal(calls[0].includes('https://x.test/r.git; rm -rf /'), true, 'passed as one argument, never parsed')
})

test('the code tree is a real directory and the bare clone stays outside it', async () => {
  const { cfg, stateDir } = setup()
  await syncCode(cfg, { run: fakeRun().run })
  assert.equal(lstatSync(cfg.codeDir).isDirectory(), true)
  assert.equal(existsSync(join(stateDir, 'code.git', 'HEAD')), true)
  assert.equal(existsSync(join(cfg.codeDir, '.git')), false)
})
