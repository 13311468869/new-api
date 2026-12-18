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

export type BailianSpecItem = {
  direction: string
  resolution: string
  usage: number
  usage_unit: string
  amount: number
  has_customer_price: boolean
  customer_price: number
}

export type BailianModelItem = {
  model: string
  amount: number
  original: number
  has_discount: boolean
  discount: number
  customer_price: number
  specs: BailianSpecItem[]
}

export type BailianKeyItem = {
  key_id: string
  provider: string
  providers: string[]
  note: string
  api_note: string
  workspace: string
  budget: number
  used: number
  remaining: number
  ratio: number
  status: string
  disabled: number
  has_key: boolean
  api_key_masked: string
  access_ips: string[]
  accessible_models: string[]
  auth_type: string
  allow_all_models: boolean
  sync_disabled: boolean
  sync_error: string
  created_at: number
  models: BailianModelItem[]
}

export type BailianOverview = {
  total_used: number
  total_original: number
  total_customer: number
  key_count: number
  warning: string
  generated_at: string
  cached: boolean
  keys: BailianKeyItem[]
}

export type BailianTaskItem = {
  task_id: string
  request_id: string
  key_id: string
  model: string
  resolution: string
  aspect_ratio: string
  fps: number | null
  input_seconds: number | null
  output_seconds: number | null
  status: string
  submit_time: string
  end_time: string
  amount: number | null
  original: number | null
  customer_price: number | null
  discount: number | null
  collected_at: string
}

export type BailianTaskPage = {
  total: number
  items: BailianTaskItem[]
}

export type BailianSettings = {
  access_key_id: string
  has_access_key: boolean
  access_key_secret_mask: string
}

export type BailianKeyOption = {
  key_id: string
  provider: string
  note: string
  has_key: boolean
}

export type BailianKeyPayload = {
  key_id: string
  provider: string
  note: string
  budget: number
  model_discounts: Record<string, number>
  updated_time: number
  api_key: string
  update_auth: boolean
  sync_disabled: boolean
  restrict_models: boolean
  access_ips: string[]
  accessible_models: string[]
}

export async function getBailianOverview(
  month: string,
  refresh = false
): Promise<BailianOverview> {
  const res = await api.get('/api/bailian/overview', {
    params: { month, ...(refresh ? { refresh: 1 } : {}) },
  })
  requireServerSuccess(res.data)
  return (res.data?.data ?? {}) as BailianOverview
}

export async function getBailianSettings(): Promise<BailianSettings> {
  const res = await api.get('/api/bailian/settings')
  requireServerSuccess(res.data)
  return (res.data?.data ?? {}) as BailianSettings
}

export async function updateBailianSettings(payload: {
  access_key_id: string
  access_key_secret: string
}): Promise<void> {
  const res = await api.put('/api/bailian/settings', payload)
  requireServerSuccess(res.data)
}

export async function upsertBailianKey(
  payload: BailianKeyPayload
): Promise<{ key_id: string; has_key: boolean; auth_warning?: string }> {
  const res = await api.post('/api/bailian/keys', payload)
  requireServerSuccess(res.data)
  return (res.data?.data ?? {}) as {
    key_id: string
    has_key: boolean
    auth_warning?: string
  }
}

export async function deleteBailianKey(keyId: string): Promise<void> {
  const res = await api.delete(
    `/api/bailian/keys/${encodeURIComponent(keyId)}`
  )
  requireServerSuccess(res.data)
}

export async function importBailianKeys(
  items: BailianKeyPayload[]
): Promise<{ imported: number; total: number }> {
  const res = await api.post('/api/bailian/keys/import', { items })
  requireServerSuccess(res.data)
  return (res.data?.data ?? { imported: 0, total: 0 }) as {
    imported: number
    total: number
  }
}

export async function getBailianKeyOptions(): Promise<BailianKeyOption[]> {
  const res = await api.get('/api/bailian/key-options')
  requireServerSuccess(res.data)
  return ((res.data?.data?.items ?? []) as BailianKeyOption[]) ?? []
}

export async function getBailianTasks(params: {
  page: number
  page_size: number
  key_id?: string
  status?: string
  search?: string
  refresh?: boolean
}): Promise<BailianTaskPage> {
  const res = await api.get('/api/bailian/tasks', {
    params: {
      page: params.page,
      page_size: params.page_size,
      key_id: params.key_id || undefined,
      status: params.status || undefined,
      search: params.search || undefined,
      ...(params.refresh ? { refresh: 1 } : {}),
    },
  })
  requireServerSuccess(res.data)
  return (res.data?.data ?? { total: 0, items: [] }) as BailianTaskPage
}
