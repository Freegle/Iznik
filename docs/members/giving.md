---
last_reviewed: 2026-12-31
owner: Freegle dev team
covers:
  - iznik-nuxt3/pages/give/**
  - iznik-nuxt3/pages/myposts.vue
  - iznik-nuxt3/pages/mypost/**
  - iznik-nuxt3/components/MyMessage.vue
  - iznik-nuxt3/components/OutcomeModal.vue
  - iznik-nuxt3/components/MessageOwnActions.vue
  - iznik-batch/app/Console/Commands/Queue/ProcessBackgroundTasksCommand.php
  - iznik-nuxt3/components/PhotoUploader.vue
  - iznik-nuxt3/components/PostItem.vue
  - iznik-nuxt3/components/PostItemWarning.vue
  - iznik-nuxt3/composables/useItemWarnings.js
  # cross-stack behaviour tests (change when the behaviour changes)
  - iznik-nuxt3/tests/e2e/test-post-flow.spec.js
  - iznik-nuxt3/tests/e2e/test-bulk-offer-flow.spec.js
  - iznik-server-go/test/message_test.go
---

# Giving something away

Giving something away on Freegle takes a couple of minutes. You post an **OFFER**, people
reply, you pick someone, and they collect. This guide walks through the whole thing.

## Posting an OFFER

![Starting an OFFER](assets/give-start.png)

1. Click **Give** (`/give`), or the **+** button in the app.
2. **Describe the item.** Give it a clear name (for example "Child's blue bicycle") and a
   short description. A description that is only numbers or symbols, like "24", does not
   count, and the form says so. With no photo of your own, the description also needs at least
   3 characters, and the phone and app form says so before you move on. You can add one or more **photos**. On the app you can take a photo
   there and then, and Freegle can suggest a name from the picture.
   Some items get a note under the name box as you type: for a child car seat it asks you to
   say the make, model and age and that it has never been in a crash, and there are notes for
   cycle helmets, knives, upholstered furniture, things that must be sealed and in date, and
   plants that cannot be given away. The notes are the same on a computer, a phone and the app.
   Tap a photo in the strip underneath to see it large, and the rotate button turns it
   the right way up. The first photo is the main one; drag a photo onto the big one to make
   it the main photo.
3. **Say where it is.** Enter your postcode. Freegle works out the local community for
   you from the postcode, so there is no group to choose. If no community covers that
   postcode, you will see a note asking you to get in touch. If the community is closed, you
   will see a note saying so, and the post button stays off. The same goes if your account is
   deleted and you have not yet decided whether to restore it.
4. **Set the options.** Choose whether you could deliver or it is collection only, and
   optionally set a deadline. If you go back to this step later, it shows what you chose.
5. **Confirm who you are.** If you are logged in this is filled in already. If not, enter
   your email. If that email already belongs to an account, we ask you to log in rather
   than create a duplicate. Once you have logged in, your post is sent for you without
   filling anything in again. If the email is new to Freegle, we make you an account and you
   stay signed in on that device. The first time you sign in with a link we email you, or with
   Google, Facebook or Apple using that email, we sign out anywhere you posted like this
   without signing in. The device you signed in on stays signed in, and so do any others
   where you signed in yourself.
6. Click **Freegle it!** Your post goes live and starts reaching people nearby.

On a phone the steps are the same but split into photo, details, options and location
screens. The photo screen has an **Add Photos** button. You do not need a photo to carry
on: below the button is a small **Skip** link, which takes you to the details screen.

Occasionally, when Freegle is dealing with a wave of spam, new posts are held back for a
while before they appear. Yours is not lost: it goes through the usual checks once the
hold is lifted.

If your post mentions things like a refuge, a hostel or domestic abuse, a volunteer checks it
before it goes up, in case it shows where somebody lives who needs to stay safe. Until then
only you and the volunteers can open it, so a link to it that you share shows "This post isn't
available". It works for everybody once the post has been approved.

### Tips for a good OFFER

- A clear photo gets far more interest than none.
- Be honest about condition. "Well used but working" saves everyone time.
- Do not put your address or phone number in the description. You share those privately in
  the chat once you have chosen someone. Freegle warns you if your text looks like it
  contains personal information.

## Giving away a lot of things at once

If you are clearing a house, office or garage, use the **bulk clearance** post
(`/give/clearance`). You give an overall title and then list the individual items in one
post, instead of making dozens of separate ones. You can then manage who gets what from a
single dashboard. The closing date is optional and must be today or later; a date that has
passed is dropped from a saved draft, and clearing the date when you edit a clearance removes it.

If you change what somebody asked for, they get a line in their chat from you about a minute
later, such as "I've changed what you asked for: Office chair × 2 (was 4)." Several changes in a
row make one line, and nothing is sent if you put it back as it was. Their own message stays as
they wrote it.

## Posts of several things

If one OFFER lists several separate things ("sofa, bed and two chairs"), Freegle lists them as
separate items a minute or two after you post, and puts each photo with the thing it shows. People
can then say which item they want, and you can mark each one TAKEN as it goes. You will see "We've
listed this as N items" on the post in My Posts:

- **Mark TAKEN** on an item when it has gone. If you press it by mistake, **Undo TAKEN** puts it
  back. When the last one is TAKEN, you are asked to mark the post TAKEN as usual.
- **Edit items** to change how many there are, or take an item off the list. To change the
  names, use **Undo** and edit your post.
- **Undo** to put the post back exactly as you wrote it. It will not be split again.

Things that belong together, such as a dining set, a box of toys, or a drill and its bits, are
left as one post. So is anything Freegle is not sure about. A WANTED is never split, and if you
change a split OFFER to a WANTED, it goes back to one post.

## Replies and choosing someone

When people are interested they reply, and each reply starts a private **chat** with you.
You will get a notification and can see all your posts and their replies under **My
Posts** (`/myposts`).

In My Posts, tap a post's title to read what you wrote, and tap it again to close it. Your post's own page
always shows it.

Tap **Chat** on a reply to read it. Going back, with the arrow at the top or your phone's back button,
returns you to the same reply in My Posts, briefly highlighted. The first time back after opening Freegle
straight onto My Posts still starts at the top.

From My Posts, or from the post itself, you can:

- **Promise** the item to a particular person, so others know it is spoken for. If it
  falls through, you can undo this ("renege") and offer it to someone else.
  The reminder emails about your post have a Mark as Promised button for offers, which opens the Promise window for you.
- **Edit** the post if you got a detail wrong. Some communities do not let a member who is
  moderated there change the words or photos of a live post. Edit is then not offered, and
  the number left and the deadline can still be changed from the deadline email.
- **Edit and resend** to freshen it up.
- **Repost** to bump it back to the top.

**Repost** appears once your post has been up for as long as your community's repost
interval (often a few days). If your post has rippled out to other communities, you do not
have to wait for the newest one to catch up: as soon as any community it is on has reached
its interval, you can repost.

## How long your post shows

Most communities repost your post for you a few times. After the last repost it stays on
Browse for a time your community's settings decide, never more than 90 days. If it has not
gone, use **Repost** in My Posts to put it back at the top.

Freegle is first come, not an auction. It is good manners to reply to everyone, even if
just to say it has gone.

## When it is gone: marking it TAKEN

When someone has collected the item, mark your OFFER as **TAKEN**. This closes the post so
you stop getting replies, and lets you thank and rate the person who collected.

- Go to **My Posts**, open the post, and choose **Mark as TAKEN**.
- Or open your post anywhere on the site, for example from Browse. Your own post shows
  **Mark as TAKEN** where other people see **Reply**.
- You can also do this from the "What happened to ..." email we send you.

If nobody took it and you no longer want to offer it, choose **Withdraw** instead. The
post is marked withdrawn on every community it has reached, including any copy still
waiting for a moderator's look on a neighbouring community.

### If you offered more than one

Say who took some, then tell us whether that is everything:

- **Yes, it's all gone** closes the post, and asks how it went.
- **No, some are left** leaves your post up. The button then says **Save, keep my post up**,
  not Mark as TAKEN. Other people see it as "Part gone, some still available". When the
  rest has gone, choose **Mark as TAKEN** again and pick **Yes, it's all gone**.

You are never asked how many each person took. If you find you have more to give away
than you posted, change the number on the post itself with **Edit**.

A post offering several of something only shows as PROMISED once as many people have
been promised as there are items left. Promise one of seven jars and the post stays open
with six to go; the people you have promised to still see "promised to you" in their chat.
A promise counts as one item, so if one person is having the whole lot, mark the post
taken once they have collected.

When a post becomes promised, everyone else who replied to it gets one message in their chat
with you: "This has been promised to someone else for now. If they do not collect it, I will let you know." followed by
a line saying it is an automated message, as other automated chat messages carry. The person promised to is not sent it, nobody is sent it twice for the same post,
and undoing the promise sends nothing. It is sent for Offers only, and only once every item is promised.
It is not sent when a Trash Nothing member promises an item on Trash Nothing. Trash Nothing does not
say who the item went to, so that person would be told it went to someone else.

## Reminders and auto-reposting

If your item is still available after a while, Freegle reminds you before it
automatically reposts it ("Will Repost: ..."), and later checks in to ask what happened
("What happened to: ..."). You only ever get one reminder and one check-in per item, even
if it has rippled out to several communities. Whatever you choose - taken, withdrawn, or
promised - applies everywhere the post has reached.

You can turn auto-reposting on or off in [your account settings](your-account.md).

## Next steps

- Looking for something yourself? See [Getting something](getting.md).
- Manage your emails, communities and profile in [Your account](your-account.md).
