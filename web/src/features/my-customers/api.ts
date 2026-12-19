import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

// 我的客户：被当前用户推荐注册的下线，附带当月消费概况。
export type AffiliateCustomer = {
  user_id: number
  username: string
  display_name: string
  quota: number
  status: number
  created_at: number
  month_requests: number
  month_quota: number
  last_active_at: number
}

export type AffiliateModelUsage = {
  model_name: string
  requests: number
  quota: number
  prompt_tokens: number
  completion_tokens: number
}

export type AffiliateCustomerPage = {
  page: number
  page_size: number
  total: number
  items: AffiliateCustomer[]
}

export async function getAffiliateCustomers(
  page: number,
  pageSize: number,
  month?: string
): Promise<AffiliateCustomerPage> {
  const res = await api.get('/api/user/aff/customers', {
    params: { p: page, page_size: pageSize, month },
  })
  requireServerSuccess(res.data)
  return (res.data?.data ?? {
    page,
    page_size: pageSize,
    total: 0,
    items: [],
  }) as AffiliateCustomerPage
}

export async function getAffiliateCustomerUsage(
  customerId: number,
  month?: string
): Promise<AffiliateModelUsage[]> {
  const res = await api.get(`/api/user/aff/customers/${customerId}/usage`, {
    params: { month },
  })
  requireServerSuccess(res.data)
  return (res.data?.data ?? []) as AffiliateModelUsage[]
}
