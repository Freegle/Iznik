# Candidate: make ChitChat useful, and tell local from national

Status: draft
Last reviewed: 2026-12-09

## Goal

ChitChat becomes the place a member goes to hear from and talk to the people around them. Today a
national argument about Freegle can sit next to "does anyone know a good plumber". Brief from
Edward, 2026-10-29. There are two parts. The first is a review of how other platforms give
members a local voice, taken seriously rather than copied. The second is a way of telling whether
a post is of local interest or a national discussion, so each goes to the people it is for.
Locality is where the poster and the repliers are, not which community a post was filed under.

The classifier looks at three things: places named in the text, the topic, and how far repliers
are from the poster once there are replies. The poster can change the suggestion. A local post
goes to the people near the poster. A national post goes to a Freegle-wide view that any member
can open. A Freegle-wide post about Freegle itself can carry a link to the relevant help page.

The platforms the review starts from, each with a different answer to "what is local":

- Front Porch Forum (daily digest per neighbourhood, human-moderated).
- Nextdoor (address-verified neighbourhoods, a radius the member can widen).
- Reddit local subreddits and Facebook groups (discovery by place name, volunteer moderators).
- Mastodon and Bluesky local timelines and feeds (opt-in, no verification).
- Civic platforms (Decidim, Consul, Pol.is), for how members talk about Freegle itself.
- Freegle's own history: the group ChitChat of the mailing-list era.

## Why it qualifies

- Token-heavy because: a structured review of about a dozen platforms, a measurement of ChitChat,
  a classifier built and backtested, and feed, composer and notification changes across the Go
  API, the site and the app, with experiments.
- Unattended because: task 2 and the code in tasks 3 and 4 need nobody; the measurement (task 1),
  the shadow run and the experiment outcome read production data and need a person with that
  access, so this is a stated weakness, not a claim of full autonomy.
- Worth it because: ChitChat is the one member-to-member space beyond a chat about an item, and
  its Nearby radius is sized to find ten posts, so a quiet area may be shown a town's chatter
  (the code allows up to 128 km; how often that happens is unmeasured, and is task 1).

## What exists today

- `iznik-server-go/newsfeed/newsfeed.go` line 123: `GetNearbyDistance` sizes the Nearby radius
  from the tenth distinct nearby post, after dropping alerts, stale posts and the member's own
  posts, with a 1 km floor and a 128 km cap. That is a density rule, not an interest rule.
  There is a Nearby and an Anywhere view and nothing between.
- `iznik-server-go/newsfeed/newsfeed.go` line 152 onward: a member with no location (latitude
  and longitude both 0) gets a distance of 0 back from `GetNearbyDistance`, and the code comment says the caller then falls back to an unfiltered feed (the caller was not traced).
- `iznik-server-go/newsfeed/convertinfo.go` line 44: `canHidePost` gates hiding. Reports are
  stored in `newsfeed_reports` (`newsfeed.go` line 1270) and queue an email (line 1293).
  Convert-to-post is in `convertinfo.go`; Who may use it: unknown.
- `iznik-server-go/newsfeed/duplicate.go`: duplicate detection against the poster's own posts.
- `iznik-server-go/isochrone/isochrone.go`: travel-time areas, used by browse.
- Nothing in `iznik-server-go/newsfeed/newsfeed.go` or the feed page changes the radius rule or
  classifies posts (checked from line 123 onward). Recent ChitChat PRs are display fixes, for
  example #2091 (link previews).
- `docs/members/your-account.md` lines 153 to 154: ChitChat is "a community discussion feed, separate from OFFER and WANTED posts" where members chat about local goings-on and ask for recommendations.
- `docs/developers/reference/ux-telemetry.md` does not mention ChitChat, and
  `iznik-batch/app/Console/Commands/Ux/WeeklyReportCommand.php` line 136 only labels the ChitChat
  pages. There is no ChitChat funnel or rollup.
- `docs/developers/reference/ux-experiments.md`: how experiments are decided, counted and kept
  or dropped.
- `plans/active/2026-09-05-chat-ai-intervention-candidates.md` is about item chats, not ChitChat.
- Unknown: posts a day, replies per post, median distance between poster and repliers, share of
  posts about Freegle itself or national matters, share with no reply. This is task 1.

## Decisions settled

- **Changes ship as experiments, each with a stated outcome.** Reason: the UX framework decides,
  counts and keeps or drops changes this way (`docs/developers/reference/ux-experiments.md`).

## Open questions for Edward

- What is ChitChat for, in one sentence, so the review and the measures have a target?
  Recommended: "where members help and hear from the people near them", with Freegle-wide
  discussion a secondary view that stays inside ChitChat.
- Is locality a travel-time area around the poster, replacing the density radius? Recommended:
  yes, "near you, however few", with "further away" as an explicit step, so a quiet area sees its
  own few posts first.
- Default travel-time band for "near you"? Recommended: 30 minutes driving, because
  `plans/token-burn/modtools-by-role.md` proposes the same band (not yet built); the isochrone
  code exists in `iznik-server-go/isochrone/isochrone.go` for browse.
- Is Near you the default view, and is Freegle-wide hidden by default? Recommended: yes to both,
  with Freegle-wide one tap away. This removes posts that members see today, so it runs only
  behind an experiment.
- Does the poster decide, with the model only suggesting? Recommended: yes. No post is
  reclassified against the poster's choice; a changed suggestion is logged as a measured error.
- Members with no location? Recommended: show Freegle-wide with a prompt to set a postcode.
- Spend on the topic model? Recommended: classify each new post once, with a monthly ceiling you
  name.
- Do notifications follow the split? Recommended: yes, behind the experiment only.
- Which outcome decides keep or drop for the first experiment? Recommended: share of posts with
  a reply within 24 hours, from someone within the band.

## External prerequisites

- [ ] A data extract of ChitChat posts, replies and locations, taken by a person with production
  access. Tasks 1 to 3 need it for numbers, the backtest and the shadow run. Not in hand.
- [ ] A person with production access to read the experiment results for task 5, some weeks after
  task 4 ships. Not in hand.
- [x] The review reads public material and needs nothing outside the repository.

## Tasks

| # | Task | Depends on | Parallel track | Touches |
|---|------|-----------|----------------|---------|
| 1 | ChitChat telemetry funnel and rollup; measurement script, with its output in the PR body | - | A | iznik-batch, iznik-server-go/ux, docs |
| 2 | The platform review: locality rule, moderation load, what made people help or leave; one report and its docs | - | B | docs |
| 3 | Classifier: place resolution, topic model with reasons, reply-distance truth, backtest, shadow run, composer suggestion and log of changes | 1 | C | iznik-server-go/newsfeed, iznik-batch |
| 4 | Feed and notifications on the travel-time area, a Freegle-wide view, behind an experiment switch | 3 | D | iznik-server-go/newsfeed, iznik-nuxt3, app |
| 5 | Experiments: the first on the agreed outcome, then one from the review; member guide updated | 4, 2 | A | ux experiments, docs/members |

Tasks 1 and 2 need no answers. Task 3 onward waits on the answers to the questions above.

## Acceptance

- The measurement output in task 1's PR answers the unknowns above with numbers, and a ChitChat
  funnel appears in the UX telemetry.
- The review report says, per platform, what the locality rule was, what it needed in moderation,
  and what the evidence says it did to helping and to leaving, with sources.
- On the backtest the suggestion matches reply distance at least at the rate the PR states, and
  the PR says why that rate is enough. The composer shows the suggestion with a one-tap change.
- On a phone, with the experiment on, a member in a quiet area sees their own area's posts first,
  however few, and Freegle-wide is one tap away.
- A member with no replies yet is shown their own area first.
- A member with no location sees what the answer to the no-location question says.
- Notifications follow the split, as agreed in the open questions.
- The first experiment's outcome is read against the threshold the PR names before it starts.

## Review burden

- PRs: 5
- Each UI PR carries: screenshots or a walkthrough video of the composer suggestion and the two
  views, on a phone
- Each migration PR carries: raw production SQL in the description (classification and
  suggestion-change columns on newsfeed)
- Docs page(s) to add or update, with `covers:`: a developer reference page for ChitChat (there is
  none), the members' guide, the telemetry page

## Out of scope

- Item chats and the chat intervention candidates.
- Moderation tooling for ChitChat beyond what the split needs.
- Any per-community setting, or a separate ChitChat feed for each community.

## Related plans

- `plans/token-burn/modtools-by-role.md` - linked: shares the travel-time area idea (not built).
- `plans/active/2026-09-05-chat-ai-intervention-candidates.md` - linked: the intervention pattern,
  for item chats.
