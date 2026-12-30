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
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { readFile } from 'node:fs/promises'

import { JSDOM } from 'jsdom'

const root = process.argv[2] || 'build/hub-preview'
const read = (path) => readFile(root + path, 'utf8')
const { files, live, origin } = JSON.parse(await read('/manifest.json'))
const routes = new Set(
  files
    .filter((path) => path.endsWith('/index.html'))
    .map((p) => p.slice(0, -10))
)
assert(routes.delete('/404/'))
const missing = new JSDOM(await read('/404/index.html')).window.document
assert(!missing.querySelector('link[rel=canonical]'))
assert(missing.querySelector('meta[name=robots]').content.includes('noindex'))
assert.equal(new Set(files).size, files.length)
for (const file of files) assert((await readFile(root + file)).length > 0, file)
const xml = new JSDOM(await read('/sitemap.xml'), {
  contentType: 'application/xml',
})
const locs = [...xml.window.document.querySelectorAll('loc')].map(
  (x) => x.textContent
)
assert.deepEqual(locs.sort(), [...routes].map((path) => origin + path).sort())
const robots = await read('/robots.txt')
assert(
  live
    ? robots.includes(`Sitemap: ${origin}/sitemap.xml`)
    : robots.includes('Disallow: /')
)
const graph = new Map()
const unique = new Set()
const fragments = []
const ids = new Map()
let references = 0
for (const path of routes) {
  const dom = new JSDOM(await read(`${path}index.html`), { url: origin + path })
  const doc = dom.window.document
  const find = (q) => {
    const nodes = doc.querySelectorAll(q)
    assert.equal(nodes.length, 1, `${path} ${q}`)
    return nodes[0]
  }
  const title = find('head > title').textContent
  const desc = find('meta[name=description]').content
  const heading = find('h1').textContent.replaceAll(/\s+/g, ' ')
  for (const value of [
    `title:${title}`,
    `description:${desc}`,
    `heading:${heading}`,
  ]) {
    assert(
      value.slice(value.indexOf(':') + 1).trim() && !unique.has(value),
      `Missing or duplicate ${path} ${value}`
    )
    unique.add(value)
  }
  assert.equal(doc.documentElement.lang, 'ru')
  assert.equal(find('link[rel=canonical]').href, origin + path)
  assert.equal(find('meta[property="og:url"]').content, origin + path)
  assert.equal(find('meta[property="og:title"]').content, title)
  assert.equal(find('meta[property="og:description"]').content, desc)
  const cover = new URL(find('meta[property="og:image"]').content)
  assert(cover.origin === origin && files.includes(cover.pathname))
  const png = await readFile(root + cover.pathname)
  assert.equal(png.readUInt32BE(16), 1200)
  assert.equal(png.readUInt32BE(20), 630)
  assert.equal(
    find('meta[name=robots]').content.split(',')[0],
    live ? 'index' : 'noindex'
  )
  const schema = JSON.parse(
    find('script[type="application/ld+json"]').textContent
  )['@graph']
  assert(
    schema.some(
      (node) =>
        node.url === origin + path &&
        node.headline === heading &&
        node.description === desc
    )
  )
  if (
    path.startsWith('/media/') &&
    path !== '/media/' &&
    !path.includes('elevenlabs')
  ) {
    const body = JSON.parse(find('pre code').textContent)
    assert.equal(body.model.split(':')[0], path.split('/')[2])
  }
  if (schema.some((node) => node['@type'] === 'TechArticle')) {
    const notice = find('main [role="note"]')
    assert(notice.querySelector('a[href="/about/#requests"]'), path)
    const example = doc.querySelector('main pre')
    if (example) {
      assert(
        notice.compareDocumentPosition(example) &
          dom.window.Node.DOCUMENT_POSITION_FOLLOWING,
        path
      )
    }
  }
  if (live) assert(doc.querySelector('footer a[href^="mailto:"]'))
  else assert(!doc.querySelector('a[href$="/sign-up"],a[href$="/wallet"]'))
  if (path !== '/') {
    assert.equal(
      schema.find((x) => x['@type'] === 'BreadcrumbList').itemListElement.at(-1)
        .item,
      origin + path
    )
  }
  assert(
    find('footer').textContent.includes(
      'Frontend design and development by New API contributors.'
    )
  )
  assert(
    doc.querySelector('footer a[href="https://github.com/QuantumNous/new-api"]')
  )
  assert(doc.querySelector('footer a[href="/source.tar.gz"]'))
  assert(!doc.querySelector('iframe, form, input[type=password], [src^=http]'))
  for (const element of doc.querySelectorAll(
    'script[src],link[rel=stylesheet],link[rel=icon]'
  )) {
    const link = new URL(element.src || element.href)
    assert(link.origin === origin && files.includes(link.pathname), link.href)
  }
  const anchors = [...doc.querySelectorAll('[id]')].map((e) => e.id)
  ids.set(path, new Set(anchors))
  assert.equal(ids.get(path).size, anchors.length, path)
  const links = new Set()
  for (const a of doc.querySelectorAll('a')) {
    const url = new URL(a.href)
    if (url.origin !== origin) {
      assert(['mailto:', 'https:'].includes(url.protocol))
      continue
    }
    assert(
      routes.has(url.pathname) || files.includes(url.pathname),
      `${path} → ${a.href}`
    )
    if (url.hash) fragments.push([url.pathname, url.hash.slice(1)])
    if (routes.has(url.pathname)) links.add(url.pathname)
    references++
  }
  graph.set(path, links)
  dom.window.close()
}
const models = JSON.parse(
  await readFile('src/features/hub/content/ru/models.json', 'utf8')
)
for (const model of models) assert(routes.has(`/models/${model.id}/`), model.id)
for (const [path, id] of fragments) {
  assert(
    ids.get(path)?.has(id) ||
      (path === '/calculator/' && models.some((m) => m.id === id)),
    `${path}#${id}`
  )
}
const depth = new Map([['/', 0]])
for (const [path, n] of depth) {
  for (const url of graph.get(path)) if (!depth.has(url)) depth.set(url, n + 1)
}
assert.deepEqual(new Set(depth.keys()), routes, 'Orphan pages')
const maxDepth = Math.max(...depth.values())
assert(maxDepth <= 3)
const archive = execFileSync('tar', ['-tzf', `${root}/source.tar.gz`], {
  encoding: 'utf8',
}).split('\n')
assert(
  archive.includes('NOTICE') &&
    archive.includes('web/src/features/hub/pages.tsx')
)
assert(
  !archive.some((file) => /\.env|\.db|^\/|\.\.|node_modules|^\.git/.test(file))
)
console.log(
  `Verified ${routes.size} HTML pages, ${references} internal links, depth ${maxDepth}, metadata, sitemap, JSON-LD, source archive`
)
