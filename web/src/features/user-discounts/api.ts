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
import { getChannelOptions } from '@/features/channel-margin/api'
import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

export type UserDiscountOverviewRow = {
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
  updated_at: number
}

export type UserDiscountOverviewQuery = {
  keyword?: string
  model?: string
  channelId?: number
  onlyWithChannel?: boolean
  page: number
  pageSize: number
}

export type UserDiscountOverviewResult = {
  items: UserDiscountOverviewRow[]
  total: number
}

// 管理员：全部客户的折扣配置总览（分页）
export async function listUserDiscountOverview(
  query: UserDiscountOverviewQuery
): Promise<UserDiscountOverviewResult> {
  const res = await api.get('/api/user/pricing/discounts/list', {
    params: {
      ...(query.keyword ? { keyword: query.keyword } : {}),
      ...(query.model ? { model: query.model } : {}),
      ...(query.channelId ? { channelId: query.channelId } : {}),
      onlyWithChannel: query.onlyWithChannel ? 'true' : 'false',
      page: query.page,
      pageSize: query.pageSize,
    },
  })
  requireServerSuccess(res.data)
  const data = res.data?.data ?? {}
  return {
    items: (data.items ?? []) as UserDiscountOverviewRow[],
    total: Number(data.total ?? 0),
  }
}

export { getChannelOptions }
