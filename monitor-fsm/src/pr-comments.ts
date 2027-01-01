/**
 * Print a pull request's comments, keeping only those written by people with
 * write access to the repository. Fix sessions read earlier attempts' comments
 * through this rather than `gh pr view --comments`, which shows anyone's.
 *
 *   node dist/pr-comments.js <number>
 */
import { execFile } from 'node:child_process'
import { promisify } from 'node:util'
import { fileURLToPath } from 'node:url'

const REPO = 'Freegle/Iznik'

export type GhRunner = (args: string[]) => Promise<string>

const defaultGh: GhRunner = async (args) => (await promisify(execFile)('gh', args, { maxBuffer: 20 * 1024 * 1024 })).stdout

export interface PrComment { author: string; kind: 'comment' | 'review' | 'line'; body: string; at: string }

export async function writerComments(pr: number, gh: GhRunner = defaultGh): Promise<PrComment[]> {
  if (!Number.isInteger(pr) || pr <= 0) throw new Error('pull request number required')
  // GitHub gives 100 a page, oldest first, so every page is read to reach the newest. A page that
  // cannot be read is an error: a list with some comments missing looks like a whole one.
  const list = async (path: string) => {
    const out: any[] = []
    for (let page = 1; page <= 100; page++) {
      let got: any[]
      try { got = JSON.parse(await gh(['api', `${path}?per_page=100&page=${page}`])) } catch (e: any) {
        throw new Error(`Could not read ${path}, page ${page}: ${String(e?.message ?? e).slice(0, 200)}`)
      }
      if (!Array.isArray(got)) throw new Error(`Could not read ${path}, page ${page}: not a list`)
      out.push(...got)
      if (got.length < 100) break
    }
    return out
  }
  const all: PrComment[] = [
    ...(await list(`repos/${REPO}/issues/${pr}/comments`)).map((c) => ({ author: c?.user?.login, kind: 'comment' as const, body: c?.body ?? '', at: c?.created_at ?? '' })),
    ...(await list(`repos/${REPO}/pulls/${pr}/reviews`)).map((c) => ({ author: c?.user?.login, kind: 'review' as const, body: c?.body ?? '', at: c?.submitted_at ?? '' })),
    ...(await list(`repos/${REPO}/pulls/${pr}/comments`)).map((c) => ({ author: c?.user?.login, kind: 'line' as const, body: c?.body ?? '', at: c?.created_at ?? '' })),
  ].filter((c) => typeof c.author === 'string' && c.author && c.body.trim())

  const canWrite = new Map<string, boolean>()
  for (const login of new Set(all.map((c) => c.author))) {
    let ok = false
    try {
      const p = JSON.parse(await gh(['api', `repos/${REPO}/collaborators/${encodeURIComponent(login)}/permission`]))
      ok = ['admin', 'maintain', 'write'].includes(p?.permission)
    } catch (e: any) {
      // 404 is how GitHub says that somebody is not a collaborator.
      if (!/404/.test(String(e?.message ?? e))) throw new Error(`Could not read the permission of ${login}: ${String(e?.message ?? e).slice(0, 200)}`)
    }
    canWrite.set(login, ok)
  }
  return all.filter((c) => canWrite.get(c.author)).sort((a, b) => a.at.localeCompare(b.at))
}

if (process.argv[1] && fileURLToPath(import.meta.url) === process.argv[1]) {
  writerComments(Number(process.argv[2]))
    .then((cs) => {
      if (!cs.length) console.log('(no comments from people with write access)')
      for (const c of cs) console.log(`--- ${c.author} (${c.kind}, ${c.at})\n${c.body}\n`)
    })
    .catch((e) => { console.error(String(e?.message ?? e)); process.exit(1) })
}
