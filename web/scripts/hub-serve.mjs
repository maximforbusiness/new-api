/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { readFile } from 'node:fs/promises'
import { gzipSync } from 'node:zlib'

const port = Number(process.env.HUB_PORT)
if (!Number.isInteger(port) || port < 41000 || port > 49000) {
  throw new Error('Set HUB_PORT to a free port in 41000–49000')
}
const live = process.argv.includes('--publish')
const root = `build/hub-${live ? 'public' : 'preview'}`
const manifest = JSON.parse(await readFile(`${root}/manifest.json`, 'utf8'))
if (manifest.live !== live) throw new Error('Build mode mismatch')
const routes = new Map()
for (const file of manifest.files) {
  const path = file.replace(/(?<=\/)index\.html$/, '')
  const asset = Bun.file(root + file)
  const body = new Uint8Array(await asset.arrayBuffer())
  const compressed = /\.(html|css|js|xml|txt|svg)$/.test(file)
    ? gzipSync(body)
    : null
  routes.set(path, {
    body,
    compressed,
    type: asset.type || 'application/octet-stream',
  })
}
const headers = {
  'Content-Security-Policy':
    "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'",
  'X-Content-Type-Options': 'nosniff',
  'Referrer-Policy': 'no-referrer',
  'Permissions-Policy': 'camera=(), microphone=(), geolocation=()',
  'Cache-Control': 'no-cache',
}
if (!live) headers['X-Robots-Tag'] = 'noindex, nofollow'
Bun.serve({
  hostname: '127.0.0.1',
  port,
  maxRequestBodySize: 1024,
  fetch(request) {
    const url = new URL(request.url)
    if (live && request.headers.get('host') !== new URL(manifest.origin).host) {
      return new Response(null, { status: 421, headers })
    }
    if (!['GET', 'HEAD'].includes(request.method)) {
      return new Response(null, {
        status: 405,
        headers: { ...headers, Allow: 'GET, HEAD' },
      })
    }
    const path = url.pathname
    const clean = path.replace(/(?<=\/)index\.html$/, '').replace(/\/?$/, '/')
    if (path !== clean && routes.has(clean)) {
      return new Response(null, {
        status: 308,
        headers: { ...headers, Location: clean + url.search },
      })
    }
    const missing = !routes.has(path) || path === '/404/'
    const asset = routes.get(missing ? '/404/' : path)
    const gzip =
      asset.compressed &&
      /\bgzip\b(?!\s*;\s*q=0(?:\.0*)?(?:\s*,|\s*$))/.test(
        request.headers.get('accept-encoding') || ''
      )
    const response = {
      ...headers,
      'Content-Type': asset.type,
      Vary: 'Accept-Encoding',
    }
    if (gzip) response['Content-Encoding'] = 'gzip'
    if (
      missing ||
      url.search ||
      path.endsWith('.txt') ||
      path === '/source.tar.gz'
    ) {
      response['X-Robots-Tag'] = 'noindex'
    }
    if (path === '/source.tar.gz') {
      response['Content-Disposition'] =
        'attachment; filename="api-hub-source.tar.gz"'
    }
    if (live && /^\/assets\/hub-[a-f0-9]{16}\.(css|js)$/.test(path)) {
      response['Cache-Control'] = 'public,max-age=31536000,immutable'
    }
    const data = gzip ? asset.compressed : asset.body
    response['Content-Length'] = String(data.length)
    return new Response(request.method === 'HEAD' ? null : data, {
      status: missing ? 404 : 200,
      headers: response,
    })
  },
})
