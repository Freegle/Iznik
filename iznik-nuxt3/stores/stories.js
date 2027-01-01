import { defineStore } from 'pinia'
import { nextTick } from 'vue'
import api from '~/api'
import { useUserStore } from '~/stores/user'

export const useStoryStore = defineStore('story', {
  state: () => ({
    list: {},
    recent: [],
    // Set when we've sent someone off to log in before they can tell us their
    // story (see composables/useStoryAdd.js). Logging in re-runs the setup of
    // the page they were on, so this can't live in the page.
    addWanted: false,
  }),
  actions: {
    init(config) {
      this.config = config
      this.fetching = {}
    },
    async fetchReviewing() {
      // V2 pattern: get IDs of stories needing review, then fetch each.
      const ids =
        (await api(this.config).stories.listv2({
          reviewed: 0,
          dontzapfalsey: true,
        })) || []

      this.list = {}
      await Promise.all(ids.map((id) => this.fetch(id, true)))
    },
    async fetchNewsletterReviewing() {
      // V2 pattern: get IDs of stories needing newsletter review.
      // reviewed=1, public=1 are the defaults, so only need newsletterreviewed=0.
      const ids =
        (await api(this.config).stories.listv2({
          newsletterreviewed: 0,
          dontzapfalsey: true,
        })) || []

      this.list = {}
      await Promise.all(ids.map((id) => this.fetch(id, true)))
    },
    async fetch(id, force) {
      if (force || !this.list[id]) {
        if (this.fetching[id]) {
          await this.fetching[id]
          await nextTick()
        } else {
          this.fetching[id] = api(this.config).stories.fetchv2(id, false)
          this.list[id] = await this.fetching[id]
          this.fetching[id] = null
        }
      }

      return this.list[id]
    },
    // Fetch several stories in as few requests as the API allows (20 ids each). A fetch(id) made
    // meanwhile waits for the batch instead of asking on its own. Each story in the answer carries
    // its author's public place, which goes into the user store so StoryOne does not ask for it.
    async fetchMultiple(ids, force) {
      const CHUNK_SIZE = 20
      const userStore = useUserStore()
      const needFetch = [...new Set(ids)].filter(
        (id) => (force || !this.list[id]) && !this.fetching[id]
      )

      const chunks = []
      for (let i = 0; i < needFetch.length; i += CHUNK_SIZE) {
        chunks.push(needFetch.slice(i, i + CHUNK_SIZE))
      }

      await Promise.all(
        chunks.map((chunk) => {
          const done = (async () => {
            let stories

            // A single id has no comma, so the API would answer with one story rather than a list:
            // ask for it on its own, below.
            if (chunk.length > 1) {
              try {
                stories = await api(this.config).stories.fetchMultiplev2(chunk)
              } catch {
                // Fall back to one request each, below.
              }
            }

            if (Array.isArray(stories)) {
              for (const { publiclocation, ...story } of stories) {
                this.list[story.id] = story

                if (publiclocation && story.userid) {
                  userStore.locationList[story.userid] = publiclocation
                }
              }
            } else {
              // One id, an API without the list form, or an error. Ask for each one on its own, as
              // fetch() would.
              await Promise.all(
                chunk.map(async (id) => {
                  try {
                    this.list[id] = await api(this.config).stories.fetchv2(
                      id,
                      false
                    )
                  } catch {}
                })
              )
            }
          })()

          chunk.forEach((id) => {
            this.fetching[id] = done
          })

          return done.finally(() => {
            chunk.forEach((id) => {
              this.fetching[id] = null
            })
          })
        })
      )
    },
    async fetchRecent(limit) {
      this.recent = await api(this.config).stories.listv2({ limit })
    },
    async fetchByAuthority(authorityid, limit) {
      // V2 pattern: get IDs, then the stories together.
      const ids =
        (await api(this.config).stories.fetch({
          authorityid,
          limit,
        })) || []

      await this.fetchMultiple(ids, true)
      return ids.map((id) => this.list[id]).filter(Boolean)
    },
    async fetchByGroup(groupid, limit) {
      // Not used enough to bother caching.
      this.recent = await api(this.config).stories.byGroupv2(groupid, limit)
    },
    add(headline, story, photo, allowpublic) {
      return api(this.config).stories.add({
        headline,
        story,
        photo,
        public: allowpublic,
      })
    },
    async love(id) {
      await api(this.config).stories.love(id)
    },
    async unlove(id) {
      await api(this.config).stories.unlove(id)
    },
  },
  getters: {
    byId: (state) => (id) => {
      return state.list[id]
    },
  },
})
