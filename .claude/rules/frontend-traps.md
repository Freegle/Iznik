---
paths:
  - "iznik-nuxt3/**/*.vue"
  - "iznik-nuxt3/**/*.js"
  - "iznik-nuxt3/**/*.mjs"
  - "iznik-nuxt3/patches/**"
---

# Traps in the Nuxt frontend

## `process.client` is a Nuxt 3 define and Nuxt 4 does not set it

Nuxt 3's vite builder defines `process.client` / `process.server` / `process.browser`. Nuxt 4's
does not. So on Nuxt 3 these guards work and are not dead code; the moment Nuxt 4 lands, every
surviving guard evaluates undefined and **its body silently never runs**. No error, no warning,
no test failure.

Write `import.meta.client`. Unit tests cannot catch a missed conversion: `vitest.config.mts` has
a pre-transform that rewrites `import.meta.client` to the literal `true` in app source, so a
guard is always live under test whichever flag it reads. Find them by grep, not by testing.

## Three `await`s that can hang forever

1. **`api/BaseAPI.js` returns a promise that never settles** for any aborted request. It is
   deliberate, to keep abort-on-unload out of Sentry, but a caller awaiting it gets neither success
   nor catch. Aborts come from logout.
2. **`stores/misc.js waitForOnline()`** polls every second with no timeout and no reject, and
   `$requestv2` awaits it *before* fetching. If `online` sticks false, everything downstream
   stops.
3. Persisted upload state can leave a member permanently unable to post.

When a member reports "it just spins forever" rather than an error, look here before looking at
the endpoint.

## A failed API call is a Sentry issue only for a 400, a 500 or "no reply"

`composables/useApiFailurePolicy.js` decides. A 401, 403, 404, 409, 410 or 429 is an answer, not a
fault, and goes to the client log only. A call with no reply, or a 502, 503 or 504, is one issue
(`api-unreachable`) with the endpoint as a tag. The thrown `APIError` carries `failureHandled` and
`sentryReported`, so the Vue handler and the unhandled-rejection listener do not report it again.

`fetchRetry` rejects on every 4xx and only resolves on 2xx, so code in `$requestv2` after the
`await ourFetch` can never see a 401. A status check there is dead; handle statuses after the
`catch`. A unit test that mocks `fetchRetry` to resolve `[401, {}]` runs code that production
cannot reach.

A `ref` is always truthy: `if (me && ...)` tests the ref, `if (me.value && ...)` tests the member.
The first made a signed-out visitor's page fetch chats and notifications and get a 401 each time.

## `SpinButton` spins for 20 seconds when a handler returns early

`SpinButton` emits `handle` with a `finishSpinner` callback and arms a 20 second forgotten
callback timer. A handler that returns without calling it spins for the full 20 seconds, then
reports to Sentry.

**The usual cause is a validation guard, not an async bug**: `if (!ok) { warning = ...; return }`
placed before the work. Moderators report it as the send having hung, with no idea what was
wrong. Call the callback on **every** early-return path.

## Do not remove `autocapitalize="none"` from the chat or comment boxes

It is not working around a fixed iOS bug. With `autocapitalize="sentences"`, iOS turns Shift on
at the start of a sentence, so Return reports `shiftKey: true` and our send-on-enter handlers
treat it as a newline. The keyboard is behaving as designed; the attribute is the fix.

## A range input moves its value on a press anywhere on the track

`<input type="range">` jumps the handle to wherever the track is pressed. On a phone that makes
the beginning of a scroll indistinguishable from a deliberate adjustment, so members found their
ChitChat distance had changed and nothing said why.

It is easy to fix the wrong half of this. `touch-action: pan-y` and a `preventDefault` on wheel
both look like the cause, both are worth having, and neither stops a plain press on the track
from moving the handle. The suite passed after that first attempt and the complaint stayed.

`RangeSlider.vue` covers the track either side of the handle with two inert divs, leaving a gap
around the handle, so the only press the input can receive is one on the handle itself. The gap
is positioned from the same fraction the browser lays the handle out with, and sized from the
same custom property that sizes the handle, so the two cannot drift apart. Change the handle
size in `--range-slider-thumb` and nowhere else.

Unit tests cannot see any of this: jsdom has no layout, so the covers are in the DOM in the
right order whatever their geometry would really be. Check it in a browser, with
`document.elementFromPoint` at the handle and at both ends of the track.

## Enter bound twice sends twice

A comment box bound `keydown.enter` on the wrapping element **and** `keyup.enter` on the
textarea inside it. One key press fired the send twice, and because the box is cleared only
after the send resolves, both calls passed the non-empty check and both posted.

It surfaced as an **editing** bug: the member saw their original and edited text side by side,
because they had unknowingly posted twice and then edited one copy. Two rows with the same
author, the same parent and the same timestamp is the signature.

Bind the key once, and clear or disable the input before awaiting.

## A setup function that registers a watcher per call

`modtools/composables/useModMessages.js` `setupModMessages()` carries a comment forbidding
watchers inside it, and then registers several. Each call adds another `watch`, and each firing
watch triggers a full clear-then-refetch. The cost is invisible locally and shows up as repeated
identical API calls in production logs.

When a composable's setup runs per component instance, anything it registers is per instance
too. Check before adding a watcher, an observer, or an interval.

## Stores, SSR and registration

- **Calling `useXStore()` after an `await` in SSR** throws "no active Pinia", most visibly
  during prerender. Capture the store before the first await.
- **A new store used by a ModTools page must be registered in that app's init**, or it is simply
  absent at runtime.
- **An unguarded top-level await in a component silently fails the thing it was opening.** A
  rejected fetch left a reply overlay that never appeared, with no error shown.

## Editing the chat has three headers to choose from

Chat has three header implementations and the one members actually see is inline markup, not the
component named `ChatHeader`, which is ModTools only. Changing the obvious file changes nothing
for members.

## A widget a third party draws for us can fail without saying so

`LoginModal` leaves an empty element for Google to draw the sign-in button into, and Facebook's
SDK decides whether its button is usable. Neither tells us when it goes wrong, and both go wrong
in the field: Facebook login was dead on the iOS app for five days in August 2026, and in
September 2026 a member's login screen had no Google button at all, because Google's script never
delivered one.

The shape to avoid is asking a third party to draw something and then trusting that it did.
**Check the result, retry, and report**: `drawGoogleButton` measures the element afterwards, so a
button never drawn and a button drawn too small to use are both caught. Code that only checks the
call returned cannot tell either from success.

Three things make this worse than it sounds:

- **An empty container is not necessarily blank.** `.social-button--google` carries
  `border: 1px solid` and `min-height: 42px`, and sits in a centred column, so an empty one
  shrink-wraps to a **1px wide, 42px tall grey line**. That is what the member photographed. It
  reads as a broken button rather than a missing one, which sends you looking for why Google drew
  it wrong instead of why Google drew nothing. Reproduce the empty state and measure it before
  believing either story.

- **A flag that nothing ever sets reads as "never blocked".** `showSocialLoginBlocked` was
  declared, read in two computed properties, and assigned nowhere, so the "social sign in
  blocked" warning could not appear for Google however broken it was.

- **Waiting is not failing.** The script is deliberately held back until the browser is idle for
  a first-time visitor, so a retry loop that counts those ticks as attempts will report every
  slow visitor as broken. Only count an attempt when we actually asked.

## Libraries and packaging

- **A bare `leaflet` import loads a second Leaflet and overwrites `window.L`.** The package entry is the
  UMD build, which ends `window.L = exports`. vue-leaflet does it when the global is unset, and
  `leaflet-control-geocoder` does it always. Bounds built from one copy then fail the other's
  `instanceof`, so `fitBounds` throws "Bounds are not valid" and `flyToBounds` reads
  `_northEast.lat` of an empty object. No error names the cause. `build-plugins/leafletAlias.js`
  sends the bare specifier to the ES build; keep every import on `leaflet/dist/leaflet-src.esm`.
- **`loadLeaflet()` must not skip the extensions when `window.L` is already set.** The vue-leaflet plugin
  sets it first, and wicket-leaflet then never loaded (`this.construct[this.type]`).
- **Nothing sets `window.L` at import time, so a script that reads it must load after `loadLeaflet()`.**
  The drawing tools (`@geoman-io/leaflet-geoman-free`), `wicket/wicket-leaflet` and `leaflet-draw` are
  old-style scripts that read the global `L` as they load. With the alias above, `import 'leaflet'`
  no longer sets it as a side effect, so one of them as a static import throws "L is not defined"
  ("Can't find variable: L" in Safari) and the page falls to the error view. Import them
  dynamically, after `await loadLeaflet()`. This took the ModTools map down for every moderator in
  November 2026, and the component's unit test did not see it because it mounts a stand-in.
  `leaflet-single-instance.spec.js` now checks the order from the source.
- **`<b-alert show>` never appears.** bootstrap-vue-next's `BAlert` shows only while its model value
  is true; `show` is the bootstrap-vue 2 attribute and does nothing, with no warning. Use
  `:model-value="true"` (or `v-model`) and control it with `v-if`. Unit tests stub `b-alert`, so they
  pass either way. Eight alerts were hidden like this until December 2026, among them the Related
  Members "why these two" note. `b-alert-visibility.spec.js` now checks the source.
- **Lockfiles are not interchangeable between npm 10 and npm 11.** A lockfile written by one
  fails a clean install under the other.
- **Capacitor's plugin allowlist overrides dependency scanning**, so adding a dependency is not
  enough; it must be listed.
- **A white screen on app launch** is usually the combination of no splash plugin, an empty body
  in the entry HTML, and a root component that suspends.

## Every button is kept on one line, site-wide

`assets/css/buttons.scss` sets `button { white-space: nowrap !important; }`. A button whose label
can be a sentence (an answer option, a problem title, a step name) therefore runs off the right
edge of a phone screen, with no error and no scrollbar, and a scoped `white-space: normal` does
nothing. Wrap it with `white-space: normal !important` on a more specific selector, as
`components/ModSysAdminUxFunnelChart.vue` does for its row labels, and check it at phone width.
The member question card (components/MicroVolunteeringUxPrompt.vue) is the second place this bit.

## A filter the old API ignores shows unfiltered figures as filtered

The frontend ships itself: a green master merges to `production` and Netlify builds it. The Go API
is rebuilt by hand, hours or days later. A tab that sends a new filter parameter is therefore
**live before the code that honours it**. The old API ignores a parameter it does not know and
answers 200 with the figures for everyone, so the screen says "Device: iOS app" over figures that are
not cut by device, and both test suites pass.

- Every filtered answer must say which filters it used (`filters`) and which it left alone
  (`ignored`), and the frontend must compare that with what it asked. An answer with no
  `filters` at all is an old server: say its figures may not be filtered
  (`filterNotes` in `modtools/composables/useUxFormat.js`).
- Compare the echo with the request **that produced that answer**, not with the newest request.
  While a changed filter loads, the slot still holds the answer to the one before, so comparing
  its echo with the new request prints the old-server warning on every filter change, from a
  server that is up to date. The sentence then means nothing, and a real old server is missed. The
  store keeps what each answer was asked with (`answered` in `modtools/stores/ux.js`) and
  `store.notes(name)` reads it.
- Say so in the PR description: deploy the Go change first.

## Change the address with `router.replace`, never `push`, inside a view

`plugins/back-navigation.client.js` tracks paths only. For someone who arrived on a link, the first
Back after a pushed **query** change calls `router.replace('/')` and sends them to the home page.
A view that keeps its state in the query string (the SysAdmin UX tab, `composables/useUxView.js`)
must write it with `replace`, so there is no history entry for Back to find and Back leaves the
page, which is what a person expects. Do not call `replace` when the new query equals the current
one: a date filter emits on mount.

## An `onErrorCaptured` hook that returns `false` also stops the report

Returning `false` ends Vue's error propagation, so `app.config.errorHandler` is never called. That
is where Sentry is wired in (`plugins/sentry.client.ts`) and where
`plugins/something-went-wrong.client.js` sits. A component that catches a child's error to draw
its own notice and returns `false` reports nothing: no Sentry event and no console line, and the
person sees only the notice. Return nothing, as `modtools/components/ModSysAdminUx.vue` does, and
the error carries on to the handler. On the client Nuxt's root only turns a fatal Nuxt error into
the error page, so an ordinary error is not made worse by this.

In a unit test, Vue Test Utils re-throws any error that reaches the app handler while a component
is mounting. Mount the part that works, then open the part that fails, and give `global.config` an
`errorHandler` to see what was reported.

## A UX experiment switch must be a literal name, listed in the manifest

`tests/unit/uxExperimentsManifest.spec.js` finds switches by grepping the source for
`useExperiment('<name>')` and `flowArm(<flow>, '<name>')` with a string literal. A name held in a
variable or a wrapper that passes it on would be invisible to it, so that switch would never be
listed, never age out and never be cleaned up; the test now fails on any call whose name is not a
literal. A call under `tests/` is still not scanned. Write the literal at the call site.

Every switch needs an entry in `ux-experiments.manifest.json` (`name`, `opened` as `YYYY-MM-DD`,
`pr`). An entry more than 14 days old only prints a warning; more than 30 days (`max_age_days`)
fails the test on **every** branch, not only the one that added it, unless it has a future
`keep_until` and a `reason`. Remove the switch in the cleanup PR rather than raising the limit. The
manifest also tells the client which switches its own bundle contains, and only those are stamped
into `variant`, so a switch whose name is missing from it is counted as no arm at all.

The hourly read matches a name only at the start of the `variant` field or after a comma, so `give`
and `my-give` do not collide; it still reads better not to reuse one as the tail of another. See
`docs/developers/reference/ux-experiments.md`.

## A config key the frontend reads ships before the API allows it

The frontend ships itself: green master merges to `production` and Netlify builds it. The Go API is
rebuilt by hand, hours or days later. A key the new frontend fetches from `GET /config/<key>`, or an
answer shape it sends, is therefore **live in the browser before the Go code that serves it**. For a
key `isPublicConfigKey` (`iznik-server-go/config/config.go`) does not yet list, every page view gets
a 403. `BaseAPI` no longer sends a 403 to Sentry (it goes to the client log as
`api_failure_dropped`), so the symptom is a feature that silently does nothing for as long as the
deploy takes, not an alert. Nothing is wrong in either codebase taken alone, and both test suites
pass.

- Fetch such a key with `logError` off (`api(config).config.fetchv2(key, false)`), treat a refusal as
  "no value", and make the missing value mean the safe default (for an experiment, control).
- Deploy the Go change first, then let the frontend merge. Say so in the PR description; do not call
  the opposite order "harmless".
- The same goes for a new field or accepted value in a POST body: old Go answers 400, and the client
  must cope.
- UX experiments: `docs/developers/reference/ux-experiments.md`, "How arms reach members, live" and
  "Deploying it".

## A modal opened after a navigation can be thrown away, or cancel it

Something that should pop up "once the member reaches the next page" (after a reply, say) has two
silent ways to fail, and a unit test with one mounted copy catches neither:

- **Opened while the navigation is under way, it cancels it.** `useOurModal` registers a
  `beforeEach` guard that treats any navigation while a modal is shown as the back button: it hides
  the modal and calls `next(false)`. Only a route with `?noguard=true` gets through. The member stays
  where they were, with no error.
- **The router's `afterEach` is too early when the layout changes.** `/message` and `/chats` use
  different layouts, so `LayoutCommon` and everything mounted in it are unmounted and mounted again
  during the move. `afterEach` runs before that, so a modal opened there belongs to the copy that is
  about to go: it is thrown away, and the new copy never knew. Wait for Nuxt's `page:finish`
  instead, and keep the request somewhere outside the component (a module-level ref) until the copy
  that opens it is the one on the new page.

## My Posts is kept in memory, so nothing on it is mounted twice

`pages/myposts.vue` sets `keepalive: true`. While the member is on another page with the same layout
(chats, browse, ChitChat, settings) it is parked, not unmounted. Three things then go wrong with no
error, and a test that mounts the page once sees none of them:

- **A part that loads in `onMounted` or in setup never loads again.** Someone marks a post on Browse,
  taps My Posts and does not see it. Take the `visit` prop, as `MyPostsInterested` does, and load when
  it goes up. A return with Back is meant to leave the page as it was, so `visit` does not change then.
- **Anything drawn at the end of `<body>` stays on screen.** Vue leaves teleported content where it is
  when it parks a page, so an open modal covers the next page. `useOurModal` and
  `MessagePhotosModal` close themselves in `onDeactivated`; a new overlay must too.
- **Another page can empty a store this one is showing.** `messageStore.search()` resets the whole
  message store. My Posts checks for that when it is shown again.

Timers and listeners set up in a component also keep running until it is unmounted.

## A page a crawler has to read must not be inside `<client-only>`

`/terms`, `/privacy`, `/disclaimer`, `/help`, `/about` and `/security` wrap their whole body
in `<client-only>`, because Bootstrap components are not safe to render on the server. They look
complete in a browser, and the server sends a title and no words. Nothing fails: a unit test stubs
`client-only` and sees the text, and a browser test waits for the page to draw.

`/child-safety` is the page Google Play fetches when it reviews the apps, and an app update was
rejected in December 2026 because there was no such page. It is plain HTML with an `isr` route
rule, like `/compare/**`. `tests/e2e/test-child-safety.spec.js` asks the server for it and reads
the reply, and `tests/unit/pages/child-safety.spec.js` refuses a `client-only` or Bootstrap tag
in its source. Do the same for any other page a reviewer or a crawler must be able to read.

## An `isr` rule on a page's exact path fails the Netlify build, and only there

Write the rule as `'/child-safety/**': { isr: true }`, never `'/child-safety': { isr: true }`.
A page with an `isr` rule links to its data file, `<path>/_payload.js`. The Netlify build renders
every page that a rendered page links to, follows that link, and asks for the file. The `/**` form
covers it. The exact form does not: the request is treated as a page that does not exist, answers
404, and the build stops with "Exiting due to prerender errors". The live site then stays on its
last good build, and every later deploy fails the same way.

The dev server, the containers and CircleCI run with that step off
(`NUXT_NITRO_PRERENDER_ROUTES=false`), so everything passes until the Netlify preview on the pull
request goes red. Read that check before merging a change to `routeRules`.
`tests/unit/config/routeRules.spec.js` fails an exact-path `isr` rule for a page. Server routes
such as `/sitemap.xml` have no data file and are not affected.

## A `compiled` hook in the `nitro` config removes the Netlify server function

Never set `nitro.hooks.compiled` in `nuxt.config.ts`. Nitro's Netlify preset has a step of the same
name, which writes the server function, and ours replaces it. The build still passes, and the home
page and every other prerendered page load. Each page the server draws answers 404: `/browse`, a
post, and every ModTools page except the front one. Add to the preset's step from the `nitro:init`
hook instead, with `nitro.hooks.hook('compiled', ...)`, as `build-plugins/netlifyDeployProxy.js`
does. `tests/unit/config/netlifyServerFunction.spec.js` runs the real preset with our config.

A green Netlify check says only that the build finished. When a change touches the build, ask the
preview for a page the server draws, such as `/browse`, and compare its status with the live
site's. ModTools has no preview, so run its built server function.

## A plain button ignores a scoped border-radius

`assets/css/global.scss` rounds every button that has no `btn` in its class with
`button:not(.input-group button):not([class*="btn"])`. The `:not()` arguments count towards
specificity, so that selector is (0,2,2) and beats a scoped single-class rule such as
`.composer-prompt[data-v-x]` (0,2,0). A pill or round button styled that way renders with the
global 6px corners, with no warning. Nest the rule under its parent (`.row .chip`, which is
(0,3,0) once scoped) or give the button a class containing `btn`. Check the computed
`border-radius` in a browser; a unit test cannot see it.

## An edited library patch fails every build that keeps its `node_modules`

Netlify and the app builds start from the last build's `node_modules`, with the old patch already on
the library. `patch-package` cannot put an edited patch on top of that, so the build stops at "Failed
to apply patch". Outside CI it only prints a warning and leaves the library as it was. The test stack
installs a clean copy, so every test passes. Only the Netlify preview fails, and that looks like the
previews Netlify skips.

Leave the patch that is there alone and add a second one:

```bash
npx patch-package <package> --append <what-it-does>
```

The files are then numbered (`+001+initial`, `+002+what-it-does`) and applied in order. That works on
a clean copy, on a cached one with the first patch on, and on going back to one patch, as long as the
second changes different lines. Checked for `@vue-leaflet/vue-leaflet`, December 2026.

## See also

- `docs/developers/` for how the feeds and stores are meant to work.
- Testing notes live in `docs/developers/testing.md`.
