import { test } from 'node:test'
import assert from 'node:assert/strict'
import { testRule } from './ruleTest.js'

const catalog = [
  { name: 'youtube', label: '油管' },
  { name: 'ads', label: '广告拦截' },
]

test('private address goes direct', () => {
  assert.equal(testRule('192.168.1.1', catalog, ['youtube']).action, '直连')
})

test('selected category hit goes proxy', () => {
  const r = testRule('www.youtube.com', catalog, ['youtube'])
  assert.equal(r.action, '代理')
  assert.match(r.reason, /油管/)
})

test('ad category is blocked, unselected falls back to proxy estimate', () => {
  assert.equal(testRule('ads.example.com', catalog, ['ads']).action, '拦截')
  const r = testRule('example.org', catalog, [])
  assert.equal(r.action, '代理')
  assert.equal(r.estimate, true)
})

test('empty input returns null', () => {
  assert.equal(testRule('  ', catalog, []), null)
})
