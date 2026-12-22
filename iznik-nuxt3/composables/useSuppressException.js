// A page served by a local or CI stack (freegle-prod-local.localhost,
// modtools-prod-local.localhost:9080, a dev server on http://localhost:3000).
// The app is served from https://localhost on Android and capacitor://localhost
// on iOS, so a bare localhost is local only over plain http.
export function isLocalStack({ hostname, protocol }) {
  return (
    hostname.endsWith('.localhost') ||
    hostname === '127.0.0.1' ||
    (hostname === 'localhost' && protocol === 'http:')
  )
}

// Scripts that are never ours. An exception thrown inside one of them is the
// vendor's, whatever page it lands on:
//   - Google sign-in (accounts.google.com/gsi): after its own status call fails
//     with a 400 it throws minified errors ("pa", "Na", "Ma") from an XHR
//     callback. Sentry "Error: pa": 65 web events in the 14 days to
//     2026-11-11, beside 1,532 from local stacks.
//   - btloader.com (ad recovery), imasdk.googleapis.com (video ads) and the ad
//     viewability score.min.js.
//   - Browser extensions, and the iabjs: bridge of Facebook's in-app browser
//     ("Java object is gone").
// Only the frame the error was thrown from is tested, and only for the error
// itself, not for errors it wraps as a cause, so an error in our own code that
// passes through or wraps one of these is still reported.
const THIRD_PARTY_SCRIPTS = [
  /^https:\/\/accounts\.google\.com\/gsi\//,
  /^https:\/\/([a-z0-9-]+\.)*btloader\.com\//,
  /^https:\/\/imasdk\.googleapis\.com\//,
  /\/score\.min\.js(\?|$)/,
  /^(chrome|moz|safari|safari-web)-extension:/,
  /^iabjs:/,
]

export function thrownByThirdParty(event) {
  // Sentry lists an error's causes first and the error itself last.
  const values = event?.exception?.values || []
  const ex = values[values.length - 1]
  const frames = (ex?.stacktrace?.frames || []).filter(
    (f) => f.filename && f.filename !== '<anonymous>'
  )
  // Frames are ordered outermost first, so the last is where it was thrown.
  const thrownAt = frames[frames.length - 1]

  return Boolean(
    thrownAt && THIRD_PARTY_SCRIPTS.some((re) => re.test(thrownAt.filename))
  )
}

// Robust suppression for Freestar ftUtils.js null-property errors
// (NUXT3-CES getPlacementPosition, NUXT3-D2H getInnerDimensions) operating on
// Sentry's parsed event frames. suppressException() below already matches on
// err.stack string contents, but some events reach Sentry with a stack that
// doesn't string-match (e.g. framework-wrapped TypeErrors where the original
// exception is reconstructed before beforeSend sees it). A frame whose filename
// is ftUtils.js AND whose function is one of Freestar's known null-property
// sites is a narrow Freestar signature — won't mask real bugs in our own code.
// A frame filed under a page's own URL rather than a script's: inline or
// injected script.
function isPageUrlFrame(frame) {
  const url = frame.abs_path || frame.filename || ''
  if (!/^https?:\/\//.test(url)) {
    return false
  }
  const path = url.replace(/^https?:\/\/[^/]+/, '').replace(/[?#].*$/, '')
  return !path.includes('/_nuxt/') && !/\.(m?js|vue|ts)$/.test(path)
}

export function suppressSentryEvent(event) {
  if (!event?.exception?.values) {
    return false
  }
  for (const ex of event.exception.values) {
    const frames = ex.stacktrace?.frames || []

    // A stack overflow whose every frame is filed under a page URL, which is how a
    // browser labels inline or injected script: the ad stack recursing during
    // header bidding (19 events, Chrome on iOS 26.5, 2026-11-14; minified yk/Ak,
    // breadcrumbs the Prebid SSP calls). Our own code is either a /_nuxt/ script
    // or, source-mapped, a .vue/.js/.ts path, so a recursion of ours is still
    // reported.
    if (
      frames.length > 0 &&
      (ex.type === 'RangeError' ||
        (ex.value || '').includes('Maximum call stack')) &&
      frames.every(isPageUrlFrame)
    ) {
      return true
    }

    // Google sign-in's minified errors ("Ma", "pa") again, from a copy that the Google app and
    // Chrome on iOS put in the page itself, so its frames carry the page's own URL.
    if (
      frames.length > 0 &&
      ex.type === 'Error' &&
      /^[A-Za-z]{2}$/.test(ex.value || '') &&
      frames.every(isPageUrlFrame)
    ) {
      return true
    }
    for (const frame of frames) {
      const isFtUtilsFrame =
        frame.filename?.includes('/ftUtils.js') ||
        frame.abs_path?.includes('/ftUtils.js')
      const fn = frame.function || ''
      const isFreestarFn =
        fn === 'getPlacementPosition' ||
        fn === 'Object.getPlacementPosition' ||
        fn === 'getInnerDimensions' ||
        fn === 'Object.getInnerDimensions'
      if (isFtUtilsFrame && isFreestarFn) {
        return true
      }

      // Third-party ad / IAB-TCF consent stack. These fire from anonymous/injected
      // ad scripts (Prebid header bidding + the TCF __tcfapiLocator frame-walk) with
      // no Freegle source frame, so match the exact vendor frame signature - our own
      // code source-maps to real files and never hits these:
      //   - RangeError "Maximum call stack size exceeded" in HTMLIFrameElement.get:
      //     the TCF locator recursing up cross-origin iframes (Sentry 7372856855,
      //     258 events / 78 users; breadcrumbs "TC String set" + "Prebid loaded").
      //   - TypeError null.document in an anonymous HTMLDocument handler: an ad
      //     bidder's document handler (Sentry 7377347048, 186 events / 75 users;
      //     breadcrumbs are the Prebid SSP fan-out - teads / criteo / rubicon / ...).
      const noSource = !frame.filename || frame.filename === '<anonymous>'
      if (
        fn === 'HTMLIFrameElement.get' &&
        (ex.type === 'RangeError' ||
          (ex.value || '').includes('Maximum call stack'))
      ) {
        return true
      }
      //   - TypeError null.document in CrossScreenBannerFormat: an ad resizing its own frame after
      //     the frame has gone (NUXT3-DWZ).
      if (
        (fn === 'HTMLDocument.<anonymous>' ||
          fn.startsWith('CrossScreenBannerFormat.')) &&
        noSource &&
        (ex.value || '').includes("reading 'document'")
      ) {
        return true
      }
    }
  }
  return false
}

export function suppressException(err) {
  if (!err) {
    return false
  }

  if (
    err.message?.includes('leaflet') ||
    err.message?.includes('LatLng') ||
    err.message?.includes('Map container not found') ||
    err.message?.includes('latLngToLayerPoint') ||
    err.stack?.includes('leaflet') ||
    err.stack?.includes('LMap') ||
    err.stack?.includes('LMarker') ||
    err.stack?.includes('layer') ||
    err.stack?.includes('latLngToLayerPoint') ||
    err.stack?.includes('_updatePosition') ||
    err.message?.includes('Map container not found')
  ) {
    // Leaflet throws all kinds of errors when the DOM elements are removed.  Ignore them all.
    console.log('Leaflet in stack - ignore')
    return true
  }
  if (
    // Safari leaves the message out of the stack, so look in both.
    [err.stack, err.message].some(
      (t) => t?.includes('chart element') || t?.includes('charts lib property')
    )
  ) {
    // GChart throws this when the page it was on has gone before Google's chart script arrives.
    // There is nothing left to draw, so ignore it.
    console.log('suppressException chart element - ignore')
    return true
  }

  // focus-trap library throws when a modal briefly has no tabbable elements during a transition
  // (e.g. while buttons are disabled during an API call). The error is transient — the modal
  // recovers — but if unsuppressed it reaches Nuxt's error handler and shows an error page.
  if (err.message?.includes('focus-trap must have at least one container')) {
    console.log('focus-trap timing error during modal transition - suppress')
    return true
  }

  // Freestar (third-party ad provider) ftUtils.js throws a range of null-property
  // TypeErrors from cross-origin iframes — getPlacementPosition reads
  // (this.isPlacementXdom?t:t.parent).document with t.parent=null (NUXT3-CES),
  // getInnerDimensions reads t.display with t=null (NUXT3-D2H). Match on the
  // Freestar signature (ftUtils.js filename or known Freestar function names in
  // the stack) rather than the generic message, so we don't mask real bugs in
  // our own code.
  if (
    err.stack?.includes('ftUtils.js') ||
    err.stack?.includes('getPlacementPosition') ||
    err.stack?.includes('getInnerDimensions')
  ) {
    console.log('Freestar ftUtils - suppress exception')
    return true
  }

  // Browser-native NotReadableError from file/camera/media reads. Sentry issue
  // NUXT3-D2P (568 events / 357 users). Typically fired on mobile Safari/iOS
  // when the user denies permission, an iCloud Photo is not yet downloaded,
  // the file disappears mid-read, the device is low on memory, or the user
  // cancels a file picker. Benign user-environment error, not a Freegle bug.
  // Match on the full inner phrase so unrelated NotReadableErrors still report.
  if (
    err.message?.includes('NotReadableError: The I/O read operation failed') ||
    err.toString?.().includes('NotReadableError: The I/O read operation failed')
  ) {
    console.log('NotReadableError I/O - suppress exception')
    return true
  }

  return false
}
