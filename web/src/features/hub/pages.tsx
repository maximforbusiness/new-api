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
import type { ReactNode } from 'react'

import { modelPath, models } from './catalog'
import families from './content/ru/families.json'
import guides from './content/ru/guides.json'
import media from './content/ru/media.json'
import text from './content/ru/site.json'
import {
  Directory,
  FamilyComparison,
  FamilyLinks,
  GuideLinks,
  MediaLinks,
  ModelArticle,
  Reference,
  Snippet,
} from './directory'
import { Guide, MediaArticle } from './guides'
import { About, HomeBody } from './layout'
import { Calculator } from './widgets'

export interface Publication {
  origin: string
  owner?: {
    name: string
    address: string
    email: string
    privacy: string
    terms: string
  }
  gateway?: {
    origin: string
    approved: string[]
    contentHandlingVerified: true
  }
}
export interface Page {
  path: string
  title: string
  description: string
  h1: string
  intro: string
  label: string
  parent?: string
  article?: boolean
  body: ReactNode
}
export default function pages(site: Publication): Page[] {
  const list: Page[] = [
    {
      ...text.home,
      path: '/',
      label: 'API Hub',
      body: <HomeBody site={site} />,
    },
    {
      ...text.models,
      path: '/models/',
      body: (
        <>
          <h2>{text.developers}</h2>
          <FamilyLinks developers />
          <div id='search' />
          <Reference />
          <Directory items={models} />
        </>
      ),
    },
    { ...text.media, path: '/media/', body: <MediaLinks /> },
    { ...text.guides, path: '/guides/', body: <GuideLinks /> },
    { ...text.about, path: '/about/', body: <About site={site} /> },
    {
      ...text.calculator,
      path: '/calculator/',
      body: (
        <>
          <Reference />
          <noscript>{text.noScript}</noscript>
          <div id='calculator'>
            <Calculator />
          </div>
          <div className='article'>
            <p>{text.formula}</p>
            <h2>{text.report}</h2>
            <p>{text.agentStep}</p>
            <Snippet
              label='OpenCode 2'
              code='opencode stats --days 7 --json > stats.json'
            />
            <p>{text.statsNote}</p>
          </div>
          <GuideLinks ids={['opencode', 'cache', 'errors']} />
        </>
      ),
    },
    {
      ...text.notFound,
      path: '/404/',
      label: '404',
      body: (
        <a className='action primary' href='/models/'>
          {text.browse} →
        </a>
      ),
    },
  ]
  for (const f of families) {
    const versions = models.filter((m) => m.family === f.id)
    if (!f.title) continue
    list.push({
      path: modelPath(f),
      parent: '/models/',
      label: f.name,
      title: f.title,
      description: f.description,
      h1: `${f.name} API`,
      intro: f.intro,
      body: (
        <>
          <Reference />
          <p>
            {text.developer}:{' '}
            <a href={`/models/#developer-${f.id}`}>{f.developer}</a>
          </p>
          <Directory items={versions} />
          <FamilyComparison items={versions} />
          <section className='section article'>
            <h2>{f.heading}</h2>
            <p>{f.advice}</p>
            <a href={`/guides/api-key/#${f.id}`}>
              {text.keys} {f.name} →
            </a>
          </section>
          <section className='section'>
            <h2>{text.guideFamily}</h2>
            <GuideLinks ids={['quickstart', 'api-key', f.guide]} />
          </section>
        </>
      ),
    })
  }
  for (const m of models) {
    const parent =
      list.find((p) => p.path === modelPath({ id: m.family }))?.path ??
      '/models/'
    list.push({
      ...m,
      path: modelPath(m),
      label: m.name,
      h1: `${m.name} API`,
      parent,
      article: true,
      body: <ModelArticle model={m} gateway={site.gateway} />,
    })
  }
  for (const m of media) {
    list.push({
      ...m,
      path: `/media/${m.id}/`,
      parent: '/media/',
      label: m.name,
      h1: `${m.name} API`,
      article: true,
      body: <MediaArticle item={m} />,
    })
  }
  for (const g of guides) {
    list.push({
      ...g,
      path: `/guides/${g.id}/`,
      parent: '/guides/',
      label: g.name,
      h1: g.title,
      article: true,
      body: <Guide guide={g} />,
    })
  }
  return list
}
