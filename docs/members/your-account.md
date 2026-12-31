---
last_reviewed: 2026-12-31
owner: Freegle dev team
covers:
  - iznik-nuxt3/pages/merge.vue
  - iznik-nuxt3/pages/settings/**
  - iznik-nuxt3/components/settings/**
  - iznik-nuxt3/pages/unsubscribe/**
  - iznik-nuxt3/pages/mydata.vue
  - iznik-nuxt3/components/StoryAddModal.vue
  - iznik-nuxt3/pages/stories/[[groupid]].vue
  - iznik-nuxt3/pages/story/[id].vue
  # cross-stack behaviour tests (change when the behaviour changes)
  - iznik-nuxt3/tests/e2e/test-settings.spec.js
  - iznik-nuxt3/tests/e2e/test-register-unsubscribe.spec.js
---

# Your account

Everything about how Freegle works for you lives on the **Settings** page (`/settings`).
This guide covers the parts you are most likely to want.

## Email and notifications

![Your settings](assets/settings.png)

This is the setting people ask about most. You control how much Freegle emails you, per
community.

- **Simple mode** gives you one "Email level" (Off, Basic or Standard) plus how often you
  want to hear about new OFFERs and WANTEDs.
- **Advanced mode** ("Show advanced settings") lets you set, for each community you belong
  to, how often you get new-post emails, and toggle things like:
  - replies to your own posts,
  - a copy of messages you send,
  - ChitChat and notifications,
  - Freegle's messages about your posts,
  - suggested posts,
  - newsletters and stories,
  - encouragement emails.

**Freegle's messages about your posts** are the ones Freegle itself sends you in Chat when a
post has been up a while with no replies: whether you could deliver it, whether you need it
gone by a date, and how many people have looked at it. They come with buttons, so answering
takes one tap and updates your post. They are on by default and can be turned off here.

You can set each community to **immediate**, **daily digest**, or **no emails**. If you
turn emails right down, Freegle warns you to check your Chats regularly so you do not miss
a reply.

There is also a weekly **Community Event Roundup** email (sent Thursdays) listing local
events. It is on by default and can be turned off in Settings.

If you are in the app, you can also turn on a **daily push notification** of new posts.

When you sign out of the app (from the next app update), that phone stops getting your
notifications. Your other phones and tablets still get them.

**Freegle updates** in Settings is news and ways to support Freegle, including fundraising
emails and the newsletters your community's volunteers send. It is on if you left the box under the
login form ticked, or turned it on here. You can turn it off at any time. The opt-out link at
the foot of a community newsletter turns it off too.

If you have ever donated to Freegle, Settings also has a **Donation requests** switch. Turn it
off and we will not ask you to donate for a year, on the site or by email. Settings shows the
date it ends. After that we may ask again, and you can turn it off for another year. The switch
stays there for good, so you can turn it back on whenever you like. If you have never donated, you will not
see it.

Above the email settings there is a **Feed** section with a "How far away" slider, marked
Nearer at one end and Further at the other. It changes what you see when browsing, what we
email you about, and how far away other people can be and still see your posts. How far
"Further" actually reaches depends on how spread out freeglers are around your postcode, so it
goes further in the countryside than in a city - [rippling out](rippling-out.md) explains why.

If you want those to be different, choose **Set separately** under the slider. You then get two:
"Posts I see" and "Who sees my posts". People often want the second one further than the first -
you might only want to look at things in your own town, while still being happy for someone a
few towns away to come and collect something you are giving away. Choose **Link them again** to
go back to one slider.

## Your communities

You can belong to as many local communities as you like. It is best to stick to ones near
where you live or visit, because that is where you can realistically give and collect.
Joining a great many communities can flag your account for a routine review by
moderators, so there is no benefit to joining everywhere.

- Each community has its own email frequency, set in Email settings above.
- To **leave** a community, use **Unsubscribe** (`/unsubscribe`) and pick the community.
  Leaving stops its posts reaching you.
- If you are a **moderator or owner** of a community, you cannot leave it from here, and
  Freegle refuses a leave request for it, because leaving would drop your role. To leave,
  change your own role to **Member** in ModTools first, or ask another owner to. This stops
  you dropping your own role by accident; a community a post rippled you into is not
  protected this way, because leaving it is how you stop that post reaching there.

## The Unsubscribe link in our emails

Most email apps show an **Unsubscribe** link at the top of, or inside, our emails. Clicking
it turns off **the kind of email you were reading** — so unsubscribing from a What's New
digest stops digests, and nothing else. It does not delete your account.

Because of that, you may still get other kinds of email from us: chat messages, newsletters
and so on. We will send you a note saying what we turned off and what is still switched on.
You can change any of it, or turn everything off, on the Settings page.

## Your profile and ratings

- Set a **display name** and, if you like, a **profile photo** (or hide it). If you have not given
  a name, Freegle makes one up for you, such as "Tompos". It never uses your email address or phone
  number. You can change it in Settings at any time.
- Write an **About Me** so people you freegle with know a little about you. Freegle will
  occasionally prompt you to add or refresh this.
- Other members can leave you **ratings** (a thank-you and thumbs up or down) on your
  public profile at `/profile/<id>`. Being reliable and polite keeps your ratings good,
  which helps people choose to give to you.
- A profile shows how many **OFFERs** and **WANTEDs** the person posted in the last 90 days. Tap
  either number to see those posts, including ones that are finished.

If Freegle is in the middle of a security incident, profile changes are paused for
everyone for a few hours. You will see a message explaining why if you try to change
your name, photo or About Me while it is on; nothing is lost, and you can try again once
it is lifted.

## Your posts

**My Posts** (`/myposts`) is the home for everything you have offered or asked for, active
and old. From here you edit, repost, promise, and mark items TAKEN or RECEIVED. See
[Giving something away](giving.md) and [Getting something](getting.md).

Note that old posts stay in your history and cannot be deleted. They are kept for
community statistics and so you always have a record of what you gave or received.

## Account and privacy

- **Change your email or password**, add a second email, or update your home postcode
  under Account settings. We email a new address a link to confirm it. The link works for 7 days. If you open it
  where you are not signed in, we ask you to sign in to the account you added the address to, and
  then confirm it straight away.
  If it is out of date, add the address again and we will send a new one. If Freegle cannot
  deliver to your email (it is "bouncing") you will see a warning and can fix it here. A
  TrashNothing address (one ending
  `@user.trashnothing.com`) can't be added here: only TrashNothing links one to an account,
  so use your own email address.
- **If the address is already on another Freegle account**, confirming it joins that account to
  the one that asked for the address. Its posts and chats move across, and it closes. The email
  we send names the account that asked. If both are yours, sign in to the one you want to keep and then
  click the link. If you get an email like this and do not know the other account, do not click.
  Ignore it and nothing will change. A few accounts can't be joined, such as one from
  TrashNothing. Then only the address moves, and the email says so.
- **Address book**: save one or more addresses to share quickly in chat when arranging
  collection.
- **Download your data** (`/mydata`): see everything Freegle holds about you and download
  it, for your right to access your data.
- **Duplicate accounts**: if a volunteer thinks you have two accounts, we email each of them
  a link to the **merge** page (`/merge`). If you would rather keep them separate, you can
  ignore the email: nothing changes unless somebody says yes. When you say yes and choose
  which email to keep, we email your other account to check. If that account says yes too,
  we combine them straight away. If either account says no, they stay separate for good.
  If nobody says no within a week, we combine them, and we email both addresses to say so.
  If we can't email your other account, one of our volunteers decides instead.
  Only say yes if both accounts are yours, because whoever uses either one will be able to
  use the combined account.
- **Deactivate or delete**: you can permanently delete your account from **Unsubscribe**
  (`/unsubscribe`). This is permanent. If you are logged out, enter your email and open
  the link we send you. The link logs you in and then asks "Permanently delete your account?".
  Nothing is deleted until you click **Delete** there.
- **If you stop using Freegle**: after six months without a visit your account goes
  dormant and we stop emailing you. We do not remove member data for inactivity, so your
  posting history stays intact and you can pick up where you left off just by logging back
  in. Accounts that signed up but never joined a community do have their personal data
  removed automatically after six months. See
  [/privacy](https://www.ilovefreegle.org/privacy) for the full policy.

## More things members do

- **ChitChat** (`/chitchat`): a community discussion feed, separate from OFFER and WANTED
  posts. Chat about local goings-on, ask for recommendations, and so on. If a ChitChat
  post looks like an item request, Freegle nudges you to use Give or Ask instead. On a
  phone, the post box is one line until you tap it, and the distance button above the
  posts opens the slider that sets how far away posts can be.
- **Stories** (`/stories`): share why you freegle and the difference it has made,
  with a photo if you can. Stories with a photo are the ones Freegle can share to
  get more people freegling, and good stories may feature in a community newsletter.
- **Community events** (`/communityevents`) and **volunteering** (`/volunteerings`):
  browse and add local events and volunteering opportunities. You can edit yours after it is
  approved, and move it to another community, but not make a local opportunity national.
- **Invite a friend** (`/promote`): invite someone by email, or print a poster.
- **The app** (`/mobile`): the Freegle app does everything the site does, plus native
  camera, push notifications and calendar integration.

## Next steps

- New here? Start with [Getting started](getting-started.md).
- The moderators who run your community have their own guide under
  [../moderators/](../moderators/README.md).
