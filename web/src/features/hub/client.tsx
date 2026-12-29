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
import i18n from 'i18next'
import { createRoot } from 'react-dom/client'
import { initReactI18next } from 'react-i18next'

import { Calculator, CatalogSearch, CopyCode } from './widgets'

async function start() {
  const dictionary = document.querySelector('#hub-language')
  if (!dictionary?.textContent) return
  await i18n.use(initReactI18next).init({
    lng: 'ru',
    resources: { ru: { translation: JSON.parse(dictionary.textContent) } },
    keySeparator: false,
    interpolation: { escapeValue: false },
  })
  const search = document.querySelector('#search')
  if (search) createRoot(search).render(<CatalogSearch />)
  const calculator = document.querySelector('#calculator')
  if (calculator) {
    createRoot(calculator).render(
      <Calculator initialId={window.location.hash.slice(1) || undefined} />
    )
  }
  for (const slot of document.querySelectorAll('[data-copy]')) {
    const value = slot.closest('figure')?.querySelector('code')?.textContent
    if (value) createRoot(slot).render(<CopyCode value={value} />)
  }
}
void start()
