import { describe, it, expect } from 'vitest'
import {
  reduceSuccessful,
  showSuccessful,
} from '~/composables/useSuccessfulPosts'

const post = (id, successful = false, extra = {}) => ({
  id,
  successful,
  ...extra,
})
const ids = (list) => list.map((m) => m.id)

describe('reduceSuccessful', () => {
  it('drops a taken post when a taken post is exactly four kept posts back', () => {
    const list = [
      post(1),
      post(2, true),
      post(3),
      post(4),
      post(5),
      post(6, true),
    ]
    // Before post 6 the kept posts are 1-5; the last four are 2, 3, 4, 5, and 2 is taken.
    expect(ids(reduceSuccessful(list))).toEqual([1, 2, 3, 4, 5])
  })

  it('keeps a taken post when the nearest taken post is five kept posts back', () => {
    const list = [
      post(1),
      post(2, true),
      post(3),
      post(4),
      post(5),
      post(6),
      post(7, true),
    ]
    expect(ids(reduceSuccessful(list))).toEqual([1, 2, 3, 4, 5, 6, 7])
  })

  it('compares with the posts kept, not the posts given', () => {
    // Post 3 is dropped, so it does not count against post 8.
    const list = [
      post(1),
      post(2, true),
      post(3, true),
      post(4),
      post(5),
      post(6),
      post(7),
      post(8, true),
    ]
    expect(ids(reduceSuccessful(list))).toEqual([1, 2, 4, 5, 6, 7, 8])
  })

  it('drops a taken post at the very top', () => {
    expect(ids(reduceSuccessful([post(1, true), post(2)]))).toEqual([2])
  })

  it('passes through a list with nothing taken, and copes with no list', () => {
    expect(ids(reduceSuccessful([post(1), post(2)]))).toEqual([1, 2])
    expect(reduceSuccessful(undefined)).toEqual([])
  })
})

describe('showSuccessful', () => {
  const weekAgoTs = Date.parse('2026-12-01T00:00:00Z')
  const recent = '2026-12-05T00:00:00Z'
  const old = '2026-11-20T00:00:00Z'
  const all = { myid: 7, selectedType: 'All', weekAgoTs }
  const offers = { myid: 7, selectedType: 'Offer', weekAgoTs }

  it('always shows a post that is not taken', () => {
    expect(showSuccessful(post(1, false, { arrival: old }), offers)).toBe(true)
  })

  it('shows the poster their own taken post from the feed, which marks it mine', () => {
    // The feed never sends the author (fromuser), only mine.
    const mine = post(1, true, { mine: true, arrival: old })
    expect(showSuccessful(mine, offers)).toBe(true)
    expect(showSuccessful(mine, all)).toBe(true)
  })

  it('shows the poster their own taken post when given a full post with its author', () => {
    const mine = post(1, true, { fromuser: 7, arrival: old })
    expect(showSuccessful(mine, offers)).toBe(true)
  })

  it('does not treat a signed-out visitor as the poster', () => {
    // Signed out there is no id, and a feed post has no author: they must not count as equal.
    const theirs = post(1, true, { arrival: old })
    expect(
      showSuccessful(theirs, { myid: null, selectedType: 'Offer', weekAgoTs })
    ).toBe(false)
    expect(
      showSuccessful(theirs, {
        myid: undefined,
        selectedType: 'All',
        weekAgoTs,
      })
    ).toBe(false)
  })

  it('shows another member a taken post only in the all-types view and only for a week', () => {
    const theirs = (arrival) => post(1, true, { arrival })
    expect(showSuccessful(theirs(recent), all)).toBe(true)
    expect(showSuccessful(theirs(old), all)).toBe(false)
    expect(showSuccessful(theirs(recent), offers)).toBe(false)
  })

  it('counts a post exactly a week old as still in its week', () => {
    const atCutoff = post(1, true, { arrival: '2026-12-01T00:00:00Z' })
    expect(showSuccessful(atCutoff, all)).toBe(true)
  })

  it('shows a taken post with no arrival date in the all-types view', () => {
    expect(showSuccessful(post(1, true), all)).toBe(true)
  })
})
