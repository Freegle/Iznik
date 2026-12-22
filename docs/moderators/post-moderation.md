---
last_reviewed: 2026-12-22
owner: Freegle dev team
covers:
  - iznik-nuxt3/modtools/components/ModAutomodLine.vue
  - iznik-nuxt3/modtools/components/ModAutomodModal.vue
  - iznik-nuxt3/modtools/components/ModHelpPending.vue
  - iznik-nuxt3/modtools/components/ModHelpApproved.vue
  - iznik-nuxt3/modtools/components/ModHelpCheck.vue
  - iznik-nuxt3/modtools/components/ModSysAdminAutomod.vue
  - iznik-nuxt3/modtools/components/ModSysAdminModerationStats.vue
  - iznik-nuxt3/modtools/components/ModMessage*.vue
  - iznik-nuxt3/modtools/components/ModGroupSelect.vue
  - iznik-nuxt3/modtools/components/ModMenuItemLeft.vue
  - iznik-nuxt3/modtools/components/ModSysAdminRipplingAnalytics.vue
  - iznik-nuxt3/modtools/composables/useAutoapproveTrial.js
  - iznik-nuxt3/modtools/composables/useModMessages.js
  - iznik-nuxt3/modtools/layouts/default.vue
  - iznik-nuxt3/modtools/pages/messages/check/**
  - iznik-nuxt3/stores/message.js
  - iznik-nuxt3/api/MessageAPI.js
  - iznik-server-go/message/autoapproveat.go
  - iznik-server-go/message/markchecked.go
  - iznik-server-go/message/message_list.go
  - iznik-server-go/session/session.go
  - iznik-server-go/automod/**
  - iznik-server-go/utils/autoapprovetrial.go
  - iznik-server-go/utils/automod.go
  - iznik-batch/app/Services/AutoApproveCleanService.php
  - iznik-batch/app/Services/Automod/**
  - automod/chart.json
  # cross-stack behaviour tests (change when the behaviour changes)
  - iznik-server-go/test/autoapprove_countdown_test.go
  - iznik-server-go/test/automod_test.go
  - iznik-batch/tests/Unit/Services/AutoApproveCleanServiceTest.php
  - iznik-batch/tests/Unit/Services/Automod/**
---

# Post-Moderation (Auto-Approve) - What It Is, Honestly

> **Current reference document.** This is the single description of post-moderation:
> the problem it tries to solve, what it does, the case for and against, the risks and
> what bounds them, and what changes for moderators and for members. It replaces the
> earlier root-level moderator guide and the earned-reach design note. How it interacts
> with rippling out is summarised here and covered from the rippling side in
> [rippling-out.md](rippling-out.md) (moderators) and
> [../members/rippling-out.md](../members/rippling-out.md) (members).
>
> **Status: built, switched off.** Nothing changes on any community until it is
> deliberately switched on - the plan is a small number of volunteer trial groups with
> published error rates, and the decision to go further rests with the Board.
>
> Worth being precise about who chooses, because two different things are easily
> confused: **which communities post-moderation runs on is set centrally** (a master
> switch, plus a list of named communities for the trial phase), and **a community has
> no setting of its own to opt out of it**. The trial runs on volunteer communities
> because they volunteered, not because each community holds a switch. What each
> community does control is covered under "What changes for moderators". This was
> discussed at length by moderators in
> [Evolution of our approach](https://discourse.ilovefreegle.org/t/evolution-of-our-approach-improving-the-freegle-experience/9620);
> the objections raised there shaped what was built, and this document tries to state
> plainly which of them the design answers and which it does not.

---

## The problem it tries to solve

Most members have never been given an explicit posting status. Their posts sit in
Pending until a moderator acts, or until the 48-hour fallback publishes them anyway.
In practice around 97% of those posts are approved unchanged - the queue is mostly
rubber-stamping - but each post still waits, typically for hours, during the window
when interest in it would have been highest. Meanwhile roughly half of all Freegle
posts already publish with no human look at all (trusted members, unmoderated members,
and the 48-hour fallback), so pre-moderation is already partial, not the universal
safety net it feels like.

The cost of the wait is real: a freegler posts an offer, gets no visible result for
hours, and the moment of engagement passes. The cost of the rubber-stamping is also
real: volunteer attention is spent confirming the overwhelming majority of fine posts
instead of examining the small minority that need judgement.

Post-moderation flips the order for the clean majority: **publish first, review after**,
with the review effort concentrated on posts that show any reason for caution.

## What it does

Where it is running (see the status note above - centrally switched on, during the trial
for named communities only):

- A post from an **auto-moderated member** (no explicit posting status) that
  **automated review approves** goes live by itself after a short delay - **20 minutes**,
  the same for every community, counted from automated review's decision (normally a
  minute or two after the post arrives, so the countdown you see starts then rather than
  at the moment of posting). Automated review is a flowchart of plain questions, set
  out in "Automated review" below. Anything it is unsure about stays in Pending for you.
- It does **not** go live automatically if there is any **danger signal**: a moderator
  note on the member, a microvolunteer rejection, a negative moderation action in the
  last 90 days (that window is configurable), a known or suspected spammer record (spam
  on any community blocks approval on all of them), or an outstanding membership review.
  These are the first questions on the flowchart. Those posts stay in Pending for a
  human, exactly as now.
- It does **not** go live automatically either while a moderator of another community the
  post is on has sent it back to Pending and nobody has approved it there since, or once
  the member has marked it taken or received, or its deadline has passed.
- Members you have explicitly set to **Moderated** or **Prohibited** are completely
  untouched - their posts always wait for you.
- A configurable **quality sample** of otherwise-clean posts is held back in Pending
  for a human verdict, so there is always a control group to measure the automation
  against.
- Moderators oversee auto-published posts **after** they are live, from a dedicated
  Check queue (see "What changes for moderators"), and can pull one back with one click.
- The **error rate** - how often an auto-published post later needed a moderator to
  step in - is measured continuously, and is the yardstick for widening, holding or
  reversing the rollout.

### How it works with rippling out

A post that auto-published has not had a human look, so it is not allowed to spread
network-wide unchecked. When the companion "earned reach" switch is on:

- A freshly auto-published post waits about **an hour** before it starts rippling at
  all, giving its home community first look.
- After that, **reach is earned by clean exposure**: spreading into each additional
  community requires that a number of members (five per community, by default) have
  already seen the post with nobody objecting. Views accumulate naturally as people
  browse, so a normal post earns its spread simply by being seen; a post nobody is
  seeing stays local.
- **One complaint pauses all further spread** - a member reporting the post to the mods,
  or a microvolunteer rejecting it. Pausing means the post's visible reach area stops
  growing too, not just its community placements: nobody new starts seeing it in
  browse, search or emails while it is paused. What it has already reached stays put.
- **A human look settles it**: a moderator checking the post lifts the hold entirely.
  Pulling it back sends it to Pending and pauses its spreading until a moderator decides:
  approving it again lets it carry on, and rejecting it ends it. Two different
  microvolunteers approving the post count as a human look too, as long as no
  microvolunteer has rejected it.
- **Posts a moderator approved by hand are exempt** - they have had their human look
  and ripple normally.

Requiring active reviewer sign-off for every community was considered and dropped:
review capacity could never keep pace with post volume, so it would have quietly
stopped rippling for most posts. Passive exposure with a complaint brake scales;
active ratification does not.

## What a community NOT taking part still sees

ModTools looks as it did before post-moderation: no countdown on Pending, no Check queue
or badge, no post-moderation help text, and no automated review line or its explanation.
The one change you will see on every community is how the notices on a pending post are
drawn (flagged words, no location, a bulk clearance and the like): they were made
consistent, with the same colours for the same seriousness, and the two notices about a
missing location became one. Their wording and the buttons beside them are otherwise
unchanged. Three effects reach a community that is not in the trial:

- **Posts from participating communities can ripple in.** This is the substantive one.
  A post that auto-published on a trial community, with no human look, can spread to
  yours - it is the hold on spreading, not your moderation settings, that governs how
  far and how fast (see above: an hour's head start, spread earned by clean exposure,
  any complaint freezing it, a moderator look settling it). If you reject the copy on
  your community, that removes it from your area exactly as any secondary rejection
  does. The hold applies only to a post that published itself on a community in the
  trial. A post that started on a community outside the trial is not held or capped.
- **A post pulled back from Check can come back to your queue.** If a moderator of a
  trial community pulls a post back, a copy of it on your community that none of your
  moderators has approved or checked goes back to your Pending queue too, with the
  note "A moderator moved this post back to pending for review." It is what Back to
  Pending does from any community. A copy one of you has approved or checked stays live.
- **Approve on a copy that is already live is refused.** Clicking Approve on a post that
  went live a moment earlier, or that another moderator just approved, now answers "no
  longer pending" and does nothing. It used to approve a second time, which logged a
  second approval, told the poster again and could send a second alert. It is a safety
  fix on every community, not part of the trial.

What does **not** cross over: no member of yours starts auto-publishing because a
neighbouring community joined the trial. Whether a post auto-publishes is decided by the
community it was posted to.

The trial analytics (error rate, quality sample, time paused waiting for a moderator) are network-wide
figures under SysAdmin, so ordinary moderators - in or out of the trial - do not see
them unless they are published (see "Remaining problems").

## The case for (pros)

- **Posts move when interest is highest.** The first hour or two is when an offer gets
  its replies; a multi-hour Pending wait spends that window on a queue.
- **Volunteer attention goes where judgement is needed.** The ~3% of posts with a
  reason for caution still get a human; the ~97% that were being approved unchanged
  stop consuming clicks.
- **More safeguards than the existing instant tiers.** Trusted and unmoderated members
  already publish with no delay, no danger-signal check, and (until now) no oversight
  queue. The auto-moderated path gets all three.
- **It is measured, not asserted.** Error rate, quality-sample comparison, and
  time paused waiting for a moderator are all tracked from day one, so the trial produces numbers rather
  than anecdotes.
- **It is reversible.** Dark by default, per-group trial list, a master switch that can
  be turned off again, and no change to what members or moderators see on a community
  outside the trial, apart from the effects listed in "What a community NOT taking part
  still sees".
- **One consistent member experience** network-wide once rolled out, rather than a
  patchwork of moderation models per community.

## The case against (cons)

- **A bad post that passes the filters is publicly visible until someone acts.**
  Pre-moderation would have caught it before anyone saw it. This is the fundamental
  trade, and it cannot be argued away - only bounded.
- **Vague-but-harmless rubbish goes live.** "Any", "Pond fish", incoherent one-word
  posts - no filter or danger signal catches these, and under post-moderation some
  will publish that a moderator would have queried in Pending. This is the weakest
  spot in the design.
- **A first-time bad actor with a clean record gets one post live for a while.** The
  danger signals are history-based; someone with no history has no signals.
- **The moderator role changes,** from gatekeeper to overseer. Some moderators object
  in principle, find the work less meaningful, or have said they would resign over it.
  People quitting is a real cost, already partly realised in the consultation thread.
- **The most permissive decision in the chain governs what reaches you.** Communities
  genuinely differ on what they allow, and rippling carries a post outwards from wherever
  it was published - so a post nobody queried locally, or one a single moderator
  elsewhere was happy with, can land on a community that would have handled it
  differently. Your response is limited to your own copy. See "different communities
  allow different posts" below; this is probably the sharpest practical objection.
- **A community cannot opt out.** Whether post-moderation applies is decided centrally,
  not community by community: during the trial it runs on the communities chosen for it,
  and the intent beyond the trial is that it becomes how Freegle works everywhere, so
  members get one consistent experience rather than a patchwork. Every explicit member
  posting status is honoured absolutely - but the wait before a post publishes itself and
  the size of the quality sample are the same everywhere, and there is no setting that
  turns the feature off locally. Local autonomy
  is deliberately narrowed here, and that should be said plainly rather than softened.

## Risks and what bounds them

| Risk | What bounds it |
|---|---|
| Dangerous content goes live (safeguarding, personal data, illegal items) | The automated content checks still run **before** publication for every post, exactly as today; anything flagged stays in Pending. The gap is content dangerous in ways no filter recognises - which already reaches the board today via the roughly half of posts that publish instantly. |
| A bad post is seen before a moderator can act | The delay (20 minutes from automated review's decision, the same for every community) keeps it in Pending first; opening the Pending queue holds everything on it for at least 10 more minutes; the oversight queues make it findable once live; Pull back takes it off the live site. |
| A bad post spreads to neighbouring communities | The hold on spreading: about an hour before any rippling, exposure-earned spread after that, and any single complaint freezes further spread - including the visible reach area - until a moderator looks. Bounded, not sealed: the exposure it requires can be manufactured with a few accounts (below), and the ceiling is however far rippling would have carried the post anyway. |
| Someone games the hold to spread their own post | Needs several distinct accounts rather than repeat views, and at best restores the spread the post would have had with no hold at all - so it buys speed, not extra reach. |
| Someone uses the hold to stall other people's posts | One objection pauses a post until a moderator looks, so it is cheap to abuse - but it only pauses spread (nothing is hidden or removed), and the objection lands in the mod queue, so it is visible rather than silent. |
| Scammers exploit the automatic path | Known and suspected spammer records veto auto-approval everywhere; a Spam-collection post on any community blocks all of them; a negative moderation action in the last 90 days vetoes it; each caught post creates the history that stops the next one. |
| The moderators-know-their-members knowledge is lost | A moderator note on a member keeps their posts in Pending (any note, from any community - see the surprises section, which cuts both ways). Explicit Moderated/Prohibited statuses always win. The judgement calls stay human; only the rubber-stamping is automated. |
| The automation is worse than believed | The quality sample is a continuously-running control group, and the error rate is computed from day one. If auto-published posts need intervention more often than the held-back sample suggests is tolerable, the numbers show it and the switch comes off. |
| The rollout itself goes wrong | Nothing changes until switched on; the trial list limits it to volunteer communities; success and failure criteria are meant to be stated before the trial starts, not after. |

## Gaming, abuse, and things that will surprise you

Worth setting out plainly, because most of these are consequences of deliberate design
choices rather than oversights - but they are the sort of thing that is much worse to
discover in the wild than to be told in advance.

### The two ways the hold can be played

- **Manufacturing approval (making a post spread faster).** Reach is earned by distinct
  members having seen the post, and "seen" means it passed through their browse list -
  not that anyone deliberately examined it. So the votes of confidence are cheap:
  somebody with a handful of accounts, or a few willing friends, can clear the exposure
  bar for their own post. Two things bound it: it needs *distinct accounts*, not repeat
  views, and the worst outcome is that the post spreads at the speed it would have
  spread at anyway if the hold did not exist - the hold can only ever slow a post down,
  never carry it further than rippling would have.
- **Freezing a post (stopping it spreading).** The brake is deliberately cheap: **one**
  message to a mod team referencing the post, or **one** microvolunteer rejection,
  pauses all further spread until a moderator looks. That asymmetry - five quiet views
  to go forward, one objection to stop - is the intended safety bias, but it does mean a
  single member can stall any auto-published post, including maliciously. What limits
  the damage: it only pauses spread (nothing is hidden or deleted, and everyone who
  could already see the post still can), the objection itself arrives in your mod queue
  so it is not silent, and your check releases it.

### The big one: different communities allow different posts

Moderators do not all draw the line in the same place, and they are not meant to - rules
about kerbside collections, bulk clearances, part-worn goods, business-ish offers, what
counts as free, and how much benefit of the doubt a vague post gets are genuinely local.
Rippling already means a post approved by one team can appear on another's community.
Post-moderation sharpens that in a way worth being blunt about:

- **The standard that governs what reaches you is the standard of wherever the post
  started** - and where post-moderation is on, that may be **no human standard at all**,
  just the automated checks plus enough quiet views. A post your team would have queried
  in Pending can arrive on your community already live, because the community it was
  posted to never queried it.
- **One moderator's "fine" unlocks it for everybody.** The hold asks whether *any* human
  has looked, so a check by a moderator of any community the post has reached - including
  one it merely rippled into, whose local rules differ from yours - lifts the hold and
  lets it spread onwards everywhere. So do two microvolunteers approving it.
- **Your disagreement only trims your own patch.** Rejecting a rippled-in post removes it
  from your area and nowhere else. You cannot apply your community's standard to the
  post generally, only locally - which is existing rippling behaviour, but it matters
  more once fewer posts have been through anyone's Pending queue.

None of this is accidental: a single network-wide experience is the stated aim, and a
patchwork of standards is what it is trading away. But the practical effect is that the
**most permissive decision in the chain wins**, and the honest summary is that your
community will see posts you would not have approved, more often than it does today.
The levers you keep are local: reject your copy, keep specific members moderated, and
write notes.

### Things that will surprise moderators

- **"Reporting" is broader than the Report button.** Any message from a **member** to a
  mod team that references a particular post counts as an objection - including messages
  never meant as complaints ("is this one still going?"). Messages from the mod side of
  that conversation do not count, so discussing a post with a member is safe; but a
  member raising it in any wording will pause its spread until someone checks it.
- **Any moderator's check lifts the hold for the whole post, everywhere.** The hold
  asks "has any human looked at this post?", not "has this community's moderator looked
  at it". A moderator of a community the post merely rippled into can clear it - after
  which it spreads normally for everyone. That is intentional (one human look is one
  human look) but it is a wider authority than it appears.
- **Two microvolunteers can clear a post as well.** When two different members approve
  a post through microvolunteering and nobody has rejected it, it counts as looked at:
  it leaves the Check queue and the hold is lifted. Only votes from members who could
  have been offered the post count: they have belonged to the community for at least a
  week, the community has microvolunteering on for approved posts, their trust level
  is not Declined or Excluded, the vote was cast on the day the post arrived, and the
  copy is not an autorepost. Only a live copy is stamped, never one that is Pending.
  A rejection afterwards puts it back in the queue, and so does an edit by the poster,
  which also discards the votes cast on the old text. A moderator's own check is never
  undone by a rejection or an edit.
- **A paused post does not say so.** There is no badge on the post, and no queue of
  "posts frozen awaiting review" - only the aggregate figures on the SysAdmin page. If a
  member asks why their post seems stuck locally, nothing in ModTools will tell you it
  is on hold.
- **Any moderator note turns off auto-approval for that member - everywhere, for good.**
  This one deserves emphasis, because many teams use notes as an **information** store
  rather than a warning: "collects after 6pm", "has a van", "please text rather than
  ring", "lovely, gave away a sofa last month". The danger-signal check does not read
  the note or judge its tone - it only asks whether one exists - so every one of those
  members keeps waiting for a human indefinitely. Two consequences worth knowing:
  - On a team that notes people routinely, auto-approve will hardly ever fire. The
    feature will look broken rather than switched on, and the difference is invisible
    unless you know this rule.
  - **The check is not scoped to your community.** A note written by *any* community's
    moderators - about anything, however friendly - suppresses auto-approval for that
    member on *every* community. So a note-heavy team quietly makes its members'
    posts wait everywhere else too.

  Safe by default, and deliberately so, but it also means the members who do
  auto-publish are "the ones nobody has ever written anything about", which is not the
  same as "the ones nobody has concerns about". Whether the check should look only at
  notes on your own community, or at what a note actually says, is a real design
  question the trial should settle rather than assume.
- **Having the Pending queue open delays auto-approval.** Each load pushes every pending
  post on the trial communities it lists at least 10 minutes further out. That is the
  intended guarantee, but it means a page left open on a second screen quietly holds posts
  back.
- **Pulling back a rippled-in copy is not done from the Check queue.** Pull back only ever
  applies to a post's own community. A bad post that rippled in is rejected the ordinary
  way, which trims it from your area alone.

### Things that will surprise members

- **A post can be live but not yet in Nearby.** For its first hour an auto-published
  post is on its community's page and in emails but not in the Nearby feed, so a poster
  checking "is it showing?" from the default view may not find it.
- **Reporting a post appears to do nothing.** It quietly freezes the post's spread; the
  member sees no acknowledgement of that and the post stays visible where it already is.
- **Nobody is told whether a human approved their post.** There is no visible difference
  between a mod-approved and an auto-published post, and a post pulled back afterwards
  behaves exactly like one rejected from Pending.

## Remaining problems, stated plainly

These are known and not fully solved:

- **The trial measures an unrepresentative population.** Because any moderator note
  anywhere vetoes auto-approval (see above), and note-writing habits vary enormously
  between teams, the posts that actually auto-publish are skewed towards members nobody
  has ever written about. A low error rate in the trial may partly reflect that
  selection rather than the automation being sound - worth stating alongside the
  numbers rather than discovering later.
- **The trial numbers live under SysAdmin,** which ordinary moderators cannot see.
  Trial results have to be actively published to moderators (on Discourse); "it's
  available" is not true for the people being asked to trust it. Widening access to
  that page is a fair ask and has not been done.
- **A post inside its one-hour rippling hold is not yet in the reach-based Nearby
  browse feed.** It is live on its own community's page and in "All my communities",
  and its community's email digests (immediate and daily) go out as normal - but the
  Nearby feed (and the search that mirrors it) only picks the post up once the post
  starts to spread. For that first hour an auto-published post is less visible than a
  mod-approved one.
- **The paused-time figures count pauses, not the first hour.** The SysAdmin panel
  shows time posts spent paused by the hold on spreading; the fixed one-hour wait
  before spreading starts is not included in those figures.
- **The hold lifts for a whole stretch of spreading at once.** If the next stretch
  of spread would add three communities, the post waits until it has enough views to
  cover all three; it does not trickle into them one at a time.
- **A flag is deliberately crude** (see "Gaming, abuse and surprises"): any message from
  a member to a mod team referencing the post counts, so innocent messages pause posts.
  Conservative by design - a false pause costs a delay, a false pass spreads a bad post -
  but it is also the cheapest available way to stall someone else's post.
- **A paused post is not visible as paused anywhere per-post.** Only the SysAdmin
  aggregate shows how much is being held; there is no queue of posts on hold and no badge,
  so a moderator cannot see that a particular post is waiting on them.
- **"Seen" is not "scrutinised".** Views are counted from anyone whose browse list the
  post passed through, with no check that they are near enough to collect the item or
  that they read it. A post can therefore earn its spread from people who were never
  going to act on it, and the crowd signal is weaker than "five people vouched for it"
  sounds. Tightening it (in-reach viewers only, dwell time, trusted accounts) is a
  known lever that is not built.
- **Wanted-versus-offer error rates may differ,** and restricting auto-approve by
  post type (Offers first) is an obvious lever that is **not built**. The analytics
  split exists so the trial can show whether it is needed.
- **Fastest-finger-first.** Faster publication rewards quick responders, and leaning
  on moderation delay to blunt that was always indirect. A better fairness mechanism
  (for example a short reply-gathering window before the offerer chooses) deserves
  designing in its own right; it is not part of this change.

## What changes for moderators, and where you see it

- **Pending** is still the full queue, and you can still stop anything before it goes
  live. New on each post that is on the auto-approve path: a **live countdown** to
  when it will publish (muted "~Nh" when far off, a yellow badge of minutes and seconds
  inside the last hour). Posts that are not going to auto-approve (suspect, spam, held,
  sampled for quality, or not approved by automated review) show no countdown, and nor
  does a copy that rippled in and was pulled back, is held by its home community, has
  been taken, or has no Approved copy on the community it started on. A
  community outside the trial never shows one. When the countdown belongs to another
  community the post is on, it says which ("(on Little Hampton)"). Hold the pointer over
  it for the reminder that opening the list puts it back up to 10 minutes. Once the time
  has passed it reads "Auto-approving..." for up to three minutes and then goes: a post
  still waiting after that was held back for a reason the card cannot show.
- **Opening Pending guarantees you a look.** Every post on the queue gets at least 10
  more minutes before it can auto-approve, extended each time you load the page.
  Nothing publishes out from under you while you are reading it. The 48-hour sweep
  honours the same pause, but a post stops being extended once it is 48 hours old, so
  a page left open cannot hold a post back for ever.

  ![The Pending queue on a community in the trial: the help box, and automated review's line on a post it is holding](assets/pending.png)
- **One oversight queue, Check**, sits under Approved in the menu, indented and joined
  to it by a small line, because it is a slice of Approved. It appears only if you
  moderate a community in the trial.
  It lists the posts that went live by themselves via automated review and that
  nobody has looked at yet. It shows a blue count of what you have not yet looked at.
  Each post has **Checked**, which clears that post, and the page has **Mark these as
  checked** for every post listed: it asks first, naming how many, and never marks a
  post further down the queue that you have not seen. The community choice lists only
  communities in the trial, and if the one you last picked has nothing to check while
  others do, the page says so and offers to show them all. Posts age out after **7
  days** so the queue never piles up. Posts that merely rippled in from another community do not appear -
  overseeing those belongs to the community they were posted on. Posts from trusted
  members go straight to Approved and are not listed here. A post that two
  microvolunteers have approved drops out of Check by itself, and comes back if a
  microvolunteer then rejects it. A post you approve on another of your communities
  drops out too: you have looked at it, so your own self-published copy of it is marked
  checked. One you reject or delete there stays in Check here, where somebody still has to
  decide about it.
- **Microvolunteers are asked about these posts first.** While a post is still inside
  its 20-minute wait, it goes to the front of the microvolunteer review queue, and the
  "could you review this" notification says how long there is before it goes live.
  Only members with a Moderate or higher trust level are offered pending posts, and only
  on communities with microvolunteering switched on.

  ![The Check queue: posts that published themselves, waiting for a look](assets/check.png)
- **Pull back**, on a post in the Check queue, takes a live post off the site and puts
  it back in Pending, held by you. It asks first, because it takes the post down. The card
  turns into an ordinary Pending card where it is, so you approve, edit or reject it with
  the usual buttons and standard messages without going to find it again. This is Back to
  Pending, the same as on any approved post: a copy on another community that none of its
  moderators has approved or checked goes back to that community's own Pending queue too,
  with the note "A moderator moved this post back to pending for review.", and a copy one
  of them has approved or checked stays live. Nothing is withdrawn from a neighbouring
  community and nothing is blocked. Spreading is paused until you decide: approve the post
  again and it carries on spreading, reject it and spreading ends. The member is not told. It is
  recorded as a hold and counts towards the error rate; what you then do records the
  decision, so a post you approve does not count against the member, and one you reject
  becomes a danger signal on their next post. The Pending card you get back behaves like
  any other: if the post is also waiting on other communities you moderate, its Approve and
  Reject act on every one of those copies at once, as the card says, unless you switch that
  off on the card. Pull back is only offered on a copy that published itself here; a copy a
  moderator approved by hand, or one that rippled in, is not pulled back from Check. If the
  post had changed since you loaded the page (somebody else pulled it back first, say) the
  card says that nothing was pulled back and shows the post as it is now.
- **"Should not have published"** sits beside the automated review line on a post that
  went live by itself. One click records that the approval was wrong, against the
  decision itself rather than any one question, and the line changes to say it is noted,
  with an **undo** beside it for a click made by mistake. It is the quick way to say "wrong"
  when you have already dealt with the post, or when it can stay up but should still have
  waited for a moderator; Pull back is for taking the post down. It is not offered on a
  quality-check sample that nobody looked at and the 48-hour fallback published: that is the
  sample working as designed, not a mistake of automated review's.
- **Automated review's reason** appears as one short line on each post on a trial
  community - on Pending ("Automated review: holding - asks to borrow") and on Approved
  ("Auto-approved by automated review", or "Approved by a moderator - automated review
  would have held: ..."). A post that went live with no moderator and no approval from
  automated review - the 48-hour fallback, or the clock running out after a late review -
  says so: "Published without a moderator; automated review would have held: ...". A post
  the review has not reached yet says "Automated review: waiting for a decision". A post it
  approved that is not counting down (held, pulled back, edited or finished since) says so, rather
  than promising it will publish; an approved quality-check sample says it is held back for
  a moderator, and one the fallback published says that. A community that has moderators
  check every post is given no decision, and the line says "No automated review". If the
  review could not run at all (the service was down), the line says that rather than
  calling it a hold; the post simply waits for a moderator and the review retries.
  **Why?** opens the questions it asked, in order, what it answered, how sure it was, and
  the words in the post that decided it, in quotation marks when they are the member's own;
  for a review that did not run it says so and lists no questions. If one of those answers
  is wrong, **This step is wrong** records it against that question, once per moderator; a
  step you have already marked shows as noted, after a reload too, with an **undo**. Those
  marks are how the questions are corrected.

  ![Automated review's reason on a Pending post](assets/automod-line.png)

  ![Why? opened: each question in order, with the one that held the post highlighted](assets/automod-why.png)
- **Your notes and statuses matter more, not less.** A note on a member keeps their
  posts in Pending. Explicit statuses always win. If you know a reason someone needs
  a human eye, write it down.
- **Analytics** (currently SysAdmin-only, see above): where posts went, the
  error rate for the posts automated review's approve published (the 48-hour fallback
  publishes on every community, so it is counted separately and not allowed to dilute the
  trial's rate), how many of the checks were two microvolunteers rather than a moderator,
  the quality sample's verdicts against it (the share of the sampled posts a moderator
  has given a verdict on that they rejected or deleted; samples still waiting are not
  counted, so the rate does not read low while moderators catch up), and the time posts
  spent paused waiting for a moderator. The automated review panel beside it, for the last
  7, 30 or 90 days and for all trial communities or one of them: how many posts it reviewed in shadow and in
  approve mode; how many posts were pulled back from Check and how many of those a
  moderator then approved (false alarms) or rejected (real catches); how many times it
  **could not run** (the service was down, so the post waited for a moderator); how many
  it decided **late**, after the wait had already run out, so the post published with no
  countdown ever shown; the time from content check to decision, average and longest;
  for each place the flowchart ended, how often a **moderator disagreed** (a hold they
  approved, or an approval they rejected, deleted or put on hold; the poster withdrawing
  their own post does not count) and how often a **neighbour disagreed** (a copy of an
  approved post that a neighbouring community's moderator rejected, deleted or held after
  it rippled in; your own community's pull-backs are not a neighbour's); decisions where
  the service could not run, or the community has every post checked, are left out of
  those counts; the same per community (a community that ran
  in shadow and then in approve mode has a row for each, and the approve mode figure is a
  lower bound, because only a post somebody opens in Check meets a moderator), per chart
  version (so a new chart or model shows as its own row) and per day (the trend); and the
  steps moderators marked wrong, as the number of posts and the number of marks.
- **Your day-to-day habits are unchanged otherwise** - including the rippling ones:
  "out of area" is still never a reason to reject, and a post arriving from a
  neighbouring community is still the system working.

## Automated review

Automated review decides whether a post is clean enough to go live by itself. It is a
flowchart of plain questions, the same for every community, kept centrally:

1. Facts Freegle already knows, each answered from its records and shown with what was
   found: a moderator's note on the member; a member who checked or reported the post
   saying something is wrong with it; a moderator rejecting, deleting or replying to one of
   the member's posts, or writing to them, in the last 90 days; the spammer list, or a report
   for it; an open membership review; a posting status, or no membership of the community;
   no location, or a location outside the UK (the place the member gave, mapped to a
   point, never their IP address); the member's own post posted again, or a repost
   sooner than the community allows; a web or messaging link, or a blocklisted one; the
   spam checks (bulk mail, a repeated subject, a known spammer, a greeting-only post,
   image spam); another language; and, only where the community restricts personal
   details, a phone number or email address. Two are answered by the service from the
   words themselves, without asking the model: a post too long to read in full, and a
   post that speaks to the reviewer (a note to the checker, an order to ignore the
   questions or to answer no, text shaped like the model's own reply). The model reads
   the member's words, so it is not the only check on a post that tries to instruct it.
2. Questions about the words of the post, answered by an AI model that first writes down
   what it sees (the items named, any money or sale language, borrowing language,
   animals, medicines, links or codes, and for a very short post its likely meanings)
   and then answers, each question worded from Freegle's own rules: is it the same item
   as one of the member's other open posts, compared as items rather than as wording;
   does it name a specific item, or only "anything" or a category; is it about
   something other than a physical item, including codes, e-tickets and appeals to buy
   new goods; does it mention money, selling or buying in any way, even with no price
   (any mention holds, including "donations" and delivery money, except the poster
   saying they once bought it or that it was expensive, with no amount given); does it read like a sale advert or a trader's listing; a loan;
   any mention of swapping, even as one option; illegal, counterfeit or stolen; a hazardous substance;
   animals; weapons, firearms, knives; prescription medicine, non-prescription medicine
   and supplements, animal medicine; contact lenses and lens solution; alcohol,
   tobacco, vaping; tickets and vouchers; gas cylinders; and, where a concern word
   appears, whether it is really about the concern. A plain list of words that often
   signal each rule ("ono", "buyer", "borrow", a breed name) is matched in code as well:
   the model is shown them and, if it still says no, is asked that one question again on
   its own.
3. Your community's own rules decide the item questions: if your community allows loans,
   animals or alcohol, those questions are skipped and never hold a post.

It reads the words of a post and never looks at its photos, so a photo that should not be
there is for a moderator, or a member who sees it, to catch.

The first question answered "yes" holds the post in Pending with that reason; if none is,
the post is approved. It never rejects anything. Out of area is not a question: with
rippling, a post reaches the communities around it by design.

It runs in two modes, set centrally per community for the trial:

- **Shadow**: it records what it would have done on every Pending post, and changes
  nothing. You see its line and its reasons, and moderate as normal.
- **Approve-only**: a post it approves goes live after the 20-minute wait, as described
  above. A post it holds waits for you, with the reason shown.

How well it does was measured against real decisions, treating neither the model nor the
moderator as always right. Only decisions by moderators in the middle of the range were
used: over six months the median moderator rejects 1.7% of what they see, and the strictest
reject 13 to 17%, so those outside the middle half were left out. Each post was read as the
moderator saw it, because members often edit a post after it is rejected. On 516 such posts,
the review held 97% or more of the posts rejected for money, borrowing or swapping, 94% of
those rejected as not an item or for medicines, all of those rejected for animals, and 73%
of those rejected as vague. It held 13 of 300 posts moderators had approved, most of them
because they mention selling in passing ("giving away, not selling"), which it holds on
purpose. A second set from other months, never used to word the questions, gave the same
picture: 94% of rejections held and 14 of 400 approved posts. Most of the vague rejections it does not hold name an item, or apply a stricter
local rule such as one item per post. Many rejections turn on things the words of a post cannot show, such as a duplicate
or a reason the moderator did not record. That is why the facts come first, and why a
community runs in shadow before approve-only.

## What changes for members, and what they notice

- **Posting feels faster.** On a community with post-moderation on, a settled member's
  clean post is live in about 20 minutes, at any hour, rather than when a moderator is
  next at their screen. That is the entire point, and it is the main visible change.
- **Nothing marks a post as auto-approved.** Members do not see a badge, and a poster
  is not told whether a human approved their post. A post pulled back by a moderator
  behaves exactly like one rejected from Pending today.
- **Suspect posts behave exactly as now.** A member whose post trips the checks or
  carries a danger signal sees the same "your post is awaiting approval" experience
  as today.
- **Auto-published posts start local and spread as they are seen.** A member's
  auto-published post waits about an hour, then ripples outwards at the pace of its
  clean exposure. For most posts this is invisible - nearby people see it immediately
  and reach grows within hours - but it is slower to travel than a mod-approved post,
  and for its first hour it appears on its own community's page but not yet in the
  Nearby feed (see "Remaining problems").
- **Reporting a post quietly freezes its spread.** A member who reports a post will
  not see anything happen immediately - the post stays where it already is - but it
  stops reaching new people until a moderator has looked.
- **Microvolunteers** ("Does this look OK?") are drawn from within the area a post can
  reach, nearest first, so the people asked to look at a post are the ones with local
  context - and their rejection is one of the brakes on its spread.
