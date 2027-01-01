import { describe, it, expect, vi } from 'vitest'
import fs from 'node:fs'
import path from 'node:path'
import { spatialApi } from '../../../modtools/composables/rippling/spatialapi.js'

describe('rippling explorer spatial server calls', () => {
  it('sends the session token as a header, not in the address', async () => {
    const fetchFn = vi.fn().mockResolvedValue({ ok: true })
    const api = spatialApi(
      () => 'https://spatial.example.com',
      () => 'made-up-jwt',
      fetchFn
    )

    const url = api.url('/v1/catchment?groupid=1&minutes=20')
    expect(url).toBe(
      'https://spatial.example.com/v1/catchment?groupid=1&minutes=20'
    )

    await api.fetch(url)
    expect(fetchFn).toHaveBeenCalledWith(url, {
      headers: { Authorization: 'made-up-jwt' },
    })
  })

  it('sends no header when there is no token', async () => {
    const fetchFn = vi.fn().mockResolvedValue({ ok: true })
    const api = spatialApi(
      () => 'https://spatial.example.com',
      () => '',
      fetchFn
    )
    await api.fetch(api.url('/v1/groups/list'))
    expect(fetchFn).toHaveBeenCalledWith(
      'https://spatial.example.com/v1/groups/list',
      {}
    )
  })

  it('is what the explorer uses for every spatial server call', () => {
    const src = fs.readFileSync(
      path.resolve(
        __dirname,
        '../../../modtools/composables/rippling/setupRipplingExplorer.js'
      ),
      'utf8'
    )
    expect(src).not.toMatch(/jwt=/)
    // Every address built for the spatial server is fetched with the token header.
    expect(src).not.toMatch(/[^.]fetch\(\s*apiUrl\(/)
  })
})
