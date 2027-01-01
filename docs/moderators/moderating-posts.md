---
last_reviewed: 2026-12-31
owner: Freegle dev team
covers:
  - iznik-nuxt3/modtools/pages/messages/**
  - iznik-nuxt3/modtools/components/ModMessage*.vue
  - iznik-nuxt3/modtools/components/ModStdMessageModal.vue
  - iznik-nuxt3/modtools/components/ModStdMessageSegments.vue
  - iznik-nuxt3/modtools/utils/stdMessageDirectives.js
  - iznik-nuxt3/modtools/composables/multiGroupModeration.js
  # cross-stack behaviour tests (change when the behaviour changes)
  - iznik-nuxt3/tests/e2e/test-modtools-pending-messages.spec.js
  - iznik-nuxt3/tests/e2e/test-modtools-edits.spec.js
  - iznik-server-go/test/modtools_edits_rippled_in_test.go
  - iznik-server-go/test/modmessaging_test.go
  - iznik-server-go/test/microvolunteering_report_eligibility_test.go
  - iznik-server-go/test/message_edit_and_message_test.go
  - iznik-nuxt3/tests/e2e/test-modtools-edit-message.spec.js
  - iznik-server-go/test/modtools_searchmemb_test.go
  - iznik-server-go/test/search_by_msgid_moderated_test.go
  - iznik-server-go/test/multigroup_moderation_test.go
  - iznik-batch/tests/Unit/Services/Ripple/**
---

# Moderating posts

Approving and tidying members' posts is the heart of moderation. This guide covers the
queues, the actions, why posts get held, and how reports work.

## The pending queue

![The pending queue](assets/pending.png)

**Messages > Pending** (`/messages/pending`) is where posts waiting for a decision
appear, for the community (or all your communities) you have selected.

The dropdown at the top of the page remembers what you picked, on that browser, and
applies it again next time. The **Pending** count in the menu, on the other hand, counts
posts across every community you moderate, each post once however many of your communities
it is waiting on. The count beside each community in the dropdown counts the posts waiting
on that community, so a post waiting on three of your communities adds one to each of them
but one to the menu. The menu and the page can disagree: if the community you
picked is quiet, the page is empty while the menu still shows a count. When that happens
the page says so, names the community it is filtered to, and offers a button to go back
to all your communities, which also clears the remembered choice.

For each post you can:

- **Approve** it, so it goes live and reaches members.
- **Reject** it, with a friendly standard message explaining why.
- **Edit** it inline - fix the subject, description, item, location, photos or post type,
  or move it to another community. For a well-formed OFFER or WANTED, editing the item and
  location rebuilds the subject automatically.
- **Hold** it, which locks it to you so another moderator does not act on it at the same
  time. Release it when you are done. The lock is enforced: while you hold a post, another
  moderator who tries to approve, reject, delete or spam it is told you are holding it and
  the action does not happen. If they need to act anyway - say you are away - they can
  **Release** it first, which is always allowed. A hold applies only to the copy on the community you are
  moderating, and only while that copy is still pending: holding a rippled post does not
  lock its copies on other communities, and an approved copy is never shown as held.

  A hold applies to **your community's copy of the post, not the post everywhere**. A post
  that has rippled out to neighbouring communities has a separate copy on each, and each
  community moderates its own: holding it on yours does not lock, hide the buttons for, or
  remove from anyone else's pending count the copy on theirs. If you moderate several
  communities the same post reached, you will see it held only on the one where the hold
  was placed. The buttons you see describe your community's copy in the same way: a post
  already live on yours does not show the Pending actions just because a neighbouring
  community's copy is still waiting, and a Delete on a copy that is no longer pending is
  refused with a message saying so rather than reported as done. An Approve on a copy that
  is no longer pending (already approved, rejected or withdrawn by the poster) does nothing
  and says so, so a second click or a stale page cannot put it live again.

  A post held by another volunteer shows a "Held by" banner and no action buttons. To keep
  those out of the way, turn on **Hide held posts** at the top of the Pending page. It hides
  every held post, including ones you hold yourself, and the page says how many are hidden
  ("3 held posts hidden"). The switch is off by default and your choice is remembered in your
  browser. It does not change the count on the Pending badge.
- **Delete** or **Delete as Spam** (on your own community's posts). For one that rippled in,
  **Reject** takes it off your community quietly while it is pending, and **Delete** once it is live.

### A post pending on several of your communities

If you moderate several neighbouring communities, the same post can be waiting on more than
one of them - the communities it was posted to, and the ones it rippled into whose own rules
held it. You see it once, and the card says **Pending on N of your communities**, with the
communities listed.

**Approve**, **Reject** and **Delete**, including a standard message that approves, rejects
or deletes, then act on all of them in one go. You do not have to approve the same post once
per community, and it does not come back for the next one. The member is told once, not once
per community: if they are to get a message at all, it comes from the community you are
looking at. A switch on the card narrows the buttons to just the community you are looking
at, if you want to decide one community at a time.

Some copies are left alone, and the card names them:

- A copy **held by another volunteer** is theirs to decide. It keeps its hold and stays in
  pending.
- A copy that rippled in and is **waiting for its home community** (the home community sent
  the post back to pending) cannot be approved until they approve theirs. If you also
  moderate the home community and are approving its copy too, the waiting copies are
  approved along with it.

**Hold**, **Release** and **Delete as Spam** always act on the community you are looking at.

If a post only breaks a small rule, prefer **editing it with a note** over rejecting it.
Reject only for the core rules: a post must be **free** and **legal**.

Posts left unmoderated auto-approve after a period (historically around 48 hours) so a
community keeps running through gaps in cover. You can put reliably well-behaved members
onto immediate posting so their posts do not queue at all (see below).

This applies to TrashNothing posts too, including ones the poster did not address to your
community. A TrashNothing poster has a membership of the community their post was placed
on, so a post flagged by the content check and left alone goes live about 49 hours after
that membership was added, like any other member's. If you do not want it live, approve
or delete it before then. Details are in [TrashNothing](../developers/reference/trashnothing.md#posts-nobody-chose-unaddressed-tn-posts).

## Why a post is held or flagged

ModTools tells you *why* a post needs a look, right on the post:

- **Automated spam checks** add a reason explaining a likely problem.
- **Worry words** flag posts mentioning regulated, reportable or otherwise sensitive
  content, or specific keywords, so you can check them.
- **The member's posting status.** A member can be **Moderated** (every post needs
  approval - typical for new or flagged members) or **blocked from posting**. A moderated
  member's posts arrive here; a blocked member's Approve button is disabled. Somebody who is not a
  member of your community, because they have left, say, has no posting status for you to change,
  and ModTools says so beside their name.
- **Duplicate and cross-post detection** warns when the same subject was posted recently,
  or appears on another community.
- **Rippling banners** explain when a post has rippled in from a neighbouring community
  ("do not reject just for being out of area"), or is on several of your communities but
  waiting only on this one (so approving here affects only this community). A **View rippling reach** map shows
  where the post is or will be visible. The map is the post's full reach; an individual
  member inside it still only sees the post if it is within the travel time their own
  area justifies, which is further in the countryside than in a city - so "it is on the
  reach map" and "everyone in that area saw it" are not the same thing.

  The map also shows **rings** - dashed outlines outside the shaded reach. These are
  places the post has been carried to beyond its ordinary travel time: either members in
  thinly populated areas whose own area justifies a longer drive, or a narrow corridor
  aimed at the nearest town with enough freeglers in it. A post from Hawes, for example,
  reaches its dale as a shaded area and then two corridors, one toward Penrith and one
  toward Lancaster. People inside a ring can see the post and reply to it, and are
  emailed about it, exactly as those inside the shaded area are. See
  [rippling out](rippling-out.md).

  A few posts have **no reach map at all**, and that is not a fault: a post on a phantom
  or training community never ripples, and neither does a TrashNothing item we still hold
  as several separate posts, until those are merged into one. See
  [TrashNothing posts](rippling-out.md#trashnothing-posts).
- **Bulk clearance** posts show an item count and a "see how members see it" preview.
- A post that says **Split automatically into N items** is an ordinary member's post that
  listed several things, which Freegle has listed separately so people can say which they want.
  It is moderated like any other post, and the member can undo the split. Only OFFERs are split.
  If you change one to a WANTED, the split is undone and it goes back to one post.

## Standard messages

Most actions send a **standard message** - a canned, editable reply for a common
situation (approve, reject, hold, and so on). You configure your sets under Settings (see
[running your community](running-your-community.md)). Each action can be marked:

- **rarely used**, so it hides behind a "more" expander, and
- **autosend**, so one click sends it, versus opening it for editing first. You can flip
  between "autosend" and "edit first" for a session.

Keep them friendly and personal. A short human note lands far better than a corporate one.

A standard message can also change the member's email frequency or moderation status on
your community, for example to approve a post and unmoderate the poster. If the poster is
not a member any more, perhaps because they left after posting, there is nothing to change.
The message box says so, and the approve, reply or delete still goes ahead.

The member gets a standard message once, by email. It also goes into their chat with the
volunteers, so the other moderators can see what was said. Whether they are emailed a copy
depends on **Leave chat unread?** in your settings: "Leave as unread" emails them and shows
it as unread, while "Mark as read" does neither. You are not sent a copy of your own.

On a post that **rippled in** from another community, you only see the actions that do
something on yours. Anything we say to a poster about their post comes from the community
they posted it on, so Blank Reply and the standard messages whose only job is to write to
the poster are hidden. A standard message that rejects or deletes shows a short
confirmation and takes the copy off your community without opening the compose box, and
the poster is not told. Approve, Hold and Release stay as plain buttons. Taken, Received
and Withdrawn are not offered either: an outcome is a fact about the whole post, so it is
recorded by the poster or by the moderators of the community it was posted on, and the
server refuses it from anywhere else. Once the poster is an ordinary member of your
community, Blank Reply and those standard messages come back. "Ordinary" means an Approved
member who joined, moved into your area, or dealt with your community themselves. Someone
rippling joined to your community, or whom TrashNothing placed there with a post they did
not address to it, is not ordinary until they do something with it. Once they are, and Reject (or a
standard message that rejects or deletes) sends them your message. The plain **Delete**
button is offered too, and removes the copy from your community without sending anything.
The notice on the post says when this applies. A rippled-in copy
can also arrive Pending because it breaks your own keyword or worry-word rules, with the
reason shown on the post. The whole picture is in [rippling out](rippling-out.md).

If the post's **home** community sends it back to pending, the post is withdrawn from your
community and never ripples to you again, even if they approve it. There is nothing for you to
do: it does not arrive in your pending list. The exception is a copy one of your moderators
has already approved by hand: that stays live on your community, because you have reviewed it.

### Adding a note to a post and telling the poster

An **Edit and Message** standard message does two things with one click. It adds its text
to the post, and it sends the poster a message saying why. It suits posts that need the
same note every time, such as knives (you must be 18 or over to collect, and the handover
must be in person) or firewood.

When you write one under Settings, the main text box is **Added to post**: the wording
that goes into the post, at the top or the bottom. A second box, **Message to poster**,
holds what the poster is sent. The subject prefix and suffix apply to that message.

When you use it, you see what the post will read and the message to the poster, and you
can change either before you click **Save Edit and Send**. Both can use
[fill-in boxes and optional bits](#fill-in-boxes-and-optional-bits), and each is laid out
the same way. The post is changed and the message is sent together. If the poster can't be messaged from your community, for example
on a post that rippled in, nothing is changed, and you are told why. On those posts the
button isn't offered, though a plain **Edit** still is.

The mod log records both the edit and the message against the standard message you used.

### Safeguarding flags

A post that mentions refuges, domestic abuse or violence, fleeing or escaping abuse,
Women's Aid, safe houses, hostels or shelters is flagged **Safeguarding** and held in
Pending. The flag says: *"This post may show where someone escaping abuse lives. Before
approving, check the location. Suggest the poster uses a public place or just the town,
and doesn't name the service."* Most of these are harmless (an offer to a local refuge), so
use your judgement; the flag is there to make you look at the location before approving.

Edit or ask the poster to change anything that gives away where somebody is. Bear in mind
that the map and title already blur a post's location: the pin is moved by a few hundred
metres and the title shows only the area and postcode district. That is enough for most
posts, but for a refuge a few hundred metres can still narrow it to a street or two, so do
not rely on the blurring alone.

Until it is approved on at least one community, a flagged post can only be opened by its
poster, the moderators who can see it, Support and Admin. Anybody else following a link to it
is told "This post isn't available", its photos are not shown, members are not asked to review
it, and a reply to it in chat is sent without the link to the post. Other pending posts can
still be opened by link as before.

Once you approve a flagged post it is treated as normal and ripples out like any other, and
links to it work for everybody.

Only a copy rippling created counts as rippled in. A post a TrashNothing member sent to
your community directly, as well as to others, is yours to moderate in full, and the
member is told when you reject it - it makes no difference which community's copy
happened to arrive first.

### Fill-in boxes and optional bits

A standard message can mark parts of its wording with `<editthis>...</editthis>` (something
you must write yourself each time) or `<optional>...</optional>` (something that only
applies sometimes). You add those tags when you write the message under Settings.

When a message uses either of them, sending it opens the message laid out in order rather
than as one block of text. For **Edit and Message** this applies to the text added to the
post and to the message to the poster alike:

- An **`<editthis>`** part is a highlighted box. Fill it in before you send.
- An **`<optional>`** part comes with **Keep** and **Remove**. You must choose one, and you
  can change your mind afterwards either way. The wording itself stays editable, so you can
  reword it as well as take it or leave it.
- The rest of the wording is editable too.
- Between the parts you will see whether there is a **blank line between these paragraphs**,
  with a click to add or remove one. That is what controls the spacing the member sees, so
  if a message arrives with its paragraphs run together, this is where you fix it.

If something is still outstanding, sending is refused: nothing goes to the member, the
outstanding boxes are outlined in red, and the message tells you what is left to do.

## The edit queue

Members can suggest edits to their own posts. **Messages > Edits** (`/messages/edits`)
shows these with an old-to-new difference, and you **Accept Edit** or **Reject Edit**.

Whether moderated members can edit is the community setting **Moderated members can edit?**
(Settings > Community > Features for Members). A community that has never set it counts as
**Yes**.

- **Yes**: a moderated member can edit their own post. The edit goes live at once and
  appears in **Messages > Edits** for you to review afterwards.
- **No**: a moderated member cannot change the words, photos or place of a live post.
  They are not offered Edit, and a change that reaches the server is refused. They can
  still change the deadline and the number left.

## Approved posts

**Messages > Approved** (`/messages/approved`) lets you browse posts that are already
live, search by id, subject or member, and mark OFFERs and WANTEDs as **Taken**,
**Received** or **Withdrawn** on the member's behalf when needed. A search by id finds
the post on your communities even after it has been taken, received or withdrawn. A
search by member
matches the community's current members by name or email address and lists their
posts; somebody who has since left is found by their member id instead. You can also
move a post **Back to Pending** for another look. Tick **Only this group's own posts (hide
rippled-in)** to leave out copies that rippled in from elsewhere; it applies to a search
by subject as well as to the plain list.

## Marking as spam versus deleting

If a post really is spam, use **Delete as Spam** rather than a plain delete. If it came by
email and the same email arrives again, it is dropped instead of coming back into Pending,
which a plain delete does not do. It does not teach a filter, so other posts like it can
still turn up. You can also **Report Spammer** straight from a post - see
[managing members](managing-members.md).

## Reports and "Back to Pending" across communities

A post can be pulled back for review in two ways, and with rippling they behave
network-wide:

- **Members reporting** a post is a review vote. When two different members flag the same
  post, it moves back to Pending on **every** community it is on, is hidden from members,
  and stops rippling while under review. Each community's moderators then decide on their
  own copy. Only reports from accounts more than 7 days old, made by a member of a community
  the post is on, count towards the two. Every report is still recorded and still reaches
  you, and the person who reports sees the same thank-you either way.
- **A moderator reporting** counts on its own - no quorum needed - and pulls the post to
  Pending everywhere it has reached.
- **A moderator moving a post Back to Pending** in ModTools pulls it to Pending everywhere it
  has reached, except on a community whose own moderator has already approved it by hand:
  that copy stays live, because that community has reviewed it. Your own copies always go
  back. When it is a moderator of the post's **home** community, the copies on the
  communities it rippled into are withdrawn instead of going to Pending, and it never
  ripples again; a rippled-in copy that community's moderator approved by hand still stays.
  If you only want a live post that rippled in off your own community, use **Delete** instead. It leaves the other
  communities' copies alone, so nobody has to approve them again.

A copy moved **Back to Pending** (other than by the home community) waits for a moderator of
that community. Nothing approves it
automatically: not the content check, not the auto-approval for posts that rippled in, and not
the post being approved again on its home community. Approve or reject it as you would any
other pending post.

A post approved automatically (by the content check, by auto-approval, or by rippling in)
has not been approved by hand, so it is pulled back.

In all these cases the copies are **kept**, each community decides independently, and
re-approving a copy does **not** re-notify members or re-ripple from scratch. Rejecting a
rippled-in copy simply removes it from your community; the poster is not told, and other
communities are unaffected. There is a full walk-through in
[./rippling-out.md](./rippling-out.md).

When a post reappears in your Pending queue this way - even one you had already approved -
the pending post now shows the reason (for example *"A moderator moved this post back to
pending for review."*), so you can see why it is back rather than assuming your Approve did
not work. The post's logs on your community record the same pull as a Hold entry, naming
the moderator who did it when it was a moderator rather than a members' review.

## Posts from Trash Nothing that nobody chose

Some posts arrive from Trash Nothing without the person choosing a Freegle community at
all - we match them to a community from where they are. A post where they did choose one
goes on that community, even when they post from inside another community's area. Those posts carry a warning saying
so, worded for where the post has got to: on one waiting in **Pending** it says approve or
delete is the whole of it, and on one already **live** it says what happens if members
report it. They behave differently from an ordinary post, because the person behind them
didn't choose your community and never agreed to hear from you:

- You can **approve** or **delete** them as normal, and hold and release them.
- You **cannot edit** them, send a **Blank Reply**, or use any **standard message** - those
  buttons aren't shown, because there is nobody to send them to.
- **Reject** still works, and simply takes the post off your community without sending
  anything.

If a member **reports** one of these posts, the report does **not** come to you - there is
no community that could act on it. Two different people reporting the same post takes it
off Freegle automatically instead. Here a report counts if the account is more than 7 days
old and belongs to at least one community, because the people who see these posts are often
not members where they were placed. It is a soft delete, so Support can still see it and put
it back.

The same applies to the person on the **members page**: they show a warning saying they are
a Trash Nothing user who didn't choose the community, and the Chat, Mail and standard-message
buttons are not offered. A Trash Nothing member who has left your community
can't be written to either, so Blank Reply and the standard messages aren't offered on their
posts any more. See [contacting Trash Nothing members](managing-members.md#contacting-trash-nothing-members).

Ordinary freeglers are unaffected - they can still reply to the post, and the reply reaches
the poster on Trash Nothing as usual.

## When ModTools shows a red lockdown banner

During a spam attack the Support team can lock Freegle down. While the red banner is up,
members' posts, chats and ChitChat posts are held and reach nobody, and ModTools offers
only the basic **Approve** button: approve one item at a time, with no message attached.
Rejecting, holding, editing, banning and similar actions are paused and say so if you try
them. Items labelled "held by lockdown" are in your queues as normal; approve the genuine
ones and report anything that looks like the attack. The banner goes when Support lifts the
lockdown, and held items then arrive in your queues at a steady pace.

## Next steps

- Looking after the people behind the posts: [Managing members](managing-members.md).
- Configuring queues, rules and standard messages:
  [Running your community](running-your-community.md).
