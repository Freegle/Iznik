import { describe, it, expect, vi } from 'vitest'
import MergeAPI from '~/api/MergeAPI'

describe('MergeAPI', () => {
  const offer = { id: '5', uid: 'key', user1: 1, user2: 2 }

  // The server tells a page that does not say this that the yes was refused, because an older page
  // takes any success to mean that the accounts are merged.
  it('says that the page knows a yes can wait', async () => {
    const api = new MergeAPI({ public: { APIv2: 'https://api.example.com' } })
    api.$postv2 = vi.fn().mockResolvedValue({ ret: 0, waiting: true })

    await expect(api.accept(offer)).resolves.toEqual({ ret: 0, waiting: true })
    expect(api.$postv2).toHaveBeenCalledWith('/merge', {
      ...offer,
      action: 'Accept',
      waits: true,
    })
  })

  it("sends a volunteer's decision for the offer alone, with no link key", async () => {
    const api = new MergeAPI({ public: { APIv2: 'https://api.example.com' } })
    api.$postv2 = vi.fn().mockResolvedValue({ ret: 0 })

    await api.decide(7, true)
    expect(api.$postv2).toHaveBeenLastCalledWith('/merge', {
      id: 7,
      action: 'Approve',
    })
    await api.decide(7, false)
    expect(api.$postv2).toHaveBeenLastCalledWith('/merge', {
      id: 7,
      action: 'Decline',
    })
  })
})
