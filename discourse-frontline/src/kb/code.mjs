// The code the helper may read: a copy of a few folders of the public repository.
//
// A bare shallow clone is kept in the state directory. Each sync fetches the newest
// commit and exports only the configured paths into a fresh directory, which then
// replaces the old tree. The exported tree has no .git, no untracked files and no
// symlinks, so nothing a tool opens inside it can lead outside it.
//
// This is the only file in the service allowed to start a process. It runs git and tar
// with fixed argument lists and never through a shell; the runner is passed in so a
// test can replace it.

import { execFile } from 'node:child_process'
import { existsSync } from 'node:fs'
import { lstat, mkdir, mkdtemp, readdir, rename, rm, unlink } from 'node:fs/promises'
import { join } from 'node:path'

/**
 * The real runner: `run(file, args, {cwd?})` resolves with the process's stdout and
 * rejects when it exits badly. Only PATH and HOME are passed on, so none of the
 * service's own settings reach git.
 */
export function defaultRun(file, args, { cwd } = {}) {
  const env = { PATH: process.env.PATH, HOME: process.env.HOME, GIT_TERMINAL_PROMPT: '0' }
  return new Promise((resolve, reject) => {
    execFile(file, args, { cwd, env, timeout: 600000, maxBuffer: 1 << 24 }, (err, stdout, stderr) => {
      if (err) reject(new Error(`${file} ${args[0]}: ${(stderr || err.message).toString().trim().slice(0, 300)}`))
      else resolve(stdout.toString())
    })
  })
}

/** Remove every symlink under dir, however deep. */
async function removeLinks(dir) {
  let removed = 0
  for (const name of await readdir(dir)) {
    const p = join(dir, name)
    const st = await lstat(p)
    if (st.isSymbolicLink()) {
      await unlink(p)
      removed++
    } else if (st.isDirectory()) {
      removed += await removeLinks(p)
    }
  }
  return removed
}

/**
 * Bring the code tree up to date. A failure leaves the previous tree where it was and
 * is returned, not thrown, so one bad night does not stop the service.
 * @returns {Promise<{ok: true, at: string, links: number} | {ok: false, error: string}>}
 */
export async function syncCode(cfg, { run = defaultRun, now = () => new Date() } = {}) {
  const bare = join(cfg.stateDir, 'code.git')
  const fresh = `${cfg.codeDir}.new`
  let work = null
  try {
    await mkdir(cfg.stateDir, { recursive: true })
    let ref = 'HEAD'
    if (existsSync(join(bare, 'HEAD'))) {
      await run('git', ['--git-dir', bare, 'fetch', '--depth', '1', 'origin', 'HEAD'])
      ref = 'FETCH_HEAD'
    } else {
      await run('git', ['clone', '--depth', '1', '--bare', cfg.codeRepo, bare])
    }
    await mkdir(join(cfg.codeDir, '..'), { recursive: true })
    work = await mkdtemp(`${fresh}-`)
    const tree = join(work, 'tree')
    const tarFile = join(work, 'export.tar')
    await mkdir(tree)
    // Files come out byte for byte as they are in the repository, whatever line-ending
    // conversion this machine's git is set to do on a checkout.
    await run('git', ['--git-dir', bare, '-c', 'core.autocrlf=false', 'archive', '--format=tar', '-o', tarFile, ref, '--', ...cfg.codePaths])
    await run('tar', ['-xf', tarFile, '-C', tree, '--no-same-owner'])
    await rm(tarFile, { force: true })
    const links = await removeLinks(tree)
    await swap(tree, cfg.codeDir)
    return { ok: true, at: now().toISOString(), links }
  } catch (e) {
    return { ok: false, error: e.message }
  } finally {
    if (work) await rm(work, { recursive: true, force: true })
  }
}

/** Put `tree` at `target`. The old tree is moved aside first and put back if the move fails. */
async function swap(tree, target) {
  const old = `${target}.old`
  await rm(old, { recursive: true, force: true })
  const hadOld = existsSync(target)
  if (hadOld) await rename(target, old)
  try {
    await rename(tree, target)
  } catch (e) {
    if (hadOld) await rename(old, target)
    throw e
  }
  if (hadOld) await rm(old, { recursive: true, force: true })
}
