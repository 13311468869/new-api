import { createFileRoute } from '@tanstack/react-router'

import { MyCustomers } from '@/features/my-customers'

export const Route = createFileRoute('/_authenticated/my-customers/')({
  component: MyCustomers,
})
