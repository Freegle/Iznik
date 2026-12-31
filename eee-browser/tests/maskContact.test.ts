import { test } from 'node:test'
import assert from 'node:assert/strict'
import { maskContact } from '../server/utils/maskContact.ts'

test('hides email addresses and phone numbers as the main API does', () => {
  assert.equal(
    maskContact('Kettle, works. Mail jo.bloggs@example.com or ring 07700 900123.'),
    'Kettle, works. Mail ***@***.com or ring *** ***.',
  )
})

test('leaves ordinary text and short numbers alone', () => {
  assert.equal(maskContact('2 kettles, 3 years old'), '2 kettles, 3 years old')
})

test('copes with no text', () => {
  assert.equal(maskContact(null), null)
})
