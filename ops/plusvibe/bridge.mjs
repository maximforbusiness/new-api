import { once } from 'node:events'
// Loaded by a dedicated bbsecrets socket worker, not by the shared HTTP service.
import http from 'node:http'

const origin = 'https://plusvibeapi.ru/v1'
// The other catalog entries are monitor-only, even with a generation grant.
const pin = 'deepseek-v4.1-flash-1214:garnet'
const history =
  /^\/v1\/generations\?request_id=[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/
const allowedHeaders = [
  'content-type',
  'date',
  'age',
  'x-pv-dropped-params',
  'x-plusvibe-model',
  'x-plusvibe-route',
  'x-plusvibe-request-id',
]

function operation(method, path) {
  if (method === 'GET' && path === '/v1/pricing') return 'hub.pricing'
  if (method === 'GET' && history.test(path)) return 'hub.history'
  if (
    method === 'POST' &&
    ['/v1/chat/completions', '/v1/responses'].includes(path)
  )
    return 'hub.generate'
}

async function envelope(req) {
  let size = 0
  const parts = []
  for await (const part of req) {
    size += part.length
    if (size > 4 * 1024 * 1024) throw Error()
    parts.push(part)
  }
  const data = JSON.parse(Buffer.concat(parts).toString('utf8'))
  const responses = req.url === '/v1/responses'
  const allowed = [
    'model',
    'max_price',
    'store',
    'stream',
    'temperature',
    'top_p',
    ...(responses
      ? ['input', 'instructions', 'max_output_tokens', 'reasoning']
      : [
          'messages',
          'max_tokens',
          'max_completion_tokens',
          'reasoning_effort',
          'stream_options',
        ]),
  ]
  const max = responses
    ? data.max_output_tokens
    : (data.max_tokens ?? data.max_completion_tokens)
  const prices = data.max_price
  if (
    Object.keys(data).some((k) => !allowed.includes(k)) ||
    data.model !== pin ||
    data.store !== false ||
    typeof data.stream !== 'boolean' ||
    !Number.isInteger(max) ||
    max < 1 ||
    max > 393216 ||
    ('max_tokens' in data && 'max_completion_tokens' in data) ||
    Object.keys(prices).length !== 2 ||
    ![prices.input, prices.output].every(
      (p) => Number.isFinite(p) && p > 0 && p <= 100
    )
  )
    throw Error()
  const text = responses ? data.input : data.messages
  if (
    !(responses && typeof text === 'string') &&
    !(
      Array.isArray(text) &&
      text.length &&
      text.every(
        (m) =>
          m &&
          Object.keys(m).length === 2 &&
          typeof m.content === 'string' &&
          ['user', 'assistant', 'developer', 'system'].includes(m.role)
      )
    )
  )
    throw Error()
  for (const k of ['temperature', 'top_p'])
    if (k in data && !Number.isFinite(data[k])) throw Error()
  if (responses) {
    if ('instructions' in data && typeof data.instructions !== 'string')
      throw Error()
    data.reasoning = { effort: 'none' }
  } else {
    data.reasoning_effort = 'none'
    delete data.stream_options
    if (data.stream) data.stream_options = { include_usage: true }
  }
  return data
}

// Retain at most a suffix matching a prefix of the secret, including across
// transport chunks. Do not delay normal SSE lines or relay provider headers.
async function forward(upstream, res, token) {
  const secret = Buffer.from(token)
  let pending = Buffer.alloc(0),
    total = 0
  for await (const part of upstream) {
    total += part.length
    if (total > 16 * 1024 * 1024 || res.destroyed) throw Error()
    const data = Buffer.concat([pending, part])
    if (data.includes(secret)) throw Error()
    let keep = Math.min(secret.length - 1, data.length)
    while (keep && !data.subarray(-keep).equals(secret.subarray(0, keep)))
      keep--
    pending = data.subarray(data.length - keep)
    if (
      keep < data.length &&
      !res.write(data.subarray(0, data.length - keep))
    ) {
      await once(res, 'drain', { signal: AbortSignal.timeout(10000) })
    }
  }
  res.end(pending.length ? pending : undefined)
}

export function handler(load, audit, send = fetch) {
  return async (req, res) => {
    const op = operation(req.method, req.url)
    let outcome = 'denied'
    try {
      const { connection: c, grants } = load()
      if (
        !op ||
        !Array.isArray(grants) ||
        !grants.includes(op) ||
        c?.provider !== 'http' ||
        c.public?.baseUrl !== origin ||
        typeof c.fields?.token !== 'string' ||
        c.fields.token.length < 16
      ) {
        res.writeHead(403).end()
        return
      }
      outcome = 'error'
      const body = op === 'hub.generate' ? await envelope(req) : undefined
      const token = c.fields.token
      const upstream = await send('https://plusvibeapi.ru' + req.url, {
        method: req.method,
        redirect: 'error',
        signal: AbortSignal.timeout(100000),
        headers: {
          authorization: 'Bearer ' + token,
          accept: body?.stream ? 'text/event-stream' : 'application/json',
          ...(body ? { 'content-type': 'application/json' } : {}),
        },
        body: body ? JSON.stringify(body) : undefined,
      })
      const headers = {}
      for (const name of allowedHeaders) {
        const value = upstream.headers.get(name)
        if (value?.includes(token)) throw Error()
        if (value) headers[name] = value
      }
      if (!headers.date) throw Error()
      res.writeHead(upstream.status, headers)
      await forward(upstream.body, res, token)
      outcome = String(upstream.status)
    } catch {
      if (res.headersSent) res.destroy()
      else res.writeHead(502).end()
    } finally {
      audit({ op: op ?? 'unknown', outcome })
    }
  }
}

export function listen(load, audit) {
  if (
    process.env.LISTEN_FDS !== '1' ||
    Number(process.env.LISTEN_PID) !== process.pid
  )
    throw Error('socket activation required')
  http
    .createServer({ requestTimeout: 15000 }, handler(load, audit))
    .listen({ fd: 3 })
}
