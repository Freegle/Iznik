import BaseAPI from '@/api/BaseAPI'

export default class MergeAPI extends BaseAPI {
  async fetch(params) {
    const ret = await this.$getv2('/merge', params)
    return ret.merge
  }

  ask(params) {
    return this.$putv2('/merge', params)
  }

  ignore(params) {
    return this.$delv2('/merge', params)
  }

  accept(params) {
    return this.$postv2('/merge', {
      id: params.id,
      uid: params.uid,
      user1: params.user1,
      user2: params.user2,
      action: 'Accept',
      // This page knows that a yes can wait for the other account.
      waits: true,
    })
  }

  // A volunteer's decision on an offer that one account said yes to, when the other account can't be
  // emailed. It goes by who is signed in.
  decide(id, combine) {
    return this.$postv2('/merge', {
      id,
      action: combine ? 'Approve' : 'Decline',
    })
  }

  reject(params) {
    return this.$postv2('/merge', {
      id: params.id,
      uid: params.uid,
      user1: params.user1,
      user2: params.user2,
      action: 'Reject',
    })
  }
}
