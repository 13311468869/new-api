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
  effective_time: number
  updated_time: number
}

export type GrossMarginDimension = 'channel' | 'channel_user' | 'user'

export type GrossMarginRow = {
  channel_id: number
  channel_name: string
  channel_remark: string
  user_id: number
  username: string
  user_remark: string
  model_name: string
  segment_start: string
  segment_end: string
  price_window_start: string
  requests: number
  prompt_tokens: number
  completion_tokens: number
  revenue_quota: number
  list_quota: number
  discount_ratio: number
  bid_discount_ratio: number
  cost_quota: number
  gross_quota: number
  margin_rate: number
  has_cost: boolean
  cost_mode: CostMode
  cost_ratio: number
  cost_remark: string
}

// 一条进价变更历史快照（覆盖前的旧配置）。
export type ChannelModelCostHistory = {
  id: number
  channel_id: number
  model_name: string
  cost_mode: CostMode
  cost_ratio: number
  input_price: number
  output_price: number
  remark: string
  effective_time: number
  created_time: number
}

export type GrossMarginReport = {
  start: number
  end: number
  dimension: GrossMarginDimension
  channel_id: number
  user_id: number
  month: string
  generated: boolean
  generated_at: number
  items: GrossMarginRow[]
  total_revenue_quota: number
  total_list_quota: number
  total_discount_ratio: number
  covered_revenue_quota: number
  total_cost_quota: number
  total_gross_quota: number
  total_margin_rate: number
  uncovered_models: string[]
}

export type GrossMarginMonthMeta = {
  month: string
  status: 'running' | 'succeeded' | 'failed'
  generated_at: number
  row_count: number
  duration_ms: number
  message: string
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

// 报表按月读取跑批结果，month 形如 2026-11，不传则后端默认上一个月。
// excludeUserIds 里的用户在后端就被剔除，汇总卡片也是过滤后的口径。
export async function getGrossMarginReport(
  month: string,
  channelId?: number,
  options?: {
    userId?: number
    userIds?: number[]
    dimension?: GrossMarginDimension
    excludeUserIds?: number[]
  }
): Promise<GrossMarginReport> {
  const exclude = (options?.excludeUserIds ?? []).filter((id) => id > 0)
  const include = (options?.userIds ?? []).filter((id) => id > 0)
  const res = await api.get('/api/channel_cost/report', {
    params: {
      ...(month ? { month } : {}),
      ...(channelId ? { channel_id: channelId } : {}),
      ...(include.length > 0
        ? { user_ids: include.join(',') }
        : options?.userId
          ? { user_id: options.userId }
          : {}),
      ...(options?.dimension ? { dimension: options.dimension } : {}),
      ...(exclude.length > 0 ? { exclude_user_ids: exclude.join(',') } : {}),
    },
  })
  requireServerSuccess(res.data)
  return res.data?.data as GrossMarginReport
}

// 进价变更历史：按「渠道 × 模型」查，新的在前。
export async function getChannelCostHistory(
  channelId: number,
  modelName: string
): Promise<ChannelModelCostHistory[]> {
  const res = await api.get('/api/channel_cost/history', {
    params: { channel_id: channelId, model_name: modelName },
  })
  requireServerSuccess(res.data)
  return (res.data?.data ?? []) as ChannelModelCostHistory[]
}

export async function deleteChannelCostHistory(id: number): Promise<void> {
  const res = await api.delete('/api/channel_cost/history', { params: { id } })
  requireServerSuccess(res.data)
}

// 修正一条历史快照：只改审计记录，不影响当前生效进价。
export async function updateChannelCostHistory(
  id: number,
  payload: {
    cost_mode: CostMode
    cost_ratio: number
    input_price: number
    output_price: number
    remark: string
    effective_time: number
  }
): Promise<ChannelModelCostHistory> {
  const res = await api.put('/api/channel_cost/history', { id, ...payload })
  requireServerSuccess(res.data)
  return res.data?.data as ChannelModelCostHistory
}

// 用户多选面板要一次列出全部用户；接口每页最多 100 条，这里翻页取全。
export async function listAllUsers(): Promise<
  { id: number; username: string; display_name?: string; remark?: string }[]
> {
  const all: {
    id: number
    username: string
    display_name?: string
    remark?: string
  }[] = []
  const seen = new Set<number>()
  for (let page = 1; page <= 20; page++) {
    const res = await api.get('/api/user/search', {
      params: { keyword: '', p: page, page_size: 100 },
    })
    requireServerSuccess(res.data)
    const data = res.data?.data
    const items = Array.isArray(data) ? data : data?.items
    if (!Array.isArray(items) || items.length === 0) break
    for (const item of items) {
      const id = Number((item as { id?: number })?.id ?? 0)
      if (id <= 0 || seen.has(id)) continue
      seen.add(id)
      const user = item as {
        username?: string
        display_name?: string
        remark?: string
      }
      all.push({
        id,
        username: String(user.username ?? id),
        display_name: String(user.display_name ?? ''),
        remark: String(user.remark ?? ''),
      })
    }
    const total = Number(data?.total ?? 0)
    if (items.length < 100 || (total > 0 && all.length >= total)) break
  }
  return all.sort((a, b) => a.id - b.id)
}

// 已有跑批记录的月份，用于月份下拉。
export async function getGrossMarginMonths(): Promise<GrossMarginMonthMeta[]> {
  const res = await api.get('/api/channel_cost/report/months')
  requireServerSuccess(res.data)
  return (res.data?.data ?? []) as GrossMarginMonthMeta[]
}

// 手动重算某个月：只是把一次跑批排进系统任务队列，后台慢慢跑。
export async function recomputeGrossMarginMonth(month: string): Promise<void> {
  const res = await api.post('/api/channel_cost/report/recompute', { month })
  requireServerSuccess(res.data)
}

// 渠道列表只用来做下拉提示和渠道名回填，失败不影响主流程。
// /api/channel/ 是分页接口（默认每页 10 条），必须逐页取全，否则后面的渠道会显示成「未命名渠道」。
export async function getChannelOptions(): Promise<
  { id: number; name: string; remark?: string }[]
> {
  try {
    const byId = new Map<
      number,
      { id: number; name: string; remark?: string }
    >()
    const pageSize = 100

    for (let page = 1; page <= 20; page++) {
      const res = await api.get('/api/channel/', {
        params: { p: page, page_size: pageSize },
      })
      const data = res.data?.data
      if (Array.isArray(data)) {
        return data as { id: number; name: string; remark?: string }[]
      }

      const items = data?.items
      if (!Array.isArray(items) || items.length === 0) break

      for (const item of items) {
        const channel = item as { id?: number; name?: string; remark?: string }
        if (channel.id && channel.name) {
          byId.set(channel.id, {
            id: channel.id,
            name: channel.name,
            remark: channel.remark ?? '',
          })
        }
      }

      const total = Number(data?.total ?? 0)
      if (total > 0 && byId.size >= total) break
      if (items.length < pageSize) break
    }

    return Array.from(byId.values()).sort((a, b) => a.id - b.id)
  } catch {
    // ignore
  }
  return []
}
