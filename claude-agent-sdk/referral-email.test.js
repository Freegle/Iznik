'use strict'

// The MJML compile is asked never to follow mj-include. mjml and nodemailer are not installed where CI runs these
// specs, so both are stubbed and the options are checked.

const { test } = require('node:test')
const assert = require('node:assert')
const Module = require('module')

const compiles = []
const stubs = {
  mjml: (mjml, options) => {
    compiles.push({ mjml, options })
    return { html: '<html></html>', errors: [] }
  },
  nodemailer: {},
}
const realLoad = Module._load
Module._load = function (request, parent, isMain) {
  if (Object.prototype.hasOwnProperty.call(stubs, request)) return stubs[request]
  return realLoad.call(this, request, parent, isMain)
}
const { renderReferralEmail } = require('./referral-email')
Module._load = realLoad

test('the referral is compiled with includes ignored', () => {
  renderReferralEmail({ ref: 'FD-ABCD', note: 'n', messages: [{ role: 'assistant', html: '<p>x</p>' }] })
  assert.strictEqual(compiles.length, 1)
  assert.strictEqual(compiles[0].options.ignoreIncludes, true)
})
