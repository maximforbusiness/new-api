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
import type { Page } from './pages'

export function trail(page: Page, list: Page[]) {
  const chain = [page]
  while (chain[0].parent) {
    const parent = list.find((x) => x.path === chain[0].parent)
    if (!parent || chain.includes(parent)) throw new Error(page.path)
    chain.unshift(parent)
  }
  if (page.path !== '/') chain.unshift(list[0])
  return chain.map(({ path, label }) => ({ path, label }))
}
