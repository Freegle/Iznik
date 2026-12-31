// Leaflet tooltips and innerHTML read a string as markup. Community names are typed by
// moderators, so anything that came from the server goes through this first.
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
