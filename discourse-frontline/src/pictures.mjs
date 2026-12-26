// Which pictures of a thread the model is shown, and fetching them.

// A screenshot costs about 1,500 tokens each time the model reads the thread.
const MOST_PICTURES = 6

/**
 * The pictures to show, oldest first, as `[{postNumber, url}]`. When there are too many, those of the post
 * being looked at are kept, and then those of the newest posts.
 * @param posts `[{postNumber, pictures: [url]}]`
 */
export function pickPictures(posts, lookingAt, most = MOST_PICTURES) {
  const inOrder = [...posts].sort((a, b) => (b.postNumber === lookingAt) - (a.postNumber === lookingAt) || b.postNumber - a.postNumber)
  return inOrder
    .flatMap((p) => (p.pictures ?? []).map((url) => ({ postNumber: p.postNumber, url })))
    .slice(0, most)
    .sort((a, b) => a.postNumber - b.postNumber)
}

/** How many pictures each post has, by post number. */
export const countPictures = (posts) => Object.fromEntries(posts.filter((p) => p.pictures?.length).map((p) => [p.postNumber, p.pictures.length]))

/**
 * Fetch them. One that cannot be had is left out, and `onMissing` is told: the words of the thread are
 * still worth reading.
 * @returns `{pictures: [{label, mediaType, data}], shown: {postNumber: how many}}`
 */
export async function fetchPictures(discourse, picked, onMissing = () => {}) {
  const pictures = []
  const shown = {}
  for (const { postNumber, url } of picked) {
    const got = await discourse.picture(url)
    if (!got) {
      onMissing({ postNumber, url })
      continue
    }
    pictures.push({ label: `Picture ${pictures.length + 1}, from post ${postNumber}:`, ...got })
    shown[postNumber] = (shown[postNumber] ?? 0) + 1
  }
  return { pictures, shown }
}
