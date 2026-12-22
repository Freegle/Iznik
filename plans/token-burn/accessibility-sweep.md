# Candidate: an accessibility check in CI, and the fixes that make it pass

Status: draft
Last reviewed: 2026-12-09

## Goal

An automated accessibility check (axe-core) runs in Playwright over the member pages the PR lists
and the main ModTools screens. The lint rules for accessibility are turned up. Every serious or
critical violation is fixed: text alternatives for images, labels on form controls, controls that
work from the keyboard, and focus handling in modals. The check then fails CI on any new
violation. It is for members who use a screen reader, a keyboard or a switch device, and for
volunteers who use ModTools the same way.

## Why it qualifies

- Token-heavy because: the fixes touch hundreds of components in two apps (about 730 Vue files
  between them), and each fix has to be checked in a browser run, which is weeks of mechanical
  edits and debugging.
- Unattended because: once the standard is chosen, the axe report is the oracle and the work needs
  only the local test stack, with no production access and no outside party. The first PR depends
  on how many dynamic pages the e2e fixtures can seed, which the builder finds out and records.
- Worth it because: members and volunteers who use a screen reader or keyboard cannot reliably use
  some pages today, and nothing stops new problems arriving. This is the weakest test. No member
  or volunteer report asking for this was found in plans or docs. The first axe run will give the
  number.

## What exists today

Counts below were made with a short Node script that reads every `.vue` file under
`iznik-nuxt3/pages`, `components`, `layouts` and `modtools/{pages,components,layouts}` plus the two
`app.vue` files, and matches opening tags across lines. A second regex count lands within a few of
these, so treat them as rounded estimates. A tag with a dynamic `:alt` counts as having alt even if
the value is empty. A click handler counts only when it is on a `div`, `span`, `i`, `li`, `p`,
`td`, `tr`, `img`, `svg` or heading.

- `iznik-nuxt3/package.json` - no axe-core, pa11y, Lighthouse or other accessibility test package.
  `@playwright/test` ^1.62.0 is there (line 69). `eslint-plugin-vuejs-accessibility` ^2.6.2 is a
  dev dependency (line 79).
- `.circleci/orb/freegle-tests.yml` - searched for axe, accessibility and a11y. No match for any
  accessibility check. The Playwright jobs exist, so a new spec runs in the current pipeline. The
  job fails the build when any spec fails (around line 1971).
- `iznik-nuxt3/eslint.config.mjs` (lines 3 to 31) - loads the plugin but enables only two of its
  rules, both at error: `anchor-has-content` and `label-has-for`. The other rules in the plugin
  (for example alt text, click events with key events, no static element interactions) are off.
- `iznik-nuxt3/tests/e2e/` - 67 `*.spec.js` files (counted with `ls`), none checks accessibility.
  `playwright.config.js` is the shared config.
- `iznik-nuxt3/tests/e2e/fixtures.js` and `tests/e2e/utils/` - login and navigation helpers exist.
  Unknown whether they can seed one page of each dynamic kind (post, chat, profile). The builder
  lists the pages that cannot be reached and records them in the PR.
- `iznik-nuxt3/pages` - 91 `.vue` files. `iznik-nuxt3/modtools/pages` - 37.
  `iznik-nuxt3/components` - 357. `iznik-nuxt3/modtools/components` - 237.
- Images with no `alt` (member site): about 8 of about 60 `<img>`, about 62 of about 81 `<b-img>`.
  `<ProxyImage>` (27) has one tag with no `alt`; `<OurUploadedImage>` (37) always passes one. Both
  components default it to `null` (`components/ProxyImage.vue` line 61,
  `components/OurUploadedImage.vue` line 70), so some values may be empty at run time. unknown how
  many.
- Images with no `alt` (ModTools): 1 of 5 `<img>`, 3 of 6 `<b-img>`.
- Click handlers on non-interactive elements: about 90 on the member site (2 with a `role`, none
  with a `tabindex`) and about 30 in ModTools (3 with a `role`, none with a `tabindex`). Keyboard
  users cannot reach these.
- Modals: 66 `<b-modal>` uses in 62 member files and 35 in 34 ModTools files. Whether each returns
  focus on close is unknown until axe and a browser run show it.
- `aria-` or `role=` appears in about 95 files and `aria-label` in 54 files (`grep -l` over the
  same folders). So some work exists, but it is patchy.
- `docs/developers/reference/browser-testing.md` (lines 265 to 276) - the only accessibility text in
  `docs/`: a manual note on contrast ratios (4.5:1 normal text, 3:1 large text), checked by eye in
  DevTools. No page covers an automated check.
- `plans/token-burn/` and `plans/future/` - no existing plan for accessibility.
- Brand colours and contrast: unknown. Nobody has measured them. The first axe run will say.

## Decisions settled

- **The check is axe-core inside Playwright, using the existing e2e stack.** The e2e specs
  (`iznik-nuxt3/tests/e2e/`) already log in and visit pages, so a new spec reuses them and adds no
  new runner. A builder's choice that changes nothing for members.
- **The gate is a ratchet, not an all-at-once switch.** The first PR records the current violations
  as a baseline and fails only on new ones. Each fix PR lowers the baseline. Reason: the Playwright
  jobs fail the build on any failed spec (`.circleci/orb/freegle-tests.yml`), so a gate with no
  baseline would turn CI red until every fix landed. The baseline is stored as one file per area
  (member, modtools, contrast), so the fix PRs do not edit the same file. A builder's choice that
  changes no member behaviour.
- **Lint rules go up with the fixes, not before.** Each lint rule is turned on at error in the same
  PR that fixes the files it flags, so the pre-commit lint hook (`iznik-nuxt3/pre-commit`) never
  blocks other work.
- **Fixes keep the look of the page except contrast and focus outlines.** A builder's choice: it
  changes no behaviour for members. Contrast stays an open question below.

## Open questions for Edward

- Which standard and level? Recommended: WCAG 2.1 AA, serious and critical findings fail CI,
  minor and moderate are only reported, because it keeps the first sweep finite.
- Should colour contrast fixes that change how the brand colours look go ahead? Recommended: yes,
  in their own PR with before and after pictures, and the smallest change that passes, so the brand
  owner can read one PR and refuse it without blocking the rest.
- Should decorative images get an empty alt and content images a short plain-English alt, with
  member photos using the post title? Recommended: yes, because it is the standard rule and needs
  no new copy decisions.
- May the axe spec add up to about 10 minutes to the Playwright job? Recommended: yes, run it as
  one separate spec on one worker, because CI time on the single runner is the limit.

## External prerequisites

- [x] A local test stack that runs the Playwright specs. In hand: `iznik-nuxt3/playwright.config.js`
  and the CI Playwright jobs.
- [x] An axe-core package that can be added to `iznik-nuxt3/package.json`. In hand: it is a public
  package. Its licence must pass `check-licences` (`.claude/rules/conventions.md`, "Every shipped
  dependency has an AGPL-compatible licence"). axe-core is MPL-2.0, which that rule allows. It is a
  test dependency, so it is not shipped.
- [ ] The four answers above. Edward, before go.

## Tasks

| # | Task | Depends on | Parallel track | Touches |
|---|------|-----------|----------------|---------|
| 1 | Add the axe spec over the member pages and main ModTools screens it can reach, with one baseline file per area and a report of violations by rule. Fails CI on any violation not in the baseline. Adds a docs page. | - | A | iznik-nuxt3 tests, orb |
| 2 | Text alternatives and labels, both apps: image alt text, form labels, with the lint rules for them at error. Lowers the baselines. | 1 | B | iznik-nuxt3 pages, components, modtools |
| 3 | Keyboard access for the click handlers (about 90 member, about 30 ModTools) and modal focus, both apps, with their lint rules at error. Lowers the baselines. | 1 | C | iznik-nuxt3 pages, components, modtools |
| 4 | Colour contrast fixes, only if Edward says yes. Smallest change that passes. | 1 | D | iznik-nuxt3 assets, components |

Tasks 2 and 3 can overlap on a component that has both an unlabelled control and a click handler.
Whichever lands second rebases. Task 4 touches styles. Each has its own baseline file, so they do
not collide there.

## Acceptance

- The axe spec visits every page the PR lists, and the PR names each page it could not reach and
  why. It reports no serious or critical violation outside the baseline.
- At the end of tasks 2 and 3 the member and ModTools baselines hold no serious or critical
  violation, apart from any contrast findings left for task 4.
- A deliberately added unlabelled button or image with no `alt` makes the CI check fail, and the
  failure message names the page and the rule.
- The accessibility lint rules named in the PRs are at error in `eslint.config.mjs`, and lint
  passes.
- A reviewer can run the axe spec on a clean checkout and see the same violation counts as the PR
  states.
- Tab through the sign-in, give and reply pages and every control gets focus in a visible order.
- Open and close one modal with the keyboard and focus returns to the button that opened it.
- A page under `docs/developers/reference/` says how to run the check, how to read the baselines
  and how to add a page to the list.

## Review burden

- PRs: 4 (3 if Edward declines the contrast PR). Each UI PR carries the violation counts before and
  after, by rule, and a screenshot of one changed screen for each kind of fix.
- Docs page to add, with `covers:` the new spec, `iznik-nuxt3/eslint.config.mjs` and the baseline
  files: `docs/developers/reference/accessibility.md`.

## Out of scope

- Screen reader testing in the native app. unknown whether the app renders the same pages; this
  plan checks the web build only. TalkBack and VoiceOver checks are not part of this.
- WCAG AAA, and the minor and moderate axe findings.
- Rewriting content, such as plain English copy or reading level.
- Captions or transcripts for video, and anything in the emails.

## Related plans

- `plans/token-burn/modtools-by-role.md` - linked: it also edits ModTools pages and components
  (its tasks 2, 3 and 5). Fixes here are small edits to controls, so the two can conflict on a
  file. Whichever lands second rebases.
- No plan in `plans/future/` or `plans/active/` covers accessibility.
- `docs/developers/reference/browser-testing.md` - linked: holds the manual contrast note that this
  replaces with a check.
