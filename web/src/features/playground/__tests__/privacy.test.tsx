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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import { expect, test, vi } from 'vitest'

import { api } from '@/lib/api'
import { STATUS_QUERY_KEY } from '@/lib/status-query'

import { Playground } from '..'

test('does not mount a history-saving editor on a private gateway, even with stale public status', async () => {
  const client = new QueryClient()
  client.setQueryData(STATUS_QUERY_KEY, { hub_relay_privacy: false })
  const get = vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: { hub_relay_privacy: true } },
  })
  try {
    render(
      <QueryClientProvider client={client}>
        <Playground />
      </QueryClientProvider>
    )
    expect(screen.queryByRole('textbox')).toBeNull()
    const note = await screen.findByRole('note')
    expect(note).toHaveTextContent(/chat history/)
    expect(screen.queryByRole('textbox')).toBeNull()
    expect(get.mock.calls.map(([url]) => url)).toEqual(['/api/status'])
  } finally {
    get.mockRestore()
    client.clear()
    localStorage.clear()
  }
})
