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
import { useTranslation } from 'react-i18next'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'

export function HubRequestNotice(props: { playground?: boolean }) {
  const { t } = useTranslation()
  return (
    <Alert role='note'>
      <AlertTitle>
        {t(
          'Never include personal data in model requests, whether yours or anyone else’s.'
        )}
      </AlertTitle>
      <AlertDescription>
        <p>
          {t(
            'Check the entire request, including history and automatic context. You are responsible for its contents and send it at your own risk. API Hub does not look for personal data or anonymize requests. External providers may process data abroad and retain it under their own policies.'
          )}
        </p>
        {props.playground && (
          <p>
            {t(
              'The playground is disabled because it saves chat history in your browser. Use the text API instead.'
            )}
          </p>
        )}
      </AlertDescription>
    </Alert>
  )
}
