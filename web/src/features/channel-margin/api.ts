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
import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

export type CostMode = 'ratio' | 'price'

export type ChannelModelCost = {
  id: number
  channel_id: number
  model_name: string
  cost_mode: CostMode
  cost_ratio: number
  input_price: number
  output_price: number
  remark: string
  updated_time: number
}

export type GrossMarginRow = {
  channel_id: number
  channel_name: string
  model_name: string
  requests: number
  prompt_tokens: number
  completion_tokens: number
  revenue_quota: number
  cost_quota: number
  gross_quota: number
  margin_rate: number
  has_cost: boolean
  cost_mode: CostMode
  cost_ratio: number
  cost_remark: string
}

export type GrossMarginReport = {
  start: number
  end: number
  items: GrossMarginRow[]
  total_revenue_quota: number
  covered_revenue_quota: number
  total_cost_quota: number
  total_gross_quota: number
  total_margin_rate: number
  uncovered_models: string[]
}

export async function getChannelCosts(
  channelId?: number
): Promise<ChannelModelCost[]> {
  const res = await api.get('/api/channel_cost', {
    params: channelId ? { channel_id: channelId } : {},
  })
  requireServerSuccess(res.data)
  return (res.data?.data ?? []) as ChannelModelCost[]
}

export async function upsertChannelCost(
  payload: Partial<ChannelModelCost>
): Promise<ChannelModelCost> {
  const res = await api.post('/api/channel_cost', payload)
  requireServerSuccess(res.data)
  return res.data?.data as ChannelModelCost
}

export async function deleteChannelCost(
  channelId: number,
  modelName: string
): Promise<void> {
  const res = await api.delete('/api/channel_cost', {
    params: { channel_id: channelId, model_name: modelName },
  })
  requireServerSuccess(res.data)
}

export async function getGrossMarginReport(
  days: number,
  channelId?: number
): Promise<GrossMarginReport> {
  const res = await api.get('/api/channel_cost/report', {
    params: { days, ...(channelId ? { channel_id: channelId } : {}) },
  })
  requireServerSuccess(res.data)
  return res.data?.data as GrossMarginReport
}

// 渠道列表只用来做下拉提示，失败不影响主流程。
export async function getChannelOptions(): Promise<
  { id: number; name: string }[]
> {
  try {
    const res = await api.get('/api/channel/')
    const data = res.data?.data
    if (Array.isArray(data)) return data as { id: number; name: string }[]
    const items = data?.items
    if (Array.isArray(items)) return items as { id: number; name: string }[]
  } catch {
    // ignore
  }
  return []
}
