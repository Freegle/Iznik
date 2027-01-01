---
last_reviewed: 2026-12-31
owner: Freegle dev team
covers:
  - iznik-nuxt3/modtools/pages/settings/**
  - iznik-nuxt3/modtools/components/ModSettingsModConfig.vue
  - iznik-nuxt3/modtools/composables/useModConfigPdf.js
  - iznik-nuxt3/modtools/pages/members/stories.vue
  - iznik-nuxt3/modtools/pages/communityevents/**
  - iznik-nuxt3/modtools/components/ModVolunteerOpportunity.vue
  - iznik-server-go/volunteering/volunteering.go
  - iznik-nuxt3/modtools/pages/admins.vue
  - iznik-nuxt3/modtools/components/ModAdmin.vue
  - iznik-server-go/admin/admin.go
  - iznik-batch/app/Console/Commands/Mail/CopyAdminsCommand.php
  - iznik-batch/app/Console/Commands/Mail/SendAdminCommand.php
  - iznik-server-go/admin/content.go
  - iznik-batch/app/Services/AdminMjmlSanitiser.php
  - iznik-nuxt3/modtools/composables/useAdminContent.js
  - iznik-nuxt3/modtools/pages/logs.vue
  - iznik-nuxt3/modtools/components/ModSupportForumReplies.vue
  - iznik-nuxt3/modtools/components/ModSupportForumReply.vue
  # cross-stack behaviour tests (change when the behaviour changes)
  - iznik-nuxt3/tests/e2e/test-modtools-settings-modconfig.spec.js
---

# Running your community

Beyond the daily queues, ModTools lets you configure how your community works and look
after its wider life: stories, events, broadcasts and more.

## Community settings

![Community settings](assets/settings.png)

**Settings** (`/settings`) is where you configure a community (you need to be an Owner or
Moderator of it). It is a set of sections, each covering one topic:

- **Addresses** - the community's moderator email and short links.
- **Your settings** - your own active and notify preferences for this community.
- **How it looks** - appearance, logo and welcome.
- **Rules** - the local rules members see, and toggles for common cases (for example
  waste carriers, car boot sales, certain hazardous items).
- **Features for members** and **Features for moderators** - including "quicker chat
  review".
- **Micro-volunteering**, **Spam detection** and **Duplicate detection** tuning.
- **Mapping** - the community boundary, with a link to the map.
- **Social media** and **Status**.

Keep local rules short, apply them kindly, and do not try to enforce them on other
communities. A homepage with a logo, a tagline and a warm welcome message helps new
members settle in.

## Standard message sets

The **Standard Messages** tab under Settings is where you build the canned messages used
across the queues. A set of messages is a "config" that can be shared across several
communities and locked by whoever created it, and you can see who else is using a given
set. You can choose a set you can already see: your own, one a co-moderator uses, or a
Freegle default. A default set is changed only by whoever created it, or by Support; copy it
to make your own version.

Freegle provides plenty of starting-point messages for common situations, and a library
of whole-community **broadcast** templates (for example bank holidays, keeping it local,
no-shows, too many emails, safety, reselling). Adapt them to your own voice.

A message can mark part of its wording as something you must fill in each time, or as
something optional, using `<editthis>` and `<optional>` tags. See
[fill-in boxes and optional bits](moderating-posts.md#fill-in-boxes-and-optional-bits)
for what a moderator then sees when they send it.

An **Edit and Message** action adds its text to the post and sends the poster a separate
message, which you write in the **Message to poster** box. See
[adding a note to a post and telling the poster](moderating-posts.md#adding-a-note-to-a-post-and-telling-the-poster).

**Export PDF** produces the whole set as one document: the general settings, the BCC
settings for each queue, and every standard message with its wording and what sending it
does. Useful for reviewing a set away from the screen, agreeing wording with your fellow
volunteers, or handing a community over. It works on locked sets too, since you can
already read and copy those.

## Stories and newsletters

- **Stories** (`/members/stories`) is a queue of member-submitted "why I freegle"
  stories. Review, edit lightly, and approve or decline them.
- **Newsletter** (`/members/newsletter`, needs the Newsletter permission) reviews stories
  destined for the newsletter specifically. The newsletter goes out on the 12th of each month
  with up to ten of them, the ones most people have loved on the Stories page.

## Events and volunteering

- **Community events** (`/communityevents`) - review member-submitted local events, with
  Approve, Edit or Delete. Approved events appear to members and feed the weekly event
  roundup email.
- **Volunteering** (`/volunteering`) - the same review pattern for volunteering
  opportunities, including opportunities fed in from partners. Opportunities in no community
  are national, and volunteers with the national volunteering permission review those.
  Once an event or opportunity is approved, its owner's edits go live straight away. An
  approved local opportunity can only be made national by Support, Admin, or a moderator of
  its community who has the national volunteering permission; its owner and other moderators
  are told that only the volunteers who look after national opportunities can do it. Moving it
  to another community still works.
  Use **Hold** on an opportunity while you query the member, so another moderator does not
  approve it in the meantime. Others then see "Held by <your name>" and cannot act on it
  until you **Release** it. Held opportunities show in the menu count in blue instead of
  red.

## Broadcasts to the whole community

**ADMINs** (`/admins`) sends a message to the whole community. You can create an
**Essential** message (which members cannot opt out of) or a **Newsletter** message,
optionally with a call-to-action button. A Newsletter can ask for donations, so it only goes
to members who have said yes to **Freegle updates** (news and ways to support Freegle) and
have not turned off donation requests. It never goes to someone that Rippling or TrashNothing
put on the community without them choosing it. Moderators get it on the same terms. Admins and Support can target a
single community or suggest copies to many communities that each community then edits and
approves. A community's own ADMIN goes to all its members; a copy of a suggested ADMIN only goes to
members active in the last six months, to keep a burst of mail across every community from drawing spam
reports. Use these sparingly and keep them warm.

While Freegle is in a [lockdown](../ops/runbooks/lockdown.md), creating, editing or deleting
an ADMIN is refused for moderators; Support and Admin are exempt.

When Support or Admin suggests an ADMIN to every community, they can add **Guidance for
local moderators (NOT sent to members)** on the Create tab. It is a separate box from the
message body. Each community's copy shows that guidance in a highlighted box above the
message, telling you how you might adapt the ADMIN for your community. It is only advice for
you: it is never part of the email, and editing or approving your copy does not send it.

The Create tab and each pending copy also have an optional **Send after** date and time. An
approved ADMIN is held until then, and the Approve button says so ("Approve to send Thu 15 Oct,
08:15"); with it empty the button says *Approve and send now*. Who it goes to is in the note above
the subject. The email's
subject line starts "ADMIN:" for an Essential message and "NEWSLETTER:" for a Newsletter one, and
a prefix typed into the subject is not doubled.

The message body is **plain text**, and it is required. HTML typed into it is refused, though
placeholders in angle brackets such as `<your names here>` are fine. If you know
[MJML](https://mjml.io), you can also tick the box to add a **designed version**. Paste only the
`<mj-section>` elements from inside `<mj-body>`. Freegle adds its own header, footer and
unsubscribe links, and both versions end with the community's volunteers ("Your local volunteers
are ...") and the standard footer: the HMRC charity line and the registered address. So you do not
need to add your own names. A moderator is named if they have used Freegle in the last year and
have *Show me as a volunteer* on in their own Settings; anyone with it off is left out. That
footer, with the names it will use, is shown under the message box. An ADMIN sent on behalf of
someone else, such as a council partner, can leave the volunteers out and come from Freegle instead of
the community's volunteers, so it does not look as if they wrote it; that is set centrally (`admins.volunteercredits`), not in ModTools. The footer is also shown under the MJML box, with a
copy button that gives the designed version, the names and the footer as one document for the
[MJML live editor](https://mjml.io/try-it-live). Members whose email shows formatted mail get the designed version and
everyone else gets the plain text, so both must say the same. Before it is sent, scripts, forms,
embedded frames, event handlers and links that are not http, https, mailto or tel are removed.
A designed version has no separate big button: put any buttons in the MJML.

A pending ADMIN can be switched between Essential and Newsletter before it is approved, with the
same toggle as the Create tab.

On a pending ADMIN with a designed version, the two versions are shown as tabs, *Plain text version*
and *Designed (MJML) version*, with a reminder that every member gets one of them, so any change
must be made in both. Saving a change to only one of them asks you to confirm. The MJML tab says how
to change the wording without touching the tags, and links to the
[MJML live editor](https://mjml.io/try-it-live) for checking how it looks. A text-only pending ADMIN
can have a designed version added with a tick box.

Creating an ADMIN (*Save to Pending ADMINs*) sends nothing: it goes to the Pending tab.
**Before a pending ADMIN with a designed version can be approved, you must send a test of it.**
Text-only ADMINs need no test. Give one email address (it starts as your own) and press
*Send one test to this address only*. That sends one email, to that
address only, built exactly as a member of that community would get it, with "TEST:" in front of
the subject. *Approve and send to all members* stays unavailable until the test is sent, and any
change after the test needs a new test. While it is waiting, a line beside the button says so,
with *Go to the test* to jump to the test box. The exception is a copy of a suggested ADMIN that
nobody has changed, which can be approved without a test. A change to either version counts,
including the plain-text one: after that the designed version needs a test too.

The **Previous** tab loads only when you open it, newest first, and loads more as you scroll; you
can narrow it to one community. The Pending tab lists only what is waiting for review.

## Logs and maps

- **Logs** (`/logs`) is a searchable audit trail of moderation, tabbed by Messages and
  Members and filterable by community and free text. It is where you check "who did what".
- **Map** (`/map`) shows a community's boundary and overlaps, all your communities
  together, or "caretaker" communities that currently have no active moderators. You can
  draw and change areas anywhere, up to about the size of a large town and its
  surroundings (0.15 square degrees); Support can add a bigger one. Postcodes and other
  kinds of place are changed by Support.

## Rippling explorer

**Rippling** (`/rippling`) is an interactive map and analytics tool showing how posts
ripple between neighbouring communities. It needs a moment to warm up its backing spatial
service. It is useful for understanding why a post turned up where it did.

## Specialist tools (permission-gated)

- **Gift Aid** (`/giftaid`, Gift Aid permission) - search Gift Aid declarations and their
  linked donations. Each result says *Consent given* or *Consent declined*. You can also
  record a donor's answer for them, without signing in as them: *They declined* when they
  tell you we can't claim, or *Asked, no reply yet* each time you ask and hear nothing. The
  *Asked, no reply* list, below the boxes for recording a donation and pasting from Xero,
  shows every donor still waiting, how many times they were asked, and when. It starts
  folded; open it with *Show the donors waiting for a reply*.
- **Freegle Helper / Clearances** (`/helper-escalated`, Clearance permission) - the queue for
  the AI concierge that manages replies to bulk clearance offers. *How the Helper handles a
  conversation*, on that page, opens a read-only explainer.

## Support and sysadmin tools

These pages are only available to volunteers with the Support or Admin system role:

- **Support** (`/support`) - look up a user, community or message, the AI Support Helper,
  suggested replies for Discourse and spam keyword configuration.
- **Images** (`/images`) - review and regenerate AI-generated item images that volunteers
  have flagged.

### Discourse

The **Discourse** tab on the Support page shows replies that the Discourse helper has suggested
for posts on the volunteer forum. The helper reads new posts and drafts a short, friendly reply
when one might help. It is only a suggestion. **Nothing is posted to the forum until you press
Send.** Suggestions are kept for a month and then removed. A blue number beside **Support** in the menu
says how many are waiting.

It also points out **faults**. When somebody reports something going wrong and nobody has taken it up,
a card marked "Fault to look into" appears. It is private, and its question is never posted. The question is for
the AI Support Helper:

- **Ask the AI Support Helper** asks the question and shows you the answer in a pop-up. Read the question
  through first: you can change it on the card. You can ask more there, or refer it to the Geeks. If you close the
  pop-up, the same button takes you back to it.
- **Edit and post** is in the pop-up, under an answer that suggests a reply. It opens the reply in a box, tagged for the
  person who posted. Change what you like, and take out anything about a member that other volunteers do not need to
  know. **Post to Discourse** posts it as the helper's account, with the same checks as Send below. That also marks the
  fault as done. If nobody has posted in the topic for two days you are told, and can use **Send anyway**.
- **Done** says it has been dealt with, for instance because you have the answer or have passed it to
  the Geeks. **Discard** is for something that is not a fault. The helper does not raise the same one
  again after either, and the card goes from the list straight away.

Each card shows the topic, who wrote the post, an extract of it, the short quote the reply will
carry, and the suggested reply in a box you can edit. The reply starts with an `@` tag for the person it
answers, so that Discourse tells them. If it speaks to anybody else in the topic, it tags them too. If other posts followed the one it answers,
the card says how many there were when the suggestion was written. Under the box, "Why" says what the helper was
trying to do, and links show where it looked. A label says whether the reply answers, asks a question or suggests the support mailbox. The
**Waiting** view shows what needs a decision, and **Last month** also shows what was sent,
discarded or replaced.
If the writer is on the support team or the Geeks, the card says so. The helper will not point
them at the mailbox, but may still reply, because they may be asking about their own community or
may have something wrong. If the post is your own, the card says that too, and leaves sending the reply
to somebody else.

- **Send** posts your text to the forum, as the helper's account, with a short quote of the post
  it answers. The card then goes from the list, and a line above it links to your reply. It checks your text
  again first, so you cannot add a link to a site that is not Freegle's, an email address other than a Freegle
  one, a phone number, or an `@` tag for a group or anybody who has not posted in the topic. It also checks that the topic is open
  and that nobody has posted in it since the suggestion was written. If they have, you are told
  how many new posts there are, and you can look at the topic and use **Send anyway**. If more
  posts arrive while you are looking, you are told again. A reply goes from the list once nobody has
  posted in its topic for two days, and cannot be sent after that.
- **Discard** throws the suggestion away, and it goes from the list. Do this for anything that is wrong or not needed. The
  helper is told the next time it reads that topic, and does not offer the same thing again
  unless a later post needs something different.
- **Copy** copies the text so you can post it yourself, for instance if you want to answer under
  your own name.

If another volunteer has already sent or discarded a suggestion, pressing Send or Discard takes the card
from the list, a line above the list says what happened, and the number of waiting replies goes down.
If someone is sending it at that very moment, the card says so and stays as it is.

A yellow warning on a card means the helper is not sure about something: a link it did not
check, something that sounds like a promise, or a stock phrase. Read
those carefully. A note that an earlier attempt to send was not confirmed means the forum did not
say whether the reply went out. Open the topic and look before you try again, so it is not posted
twice. Send is switched off on that card for a minute, to give the forum time to catch up. If the
helper itself posts in a topic, or the conversation moves on, the suggestion is removed from the
waiting list. A post that is looked at again gets a fresh suggestion in place of the old one. If
the tab says the Discourse helper has not run for a while, no new suggestions are arriving. Tell the
developers.

This one is for the Admin system role only, and is not in the menu for anyone else:

- **Sysadmin** (`/sysadmin`) - housekeeping, cron jobs, outgoing, incoming and delayed
  email, member behaviour and experiments, rippling analytics and the AI Helper review.

## Partner platforms: TrashNothing and LoveJunk

Freegle works with two partner platforms, and their users turn up in your community. The
one thing to remember is simple: **treat these members exactly like any other** - approve,
chat and moderate them as normal.

- **TrashNothing** is another app people can use to read and reply to Freegle posts. Someone
  who joined through TrashNothing appears as an ordinary member and posts and replies just
  like anyone else. A few of their settings (some email and notification preferences) are
  managed by TrashNothing rather than Freegle, so those options may be hidden on their
  member panel. You cannot add a TrashNothing member to your community yourself, and they
  are not sent the Stories newsletter, engagement emails or Community News. A member whose
  post TrashNothing placed on your community without them choosing it is flagged on the members
  page, as described in [managing members](managing-members.md).
- **LoveJunk** is a reuse marketplace that Freegle shares OFFERs with, to help more items
  get taken. By default your community's OFFERs are also shown on LoveJunk, and LoveJunk
  users can reply through the normal chat. Those members show a "LoveJunk user" note on
  their panel, and their chat messages are kept in step between the two sites.

Whether your community shares posts with TrashNothing and LoveJunk is a community setting.
There is technical detail for the curious in [../developers/reference/trashnothing.md](../developers/reference/trashnothing.md).

## Next steps

- Back to the daily work: [Moderating posts](moderating-posts.md) and
  [Managing members](managing-members.md).
- New to ModTools? Start with [Getting started](getting-started.md).
