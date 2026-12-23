import BaseAPI from '@/api/BaseAPI'

export default class ConfigAPI extends BaseAPI {
  fetchv2(key, logError = true) {
    return this.$getv2('/config/' + key, {}, logError)
  }

  // Admin config endpoints
  fetchAdminv2(key) {
    return this.$getv2('/config/admin/' + key)
  }

  // Concern keywords management
  fetchConcernKeywordsv2(params = {}) {
    const query = new URLSearchParams(params).toString()
    return this.$getv2(
      '/config/admin/concern_keywords' + (query ? '?' + query : '')
    )
  }

  addConcernKeywordv2(data) {
    return this.$postv2('/config/admin/concern_keywords', data)
  }

  deleteConcernKeywordv2(id) {
    return this.$requestv2('DELETE', `/config/admin/concern_keywords/${id}`, {})
  }
}
