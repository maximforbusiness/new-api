import assert from 'node:assert/strict'
import { Readable } from 'node:stream'
import { test } from 'node:test'

import { handler } from './bridge.mjs'

const token = 'only-a-fixture-credential'
const body = {
  model: 'deepseek-v4.1-flash-1214:garnet',
  store: false,
  max_tokens: 128,
  stream: true,
  max_price: { input: 3, output: 12 },
  messages: [{ role: 'user', content: 'example' }],
}
function run(
  grants,
  send,
  changes = {},
  url = '/v1/chat/completions',
  method = 'POST'
) {
  const req = Object.assign(
    Readable.from([Buffer.from(JSON.stringify({ ...body, ...changes }))]),
    { method, url }
  )
  const res = {
    chunks: [],
    writeHead(code, headers) {
      Object.assign(this, { code, headers, headersSent: true })
      return this
    },
    write(chunk) {
      this.chunks.push(chunk)
      return true
    },
    end(chunk) {
      if (chunk) this.write(chunk)
    },
    destroy() {
      this.destroyed = true
    },
  }
  return handler(
    () => ({
      connection: {
        fields: { token },
        provider: 'http',
        public: { baseUrl: 'https://plusvibeapi.ru/v1' },
      },
      grants,
    }),
    (entry) => {
      res.audit = entry
    },
    send
  )(req, res).then(() => res)
}
test('only exact grants and pinned stateless text', async () => {
  let sent = 0
  const send = async () => {
    sent++
    throw Error()
  }
  for (const grant of ['*', 'http.get', 'hub.pricing'])
    assert.equal((await run([grant], send)).code, 403)
  for (const url of [
    '/v1/chat/completions?x',
    '/v1/pricing',
    '/v1/images/generations',
    '//other.host/',
  ])
    assert.equal((await run(['hub.generate'], send, {}, url)).code, 403)
  for (const change of [
    { model: 'other' },
    { model: 'deepseek-v4.1-flash-1017:garnet' },
    { store: true },
    { max_tokens: 0 },
    { max_price: { input: 3 } },
    { tools: [] },
    { metadata: {} },
    { messages: [{ role: 'user', content: [] }] },
  ])
    assert.equal((await run(['hub.generate'], send, change)).code, 502)
  assert.equal(sent, 0)
})
test('one POST, safe response headers and streaming, no credential reflection', async () => {
  const send = async (url, init) => {
    assert.equal(url, 'https://plusvibeapi.ru/v1/chat/completions')
    assert.equal(init.redirect, 'error')
    assert.equal(init.headers.authorization, 'Bearer ' + token)
    assert.equal(JSON.parse(init.body).stream_options.include_usage, true)
    return {
      status: 200,
      headers: new Headers({
        date: new Date().toUTCString(),
        'set-cookie': 'secret',
      }),
      body: Readable.from(
        ['data: ok\n\n', 'data: [DONE]\n\n'].map((x) => Buffer.from(x))
      ),
    }
  }
  const res = await run(['hub.generate'], send)
  assert.equal(res.code, 200)
  assert.equal(res.headers['set-cookie'], undefined)
  assert.equal(res.chunks.length, 2)
  assert.deepEqual(res.audit, { op: 'hub.generate', outcome: '200' })
  const reflection = await run(['hub.generate'], async (...args) => ({
    ...(await send(...args)),
    body: [Buffer.from(token.slice(0, 8)), Buffer.from(token.slice(8))],
  }))
  assert.equal(reflection.destroyed, true)
  assert.equal(reflection.chunks.length, 0)
})

test('pricing and history grants cannot substitute for each other', async () => {
  const id = '744b0d36-d796-423f-9201-4c093500afec'
  const history = '/v1/generations?request_id=' + id
  const send = async (url, init) => {
    assert.equal(init.method, 'GET')
    assert.equal(init.body, undefined)
    return {
      status: 200,
      headers: new Headers({ date: new Date().toUTCString() }),
      body: [Buffer.from('{}')],
    }
  }
  for (const [grant, path] of [
    ['hub.history', history],
    ['hub.pricing', '/v1/pricing'],
  ]) {
    assert.equal((await run([grant], send, {}, path, 'GET')).code, 200)
    for (const other of [
      grant === 'hub.history' ? '/v1/pricing' : history,
      history + '&all=true',
      '/v1/generations',
    ]) {
      assert.equal((await run([grant], send, {}, other, 'GET')).code, 403)
    }
  }
})
test('responses uses the stateless envelope without injecting client headers', async () => {
  const changes = {
    messages: undefined,
    max_tokens: undefined,
    input: 'fixture',
    max_output_tokens: 1,
    stream: false,
  }
  const res = await run(
    ['hub.generate'],
    async (url, init) => {
      assert.equal(url, 'https://plusvibeapi.ru/v1/responses')
      assert.deepEqual(JSON.parse(init.body).reasoning, { effort: 'none' })
      assert.equal(init.headers.accept, 'application/json')
      return {
        status: 200,
        headers: new Headers({ date: new Date().toUTCString() }),
        body: [Buffer.from('{}')],
      }
    },
    changes,
    '/v1/responses'
  )
  assert.equal(res.code, 200)
})
