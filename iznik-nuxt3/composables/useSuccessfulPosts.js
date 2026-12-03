// How the Browse feed treats posts that have been taken or received (m.successful).

// Thin out taken posts so they never come in a run: a taken post is kept only when none of the
// four posts kept before it is taken. A taken post at the very top of the list is dropped too,
// so the feed opens on something still available.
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
// poster always; to anyone else only in the all-types view, and only for its first week.
export function showSuccessful(m, { myid, selectedType, weekAgoTs }) {
  if (!m.successful || myid === m.fromuser) {
    return true
  }

  if (selectedType !== 'All') {
    return false
  }

  return !(Date.parse(m.arrival) < weekAgoTs)
}
