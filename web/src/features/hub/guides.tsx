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
import { useTranslation } from 'react-i18next'

import { modelPath, models, reviewed } from './catalog'
import families from './content/ru/families.json'
import type guides from './content/ru/guides.json'
import type media from './content/ru/media.json'
import text from './content/ru/site.json'
import {
  Directory,
  GuideLinks,
  MediaLinks,
  Reference,
  RequestNotice,
  Snippet,
} from './directory'

const issuers = [
  ['deepseek', 'DeepSeek', 'https://platform.deepseek.com/api_keys'],
  [
    'gemini',
    'Google AI Studio · Gemini',
    'https://aistudio.google.com/api-keys',
  ],
  ['claude', 'Anthropic · Claude', 'https://platform.claude.com/settings/keys'],
  ['gpt', 'OpenAI · GPT', 'https://platform.openai.com/api-keys'],
  ['kimi', 'Kimi', 'https://platform.kimi.ai/console/api-keys'],
  ['glm', 'Z.ai · GLM', 'https://z.ai/manage-apikey/apikey-list'],
  [
    'qwen',
    'Alibaba Cloud · Qwen',
    'https://www.alibabacloud.com/help/en/model-studio/get-api-key',
  ],
]
export function Guide({ guide: g }: { guide: (typeof guides)[number] }) {
  const { t } = useTranslation()
  const examples = models.filter((m) => m.id === g.model)
  const family = families.find((f) => f.id === examples[0]?.family)
  return (
    <>
      <RequestNotice />
      <div className='split'>
        <div className='article'>
          {g.steps.map((step, i) => (
            <section key={step.h}>
              <h2>
                {i + 1}. {step.h}
              </h2>
              <p>{step.p}</p>
              {'code' in step && step.code && (
                <Snippet label={g.name} code={step.code} />
              )}
              {i === 0 && g.id === 'api-key' && (
                <div className='issuers'>
                  <h3>{text.keys}</h3>
                  {issuers.map(([id, name, url]) => (
                    <a id={id} key={id} href={url}>
                      {name} ↗
                    </a>
                  ))}
                </div>
              )}
            </section>
          ))}
          <p className='note'>
            {text.reviewed}: {reviewed}
            {g.source && (
              <>
                {' '}
                · <a href={g.source}>{t('Official documentation')} ↗</a>
              </>
            )}
          </p>
        </div>
        <aside>
          <h2>{t('Example')}</h2>
          <Directory items={examples} />
          {family?.title && (
            <p>
              <a href={modelPath(family)}>
                {text.version} {family.name} →
              </a>
            </p>
          )}
          <Reference />
          <a className='action' href={`/calculator/#${g.model}`}>
            {t('Compare costs')} →
          </a>
        </aside>
      </div>
      <section className='section'>
        <h2>{text.more}</h2>
        <GuideLinks
          ids={[g.next, 'api-key', 'quickstart', 'errors']
            .filter((id) => id !== g.id)
            .slice(0, 3)}
        />
      </section>
    </>
  )
}
export function MediaArticle({ item: m }: { item: (typeof media)[number] }) {
  return (
    <>
      <RequestNotice />
      <div className='article'>
        <h2>{text.mediaSetup}</h2>
        <p>{m.format}</p>
        <h2>{text.mediaPrompt}</h2>
        <p>{m.prompt}</p>
        <p>{m.id === 'elevenlabs-agents' ? text.mediaSocket : text.mediaJob}</p>
        <p className='note'>
          {text.mediaExample}{' '}
          {m.request.includes('assets.invalid') && text.placeholder}
        </p>
        <Snippet
          code={m.request}
          label={
            m.id === 'elevenlabs-agents'
              ? 'WebSocket'
              : 'POST /api/media/generate'
          }
        />
        <section className='check'>
          <h3>{text.result}</h3>
          <p>{m.check}</p>
        </section>
        <h2>{text.mediaCost}</h2>
        <p>{m.cost}</p>
        <p>{text.mediaSafety}</p>
        <p className='note'>
          {reviewed} ·{' '}
          <a href={`https://plusvibeapi.ru/model/${m.id}`}>
            {text.mediaLink} ↗
          </a>
        </p>
      </div>
      <section className='section'>
        <h2>{text.mediaNav}</h2>
        <MediaLinks />
      </section>
    </>
  )
}
