// Source-path handling for the monocart coverage run in playwright.config.js.
//
// The suite drives two Nuxt apps: the main site and ModTools, which extends it.
// ModTools overrides some main files under the same relative path (app.vue,
// layouts/default.vue, pages/index.vue, ...). monocart strips "../" from
// sourcemap sources, so ModTools files were reported under paths that do not
// exist in the repo (components/ModAdmin.vue), and where both apps have the
// same file they collided: monocart keys its output by path alone, so whichever
// version it handled last replaced the other, and that depended on the order
// test workers finished.
//
// Sources the ModTools app owns are reported at their real path, modtools/<path>
// relative to iznik-nuxt3. Layer files ModTools merely bundles from the main
// tree keep their path and still merge with the main app's coverage of them.

const OWNED_PREFIX = 'modtools/'

// In a Nuxt build the maps live in .output/public/_nuxt, three levels below the
// app root, so a source owned by the app being built starts "../../../" and a
// source from its parent layer starts "../../../../".
const OWNED_SOURCE_DEPTH = 3

const isModtoolsDist = (distFile) =>
  typeof distFile === 'string' && distFile.split('/')[0].includes('modtools')

const leadingParentCount = (url) => {
  const match = /^(?:\.\.\/)+/.exec(url)
  return match ? match[0].length / 3 : 0
}

// monocart calls this for each sourcemap source with (path, { url, distFile }),
// and again for istanbul data with (path, item), which has neither field.
function coverageSourcePath(sourcePath, info) {
  if (!info || typeof info.url !== 'string' || !isModtoolsDist(info.distFile)) {
    return sourcePath
  }

  return leadingParentCount(info.url) === OWNED_SOURCE_DEPTH
    ? OWNED_PREFIX + sourcePath
    : sourcePath
}

// Our application's own folders. A folder matches at the start of the path or after a slash: the
// main site's sources are reported relative to iznik-nuxt3 (composables/useMe.js) and ModTools'
// under modtools/ (modtools/composables/useModMe.js). Matching only "/composables/" left out
// every main-site composable and store, so moving code out of a component into a composable
// looked like lost coverage.
const APP_DIRS = /(^|\/)(pages|components|layouts|composables|stores)\//

// monocart calls this for each source after coverageSourcePath has named it.
function coverageSourceFilter(sourcePath) {
  return (
    // Include files that look like our source code
    (sourcePath.includes('.vue') || APP_DIRS.test(sourcePath)) &&
    // Exclude problematic paths
    !sourcePath.includes('node_modules/') &&
    !sourcePath.includes('data:') &&
    !sourcePath.includes('blob:') &&
    // Sentry error-filter composable: its branches fire only
    // on specific browser/3rd-party errors (Leaflet, Freestar,
    // NotReadableError, etc.) that e2e tests don't trigger.
    // Counting it in Playwright's denominator means every new
    // error class we add drops coverage — Vitest unit tests
    // cover it properly, so exclude from Playwright only.
    !sourcePath.includes('useSuppressException') &&
    // Uppy retry-coalesce composable: its branches fire only
    // on Uppy upload errors / state-corruption exceptions
    // that Playwright e2e flows don't trigger. Unit-tested
    // via the host components; excluded from Playwright to
    // avoid dragging per-job coverage down.
    !sourcePath.includes('useUppyRetryCoalesce') &&
    // ChatMobileNavbar: 198 relevant L+B, consistently 0%
    // covered across every Playwright run (master + PR).
    // It only renders in the mobile chat layout path that
    // the e2e suite does not navigate into, so it is pure
    // denominator noise. Unit tests cover it.
    !sourcePath.includes('components/ChatMobileNavbar') &&
    // useHaptics: native-only Capacitor haptic feedback;
    // all methods are no-ops on web so Playwright never
    // exercises them. Unit-tested via useHaptics.spec.js.
    !sourcePath.includes('useHaptics') &&
    // give/mobile/photos: app-only give-flow page for
    // attaching photos before posting; Playwright e2e tests
    // run against the web build and never navigate here.
    // Unit-tested via pages/give/mobile/photos.spec.js.
    !sourcePath.includes('give/mobile/photos') &&
    // GeneratedAvatar: the variant is allVariants[hash(name) % 6],
    // so the spots and tiles branches are reached only for two of
    // the six variants, and whether a run happens to render a
    // member whose name lands on one of them is chance. Those two
    // lines alone swing the whole Playwright suite by ±0.07% -
    // master failed against itself across 6ef68f343 (21.976%) and
    // 53d476e3d (22.048%). Excluded from Playwright only; the unit
    // spec pins both variants by name and covers the file 100%.
    !sourcePath.includes('GeneratedAvatar') &&
    // stores/mobile: the app's start-up, push notifications and deep links. Its own header says
    // it does nothing on the web, so Playwright, which runs the web build, never reaches it.
    !sourcePath.includes('stores/mobile.js') &&
    // useSessionRestore: Android Block Store; every call is behind an Android platform check.
    !sourcePath.includes('useSessionRestore') &&
    sourcePath.length < 300
  )
}

module.exports = { coverageSourcePath, coverageSourceFilter, OWNED_PREFIX }
