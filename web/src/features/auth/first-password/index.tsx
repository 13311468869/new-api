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
import { useNavigate } from '@tanstack/react-router'
import { useQueryClient } from '@tanstack/react-query'
import { KeyRound } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { logout } from '@/features/auth/api'
import { ChangePasswordDialog } from '@/features/security/components/dialogs/change-password-dialog'
import {
  clearAuthenticatedClientState,
  refreshAuthentication,
} from '@/lib/auth-session'
import { useAuthStore } from '@/stores/auth-store'

import { AuthLayout } from '../auth-layout'

export function FirstPasswordSetup() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const user = useAuthStore((s) => s.auth.user)
  const [open, setOpen] = useState(true)

  const handleSuccess = async () => {
    await refreshAuthentication()
    setOpen(false)
    navigate({ to: '/dashboard', replace: true })
  }

  const handleSignOut = async () => {
    try {
      await logout()
    } catch {
      // 退登接口失败也要把本地会话清掉，避免卡在强制改密页。
    }
    clearAuthenticatedClientState(queryClient)
    navigate({ to: '/sign-in', replace: true })
  }

  return (
    <AuthLayout>
      <div className='w-full space-y-6'>
        <div className='space-y-2'>
          <div className='bg-muted mx-auto mb-4 flex size-12 items-center justify-center rounded-full sm:mx-0'>
            <KeyRound className='text-muted-foreground size-5' />
          </div>
          <h2 className='text-center text-2xl font-semibold tracking-tight sm:text-left'>
            {t('First login requires a new password')}
          </h2>
          <p className='text-muted-foreground text-left text-sm sm:text-base'>
            {t(
              'Your account uses an initial password set by the administrator. Set your own password to continue.'
            )}
          </p>
        </div>

        <div className='space-y-3'>
          <Button className='w-full' onClick={() => setOpen(true)}>
            {t('Change it now')}
          </Button>
          <Button
            variant='link'
            className='w-full'
            onClick={handleSignOut}
          >
            {t('Sign out')}
          </Button>
        </div>
      </div>

      <ChangePasswordDialog
        open={open}
        onOpenChange={setOpen}
        username={user?.username ?? ''}
        hasPassword
        forced
        onSuccess={handleSuccess}
      />
    </AuthLayout>
  )
}
