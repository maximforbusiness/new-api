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
import { useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { EmptyState } from '@/features/pricing/components/empty-state'
import { SearchBar } from '@/features/pricing/components/search-bar'

import {
  estimate,
  fields,
  modelPath,
  models,
  openCodeUsage,
  rub,
  validCount,
  type Usage,
} from './catalog'
import text from './content/ru/site.json'

export function CopyCode(props: { value: string }) {
  const { t } = useTranslation()
  return (
    <CopyButton aria-label={t('Copy code')} value={props.value} size='sm'>
      {t('Copy')}
    </CopyButton>
  )
}

// Keep the editorial list in the initial HTML even if the search bundle fails.
export function CatalogSearch() {
  const [query, setQuery] = useState('')
  const [empty, setEmpty] = useState(false)
  function filter(query: string) {
    setQuery(query)
    const terms = query.trim().toLowerCase().split(/\s+/)
    const cards = document.querySelectorAll<HTMLElement>('[data-model]')
    let hits = 0
    for (const card of cards) {
      const haystack = card.dataset.model?.toLowerCase() ?? ''
      card.hidden = !terms.every((term) => haystack.includes(term))
      if (!card.hidden) hits++
    }
    setEmpty(!hits)
  }
  return (
    <>
      <SearchBar
        value={query}
        onChange={filter}
        onClear={() => filter('')}
        className='search'
      />
      <div role='status'>
        {empty && (
          <EmptyState
            searchQuery={query}
            hasActiveFilters
            onClearFilters={() => filter('')}
          />
        )}
      </div>
    </>
  )
}

const presets = [
  {
    labelKey: 'Single request',
    values: { input: 2000, output: 500, read: 0, write: 0 },
  },
  {
    labelKey: 'Batch of texts',
    values: { input: 1000000, output: 250000, read: 0, write: 0 },
  },
  {
    labelKey: 'Agent with cache',
    values: { input: 3000000, output: 1000000, read: 95000000, write: 2000000 },
  },
]

export function Calculator({ initialId }: { initialId?: string }) {
  const { t } = useTranslation()
  const [id, setId] = useState(
    models.find((m) => m.id === initialId)?.id ?? models[0].id
  )
  const [counts, setCounts] = useState<Record<keyof Usage, string | number>>(
    presets[1].values
  )
  const [feedback, setFeedback] = useState('')
  const readId = useRef(0)
  const selected = models.find((item) => item.id === id) ?? models[0]
  const labels = {
    input: t('Input tokens'),
    output: t('Output tokens'),
    read: t('Cache Read'),
    write: t('Cache Write'),
  }
  const valid = fields.every(
    (k) => /^\d+$/.test(String(counts[k])) && validCount(Number(counts[k]))
  )
  const usage: Usage = {
    input: Number(counts.input),
    output: Number(counts.output),
    read: Number(counts.read),
    write: Number(counts.write),
  }
  const results = valid
    ? models
        .map((model) => ({ model, cost: estimate(model.rate, usage) }))
        .sort((a, b) => a.cost - b.cost)
    : []
  function reset() {
    readId.current++
    setFeedback('')
  }
  async function load(file: File) {
    reset()
    const serial = readId.current
    if (file.size > 2000000) {
      setFeedback(t('The file is too large'))
      return
    }
    try {
      const parsed = openCodeUsage(await file.text())
      if (serial !== readId.current) return
      if (!parsed) {
        setFeedback(t('Invalid JSON format or values out of allowed range'))
        return
      }
      setCounts(parsed)
      setFeedback(t('Success'))
    } catch {
      if (serial === readId.current) setFeedback(t('Failed to load'))
    }
  }
  return (
    <>
      <div className='calculator'>
        <div className='calc-fields'>
          <Label htmlFor='model'>{t('Model')}</Label>
          <NativeSelect
            id='model'
            value={id}
            onChange={(event) => setId(event.target.value)}
          >
            {models.map((m) => (
              <NativeSelectOption key={m.id} value={m.id}>
                {m.name}
              </NativeSelectOption>
            ))}
          </NativeSelect>
          <div
            className='row presets'
            role='group'
            aria-label={t('Workload presets')}
          >
            {presets.map((item) => (
              <Button
                type='button'
                key={item.labelKey}
                variant='outline'
                onClick={() => {
                  reset()
                  setCounts(item.values)
                }}
              >
                {t(item.labelKey)}
              </Button>
            ))}
          </div>
          <div className='numbers'>
            {fields.map((key) => (
              <div key={key}>
                <Label htmlFor={key}>{labels[key]}</Label>
                <Input
                  id={key}
                  type='text'
                  inputMode='numeric'
                  maxLength={14}
                  value={String(counts[key])}
                  aria-invalid={
                    !/^\d+$/.test(String(counts[key])) ||
                    !validCount(Number(counts[key]))
                  }
                  aria-describedby='units'
                  onChange={(event) => {
                    reset()
                    setCounts({ ...counts, [key]: event.target.value })
                  }}
                />
              </div>
            ))}
          </div>
          <p className='note' id='units'>
            {text.calcUnits}
          </p>
          <Label htmlFor='stats'>{t('Local JSON file')} · OpenCode</Label>
          <Input
            id='stats'
            type='file'
            accept='.json,application/json'
            aria-describedby='local-file'
            onChange={(event) => {
              const file = event.target.files?.[0]
              event.target.value = ''
              if (file) void load(file)
            }}
          />
          <span role='status'>{feedback}</span>
          <p className='note' id='local-file'>
            {text.localFile}
          </p>
        </div>
        <section className='panel total'>
          <span className='kicker'>{t('Estimated cost')}</span>
          <h2>{selected.name}</h2>
          <output aria-live='polite'>
            {valid
              ? rub(estimate(selected.rate, usage))
              : t('Please enter a valid number')}
          </output>
          {valid && (
            <>
              <h3>{text.singlePrice}</h3>
              <dl>
                {fields.map((key) => (
                  <div key={key}>
                    <dt>{labels[key]}</dt>
                    <dd>
                      {rub(
                        ((selected.rate[key] || selected.rate.input) *
                          usage[key]) /
                          1e6
                      )}
                    </dd>
                  </div>
                ))}
              </dl>
              <p>{text.summary}</p>
            </>
          )}
          <p>{text.noOffer}</p>
          <a href={modelPath(selected)}>{t('Model details')} →</a>
        </section>
      </div>
      <h2>{text.compare}</h2>
      <div className='comparison'>
        {results.map(({ model, cost }) => (
          <a
            key={model.id}
            className={model.id === id ? 'selected' : ''}
            href={modelPath(model)}
          >
            <span>{model.name}</span>
            <strong>{rub(cost)}</strong>
          </a>
        ))}
      </div>
    </>
  )
}
