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
import { fireEvent, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, it } from 'vitest'

import { models } from '../catalog'
import { Calculator, CatalogSearch, CopyCode } from '../widgets'

it('matches all search terms, announces no matches and restores cards on clear', async () => {
  const user = userEvent.setup()
  render(
    <>
      <CatalogSearch />
      <a data-model='alpha SQL'>Alpha</a>
      <a data-model='beta SQL'>Beta</a>
    </>
  )
  const search = screen.getByRole('textbox', { name: 'Search models' })
  await user.keyboard('{Control>}k{/Control}')
  expect(search).toHaveFocus()
  await user.type(search, 'sql ALP')
  expect(screen.getByText('Alpha')).toBeVisible()
  expect(screen.getByText('Beta')).not.toBeVisible()
  await user.type(search, 'z')
  expect(screen.getByRole('status')).toHaveTextContent('No models found')
  await user.click(screen.getByRole('button', { name: 'Clear search' }))
  expect(screen.getByText('Beta')).toBeVisible()
  expect(search).toHaveValue('')
})
it('copies the exact code and announces success', async () => {
  const user = userEvent.setup()
  render(<CopyCode value={'command\n"hello"'} />)
  await user.click(screen.getByRole('button', { name: 'Copy code' }))
  expect(await navigator.clipboard.readText()).toBe('command\n"hello"')
  expect(await screen.findByRole('button', { name: 'Copied' })).toBeVisible()
})
it('selects the requested model and hides estimates while the count is invalid', async () => {
  const user = userEvent.setup()
  render(<Calculator initialId='gpt-6.2-sol' />)
  const select = screen.getByRole('combobox', { name: 'Model' })
  expect(select).toHaveValue('gpt-6.2-sol')
  await user.selectOptions(select, models[0].id)
  expect(screen.getByRole('link', { name: /Model details/ })).toHaveAttribute(
    'href',
    `/models/${models[0].id}/`
  )
  const input = screen.getByLabelText('Input tokens')
  await user.clear(input)
  expect(input).toHaveAttribute('aria-invalid', 'true')
  expect(screen.getByText('Please enter a valid number')).toBeVisible()
  expect(screen.getAllByRole('link')).toHaveLength(1)
  await user.type(input, '0')
  expect(input).toHaveAttribute('aria-invalid', 'false')
  expect(screen.getAllByRole('link')).toHaveLength(models.length + 1)
})
it('falls back from an unknown ID and keeps manual values when an import fails', async () => {
  render(<Calculator initialId='not-in-catalog' />)
  expect(screen.getByRole('combobox')).toHaveValue(models[0].id)
  const file = screen.getByLabelText(/Local JSON file/)
  const input = screen.getByLabelText('Input tokens')
  fireEvent.change(input, { target: { value: '25' } })
  fireEvent.change(file, { target: { files: [{ size: 2000001 }] } })
  expect(screen.getByText('The file is too large')).toBeVisible()
  fireEvent.change(file, {
    target: { files: [{ size: 2, text: async () => '{}' }] },
  })
  expect(
    await screen.findByText(
      'Invalid JSON format or values out of allowed range'
    )
  ).toBeVisible()
  expect(input).toHaveValue('25')
})

it('loads only local counters and does not overwrite a manual edit made during import', async () => {
  render(<Calculator />)
  const input = screen.getByLabelText('Input tokens')
  const file = screen.getByLabelText(/Local JSON file/)
  const report = JSON.stringify({
    tokens: {
      input: 33,
      output: 12,
      reasoning: 7,
      cache: { read: 13, write: 5 },
    },
  })
  fireEvent.change(file, {
    target: { files: [{ size: report.length, text: async () => report }] },
  })
  expect(await screen.findByText('Success')).toBeVisible()
  expect(input).toHaveValue('33')
  expect(screen.getByLabelText('Output tokens')).toHaveValue('19')
  let finish!: (text: string) => void
  const delayed = new Promise<string>((resolve) => {
    finish = resolve
  })
  fireEvent.change(file, {
    target: { files: [{ size: report.length, text: () => delayed }] },
  })
  fireEvent.change(input, { target: { value: '60' } })
  finish(report)
  await delayed
  expect(input).toHaveValue('60')
})
