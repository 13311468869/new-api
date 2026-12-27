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
  // 本月毛利与推荐人提成；提成 = 毛利 × 推荐人提成比例 × (1 - 推荐人税费点数)。
  month_gross_quota: number
  month_commission_quota: number
  last_active_at: number
  discount_count: number
  min_discount_ratio: number
  // 余额不足邮件提醒：阈值以 quota 为单位，0 表示未启用。
  low_balance_reminder_threshold: number
  low_balance_reminder_last_sent_at: number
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

// 汇总按「全部客户」统计，不受分页影响。
export type AffiliateSummary = {
  total_customers: number
  active_customers: number
  month_requests: number
  month_quota: number
  month_gross_quota: number
  month_commission_quota: number
  commission_rate: number
  commission_tax_rate: number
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

export async function getAffiliateSummary(
  month?: string
): Promise<AffiliateSummary> {
  const res = await api.get('/api/user/aff/customers/summary', {
    params: { month },
  })
  requireServerSuccess(res.data)
  return (res.data?.data ?? {
    total_customers: 0,
    active_customers: 0,
    month_requests: 0,
    month_quota: 0,
    month_gross_quota: 0,
    month_commission_quota: 0,
    commission_rate: 0.25,
    commission_tax_rate: 0.069,
  }) as AffiliateSummary
}

// 客户在某个模型上的折扣配置（含停用项与指定渠道）。
export type AffiliateDiscount = {
  user_id: number
  username: string
  display_name: string
  model_name: string
  discount_ratio: number
  channel_id: number
  channel_fallback: boolean
  channel_name: string
  channel_status: number | null
  remark: string
  enabled: boolean
  updated_at: number
}

export async function getAffiliateCustomerDiscounts(
  customerId: number
): Promise<AffiliateDiscount[]> {
  const res = await api.get(`/api/user/aff/customers/${customerId}/discounts`)
  requireServerSuccess(res.data)
  return (res.data?.data ?? []) as AffiliateDiscount[]
}

// 设置某个客户的余额不足邮件提醒；threshold 单位为元，enabled=false 时关闭。
export async function setAffiliateCustomerLowBalanceReminder(
  customerId: number,
  enabled: boolean,
  threshold: number
): Promise<void> {
  const res = await api.put(
    `/api/user/aff/customers/${customerId}/low-balance-reminder`,
    { enabled, threshold }
  )
  requireServerSuccess(res.data)
}
