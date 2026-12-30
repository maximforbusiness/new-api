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
import assert from 'node:assert/strict'
import { test } from 'node:test'

import { checkGateway, releaseConfig } from '../hub-gateway.mjs'

// Fictional config: no service is contacted and no publication is built.
const site = {
  origin: 'https://hub.invalid.ru',
  owner: {
    name: 'Test owner',
    address: 'Test address',
    email: 'test@invalid.ru',
    privacy: 'https://legal.invalid.ru/privacy',
    terms: 'https://legal.invalid.ru/terms',
  },
  reviewedForPublication: true,
}
const gateway = {
  origin: 'https://api.invalid.ru',
  approved: ['sample-model'],
  rightsAndDataApproved: true,
  contentHandlingVerified: true,
  paymentsAndReceiptsTested: true,
  registrationAndConsentTested: true,
}
const status = {
  setup: true,
  hub_relay_privacy: true,
  version: 'test',
  server_address: gateway.origin,
  self_use_mode_enabled: false,
  demo_site_enabled: false,
  user_agreement_enabled: true,
  privacy_policy_enabled: true,
  register_enabled: true,
  password_register_enabled: true,
  password_login_enabled: true,
  email_verification: true,
  quota_display_type: 'CUSTOM',
  custom_currency_symbol: '₽',
  custom_currency_exchange_rate: 100,
  display_in_currency: true,
}
const model = {
  model_name: 'sample-model',
  enable_groups: ['default'],
  supported_endpoint_types: ['openai'],
}

test('a reviewed directory does not require a gateway, but missing owner or approvals block the corresponding release', () => {
  assert(releaseConfig.safeParse(site).success)
  assert(releaseConfig.safeParse({ ...site, gateway }).success)
  for (const patch of [
    { origin: 'invalid' },
    { origin: 'http://site.invalid.ru' },
    { origin: 'https://preview.invalid' },
    { owner: undefined },
    { owner: { ...site.owner, address: '[[адрес]]' } },
    { owner: { ...site.owner, terms: site.owner.privacy } },
    { reviewedForPublication: false },
    { gateway: { ...gateway, origin: site.origin } },
    { gateway: { ...gateway, paymentsAndReceiptsTested: false } },
    { gateway: { ...gateway, approved: [] } },
    { gateway: { ...gateway, registrationAndConsentTested: undefined } },
    { gateway: { ...gateway, rightsAndDataApproved: false } },
    { gateway: { ...gateway, contentHandlingVerified: undefined } },
    { gateway: { ...gateway, contentHandlingVerified: 'true' } },
  ]) {
    assert.equal(releaseConfig.safeParse({ ...site, ...patch }).success, false)
  }
})

test('only public metadata is fetched and a single correctly approved model passes', async (t) => {
  const requested = []
  t.mock.method(globalThis, 'fetch', async (url, options) => {
    requested.push(url)
    assert.equal(options.redirect, 'error')
    assert.equal(options.credentials, 'omit')
    return Response.json({
      success: true,
      data: url.endsWith('/api/status') ? status : [model],
    })
  })
  assert.deepEqual(await checkGateway(gateway, [{ id: 'sample-model' }]), [])
  assert.deepEqual(requested.sort(), [
    `${gateway.origin}/api/pricing`,
    `${gateway.origin}/api/status`,
  ])
})

test('test channels, wrong endpoint, nonboolean status and hidden pricing each prevent promotion', async (t) => {
  let conf, rows
  t.mock.method(globalThis, 'fetch', async (url) =>
    Response.json({
      success: true,
      data: url.endsWith('/api/status') ? conf : rows,
    })
  )
  for (const [patch, models] of [
    [{}, [model, { ...model, model_name: 'unreviewed' }]],
    [{}, [{ ...model, supported_endpoint_types: ['other'] }]],
    [{}, [{ ...model, enable_groups: ['vip'] }]],
    [{ register_enabled: 'false' }, [model]],
    [
      { HeaderNavModules: '{"pricing":{"enabled":true,"requireAuth":true}}' },
      [model],
    ],
    [{ HeaderNavModules: '{"console":"false"}' }, [model]],
    [{ version: '' }, [model]],
    [{ version: 'v0.0.0' }, [model]],
    [{ hub_relay_privacy: false }, [model]],
    [{ hub_relay_privacy: undefined }, [model]],
    [{ hub_relay_privacy: 'true' }, [model]],
    [{ custom_currency_exchange_rate: 0 }, [model]],
  ]) {
    conf = { ...status, ...patch }
    rows = models
    assert((await checkGateway(gateway, [{ id: 'sample-model' }])).length > 0)
  }
})
