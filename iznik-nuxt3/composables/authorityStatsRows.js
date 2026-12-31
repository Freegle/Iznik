// Rows for the table on the council statistics page. Community names are typed by
// moderators, so they stay plain strings for the template to show as text.
export function authorityStatsRows(stats) {
  if (!stats) return []

  const groups = Object.values(stats)
  groups.sort((a, b) => b.avpermonth - a.avpermonth)

  const ret = []
  for (const group of groups) {
    if (group.ApprovedMemberCount.length === 0) continue

    const members =
      group.ApprovedMemberCount[group.ApprovedMemberCount.length - 1].count
    const partial = group.overlap < 1

    ret.push({
      location: {
        nameshort: group.group.nameshort,
        name: group.group.namedisplay + (partial ? ' *' : ''),
      },
      members: {
        count: Math.round(members * group.overlap).toLocaleString(),
        of: partial ? Math.round(members).toLocaleString() : null,
      },
      monthly: {
        count: Math.round(group.avpermonth * group.overlap),
        of: partial ? Math.round(group.avpermonth) : null,
      },
    })
  }

  return ret
}
