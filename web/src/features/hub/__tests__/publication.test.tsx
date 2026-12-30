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
import { render, screen } from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { expect, it } from 'vitest'

import ru from '@/i18n/locales/ru.json'

import { models } from '../catalog'
import guides from '../content/ru/guides.json'
import {
  FamilyComparison,
  FamilyLinks,
  ModelArticle,
  RequestNotice,
} from '../directory'
import { Guide } from '../guides'
import { About } from '../layout'
import { HubRequestNotice } from '../request-notice'

it('keeps cabinet actions off unapproved versions even on a connected site', () => {
  const item = models.find((m) => m.id === 'glm-5.4')
  if (!item) throw new Error('Missing GLM fixture')
  const gateway = {
    origin: 'https://console.invalid',
    contentHandlingVerified: true as const,
    approved: ['glm-5.3-flash'],
  }
  const { rerender } = render(<ModelArticle model={item} gateway={gateway} />)
  expect(
    screen.queryByRole('link', { name: /Sign up/ })
  ).not.toBeInTheDocument()
  expect(screen.getByText(/"model": "z-ai\/glm-5.4"/)).toBeVisible()
  rerender(
    <ModelArticle model={item} gateway={{ ...gateway, approved: [item.id] }} />
  )
  expect(screen.getByRole('link', { name: /Sign up/ })).toHaveAttribute(
    'href',
    'https://console.invalid/sign-up'
  )
  expect(screen.getByRole('link', { name: /View Pricing/ })).toHaveAttribute(
    'href',
    'https://console.invalid/pricing/glm-5.4'
  )
  expect(screen.getByText(/"model": "glm-5.4"/)).toBeVisible()
})

it('compares the same input and output counts and links each row to its own card', () => {
  const example = {
    ...models[0],
    rate: { ...models[0].rate, input: 4, output: 24 },
  }
  render(<FamilyComparison items={[example, models[1]]} />)
  expect(screen.getByRole('cell', { name: '₽10' })).toBeVisible()
  expect(screen.getByRole('link', { name: example.name })).toHaveAttribute(
    'href',
    `/models/${example.id}/`
  )
  for (const item of [example, models[1]]) {
    expect(
      screen.getByRole('link', { name: `Calculator: ${item.name}` })
    ).toHaveAttribute('href', `/calculator/#${item.id}`)
  }
})

it('warns about user responsibility before signup and the example request', () => {
  render(
    <ModelArticle
      model={models[0]}
      gateway={{
        origin: 'https://console.invalid',
        contentHandlingVerified: true as const,
        approved: [models[0].id],
      }}
    />
  )
  const note = screen.getByRole('note')
  expect(note).toAppearBefore(screen.getByRole('link', { name: /Sign up/ }))
  expect(note).toAppearBefore(screen.getByRole('figure'))
})

it('shows the same short Russian notice in the cabinet and the directory', async () => {
  const ban =
    'В заданиях для моделей запрещены любые персональные данные — свои и чужие.'
  const risk =
    'Вы отвечаете за содержание и отправляете запрос на свой риск. API Hub не ищет персональные данные и не обезличивает запросы. Внешние поставщики могут обрабатывать данные за рубежом и хранить их по своим правилам.'
  const i18n = createInstance()
  await i18n.init({ lng: 'ru', resources: { ru } })
  const { rerender } = render(
    <I18nextProvider i18n={i18n}>
      <HubRequestNotice />
    </I18nextProvider>
  )
  expect(screen.getByText(ban)).toBeVisible()
  expect(screen.getByText(risk)).toBeVisible()
  rerender(<RequestNotice />)
  expect(screen.getByRole('note')).toHaveTextContent(`${ban} ${risk}`)
})

it('distinguishes a preview requirement from verified handling and external retention', () => {
  const site = { origin: 'https://hub.invalid' }
  const { rerender } = render(<About site={site} />)
  expect(screen.getByText(/До подтверждения этого режима/)).toBeVisible()
  expect(screen.queryByText(/Мы не сохраняем их содержимое/)).toBeNull()
  const gateway = {
    origin: 'https://console.invalid',
    contentHandlingVerified: true as const,
    approved: [models[0].id],
  }
  rerender(<About site={{ ...site, gateway }} />)
  expect(screen.getByText(/Мы не сохраняем их содержимое/)).toBeVisible()
  expect(screen.getByText(/правила доступа и хранения/)).toBeVisible()
})

it('links developers and the Claude Code guide to the matching family without duplicating single-version pages', () => {
  const guide = guides.find((g) => g.id === 'claude-code')
  if (!guide) throw new Error('Missing Claude Code guide')
  const { rerender } = render(<FamilyLinks developers />)
  expect(
    screen.getByRole('link', { name: 'Anthropic · Claude' })
  ).toHaveAttribute('href', '/models/claude/')
  expect(screen.getByRole('link', { name: 'xAI · Grok' })).toHaveAttribute(
    'href',
    '/models/grok-4.7/'
  )
  rerender(<Guide guide={guide} />)
  expect(
    screen.getByRole('link', { name: /Как выбрать версию Claude/ })
  ).toHaveAttribute('href', '/models/claude/')
})
