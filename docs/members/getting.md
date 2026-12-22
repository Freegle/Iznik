---
last_reviewed: 2026-12-19
owner: Freegle dev team
covers:
  - iznik-nuxt3/pages/ask/**
  - iznik-nuxt3/pages/chats/**
  - iznik-nuxt3/pages/message/**
  # cross-stack behaviour tests (change when the behaviour changes)
  - iznik-nuxt3/tests/e2e/test-reply-flow-logged-in.spec.js
  - iznik-nuxt3/tests/e2e/test-reply-to-chat.spec.js
  - iznik-server-go/test/chatmessage_rippling_held_test.go
  - iznik-server-go/test/chatreplyconfirm_test.go
  - iznik-server-go/test/message_interested_test.go
  - iznik-nuxt3/tests/e2e/test-interested-button.spec.js
---

# Getting something

There are two ways to get something on Freegle: reply to an **OFFER** that someone has
posted, or post a **WANTED** describing what you are looking for. Often you will do both.

## Replying to an OFFER

![Starting a WANTED](assets/ask-start.png)

1. On **Browse**, find an OFFER you want. Set the filter to "Just OFFERs" if that helps.
2. Open the post and write a short, friendly reply saying why you would like the item and
   when you could collect. You can add a photo too, for example of where the item would
   go. It arrives in the chat just after your message.
3. Send it. This starts a private **chat** with the person offering.

Replies go **privately** to the person offering, not shown to anyone else. That keeps
Browse readable when a popular item gets lots of replies. Say a little about yourself:
offers are not first come first served, and many people like to give to whoever will make
good use of the item.

Beside Reply there is an **I'm interested** button. Tap it to save the post without writing
anything yet. Saved posts are listed under **My Posts**, in **Posts you're interested in**,
each with Reply and Remove. If you have not replied a day later and the item is still there,
Freegle sends you one email to remind you. Saving a post does not tell the person offering
anything: only a reply does.

If a post has not quite reached your area yet (this can happen if you have widened your
view beyond "Nearby"), you can still reply. Freegle holds your message for a while so that
people closer to the item get first go, then passes it on. Before you send, the site tells
you when: either when the post is due to reach your area, or, if it is never going to
spread quite that far, when it stops spreading and your reply goes anyway. It shows as
"waiting to send" until it has gone.

### If you are replying to a lot of posts

After five replies in a day, Freegle asks you to answer one quick question about somebody
else's post before your next reply goes out - for example, whether it looks like a genuine
item. This is not a punishment: it is there so that one very active account cannot crowd
out replies from everyone else. Your reply is not lost while you do this. Get the question
right and it sends straight away; get it wrong and you can simply try again.

When you reply to an offer of a child car seat, Freegle asks you in the chat whether you still want it before passing your reply on, and tells you what to check first: that you know the seat's history, that it has never been in an accident, that it carries the E mark, and how long its maker says it lasts. The question is addressed to you by name, as "@your name".

Tap **Yes, send my reply** and it goes. The person offering sees the question and your answer
with it. Tap **No, don't send it** and they see none of it. Only the two buttons answer. Anything
else you write in that chat waits with your reply: it goes after a yes, and it is not sent after a
no. If you do not answer within three days, none of it is sent. Freegle does not ask this when
either of you uses TrashNothing. It asks once for each offer.

## Posting a WANTED

If nobody is offering what you need, post a WANTED and let it find you.

1. Click **Ask** (`/ask`), or the **+** button in the app.
2. Describe what you are looking for, and add a photo if it helps. On a phone you do not need a
   photo to carry on: below the **Add Photos** button is a small **Skip** link, which takes you to
   the details screen. If you add a photo, **Next** stays greyed out until the photo has finished
   uploading. On the details screen, with no photo of your own, a description helps people know
   what you want. If you leave it empty, what you are looking for is used as the description; if
   that is under 3 characters, the screen asks you for a description before you move on.
3. Enter your postcode. As with an OFFER, Freegle works out where you are from it.
   The last step says why too if the post button is off, for example because your saved
   postcode no longer works or your account is deleted.
4. Confirm your email if you are not logged in, then click **Freegle it!**

A WANTED has no delivery or deadline step. People who have the item can reply to you.

## The chat: arranging collection

![Your chats](assets/chats.png)

Everything after the first reply happens in the **chat** (`/chats`).

- **Agree a time and place** to collect, in your own words.
- **Share an address** privately using the address button, so the other person knows
  where to come. You can save addresses in your [account settings](your-account.md) for
  next time.
- Send photos in the chat if you need to.
- Freegle may nudge the person offering to check whether they have had a reply, and to
  chase up no-shows, so conversations do not go cold.

If the person offering **promises** the item to you, you will see a "promised to you"
banner in the chat.

Occasionally a message you or the other person sends gets held for a moderator to look at
first, rather than blocked outright - Freegle still delivers it to the chat straight away,
just with a warning banner on it so you know it is under review.

### Staying safe

- Arrange collection somewhere you are comfortable, and tell someone where you are going.
- Keep the conversation in the Freegle chat until you are ready to share contact details.
- You can **report** a chat or a post to the moderators, or **block** someone, from within
  the chat if anything feels wrong. Blocking hides the conversation and stops their messages
  and nudges reaching you, and withdraws any promise you had made them. It stays in place,
  even if you open the conversation to look at it, until you choose **Unblock**.
- **Worried about a child?** Freegle does not allow child sexual abuse and exploitation of any
  kind. The child safety standards (`/child-safety`) say how to report a concern and what we
  do about it. If a child is in immediate danger, call 999.

## When you have it: marking it RECEIVED

If you posted a WANTED and got the item, mark your post as **RECEIVED**. This closes it
and lets you thank and rate the person who helped. Open the post under **My Posts** and
choose **Mark as RECEIVED**, or use the link in the "What happened to ..." email.

(When you collect an item from someone else's OFFER, it is *they* who mark their post
TAKEN. You do not need to do anything, though a thank-you in the chat is always welcome.)

After you have given or received something, Freegle may ask, the next time you visit, "How did
it go?", listing the people you dealt with. Tap thumbs up or thumbs down for each, or **Skip**. It
asks at most once a day, and only about people you have not rated.

## A few ground rules

The full rules are one page, the same for everyone: `/rules`. A few worth knowing before
you start:

- **Everything is free.** Do not offer or ask for payment, and do not swap item for item.
  Freegle is about giving, not trading.
- **Only legal items.** If something cannot legally be given away, it is not for Freegle.
- **Some items come with safety guidance.** Things like car seats, cycle helmets and cot
  mattresses can be freegled, but check the guidance a moderator may attach to the post,
  and use your judgement. When you post a WANTED for one, a note under the name box says
  what to ask about, such as a car seat's make, model and age.
- **Do not use auto-responders.** Automatically replying to lots of posts looks like spam
  and can get your account removed. Going away? Pause your Freegle emails in Settings
  instead.

## Next steps

- Want to give something back? See [Giving something away](giving.md).
- Manage your emails and profile in [Your account](your-account.md).
