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
import models from '../src/features/hub/content/ru/models.json' with { type: 'json' }
import { checkGateway } from './hub-gateway.mjs'

const [origin, ...approved] = process.argv.slice(2)
if (!origin) {
  throw new Error(
    'Specify the gateway origin and optionally approved model IDs'
  )
}
const issues = await checkGateway({ origin, approved }, models)
for (const issue of issues) process.stderr.write(`BLOCK: ${issue}\n`)
if (issues.length) process.exitCode = 1
else {
  process.stdout.write(
    'Public gateway metadata checks passed; not a verification of contracts, credentials, live results or payment settlement.\n'
  )
}
