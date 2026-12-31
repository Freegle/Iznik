// Leaflet tooltips and innerHTML read a string as markup. Names typed by moderators,
// such as community and area names, go through this first.
const ENTITIES = {
  '&': '&amp;',
  '<': '&lt;',
  '>': '&gt;',
  '"': '&quot;',
  "'": '&#39;',
}

export function escapeHtml(s) {
  if (s === undefined || s === null) return ''
  return String(s).replace(/[&<>"']/g, (c) => ENTITIES[c])
}
