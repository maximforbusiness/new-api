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
// Read-only deployment check against the two anonymous new-api endpoints.
// No credentials, registration attempts, model calls or payment requests.
import { z } from 'zod'

const publicAddress = z.url({ protocol: /^https$/ }).refine((value) => {
  if (!URL.canParse(value)) return false
  const url = new URL(value)
  return (
    !url.username &&
    !url.password &&
    !url.search &&
    !url.hash &&
    /^[a-z0-9.-]+\.[a-z]{2,}$/i.test(url.hostname) &&
    !/(^|\.)(localhost|invalid|example|test|local|example\.com|example\.net|example\.org|bb\.maxim\.org\.ru)$/.test(
      url.hostname
    )
  )
})
const origin = publicAddress.refine(
  (value) => URL.canParse(value) && new URL(value).origin === value
)
const ownerText = z
  .string()
  .trim()
  .min(3)
  .max(500)
  .refine((s) => !/(\[\[|\{\{|TODO|<|>)/i.test(s))
export const releaseConfig = z
  .strictObject({
    origin,
    owner: z
      .strictObject({
        name: ownerText,
        address: ownerText,
        email: z.email(),
        privacy: publicAddress,
        terms: publicAddress,
      })
      .refine(
        (owner) => owner.privacy !== owner.terms,
        'Separate publication URLs required'
      ),
    reviewedForPublication: z.literal(true),
    gateway: z
      .strictObject({
        origin,
        approved: z.array(z.string().regex(/^[a-z0-9][a-z0-9.-]+$/)).nonempty(),
        rightsAndDataApproved: z.literal(true),
        contentHandlingVerified: z.literal(true),
        paymentsAndReceiptsTested: z.literal(true),
        registrationAndConsentTested: z.literal(true),
      })
      .optional(),
  })
  .refine(
    (site) => site.origin !== site.gateway?.origin,
    'Use a separate domain for the gateway'
  )
  .refine(
    (site) =>
      [site.owner.privacy, site.owner.terms].every(
        (url) => URL.canParse(url) && new URL(url).origin !== site.origin
      ),
    'Host the reviewed documents outside the directory'
  )

export async function checkGateway(gateway, articles) {
  const api = new URL(gateway.origin)
  if (
    api.origin !== gateway.origin ||
    !['https:', 'http:'].includes(api.protocol) ||
    (api.protocol === 'http:' && api.hostname !== '127.0.0.1')
  ) {
    throw new Error('HTTPS required outside loopback')
  }
  const [status, pricing] = await Promise.all(
    ['/api/status', '/api/pricing'].map(async (path) => {
      const response = await fetch(api.origin + path, {
        redirect: 'error',
        signal: AbortSignal.timeout(12000),
        credentials: 'omit',
      })
      if (!response.ok) throw new Error(`${path}: HTTP ${response.status}`)
      const result = await response.json()
      if (result.success !== true || !result.data) {
        throw new Error(`Invalid response: ${path}`)
      }
      return result
    })
  )
  const config = status.data
  const issues = []
  if (
    config.setup !== true ||
    typeof config.version !== 'string' ||
    !config.version.trim() ||
    config.version.trim() === 'v0.0.0' ||
    config.self_use_mode_enabled !== false ||
    config.demo_site_enabled !== false
  ) {
    issues.push('Check setup, release version and operating mode')
  }
  if (config.hub_relay_privacy !== true) {
    issues.push('API Hub relay privacy controls not enabled')
  }
  if (config.server_address !== api.origin || api.protocol !== 'https:') {
    issues.push('ServerAddress must match the HTTPS gateway')
  }
  if (
    config.privacy_policy_enabled !== true ||
    config.user_agreement_enabled !== true
  ) {
    issues.push('Missing privacy policy or agreement')
  }
  if (
    ![
      config.register_enabled,
      config.password_register_enabled,
      config.password_login_enabled,
      config.email_verification,
    ].every((value) => value === true)
  ) {
    issues.push('Verified self-service registration not configured')
  }
  if (
    config.quota_display_type !== 'CUSTOM' ||
    config.custom_currency_symbol !== '₽' ||
    !Number.isFinite(config.custom_currency_exchange_rate) ||
    config.custom_currency_exchange_rate <= 0 ||
    config.display_in_currency !== true
  ) {
    issues.push('RUB display not configured')
  }
  if (config.HeaderNavModules) {
    const modules =
      typeof config.HeaderNavModules === 'string'
        ? JSON.parse(config.HeaderNavModules)
        : config.HeaderNavModules
    if (
      modules.pricing !== undefined &&
      modules.pricing !== true &&
      modules.pricing?.enabled !== true
    ) {
      issues.push('Public pricing disabled')
    }
    if (
      modules.pricing?.requireAuth ||
      (modules.console !== undefined && modules.console !== true)
    ) {
      issues.push('Pricing restricted or dashboard disabled')
    }
  }
  const approved = new Set(gateway.approved)
  if (!approved.size || approved.size !== gateway.approved.length) {
    issues.push('Require unique approved model IDs')
  }
  if (pricing.data.some((m) => !approved.has(m.model_name))) {
    issues.push('Unapproved models in the public gateway catalog')
  }
  for (const id of approved) {
    const rows = pricing.data.filter((m) => m.model_name === id)
    if (
      !articles.some((m) => m.id === id) ||
      rows.length !== 1 ||
      !Array.isArray(rows[0].enable_groups) ||
      !rows[0].enable_groups.some((g) => g === 'all' || g === 'default') ||
      !Array.isArray(rows[0].supported_endpoint_types) ||
      !rows[0].supported_endpoint_types.includes('openai')
    ) {
      issues.push(`Review model ID, default group and Chat Completions: ${id}`)
    }
  }
  return issues
}
