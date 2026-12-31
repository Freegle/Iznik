import { describe, it, expect } from 'vitest'
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { authorityStatsRows } from '~/composables/authorityStatsRows'

function group(namedisplay, overlap, count, avpermonth) {
  return {
    group: { nameshort: 'Freegle-Example', namedisplay },
    overlap,
    avpermonth,
    ApprovedMemberCount: [{ count: 10 }, { count }],
  }
}

describe('authorityStatsRows', () => {
  it('builds one row per community, busiest first', () => {
    const rows = authorityStatsRows({
      1: group('Quiet Town', 1, 100, 5),
      2: group('Busy Town', 1, 2000, 50),
    })
    expect(rows.map((r) => r.location.name)).toEqual([
      'Busy Town',
      'Quiet Town',
    ])
    expect(rows[0]).toEqual({
      location: { nameshort: 'Freegle-Example', name: 'Busy Town' },
      members: { count: (2000).toLocaleString(), of: null },
      monthly: { count: 50, of: null },
    })
  })

  it('scales by the overlap and gives the whole figure alongside', () => {
    const [row] = authorityStatsRows({ 1: group('Edge Town', 0.5, 3000, 40) })
    expect(row.location.name).toBe('Edge Town *')
    expect(row.members).toEqual({
      count: (1500).toLocaleString(),
      of: (3000).toLocaleString(),
    })
    expect(row.monthly).toEqual({ count: 20, of: 40 })
  })

  it('keeps a name as plain text, markup and all', () => {
    const [row] = authorityStatsRows({ 1: group('<i>Town</i>', 1, 5, 1) })
    expect(row.location.name).toBe('<i>Town</i>')
  })

  it('leaves out a community with no member counts', () => {
    const g = group('Empty', 1, 1, 1)
    g.ApprovedMemberCount = []
    expect(authorityStatsRows({ 1: g })).toEqual([])
  })
})

describe('the council statistics page', () => {
  it('does not render the table cells as HTML', () => {
    const src = readFileSync(
      resolve(__dirname, '../../../pages/stats/authority/[[id]].vue'),
      'utf8'
    )
    expect(src).not.toMatch(/v-html="data\.value"/)
  })
})
