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
import Claude from '@lobehub/icons/es/Claude/components/Mono'
import DeepSeek from '@lobehub/icons/es/DeepSeek/components/Mono'
import Gemini from '@lobehub/icons/es/Gemini/components/Mono'
import Grok from '@lobehub/icons/es/Grok/components/Mono'
import Kimi from '@lobehub/icons/es/Kimi/components/Mono'
import Minimax from '@lobehub/icons/es/Minimax/components/Mono'
import OpenAI from '@lobehub/icons/es/OpenAI/components/Mono'
import Qwen from '@lobehub/icons/es/Qwen/components/Mono'
import ZAI from '@lobehub/icons/es/ZAI/components/Mono'
import {
  ArrowRight,
  ArrowUpRight,
  AudioLines,
  Film,
  Images,
  Radio,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { formatNumber } from '@/lib/format'

import {
  estimate,
  example,
  modelPath,
  models,
  referenceDate,
  reviewed,
  rub,
  type Model,
} from './catalog'
import families from './content/ru/families.json'
import guides from './content/ru/guides.json'
import media from './content/ru/media.json'
import text from './content/ru/site.json'
import type { Publication } from './pages'

const icons: Record<string, typeof DeepSeek> = {
  claude: Claude,
  deepseek: DeepSeek,
  gemini: Gemini,
  gpt: OpenAI,
  qwen: Qwen,
  glm: ZAI,
  kimi: Kimi,
  grok: Grok,
  minimax: Minimax,
}
export function Mark({ family }: { family: string }) {
  const Icon = icons[family]
  return (
    <span className={`mark ${family}`} aria-hidden>
      <Icon size={26} />
    </span>
  )
}
export function Reference() {
  return (
    <p className='note'>
      {text.reference} ·{' '}
      <time dateTime={referenceDate}>
        {referenceDate.split('-').reverse().join('.')}
      </time>
      . {text.noOffer}
    </p>
  )
}
export function FamilyLinks({ developers = false }: { developers?: boolean }) {
  return (
    <div className='row families'>
      {families.map((f) => {
        const first = models.find((m) => m.family === f.id)
        if (!first) throw new Error(f.id)
        return (
          <a
            key={f.id}
            id={developers ? `developer-${f.id}` : undefined}
            href={modelPath(f.title ? f : first)}
          >
            <Mark family={f.id} />
            {developers && f.developer !== f.name && `${f.developer} · `}
            {f.name}
          </a>
        )
      })}
    </div>
  )
}
export function Directory({ items }: { items: Model[] }) {
  const { t } = useTranslation()
  return (
    <div className='directory grid'>
      {items.map((m) => (
        <a
          className='card'
          href={modelPath(m)}
          key={m.id}
          data-model={`${m.name} ${m.id} ${m.rate.apiModel} ${m.task} ${m.title} ${m.family} ${families.find((f) => f.id === m.family)?.developer ?? ''}`}
        >
          <div className='card-title'>
            <Mark family={m.family} />
            <h3>{m.name}</h3>
            <ArrowUpRight aria-hidden size={18} />
          </div>
          <p>{m.task}</p>
          <div className='rate'>
            <span>
              {t('Input')} <b>{rub(m.rate.input)}</b>
            </span>
            <span>
              {t('Output')} <b>{rub(m.rate.output)}</b>
            </span>
            <span>
              {t('Cache Read')} <b>{rub(m.rate.read)}</b>
            </span>
          </div>
        </a>
      ))}
    </div>
  )
}
export function GuideLinks({ ids }: { ids?: string[] }) {
  return (
    <div className='guides grid'>
      {guides
        .filter((g) => !ids || ids.includes(g.id))
        .map((g) => (
          <a className='card' key={g.id} href={`/guides/${g.id}/`}>
            <h3>
              {g.name} <ArrowRight size={18} aria-hidden />
            </h3>
            <p>{g.description}</p>
          </a>
        ))}
    </div>
  )
}
export function MediaLinks() {
  const icons = [Images, Images, AudioLines, Film, Radio]
  return (
    <div className='grid'>
      {media.map((m, i) => {
        const Icon = icons[i]
        return (
          <a className='card' key={m.id} href={`/media/${m.id}/`}>
            <span className='kicker'>
              <Icon size={16} aria-hidden />
              {m.type}
            </span>
            <h3>{m.name}</h3>
            <p>{m.description}</p>
          </a>
        )
      })}
    </div>
  )
}
export function RequestNotice() {
  const rules = text.requestRules
  return (
    <p className='check' role='note'>
      <strong>{rules.ban}</strong> {rules.risk}{' '}
      <a href='/about/#requests'>{rules.title} →</a>
    </p>
  )
}
export function Snippet({ code, label }: { code: string; label: string }) {
  return (
    <figure>
      <figcaption>
        <span>{label}</span>
        <span data-copy='' />
      </figcaption>
      <pre tabIndex={0}>
        <code>{code}</code>
      </pre>
    </figure>
  )
}
export function ModelArticle({
  model: m,
  gateway,
}: {
  model: Model
  gateway: Publication['gateway']
}) {
  const { t } = useTranslation()
  const family = families.find((f) => f.id === m.family)
  const peers = models.filter((item) => item.family === m.family && item !== m)
  const rate = m.rate
  const connected = gateway?.approved.includes(m.id)
  const modelId = connected ? m.id : rate.apiModel
  const amount = estimate(rate, {
    input: 1e6,
    output: 250000,
    read: 0,
    write: 0,
  })
  return (
    <>
      <div className='row model-id'>
        <span>
          {text.identifier}: <code>{modelId}</code>
        </span>
        {family && (
          <a
            href={
              family.title
                ? modelPath(family)
                : `/models/#developer-${family.id}`
            }
          >
            {text.developer}: {family.developer}
          </a>
        )}
        <a href='#rates'>{t('Token prices')} ↓</a>
        <a href={`/calculator/#${m.id}`}>{t('Calculator')} →</a>
      </div>
      <RequestNotice />
      {gateway && connected && (
        <section className='check access'>
          <h2>{text.go}</h2>
          <p>
            {text.setup} {text.liveNote}
          </p>
          <div className='row'>
            {[
              [`pricing/${m.id}`, t('View Pricing')],
              ['sign-up', t('Sign up')],
              ['keys', t('API keys')],
              ['wallet', t('Wallet')],
              ['usage-logs', t('Usage Logs')],
            ].map(([url, title]) => (
              <a key={url} href={`${gateway.origin}/${url}`}>
                {title} ↗
              </a>
            ))}
          </div>
        </section>
      )}
      <div className='split'>
        <section className='article'>
          <h2>{text.examples}</h2>
          <p>{m.task}</p>
          <p>
            {connected ? text.connectedNote : text.exampleNote}{' '}
            <a href='/guides/quickstart/'>{t('First request')} →</a>
          </p>
          <Snippet
            code={example(m, modelId)}
            label='POST /v1/chat/completions'
          />
          <section className='check'>
            <h3>{text.result}</h3>
            <p>{m.check}</p>
          </section>
          <h2>{m.question}</h2>
          <p>{m.answer}</p>
          <p className='note'>
            {text.reviewed}: {reviewed} · <a href={m.source}>{t('Source')} ↗</a>
          </p>
        </section>
        <aside id='rates' className='card facts'>
          <h2>{t('Token prices')}</h2>
          <Reference />
          <dl>
            {[
              [t('Input price'), rate.input],
              [t('Output price'), rate.output],
              [t('Cache Read'), rate.read],
              [t('Cache Write'), rate.write],
            ].map(([label, value]) => (
              <div key={label}>
                <dt>{label}</dt>
                <dd>{value ? rub(Number(value)) : '—'}</dd>
              </div>
            ))}
          </dl>
          {(!rate.write || !rate.read) && (
            <p className='note'>{text.writeNote}</p>
          )}
          <p>
            {text.estimate}: <strong>{rub(amount)}</strong>
          </p>
          <a className='action primary' href={`/calculator/#${m.id}`}>
            {t('Compare costs')} <ArrowRight aria-hidden size={17} />
          </a>
          <dl>
            <div>
              <dt>{text.context}</dt>
              <dd>
                {rate.context ? formatNumber(rate.context, 'ru') : text.missing}
              </dd>
            </div>
            <div>
              <dt>{text.output}</dt>
              <dd>
                {rate.limit ? formatNumber(rate.limit, 'ru') : text.missing}
              </dd>
            </div>
          </dl>
          <p className='note'>
            {text.limitsNote} {text.rateNote}
          </p>
          <a className='note' href={`https://plusvibeapi.ru/model/${m.id}`}>
            {text.channel} {rate.channel.split(':').at(-1)} ↗
          </a>
        </aside>
      </div>
      {peers.length > 0 && family && (
        <section className='section'>
          <h2>
            <a href={modelPath(family)}>
              {text.version} {family.name} →
            </a>
          </h2>
          <Reference />
          <Directory items={peers} />
        </section>
      )}
      <section className='section'>
        <h2>{text.more}</h2>
        <GuideLinks
          ids={['api-key', 'quickstart', family?.guide ?? 'errors']}
        />
      </section>
    </>
  )
}

export function FamilyComparison({ items }: { items: Model[] }) {
  const { t } = useTranslation()
  return (
    <section className='section'>
      <h2>{text.sampleTask}</h2>
      <p>{text.requestHint}</p>
      <StaticDataTable
        className='family-table'
        tableProps={{ 'aria-label': text.sampleTask }}
        data={items}
        getRowKey={(m) => m.id}
        columns={[
          {
            id: 'model',
            header: t('Model'),
            cell: (m) => (
              <>
                <a href={modelPath(m)}>{m.name}</a>
                <br />
                <a
                  href={`/calculator/#${m.id}`}
                  aria-label={`${t('Calculator')}: ${m.name}`}
                >
                  {t('Calculator')} →
                </a>
              </>
            ),
          },
          {
            id: 'context',
            header: text.context,
            cell: (m) =>
              m.rate.context ? formatNumber(m.rate.context, 'ru') : '—',
          },
          {
            id: 'total',
            header: t('Estimated cost'),
            cell: (m) =>
              rub(
                estimate(m.rate, {
                  input: 1e6,
                  output: 250000,
                  read: 0,
                  write: 0,
                })
              ),
          },
        ]}
      />
      <p className='note'>
        {text.limitsNote} {text.noOffer}
      </p>
    </section>
  )
}
