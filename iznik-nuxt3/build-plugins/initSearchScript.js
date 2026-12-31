// The first inline script in the page head. It runs before any other script, our own or a
// third party's.
//
// It keeps the address's query in window.__initSearch, because on prerendered pages the router
// rewrites the address during hydration, before app.vue and the pages that sign in from an
// emailed link (?u=&k=) get to read it. The value is not enumerable, so it does not show up in a
// list of the window's properties. window.__initPath keeps the path the page was opened on, so
// that a check on the opening query can tell when the member has moved on to another page.
//
// Where stripKey is set it then takes the login key (k) out of the address, so that ad and tag
// scripts loaded later cannot read it from location or send it on as the referrer. Everything
// else in the address, u, src and utm_* included, is left exactly as written. ModTools reads the
// key from its route, so it does not strip it.
export function initSearchScript(stripKey) {
  const keep = `var s=window.location.search;try{Object.defineProperty(window,'__initSearch',{value:s,writable:true,configurable:true,enumerable:false})}catch(e){window.__initSearch=s}try{Object.defineProperty(window,'__initPath',{value:window.location.pathname,writable:true,configurable:true,enumerable:false})}catch(e){window.__initPath=window.location.pathname}`

  if (!stripKey) {
    return `(function(){${keep}})()`
  }

  const strip = `try{if(s.length>1){var all=s.substring(1).split('&'),kept=all.filter(function(p){return p.split('=')[0]!=='k'});if(kept.length!==all.length){window.history.replaceState(window.history.state,'',window.location.pathname+(kept.length?'?'+kept.join('&'):'')+window.location.hash)}}}catch(e){}`

  return `(function(){${keep}${strip}})()`
}
