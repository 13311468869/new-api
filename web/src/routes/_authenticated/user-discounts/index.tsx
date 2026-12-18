import { createFileRoute } from '@tanstack/react-router'

import { UserDiscounts } from '@/features/user-discounts'

export const Route = createFileRoute('/_authenticated/user-discounts/')({
  component: UserDiscounts,
})
