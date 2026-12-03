// How the Browse feed treats posts that have been taken or received (m.successful).

// Thin out taken posts: a taken post is kept only when none of the four posts kept before it is
// taken, and a taken post at the very top of the list is dropped. This runs before the feed is
// filtered by community or post type, so a filtered feed can still show taken posts closer together.
export function reduceSuccessful(messages) {
  const ret = []

  for (const m of messages || []) {
    if (!m.successful) {
      ret.push(m)
    } else if (ret.length && !ret.slice(-4).some((prev) => prev.successful)) {
      ret.push(m)
    }
  }

  return ret
}

// Whether a post that has passed reduceSuccessful is shown. A taken post is shown to its own
// poster always; to anyone else only in the all-types view, and only for its first week (a post
// with no arrival date is shown).
//
// The Browse feed never sends a post's author, only m.mine (iznik-server-go
// message/messageSummary.go), so that is what marks the viewer's own post. m.fromuser counts
// only for a full post and a signed-in viewer: signed out, both are empty and would match.
export function showSuccessful(m, { myid, selectedType, weekAgoTs }) {
  if (!m.successful || m.mine || (myid && myid === m.fromuser)) {
    return true
  }

  if (selectedType !== 'All') {
    return false
  }

  return !(Date.parse(m.arrival) < weekAgoTs)
}
