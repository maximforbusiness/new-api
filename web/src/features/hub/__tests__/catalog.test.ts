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
import { describe, expect, it } from 'vitest'

import {
  estimate,
  example,
  maxTokens,
  models,
  openCodeUsage,
  validCount,
} from '../catalog'

describe('Reference estimates', () => {
  const usage = { input: 3e6, output: 1e6, read: 95e6, write: 2e6 }
  it('charges disjoint counts at four independent prices per million', () => {
    expect(
      estimate({ input: 3, output: 12, read: 0.3, write: 4 }, usage)
    ).toBeCloseTo(57.5)
  })
  it('falls back to fresh input for each unconfirmed cache rate', () => {
    expect(estimate({ input: 3, output: 12, read: 0, write: 0 }, usage)).toBe(
      312
    )
    expect(
      estimate({ input: 3, output: 12, read: 0.3, write: 0 }, usage)
    ).toBeCloseTo(55.5)
  })
  it('rejects fractional, oversized and non-numeric counts', () => {
    expect(
      [
        0,
        maxTokens,
        -1,
        0.1,
        maxTokens + 1,
        '1',
        Number.NaN,
        Infinity,
        null,
      ].map(validCount)
    ).toEqual([true, true, false, false, false, false, false, false, false])
  })
  it('uses the actual API alias for examples when different from the page slug', () => {
    const item = models.find((m) => m.id === 'glm-5.4')
    if (!item) throw new Error('Missing GLM fixture')
    expect(example(item)).toContain('"model": "z-ai/glm-5.4"')
  })
  it('preserves the full prompt as a single literal JSON message in all curl examples', () => {
    for (const model of models) {
      const body = example(model).split("<<'JSON'\n")[1].split('\nJSON')[0]
      expect(JSON.parse(body).messages).toEqual([
        { role: 'user', content: model.prompt },
      ])
    }
  })
})
describe('Local OpenCode import', () => {
  const tokens = {
    input: 2,
    output: 3,
    reasoning: 5,
    cache: { read: 7, write: 11 },
  }
  it('adds reasoning once and ignores non-counter report fields', () => {
    expect(openCodeUsage(JSON.stringify({ tokens, sessions: [{}] }))).toEqual({
      input: 2,
      output: 8,
      read: 7,
      write: 11,
    })
  })
  it('rejects missing cache fields, malformed reports and overflowing combined output', () => {
    for (const text of [
      '{',
      '{}',
      JSON.stringify({ tokens: { ...tokens, cache: { read: 0 } } }),
      JSON.stringify({ tokens: { ...tokens, output: maxTokens } }),
    ]) {
      expect(openCodeUsage(text)).toBeNull()
    }
  })
})
