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
import { execFileSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import {
  mkdir,
  readFile,
  readdir,
  rename,
  rm,
  writeFile,
} from 'node:fs/promises'

import { Resvg } from '@resvg/resvg-js'
import i18n from 'i18next'
import { createElement } from 'react'
import { renderToString } from 'react-dom/server'
import { initReactI18next } from 'react-i18next'

import { models, referenceDate } from '../src/features/hub/catalog'
import { Layout } from '../src/features/hub/layout'
import pages from '../src/features/hub/pages'
import { trail } from '../src/features/hub/trail'
import ru from '../src/i18n/locales/ru.json'
import { releaseConfig, checkGateway } from './hub-gateway.mjs'

// No host headers or fallbacks from the developer's private gateway.
const live = process.argv.includes('--publish')
if (live && !process.env.HUB_PUBLIC_CONFIG) {
  throw new Error('Publication requires an approved external HUB_PUBLIC_CONFIG')
}
const site = live
  ? releaseConfig.parse(
      JSON.parse(await readFile(process.env.HUB_PUBLIC_CONFIG, 'utf8'))
    )
  : { origin: 'https://preview.invalid' }
if (site.gateway) {
  const issues = await checkGateway(site.gateway, models)
  if (issues.length) throw new Error(issues.join('; '))
}
if (
  live &&
  (!Number.isFinite(Date.parse(referenceDate)) ||
    Date.parse(referenceDate) > Date.now() ||
    Date.now() - Date.parse(referenceDate) > 7 * 86400000)
) {
  throw new Error('Review rates with bun run hub:refresh first')
}
const list = pages(site)
const out = `build/hub-${live ? 'public' : 'preview'}`
const dir = `${out}.tmp-${process.pid}`
await mkdir(`${dir}/assets`, { recursive: true })
const files = []
async function emit(path, data) {
  if (
    files.includes(path) ||
    !/^\/[a-zA-Z0-9./_-]+$/.test(path) ||
    path.includes('..')
  ) {
    throw new Error(`Invalid output ${path}`)
  }
  await mkdir(dir + path.slice(0, path.lastIndexOf('/')), { recursive: true })
  await writeFile(dir + path, data)
  files.push(path)
}
const client = await Bun.build({
  entrypoints: ['./src/features/hub/client.tsx'],
  target: 'browser',
  minify: true,
  metafile: true,
  define: { 'process.env.NODE_ENV': '"production"' },
})
const server = await Bun.build({
  entrypoints: ['./src/features/hub/pages.tsx'],
  target: 'bun',
  packages: 'external',
  metafile: true,
})
if (!client.success || !server.success || client.outputs.length !== 1) {
  throw new Error('Hub build failed')
}
const js = await client.outputs[0].text()
const css = await readFile('src/styles/hub.css', 'utf8')
const digest = (data) =>
  createHash('sha256').update(data).digest('hex').slice(0, 16)
const style = `/assets/hub-${digest(css)}.css`
const script = `/assets/hub-${digest(js)}.js`
await emit(style, css)
await emit(script, js)
await emit(
  '/favicon.svg',
  '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 36 36"><rect width="36" height="36" rx="10" fill="#244edb"/><path d="M12 11L8 25M28 11L24 25" stroke="white" stroke-width="4"/><path d="M21 7L15 29" stroke="#7aefcd" stroke-width="4"/></svg>'
)
const languageKeys = [
  'Single request',
  'Batch of texts',
  'Agent with cache',
  'Workload presets',
  'Copy',
  'Copy code',
  'Copy to clipboard',
  'Copied!',
  'Copied',
  'Input tokens',
  'Output tokens',
  'Cache Read',
  'Cache Write',
  'Local JSON file',
  'Model',
  'Estimated cost',
  'Model details',
  'Please enter a valid number',
  'Search models',
  'Search models...',
  'Clear search',
  'No models found',
  'Clear all filters',
  'No results for "{{query}}". Try adjusting your search or filters.',
  'No models match your current filters.',
  'The file is too large',
  'Invalid JSON format or values out of allowed range',
  'Success',
  'Failed to load',
]
if (languageKeys.some((key) => !ru.translation[key])) {
  throw new Error('Missing widget translation')
}
const translations = Object.fromEntries(
  languageKeys.map((k) => [k, ru.translation[k]])
)
await i18n.use(initReactI18next).init({
  lng: 'ru',
  resources: { ru },
  keySeparator: false,
  interpolation: { escapeValue: false },
})
const escape = (s) =>
  s
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
const serialize = (data) => JSON.stringify(data).replaceAll('<', '\\u003c')
const locations = []
for (const page of list) {
  const { path, h1, description } = page
  if (!/^\/(?:[a-z0-9.-]+\/)*$/.test(path) || path.includes('..')) {
    throw new Error(`Bad slug: ${path}`)
  }
  const canonical = site.origin + path
  const title = `${page.title} | API Hub`
  const missing = path === '/404/'
  if (!missing) locations.push(canonical)
  const og = `/assets/${path.slice(1, -1).replaceAll('/', '-') || 'home'}.png`
  const lines = ['']
  for (const word of h1.split(' ')) {
    if ((lines.at(-1) + word).length > 26) lines.push('')
    lines[lines.length - 1] += `${word} `
  }
  const cover = new Resvg(
    `<svg xmlns="http://www.w3.org/2000/svg" width="1200" height="630"><rect width="1200" height="630" fill="#102240"/><circle cx="1100" cy="550" r="210" fill="#244edb"/><circle cx="1100" cy="550" r="120" fill="#102240"/><g font-family="DejaVu Sans" font-weight="bold"><text x="72" y="103" font-size="46" fill="#97f3db">API Hub</text>${lines.map((line, i) => `<text x="72" y="${233 + i * 83}" fill="#fff" font-size="64">${escape(line)}</text>`).join('')}<text x="72" y="555" font-size="30" fill="#cad9ef">Модели   /   Расчёт стоимости   /   Примеры API</text></g></svg>`
  )
  await emit(og, cover.render().asPng())
  const chain = trail(page, list)
  const graph = [
    {
      '@type': 'WebSite',
      '@id': `${site.origin}/#site`,
      name: 'API Hub',
      url: `${site.origin}/`,
      inLanguage: 'ru-RU',
    },
    {
      '@type': page.article ? 'TechArticle' : 'WebPage',
      headline: h1,
      name: page.title,
      description,
      url: canonical,
      inLanguage: 'ru-RU',
      isPartOf: { '@id': `${site.origin}/#site` },
      image: site.origin + og,
    },
  ]
  if (chain.length > 1) {
    graph.push({
      '@type': 'BreadcrumbList',
      itemListElement: chain.map((item, i) => ({
        '@type': 'ListItem',
        position: i + 1,
        name: item.label,
        item: site.origin + item.path,
      })),
    })
  }
  const markup = renderToString(createElement(Layout, { page, list, site }))
  const interactive =
    markup.includes('data-copy=') ||
    markup.includes('id="calculator"') ||
    markup.includes('id="search"')
  const html = `<!doctype html>
<html lang="ru"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>${escape(title)}</title><meta name="description" content="${escape(description)}">
<meta name="robots" content="${live && !missing ? 'index,follow,max-image-preview:large' : 'noindex,nofollow'}">
<link rel="icon" href="/favicon.svg"><link rel="stylesheet" href="${style}">
${
  missing
    ? ''
    : `<link rel="canonical" href="${canonical}">
<meta property="og:url" content="${canonical}"><meta property="og:locale" content="ru_RU"><meta property="og:site_name" content="API Hub">
<meta property="og:type" content="${page.article ? 'article' : 'website'}"><meta property="og:title" content="${escape(title)}"><meta property="og:description" content="${escape(description)}">
<meta property="og:image" content="${site.origin + og}"><meta property="og:image:width" content="1200"><meta property="og:image:height" content="630"><meta property="og:image:alt" content="${escape(h1)}"><meta name="twitter:card" content="summary_large_image">
<script type="application/ld+json">${serialize({ '@context': 'https://schema.org', '@graph': graph })}</script>`
}
</head><body>${markup}${interactive ? `<script type="application/json" id="hub-language">${serialize(translations)}</script><script type="module" src="${script}"></script>` : ''}</body></html>`
  await emit(`${path}index.html`, html)
}
await emit(
  '/robots.txt',
  live
    ? `User-agent: *\nAllow: /\nDisallow: /404/\nSitemap: ${site.origin}/sitemap.xml\n`
    : 'User-agent: *\nDisallow: /\n'
)
await emit(
  '/sitemap.xml',
  `<?xml version="1.0" encoding="UTF-8"?>\n<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">\n${locations.map((url) => `<url><loc>${escape(url)}</loc></url>`).join('\n')}\n</urlset>\n`
)
// Only the dependency graph and fixed build inputs. Never archive the checkout, .env, or release credentials.
const inputs = new Set([
  ...Object.keys(client.metafile.inputs),
  ...Object.keys(server.metafile.inputs),
])
const packages = new Set([
  '@lobehub/icons',
  '@resvg/resvg-js',
  'dayjs',
  'zustand',
  'zod',
])
const sources = [
  'package.json',
  'bun.lock',
  'tsconfig.json',
  'tsconfig.app.json',
  'tsconfig.node.json',
  'src/i18n/locales/ru.json',
  'src/styles/hub.css',
  'scripts/hub-build.mjs',
  'scripts/hub-serve.mjs',
  'scripts/hub-audit.mjs',
  'scripts/hub-gateway.mjs',
  'scripts/hub-preflight.mjs',
  'scripts/hub-refresh.mjs',
  'HUB.md',
]
for (const file of inputs) {
  if (file.startsWith('node_modules/')) {
    packages.add(
      file
        .split('/')
        .slice(1, file.startsWith('node_modules/@') ? 3 : 2)
        .join('/')
    )
  } else if (
    /^src\/[a-z0-9/_.-]+\.(tsx?|json)$/i.test(file) &&
    !file.includes('..')
  ) {
    sources.push(file)
  } else throw new Error(`Unexpected build input ${file}`)
}
let licenses = await readFile('../THIRD-PARTY-LICENSES.md', 'utf8')
for (const pkg of [...packages].sort()) {
  const base = `node_modules/${pkg}`
  const file = (await readdir(base)).find((s) =>
    /^license(\.md|\.txt)?$/i.test(s)
  )
  if (!file) throw new Error(`Missing license ${pkg}`)
  licenses += `\n\n${pkg}\n${await readFile(`${base}/${file}`, 'utf8')}`
}
await emit('/licenses.txt', licenses)
for (const name of ['LICENSE', 'NOTICE']) {
  await emit(`/${name}.txt`, await readFile(`../${name}`))
}
execFileSync('tar', [
  '-czf',
  `${dir}/source.tar.gz`,
  '-C',
  '..',
  'LICENSE',
  'NOTICE',
  'THIRD-PARTY-LICENSES.md',
  ...sources.map((f) => `web/${f}`),
])
files.push('/source.tar.gz')
await writeFile(
  `${dir}/manifest.json`,
  JSON.stringify({ origin: site.origin, live, files })
)
execFileSync('node', ['scripts/hub-audit.mjs', dir], { stdio: 'inherit' })
await rm(out, { recursive: true, force: true })
await rename(dir, out)
console.log(`Built ${locations.length} pages in ${out}`)
