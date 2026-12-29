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
// Public reference data, not the gateway's billing configuration.
import { readFile, writeFile } from 'node:fs/promises'

const root = new URL('../src/features/hub/content/', import.meta.url)
const selected = JSON.parse(await readFile(new URL('ru/models.json', root)))
const destination = new URL('reference.json', root)
const previous = JSON.parse(
  await readFile(destination, 'utf8').catch((e) => {
    if (e.code !== 'ENOENT') throw e
    return '{}'
  })
)
const url = 'https://plusvibeapi.ru/api/catalog'
const response = await fetch(url, {
  signal: AbortSignal.timeout(25000),
  redirect: 'error',
})
if (!response.ok) throw new Error(`Catalog: ${response.status}`)
const all = await response.json()
const rows = {}
if (
  !selected.length ||
  new Set(selected.map((m) => m.id)).size !== selected.length
) {
  throw new Error('Empty or duplicate selection')
}
for (const { id } of selected) {
  const matches = all.filter((x) => x.model === id)
  const apiModel = matches[0]?.apiModel
  const variants =
    matches[0]?.variants.filter((x) => x.isDefault === true) ?? []
  const rates = variants.map((v) => ({
    apiModel,
    channel: v.pinAs,
    input: v.inputRub,
    output: v.outputRub,
    read: v.cachedInputRub,
    write: v.cachedWriteInputRub,
    context: v.maxContext ?? null,
    limit: v.maxOutput ?? null,
  }))
  // Providers sometimes repeat the default under several aliases. Never choose between conflicting prices by array order.
  const v = rates[0]
  if (
    matches.length !== 1 ||
    !v ||
    typeof apiModel !== 'string' ||
    !/^[a-z0-9._/-]+$/i.test(apiModel) ||
    typeof v.channel !== 'string' ||
    !v.channel.startsWith(`${apiModel}:`) ||
    rates.some((rate) => JSON.stringify(rate) !== JSON.stringify(v)) ||
    ![v.input, v.output, v.read, v.write].every(
      (x) => Number.isFinite(x) && x >= 0
    ) ||
    !v.input ||
    !v.output ||
    ![v.context, v.limit].every(
      (x) => x === null || (Number.isSafeInteger(x) && x > 0)
    )
  ) {
    throw new Error(`Verify ${id} manually; snapshot not updated`)
  }
  rows[id] = v
  if (JSON.stringify(previous.rows?.[id]) !== JSON.stringify(rows[id])) {
    console.log(id, previous.rows?.[id] ?? 'new', '→', rows[id])
  }
}
for (const item of all) {
  if (
    !Object.hasOwn(rows, item.model) &&
    item.caps?.modalitiesOut?.includes('текст') &&
    item.caps?.releaseDate &&
    (!previous.date || item.caps.releaseDate >= previous.date)
  ) {
    console.log('Review for inclusion:', item.model, item.caps.releaseDate)
  }
}
if (process.argv.includes('--write')) {
  const date = new Date().toISOString().slice(0, 10)
  await writeFile(
    destination,
    `${JSON.stringify({ url, date, rows }, null, 2)}\n`
  )
} else {
  console.log(
    'Preview only. Repeat with --write and review git diff before publishing.'
  )
}
