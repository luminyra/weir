import assert from 'node:assert/strict'
import test from 'node:test'
import { WeirClient, HttpError } from '@luminyra/weir'

function fixture(Client, ...responses) {
  const calls = []
  const client = new Client({
    baseUrl: 'https://example.test/gateway/',
    accessToken: async () => 'test-user',
    fetch: async (url, options) => {
      assert.equal(options.headers.get('Authorization'), 'Bearer test-user')
      assert.equal(options.redirect, 'error')
      calls.push({url: new URL(url), ...options})
      const next = responses.shift()
      assert.notEqual(next, undefined)
      return next instanceof Response ? next : Response.json(next)
    },
  })
  return {client, calls}
}

test('Weir uses the self-service prefix, pagination and decimal cost strings', async () => {
  const {client, calls} = fixture(WeirClient, {keys: [], next: 'a+b'}, {total_cost: '1.000000001'},
    Response.json({code: 'FORBIDDEN'}, {status: 403}))
  const page = await client.keys()
  assert.equal(calls[0].url.pathname, '/gateway/weir/v1/me/keys')
  assert.equal((await client.usage({after: page.next, by: 'model'})).total_cost, '1.000000001')
  assert.equal(calls[1].url.searchParams.get('after'), 'a+b')
  assert.throws(() => client.revokeKey('..'))
  await assert.rejects(client.revokeKey('id'), e => e instanceof HttpError && e.status === 403)
  assert.equal(calls[2].method, 'DELETE')
})

test('rejects service keys and reports HTTP errors', async () => {
  const options = { baseUrl: 'https://gateway.test',
    fetch: async () => Response.json({ code: 'DENIED' }, { status: 403 }) }
  for (const accessToken of ['sk_example', 'ward_sk_example', 'till_sk_example', 'parley_sk_example', 'berth_enroll_example', 'my-app_enroll_example']) {
    await assert.rejects(new WeirClient({ ...options, accessToken }).me(), TypeError)
  }
  await assert.rejects(new WeirClient({ ...options, accessToken: 'user' }).me(),
    error => error instanceof HttpError && error.status === 403 && error.code === 'DENIED')
})

test('walk key metadata lazily, preserving limits and refusing cursor loops', async () => {
  const {client, calls} = fixture(WeirClient, {keys: [], next: 'a+b'}, {keys: [], next: 'a+b'})
  const pages = client.keyPages({limit: 4})
  await pages.next()
  assert.equal(calls.length, 1)
  await pages.next()
  assert.equal(calls[1].url.searchParams.get('after'), 'a+b')
  assert.equal(calls[1].url.searchParams.get('limit'), '4')
  await assert.rejects(pages.next(), /cursor/)
})

test('member spending keeps decimal costs and requests budgets without usage filters', async () => {
  const {client, calls} = fixture(WeirClient, {total_cost: '0.000000001'}, {budgets: []})
  const report = await client.spending({project: 'one'})
  assert.equal(report.usage.total_cost, '0.000000001')
  assert.deepEqual(report.budgets, [])
  assert.equal(calls[1].url.search, '')
})
