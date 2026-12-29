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
import { formatPricingAmount } from '@/features/model-pricing/currency'

import reference from './content/reference.json'
import articles from './content/ru/models.json'

export const referenceDate = reference.date
export const reviewed = '2026-12-29'
export type Rate = (typeof reference.rows)[keyof typeof reference.rows]
export type Model = (typeof articles)[number] & { rate: Rate }
export type Usage = Pick<Rate, 'input' | 'output' | 'read' | 'write'>
export const fields = ['input', 'output', 'read', 'write'] as const
export const models: Model[] = articles.map((item) => {
  const rate: Rate = reference.rows[item.id as keyof typeof reference.rows]
  if (
    !rate ||
    fields.some((key) => !Number.isFinite(rate[key]) || rate[key] < 0) ||
    !rate.input ||
    !rate.output
  ) {
    throw new Error(`Missing reference: ${item.id}`)
  }
  return { ...item, rate }
})
export function rub(value: number): string {
  // Already denominated in roubles; never use the dashboard user's USD conversion.
  return formatPricingAmount(value, {
    label: 'RUB',
    symbol: '₽',
    exchangeRate: 1,
  }).replace('.', ',')
}
export function estimate(rate: Usage, usage: Usage): number {
  const write = rate.write || rate.input
  const read = rate.read || rate.input
  return (
    (rate.input * usage.input +
      rate.output * usage.output +
      read * usage.read +
      write * usage.write) /
    1e6
  )
}
export const maxTokens = 1e12
export function validCount(value: unknown): value is number {
  return (
    typeof value === 'number' &&
    Number.isSafeInteger(value) &&
    value >= 0 &&
    value <= maxTokens
  )
}
// OpenCode 2.x stats reports fresh input, visible output and reasoning separately.
export function openCodeUsage(text: string): Usage | null {
  try {
    const tokens = JSON.parse(text)?.tokens
    const { input, output, reasoning = 0, cache } = tokens
    if (
      ![input, output, reasoning, cache.read, cache.write].every(validCount) ||
      !validCount(output + reasoning)
    ) {
      return null
    }
    return {
      input,
      output: output + reasoning,
      read: cache.read,
      write: cache.write,
    }
  } catch {
    return null
  }
}
export function modelPath(item: { id: string }): string {
  return `/models/${item.id}/`
}
export function example(item: Model, modelId = item.rate.apiModel): string {
  // A quoted heredoc preserves quotes in SQL and avoids expansion of user prompts.
  const body = JSON.stringify(
    { model: modelId, messages: [{ role: 'user', content: item.prompt }] },
    null,
    2
  )
  return `curl -sS --fail-with-body "$API_BASE_URL/chat/completions" \\
  -H "Authorization: Bearer $API_KEY" \\
  -H 'Content-Type: application/json' \\
  --data-binary @- <<'JSON'
${body}
JSON`
}
