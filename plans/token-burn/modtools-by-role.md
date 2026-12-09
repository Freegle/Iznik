# Candidate: ModTools organised by role, most urgent first, nearest first

Status: draft
Last reviewed: 2026-12-09

## Goal

A moderator who signs in lands on one list of things worth doing now, ordered by how urgent
each is and then by how near it is to them, with no left-hand menu to learn. People whose role
is not moderating (Support, SysAdmin, Finance, Partnerships) land in a view built for that role
and do not see the moderation screens. The whole tool uses one set of design tokens.

Edward's brief, 2026-10-28, as recorded in the plan notes, not re-checked against his own words: the left-hand menu "is all wrong"; most people who sign in are ordinary
moderators, so the primary view is theirs; other roles go to their own views; the moderator view
is organised by most urgent first (chat review at the top), biased towards local activity but not
limited to it, using travel-time distance to place the activity.

Roles in the first draft: Moderator (anyone with a moderator or owner membership), Support,
SysAdmin, Finance (the Gift Aid team and the treasurer's helpers) and Partnerships (whoever
maintains partner deals). Roles are national; none adds a per-community setting. The urgency
classes in the first draft, for Edward to reorder (see the open questions):

1. Chat review: a member is waiting on a held message.
2. Messages to volunteers and member questions.
3. Reports and spam: something may be live that should not be.
4. Pending posts, oldest first.
5. Edits and post reviews.
6. Members: applications, flagged members, merges.
7. Events and volunteering awaiting a look.
8. Quiet rows: just published nearby, completed freegles, new members. Information, no action.

## Why it qualifies

- Token-heavy because: ModTools has 277 Vue files (1,546 `<b-*>` tags) plus the Go endpoints behind them, and the work needs a role model, a feed, a new shell and tests at each layer.
- Unattended because: tasks 1 to 4 read data that already exists and need nobody once the open questions are answered; task 5 removes the menu and needs moderators to see a prototype first, so it needs Edward.
- Worth it because: every active moderator lands on their own work instead of a menu, and Support, Finance and Partnerships volunteers stop having to pass through moderation screens; the number of weekly users is unknown (not measured here).

## What exists today

- `iznik-nuxt3/modtools/layouts/default.vue` and `iznik-nuxt3/modtools/components/ModMenuItemLeft.vue` - the left-hand menu, one item per page tree, with badge counts gated by role. Support and Images show for Support or Admin (`supportOrAdmin`, line 234 on); SysAdmin shows for Admin only (`v-if="admin"`, lines 248 to 250). The menu has no role landing logic. Since 2026-10-28 the menu has gained badge counts and Admin-only gating (`6629a6583d`, `8c4c1039f5`, `0994547151`) and lost support cases (`4aea028b30`).
- `iznik-nuxt3/composables/useMe.js` lines 199 to 210 - the roles today: `systemrole` (User, Moderator, Support, Admin), with `support`, `admin` and `supportOrAdmin`. There is no Finance or Partnerships role and no per-person role list.
- `iznik-nuxt3/modtools/pages/` - 25 entries (counted with `ls`, files and folders): messages, chats, members, spammers, logs, support, sysadmin, giftaid, partnerships, teams, admins, alert, communityevents, volunteering, map, images, rippling, discourse, helper-escalated, simulation, applog, settings, modtools, index, login.
- `iznik-nuxt3/modtools/components/ModSysAdminUxNav.vue` and the SysAdmin page - the one place that already has a role-specific sub-navigation; a pattern to generalise, not copy.
- `iznik-server-go/isochrone/isochrone.go` - `EnsureIsochroneExists(locationid, transport, minutes)` (line 31) finds or creates a row in the `isochrones` table (a `userid` column exists). It tries the internal routing server first and falls back to Mapbox (paid, outside party). Unknown: what share of rows today come from the routing server.
- `iznik-nuxt3/composables/useMe.js` line 193 - `me.settings.mylocation` is a stored location for a member. Unknown: how many moderators have it set; this decides the fallback.
- Posts, chats, members and events all carry a location or resolve to one (post location, the post behind a chat, the member's location).
- Work counts: the badge totals (pending, spam, chat review, edits, members) are computed per page today; there is no single ordered feed. Unknown: whether the existing count queries are cheap enough to reuse per item or need a rollup.
- `plans/active/2026-07-30-nuxt-ui-scoping.md` - the only prior design work on the look: a scoping report for moving from bootstrap-vue-next 0.24 to Nuxt UI, not started. It counts 2,678 `<b-*>` tags across the member site and ModTools, with 171 ModTools components among the files scanned. It also gives a cheaper option (upgrade bootstrap-vue-next to 0.45, 1 to 2 weeks).
- No ModTools redesign has been designed before this. No work-item feed or role views exist on master.

## Decisions settled

- **Views are by role, not by community.** A role is national. No new per-community settings and no change to who may moderate what; permissions stay as they are, the order and the shell change. Reason: the brief of 2026-10-28 above asks for views by role; the roles already come from `systemrole`.
- **Locality uses the existing isochrone machinery, drive time only.** No new distance model. Reason: the code above already makes travel-time areas, and the open question on Mapbox limits where they come from.
- **The list is ordered, not filtered, by local activity.** Edward, 2026-10-28 (as recorded, see Goal): "biased towards local activity but not limited to it". A "Near me / Everywhere" control may narrow the list, but the default shows everything. The same list serves every moderator, and far work is not hidden by default, so a volunteer in a quiet area still sees what is waiting.
- **Support tools stay as they are inside the Support view.** This candidate does not redesign member search or the support queue.
- **Phone first.** The list is a phone layout that widens. Reason: the current tool is poor on phones, and no left menu is part of the brief, so there is no desktop-only shell to keep.
- **The badge-count menu does not survive in the new shell.** Reason: the brief removes the left menu; the old pages stay reachable from list rows and by URL while the list is proven (task 5 waits on moderators seeing a prototype).
- **Default travel band is 30 minutes driving, changeable and remembered.** Reason: a builder's choice that changes no scope; the control lets each moderator change it.

## Open questions for Edward

- Is the role list right (Moderator, Support, SysAdmin, Finance, Partnerships)? Recommended: those five, with Finance and Partnerships added, because the income dashboard candidate needs a home that is not SysAdmin.
- Is the urgency order above right, and is it fixed centrally rather than set per moderator or per community? Recommended: the order as listed, fixed centrally, with age shown but not used to jump classes, because two volunteers looking at the same work should see the same list.
- Should moderator locality use only drive-time isochrones that already exist or are made by our own router, never new Mapbox calls? Recommended: yes, drive only, because walk and cycle are not supported by the routing server and Mapbox calls cost money.
- How is Finance or Partnerships given to a person? Recommended: a flag set by a SysAdmin in ModTools, stored on the user, because the Gift Aid team has no membership marker today. This may need a column and a migration.
- Use the moderator's existing `settings.mylocation` for "near me"? Recommended: yes, no new column, falling back to the centre of their communities and asking them once to set a location. The saved travel band can live in the same settings.
- Restyle the Bootstrap components, or make this the first ModTools step of the Nuxt UI move? Recommended: restyle with shared tokens now, because the Nuxt UI move is a 2,678-tag job of its own and should not gate this.

## External prerequisites

- [ ] Three or four moderators willing to look at a prototype for an hour and say what is missing. Owner: Edward, via the volunteer channels. Not needed for tasks 1 to 4, needed before task 5.

## Tasks

| # | Task | Depends on | Parallel track | Touches |
|---|------|-----------|----------------|---------|
| 1 | Roles and feed in Go: extend `systemrole` resolution to add Finance and Partnerships and return the landing view; work-item feed across the classes with location, age and actions, isochrone ordering, cursor paging, fixtures in every class | - | A | iznik-server-go |
| 2 | Moderator home list and the "Near me" control behind a flag, menu left in place; row actions reuse existing endpoints; carries its docs page and screenshots | 1 | B | iznik-nuxt3/modtools, docs |
| 3 | Role views: Support, SysAdmin, Finance, Partnerships shells with their own short navigation and a role switcher; carries its docs page and screenshots | 1 | C | iznik-nuxt3/modtools, docs |
| 4 | Design tokens, applied to the new views and the components they use (not all 237 files in `iznik-nuxt3/modtools/components/`) | - | D | iznik-nuxt3/modtools |
| 5 | Remove the menu, after prototype feedback (needs Edward); old pages reachable by URL and from rows; redirects; docs and e2e for each role's landing | 2, 3, 4 | B | iznik-nuxt3/modtools, docs, iznik-nuxt3/tests |

Tracks A, C and D can start together once task 1's role call exists for C; B follows A.

## Acceptance

- A moderator with one role signs in and sees the list, not a menu, behind the flag; the first rows are held chat messages if any exist. Checked with a fixture day of data covering every class, in the order listed.
- Two items in the same class, one inside the moderator's travel-time area and one outside, appear in that order; with "Everywhere" selected both are present.
- A Support-only or SysAdmin-only person sees no moderation rows and no moderation navigation.
- A person with two roles can switch and the choice is remembered.
- A checklist in the PR lists each old page and the row or link that reaches it.
- On a 375 px wide screen every row action is a tap target of at least 44 px and the page does not scroll sideways (screenshot).
- A moderator with no location set is asked once and the list still works before they answer.
- No new Mapbox call is made to place a moderator.

## Review burden

- PRs: 5 (task 5 only after prototype feedback)
- Each UI PR carries: screenshots or a walkthrough video, on phone and desktop
- Each migration PR carries: raw production SQL in the description (only if a role flag or saved preference needs a column, decided by the open questions)
- Docs page(s) to add or update, with `covers:`: `docs/moderators/running-your-community.md` or the landing page chosen, covering `iznik-nuxt3/modtools/layouts/default.vue`; a `docs/developers/reference/` page for the feed endpoint and role resolution

## Out of scope

- Changing moderation permissions or what any role may do.
- The Nuxt UI migration itself (`plans/active/2026-07-30-nuxt-ui-scoping.md`).
- Member-site changes.
- Any per-community setting.

## Related plans

- `plans/active/2026-07-30-nuxt-ui-scoping.md` - linked; the look question above decides whether it starts here.
- `plans/token-burn/finance-dashboard.md` - the Finance view is where that dashboard would live.
