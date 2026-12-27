import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

// 推荐人管理：只维护「我的客户」里提成公式的费率，不参与转发计费。
export type ReferrerCommissionRow = {
  referrer_id: number
  username: string
  display_name: string
  remark: string
  customer_count: number
  tax_rate: number
  commission_rate: number
  configured: boolean
  updated_at: number
}

export type ReferrerCommissionPage = {
  page: number
  page_size: number
  total: number
  items: ReferrerCommissionRow[]
}

export async function listReferrerCommissions(params: {
  page: number
  page_size: number
  keyword?: string
}) {
  const res = await api.get('/api/affiliate/configs', { params })
  requireServerSuccess(res.data)
  return res.data.data as ReferrerCommissionPage
}

export async function updateReferrerCommission(payload: {
  referrer_id: number
  tax_rate: number
  commission_rate: number
  remark?: string
}) {
  const res = await api.put('/api/affiliate/configs', payload)
  requireServerSuccess(res.data)
  return res.data.data as {
    referrer_id: number
    tax_rate: number
    commission_rate: number
    remark: string
  }
}
