import BaseAPI from '@/api/BaseAPI'

export default class ConfigAPI extends BaseAPI {
  fetchv2(key, logError = true) {
    return this.$getv2('/config/' + key, {}, logError)
  }
}
