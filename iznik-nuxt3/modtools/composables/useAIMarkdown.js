// Turns an answer from the AI Support Helper into HTML for ModTools. The answer is the model's markdown and can
// quote member-written text, so the HTML is sanitised and nothing in it may load from elsewhere: no images, media,
// SVG, forms or styles. Links, lists, tables and code still show.
import { marked } from 'marked'
import DOMPurify from 'isomorphic-dompurify'

const FORBID_TAGS = [
  'img',
  'picture',
  'source',
  'video',
  'audio',
  'track',
  'svg',
  'math',
  'form',
  'input',
  'button',
  'style',
  'link',
  'iframe',
  'object',
  'embed',
]
const FORBID_ATTR = ['style', 'srcset', 'background', 'poster', 'src']

export function renderAIMarkdown(text) {
  if (!text) return ''
  return DOMPurify.sanitize(marked(String(text)), { FORBID_TAGS, FORBID_ATTR })
}
