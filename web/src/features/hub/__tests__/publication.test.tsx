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
import { expect, it } from 'vitest'

import { models } from '../catalog'
import { FamilyComparison, ModelArticle } from '../directory'

it('keeps cabinet actions off unapproved versions even on a connected site', () => {
  const item = models.find((m) => m.id === 'glm-5.4')
  if (!item) throw new Error('Missing GLM fixture')
  const gateway = {
    origin: 'https://console.invalid',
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
})
