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
import { ArrowRight, ArrowUpRight, Braces } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { rub, models, modelPath, referenceDate } from './catalog'
import text from './content/ru/site.json'
import {
  Directory,
  FamilyLinks,
  GuideLinks,
  Mark,
  Reference,
  RequestNotice,
} from './directory'
import type { Page, Publication } from './pages'
import { trail } from './trail'

function HomeHero() {
  const { t } = useTranslation()
  const sample = models[0]
  return (
    <section className='hero'>
      <div>
        <span className='kicker'>
          <i />
          {text.titleSuffix}
        </span>
        <h1>{text.home.h1}</h1>
        <p className='lead'>{text.home.intro}</p>
        <div className='row'>
          <a className='action primary' href='/models/'>
            {t('Model catalog')} <ArrowRight size={18} aria-hidden />
          </a>
          <a className='action' href='/calculator/'>
            {t('Compare costs')}
          </a>
        </div>
      </div>
      <div className='panel sample'>
        <div className='sample-top'>
          <span className='row'>
            <Braces aria-hidden size={18} /> POST
          </span>{' '}
          /v1/chat/completions
        </div>
        <div className='sample-model'>
          <Mark family={sample.family} />
          <div>
            <span>model</span>
            <br />
            <strong>{sample.id}</strong>
          </div>
        </div>
        <div className='wires' aria-hidden>
          <svg viewBox='0 0 360 60' preserveAspectRatio='none'>
            <path d='M180 0v12Q180 30 162 30H78Q60 30 60 48V60M180 0V60M180 0v12Q180 30 198 30H282Q300 30 300 48V60' />
          </svg>
        </div>
        <div className='rate'>
          <span>
            {t('Input')}
            <b>{rub(sample.rate.input)}</b>
          </span>
          <span>
            {t('Output')}
            <b>{rub(sample.rate.output)}</b>
          </span>
          <span>
            {t('Cache Read')}
            <b>{rub(sample.rate.read)}</b>
          </span>
        </div>
        <Reference />
        <a className='row' href={modelPath(sample)}>
          {text.first} <ArrowUpRight aria-hidden size={17} />
        </a>
      </div>
    </section>
  )
}
export function Layout({
  page,
  list,
  site,
}: {
  page: Page
  list: Page[]
  site: Publication
}) {
  const { t } = useTranslation()
  const nav = [
    ['/models/', t('Models')],
    ['/media/', t('Media')],
    ['/calculator/', t('Calculator')],
    ['/guides/', t('Guides')],
    ['/about/', t('About')],
  ]
  const chain = trail(page, list)
  return (
    <>
      <a className='skip' href='#main'>
        {t('Skip to Main')}
      </a>
      <header>
        <div className='wrap bar'>
          <a href='/' className='logo'>
            <span className='symbol' aria-hidden>
              <b />
              <b />
              <b />
            </span>
            API Hub
          </a>
          <nav aria-label={text.nav}>
            {nav.map(([url, label]) => (
              <a
                key={url}
                href={url}
                aria-current={
                  page.path.startsWith(url) ? 'location' : undefined
                }
              >
                {label}
              </a>
            ))}
          </nav>
          {site.gateway ? (
            <a className='action small' href={`${site.gateway.origin}/pricing`}>
              {text.live} ↗
            </a>
          ) : (
            <a className='action small' href='/guides/quickstart/'>
              {t('First request')} <ArrowUpRight aria-hidden size={16} />
            </a>
          )}
        </div>
      </header>
      <main className='wrap' id='main'>
        {page.path === '/' ? (
          <HomeHero />
        ) : (
          <>
            <nav className='crumbs' aria-label={t('Breadcrumbs')}>
              {chain.map((item, i) =>
                i === chain.length - 1 ? (
                  <span key={item.path} aria-current='page'>
                    {item.label}
                  </span>
                ) : (
                  <a key={item.path} href={item.path}>
                    {item.label}
                  </a>
                )
              )}
            </nav>
            <div className='page-title'>
              <h1>{page.h1}</h1>
              <p className='lead'>{page.intro}</p>
            </div>
          </>
        )}
        {page.body}
      </main>
      <footer>
        <div className='wrap'>
          <div className='row'>
            <strong>API Hub</strong>
            {nav.map(([url, label]) => (
              <a key={url} href={url}>
                {label}
              </a>
            ))}
            <a href='/about/#requests'>{text.requestRules.title}</a>
            <a href='/source.tar.gz'>{t('Source code')}</a>
          </div>
          <p>
            {site.owner ? (
              <>
                {site.owner.name} · {site.owner.address} ·{' '}
                <a href={`mailto:${site.owner.email}`}>{site.owner.email}</a> ·{' '}
                <a href={site.owner.privacy}>{text.privacy}</a> ·{' '}
                <a href={site.owner.terms}>{text.terms}</a>
              </>
            ) : (
              text.noLaunch
            )}
          </p>
          <p>
            {text.notice} Frontend design and development by New API
            contributors.{' '}
            <a href='https://github.com/QuantumNous/new-api'>
              QuantumNous/new-api
            </a>{' '}
            · <a href='/LICENSE.txt'>AGPL-3.0</a> ·{' '}
            <a href='/NOTICE.txt'>NOTICE</a>
          </p>
        </div>
      </footer>
    </>
  )
}

const highlights = new Set([
  'deepseek-v4.1-flash-1214',
  'claude-sonnet-5.6',
  'gpt-6.3-astra',
  'gemini-4-neon',
  'qwen4-max',
  'kimi-k3.2-flash',
])
export function HomeBody({ site }: { site: Publication }) {
  const { t } = useTranslation()
  return (
    <>
      {site.gateway && (
        <section className='section'>
          <h2>{text.configured}</h2>
          <RequestNotice />
          <p>{text.liveNote}</p>
          <div className='row families'>
            {site.gateway.approved.map((id) => (
              <a href={`${site.gateway?.origin}/pricing/${id}`} key={id}>
                {id} ↗
              </a>
            ))}
          </div>
        </section>
      )}
      <section className='section'>
        <h2>{text.sectionModels}</h2>
        <FamilyLinks />
        <Reference />
        <Directory items={models.filter((m) => highlights.has(m.id))} />
        <a className='action' href='/models/'>
          {text.browse} →
        </a>
      </section>
      <section className='section'>
        <h2>{text.homePurpose}</h2>
        <p>{text.hubExplainer}</p>
        <h3>{text.cta}</h3>
        <p>{text.start}</p>
        <GuideLinks ids={['quickstart', 'opencode', 'api-key']} />
      </section>
      <section className='section'>
        <h2>
          <a href='/media/'>
            {t('Media')} · {text.mediaNav} →
          </a>
        </h2>
        <p>{text.media.intro}</p>
      </section>
    </>
  )
}
export function About({ site }: { site: Publication }) {
  const { t } = useTranslation()
  const owner = site.owner
  const rules = text.requestRules
  return (
    <div className='article'>
      <h2 id='requests'>{rules.title}</h2>
      <p>
        <strong>{rules.ban}</strong> {rules.risk}
      </p>
      <p>{rules.check}</p>
      <p>{rules.example}</p>
      <p>
        {site.gateway?.contentHandlingVerified === true
          ? rules.verified
          : rules.local}
      </p>
      <p>
        {rules.recipients} {rules.external}{' '}
        <a href='https://plusvibeapi.ru/legal/privacy'>
          {text.privacy} · PlusVibeAPI ↗
        </a>
      </p>
      <p>{rules.help}</p>
      <h2>{text.method}</h2>
      <p>{text.editorial}</p>
      <p>{text.formula}</p>
      <p>
        <a href='https://plusvibeapi.ru/models'>
          {text.priceSource} · PlusVibeAPI ↗
        </a>{' '}
        · {referenceDate}
      </p>
      <h2>{text.legal}</h2>
      {owner ? (
        <>
          <p>
            {owner.name} · {owner.address}
          </p>
          <p>
            {text.rights}: <a href={`mailto:${owner.email}`}>{owner.email}</a>
          </p>
          <p>
            <a href={owner.privacy}>{text.privacy}</a> ·{' '}
            <a href={owner.terms}>{text.terms}</a>
          </p>
        </>
      ) : (
        <p>{text.noLaunch}</p>
      )}
      <p>{text.noStorage}</p>
      <p>{text.rightsNotice}</p>
      <h2>{t('Source code')}</h2>
      <p>{text.changes}</p>
      <p>
        <a href='/source.tar.gz'>{text.source}</a> ·{' '}
        <a href='/LICENSE.txt'>AGPL-3.0</a> · <a href='/NOTICE.txt'>NOTICE</a> ·{' '}
        <a href='/licenses.txt'>{text.licenses}</a>
      </p>
    </div>
  )
}
