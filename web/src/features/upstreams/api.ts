/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as published by
the Free Software Foundation, either version 3 of the License, or
(at your option) any later version.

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

/** 上游资源：一个上游账号/供应商下可以挂多个渠道。 */
export type UpstreamResource = {
  id: number
  name: string
  provider: string
  account: string
  base_url: string
  contact: string
  note: string
  status: number
  created_time: number
  updated_time: number
  channel_count: number
}

export async function getUpstreamResources(): Promise<UpstreamResource[]> {
  const res = await api.get('/api/upstream')
  requireServerSuccess(res.data)
  return (res.data?.data ?? []) as UpstreamResource[]
}

export async function createUpstreamResource(
  payload: Partial<UpstreamResource>
): Promise<UpstreamResource> {
  const res = await api.post('/api/upstream', payload)
  requireServerSuccess(res.data)
  return res.data?.data as UpstreamResource
}

export async function updateUpstreamResource(
  id: number,
  payload: Partial<UpstreamResource>
): Promise<UpstreamResource> {
  const res = await api.put(`/api/upstream/${id}`, payload)
  requireServerSuccess(res.data)
  return res.data?.data as UpstreamResource
}

export async function deleteUpstreamResource(id: number): Promise<void> {
  const res = await api.delete(`/api/upstream/${id}`)
  requireServerSuccess(res.data)
}

/** 单独给渠道绑定/解绑上游，避免走整条渠道保存流程。 */
export async function bindChannelUpstream(
  channelId: number,
  upstreamId: number | null
): Promise<void> {
  const res = await api.put(`/api/upstream/channel/${channelId}`, {
    upstream_id: upstreamId,
  })
  requireServerSuccess(res.data)
}
