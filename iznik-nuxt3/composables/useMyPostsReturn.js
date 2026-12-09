// Putting My Posts back where the member left it.
//
// My Posts is kept alive, so coming back shows the same page. The router's own
// scroll restore is not enough on its own: anything above the reply they left
// from can change while they are in the chat (the "waiting for you to reply"
// warning, a reply count, a promise), which moves that reply. So on a return
// the router leaves the scroll alone (see scrollToTop in pages/myposts.vue)
// and the page puts the reply back exactly where it was on screen.

// The arrival token of the My Posts page in memory: see pages/myposts.vue.
let keptToken = null

// Where to put the page back: the reply row the member left from and where it
// was on screen, else how far the page was scrolled.
let anchor = null
let leftScrollY = 0

export function setKeptToken(token) {
  keptToken = token
}

// True when the history entry now shown is the one the page in memory is
// showing, so the page, not the router, restores the scroll.
export function isMyPostsReturn() {
  return (
    import.meta.client &&
    keptToken !== null &&
    window.history.state?.myPostsArrival === keptToken
  )
}

export function setReturnAnchor(el) {
  anchor = el ? { el, top: el.getBoundingClientRect().top } : null
}

export function noteLeftScroll() {
  leftScrollY = window.scrollY
}

// Idempotent, so it can be repeated once layout has settled.
export function restoreReturn() {
  if (anchor?.el?.isConnected) {
    const moved = anchor.el.getBoundingClientRect().top - anchor.top
    if (moved) {
      window.scrollBy(0, moved)
    }
  } else {
    window.scrollTo(0, leftScrollY)
  }
}

export function clearReturn() {
  anchor = null
}
