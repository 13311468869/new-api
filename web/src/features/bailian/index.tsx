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
import { Fragment, useEffect, useMemo, useState } from 'react'

import { Main } from '@/components/layout'

import {
  deleteBailianKey,
  getBailianKeyOptions,
  getBailianOverview,
  getBailianSettings,
  getBailianTasks,
  updateBailianSettings,
  upsertBailianKey,
} from './api'
import type {
  BailianKeyItem,
  BailianKeyOption,
  BailianKeyPayload,
  BailianModelItem,
  BailianOverview,
  BailianTaskPage,
} from './api'

const PROVIDER_LABEL: Record<string, string> = {
  bailian: '百炼',
  volcano: '火山方舟',
  deepseek: 'DeepSeek',
}

function providerLabel(provider?: string) {
  const key = (provider || 'bailian').toLowerCase()
  return PROVIDER_LABEL[key] ?? key
}

function money(value?: number | null) {
  if (value === null || value === undefined || Number.isNaN(value)) return '—'
  return `¥${value.toFixed(2)}`
}

function text(value?: string | number | null) {
  if (value === null || value === undefined || value === '') return '—'
  return String(value)
}

function recentMonths(count: number) {
  const now = new Date()
  const result: string[] = []
  for (let i = 0; i < count; i++) {
    const date = new Date(now.getFullYear(), now.getMonth() - i, 1)
    result.push(
      `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, '0')}`
    )
  }
  return result
}

type DiscountRow = { model: string; ratio: string }

function KeyEditor(props: {
  title: string
  initial: BailianKeyItem | null
  onClose: () => void
  onSubmit: (payload: BailianKeyPayload) => Promise<void>
}) {
  const editing = props.initial
  const [keyId, setKeyId] = useState(editing?.key_id ?? '')
  const [provider, setProvider] = useState(editing?.provider ?? 'bailian')
  const [note, setNote] = useState(editing?.note ?? '')
  const [budget, setBudget] = useState(
    editing && editing.budget ? String(editing.budget) : ''
  )
  const [apiKey, setApiKey] = useState('')
  const [apiKeyMasked, setApiKeyMasked] = useState(editing?.has_key ?? false)
  const [updateAuth, setUpdateAuth] = useState(false)
  const [syncDisabled, setSyncDisabled] = useState(
    editing?.sync_disabled ?? false
  )
  const [discounts, setDiscounts] = useState<DiscountRow[]>(
    (editing?.models ?? [])
      .filter((item) => item.has_discount)
      .map((item) => ({ model: item.model, ratio: String(item.discount) }))
  )
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  async function submit() {
    setError('')
    const trimmed = keyId.trim()
    if (!trimmed) {
      setError('请填写 Key ID')
      return
    }
    if (trimmed.toLowerCase().startsWith('sk-')) {
      setError('Key ID 是自定义标识（如 9483311），不要填明文 Key')
      return
    }
    const modelDiscounts: Record<string, number> = {}
    for (const row of discounts) {
      const name = row.model.trim()
      const ratio = Number(row.ratio)
      if (name && Number.isFinite(ratio) && ratio > 0 && ratio <= 1) {
        modelDiscounts[name] = ratio
      }
    }
    setBusy(true)
    try {
      await props.onSubmit({
        key_id: trimmed,
        provider,
        note: note.trim(),
        budget: Number(budget) || 0,
        model_discounts: modelDiscounts,
        updated_time: 0,
        api_key: apiKey.trim(),
        update_auth: editing ? updateAuth : apiKey.trim() !== '',
        sync_disabled: syncDisabled,
        restrict_models: false,
        access_ips: [],
        accessible_models: [],
      })
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className='fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4'>
      <div className='bg-card max-h-[88vh] w-full max-w-2xl overflow-y-auto rounded-xl border p-5 shadow-xl'>
        <div className='mb-4 text-lg font-semibold'>{props.title}</div>
        {error && <p className='text-destructive mb-3 text-sm'>{error}</p>}
        <div className='grid grid-cols-1 gap-3 md:grid-cols-2'>
          <label className='flex flex-col gap-1 text-sm'>
            Key ID
            <input
              value={keyId}
              disabled={Boolean(editing)}
              onChange={(event) => setKeyId(event.target.value)}
              placeholder='如 9483311'
              className='bg-background rounded-md border px-2 py-1.5 text-sm disabled:opacity-60'
            />
          </label>
          <label className='flex flex-col gap-1 text-sm'>
            类型
            <select
              value={provider}
              onChange={(event) => setProvider(event.target.value)}
              className='bg-background rounded-md border px-2 py-1.5 text-sm'
            >
              <option value='bailian'>百炼</option>
              <option value='volcano'>火山方舟</option>
              <option value='deepseek'>DeepSeek</option>
            </select>
          </label>
          <label className='flex flex-col gap-1 text-sm'>
            备注
            <input
              value={note}
              onChange={(event) => setNote(event.target.value)}
              className='bg-background rounded-md border px-2 py-1.5 text-sm'
            />
          </label>
          <label className='flex flex-col gap-1 text-sm'>
            月度预算（元）
            <input
              value={budget}
              onChange={(event) => setBudget(event.target.value)}
              placeholder='0 表示不设预算'
              className='bg-background rounded-md border px-2 py-1.5 text-sm'
            />
          </label>
        </div>

        <div className='mt-4 flex flex-col gap-2 border-t pt-4 text-sm'>
          <label className='flex items-center gap-2'>
            <input
              type='checkbox'
              checked={syncDisabled}
              onChange={(event) => setSyncDisabled(event.target.checked)}
            />
            跳过任务日志同步
          </label>
          {editing && (
            <label className='flex items-center gap-2'>
              <input
                type='checkbox'
                checked={updateAuth}
                onChange={(event) => setUpdateAuth(event.target.checked)}
              />
              更新明文 Key
              <span className='text-muted-foreground text-xs'>
                {apiKeyMasked ? '(当前已填)' : '(当前未填)'}
              </span>
            </label>
          )}
          {(!editing || updateAuth) && (
            <label className='flex flex-col gap-1 text-sm'>
              明文 Key
              <input
                value={apiKey}
                onChange={(event) => setApiKey(event.target.value)}
                placeholder='sk-...'
                className='bg-background rounded-md border px-2 py-1.5 font-mono text-sm'
              />
            </label>
          )}
        </div>

        <div className='mt-4 border-t pt-4'>
          <div className='mb-2 flex items-center justify-between text-sm font-medium'>
            模型折扣
            <button
              className='hover:bg-muted rounded border px-2 py-1 text-xs'
              onClick={() =>
                setDiscounts((rows) => [...rows, { model: '', ratio: '' }])
              }
            >
              + 添加一行
            </button>
          </div>
          {discounts.length === 0 && (
            <p className='text-muted-foreground text-xs'>
              没有折扣行，客户价将按官方原价展示。
            </p>
          )}
          {discounts.map((row, index) => (
            <div className='mb-2 flex items-center gap-2' key={index}>
              <input
                value={row.model}
                placeholder='模型名，如 happywan'
                onChange={(event) =>
                  setDiscounts((rows) =>
                    rows.map((entry, position) =>
                      position === index
                        ? { ...entry, model: event.target.value }
                        : entry
                    )
                  )
                }
                className='bg-background flex-1 rounded-md border px-2 py-1 text-sm'
              />
              <input
                value={row.ratio}
                placeholder='折扣，如 0.63'
                onChange={(event) =>
                  setDiscounts((rows) =>
                    rows.map((entry, position) =>
                      position === index
                        ? { ...entry, ratio: event.target.value }
                        : entry
                    )
                  )
                }
                className='bg-background w-32 rounded-md border px-2 py-1 text-sm'
              />
              <button
                className='hover:bg-muted rounded border px-2 py-1 text-xs'
                onClick={() =>
                  setDiscounts((rows) =>
                    rows.filter((_, position) => position !== index)
                  )
                }
              >
                删除
              </button>
            </div>
          ))}
        </div>

        <div className='mt-5 flex justify-end gap-2'>
          <button
            className='hover:bg-muted rounded-md border px-3 py-1.5 text-sm'
            onClick={props.onClose}
          >
            取消
          </button>
          <button
            disabled={busy}
            onClick={submit}
            className='bg-primary text-primary-foreground rounded-md px-4 py-1.5 text-sm disabled:opacity-50'
          >
            {busy ? '保存中…' : '保存'}
          </button>
        </div>
      </div>
    </div>
  )
}

function BucketTable(props: { models: BailianModelItem[] }) {
  if (props.models.length === 0) {
    return (
      <p className='text-muted-foreground px-6 py-2 text-xs'>该 Key 本月没有用量</p>
    )
  }
  return (
    <div className='px-6 py-2'>
      {props.models.map((item) => (
        <div className='mb-3' key={item.model}>
          <div className='mb-1 flex flex-wrap gap-3 text-xs'>
            <span className='font-medium'>{item.model}</span>
            <span>成本 {money(item.amount)}</span>
            <span>原价 {money(item.original)}</span>
            {item.has_discount ? (
              <span className='text-emerald-700'>
                折扣 {item.discount} · 客户价 {money(item.customer_price)}
              </span>
            ) : (
              <span className='text-muted-foreground'>未配折扣</span>
            )}
          </div>
          {item.specs.length > 0 && (
            <table className='text-muted-foreground w-full max-w-2xl text-xs'>
              <thead>
                <tr>
                  <th className='py-0.5 text-left'>输入/输出</th>
                  <th className='py-0.5 text-left'>分辨率</th>
                  <th className='py-0.5 text-right'>用量</th>
                  <th className='py-0.5 text-right'>成本</th>
                  <th className='py-0.5 text-right'>客户价</th>
                </tr>
              </thead>
              <tbody>
                {item.specs.map((spec, index) => (
                  <tr key={`${item.model}-${index}`}>
                    <td className='py-0.5'>{text(spec.direction)}</td>
                    <td className='py-0.5'>{text(spec.resolution)}</td>
                    <td className='py-0.5 text-right'>
                      {spec.usage}
                      {spec.usage_unit}
                    </td>
                    <td className='py-0.5 text-right'>{money(spec.amount)}</td>
                    <td className='py-0.5 text-right'>
                      {spec.has_customer_price
                        ? money(spec.customer_price)
                        : '—'}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </div>
      ))}
    </div>
  )
}

export function Bailian() {
  const months = useMemo(() => recentMonths(6), [])
  const [month, setMonth] = useState(months[0])
  const [overview, setOverview] = useState<BailianOverview | null>(null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const [tab, setTab] = useState<'usage' | 'tasks'>('usage')
  const [expanded, setExpanded] = useState<Record<string, boolean>>({})
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(20)

  const [search, setSearch] = useState('')
  const [providerFilter, setProviderFilter] = useState('all')
  const [statusFilter, setStatusFilter] = useState('all')
  const [enabledFilter, setEnabledFilter] = useState('all')
  const [ageFilter, setAgeFilter] = useState('all')
  const [hasKeyFilter, setHasKeyFilter] = useState('all')

  const [editorTarget, setEditorTarget] = useState<BailianKeyItem | null>(null)
  const [editorOpen, setEditorOpen] = useState(false)
  const [settingsOpen, setSettingsOpen] = useState(false)
  const [akId, setAkId] = useState('')
  const [akSecret, setAkSecret] = useState('')
  const [settingsError, setSettingsError] = useState('')

  const [keyOptions, setKeyOptions] = useState<BailianKeyOption[]>([])
  const [taskPage, setTaskPage] = useState<BailianTaskPage | null>(null)
  const [taskLoading, setTaskLoading] = useState(false)
  const [taskError, setTaskError] = useState('')
  const [taskKeyId, setTaskKeyId] = useState('')
  const [taskStatus, setTaskStatus] = useState('')
  const [taskSearch, setTaskSearch] = useState('')
  const [taskPageNo, setTaskPageNo] = useState(1)
  const [taskPageSize, setTaskPageSize] = useState(30)

  async function loadOverview(refresh: boolean) {
    setLoading(true)
    setError('')
    try {
      const data = await getBailianOverview(month, refresh)
      setOverview(data)
      setPage(1)
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    } finally {
      setLoading(false)
    }
  }

  async function loadTasks(refresh: boolean, pageNo = taskPageNo) {
    setTaskLoading(true)
    setTaskError('')
    try {
      const data = await getBailianTasks({
        page: pageNo,
        page_size: taskPageSize,
        key_id: taskKeyId,
        status: taskStatus,
        search: taskSearch,
        refresh,
      })
      setTaskPage(data)
    } catch (err) {
      setTaskError(err instanceof Error ? err.message : String(err))
    } finally {
      setTaskLoading(false)
    }
  }

  useEffect(() => {
    void loadOverview(false)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [month])

  useEffect(() => {
    getBailianKeyOptions()
      .then(setKeyOptions)
      .catch(() => setKeyOptions([]))
  }, [overview])

  useEffect(() => {
    if (tab === 'tasks') {
      void loadTasks(false, 1)
      setTaskPageNo(1)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tab, taskKeyId, taskStatus])

  async function openSettings() {
    setSettingsError('')
    setAkSecret('')
    try {
      const settings = await getBailianSettings()
      setAkId(settings.access_key_id ?? '')
    } catch {
      setAkId('')
    }
    setSettingsOpen(true)
  }

  async function saveSettings() {
    setSettingsError('')
    try {
      await updateBailianSettings({
        access_key_id: akId.trim(),
        access_key_secret: akSecret.trim(),
      })
      setSettingsOpen(false)
      await loadOverview(true)
    } catch (err) {
      setSettingsError(err instanceof Error ? err.message : String(err))
    }
  }

  async function submitKey(payload: BailianKeyPayload) {
    const result = await upsertBailianKey(payload)
    if (result.auth_warning) {
      setEditorOpen(false)
      window.alert(result.auth_warning)
    } else {
      setEditorOpen(false)
    }
    await loadOverview(true)
  }

  async function removeKey(key: BailianKeyItem) {
    if (!window.confirm(`确定删除 Key「${key.key_id}」及其任务日志？`)) return
    try {
      await deleteBailianKey(key.key_id)
      await loadOverview(true)
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    }
  }

  const keys = overview?.keys ?? []
  const lowered = search.trim().toLowerCase()
  const nowSeconds = Date.now() / 1000
  const filtered = keys.filter((key) => {
    const haystack = [
      key.key_id,
      key.note,
      key.api_note,
      key.workspace,
      ...key.models.map((item) => item.model),
    ]
      .filter(Boolean)
      .join(' ')
      .toLowerCase()
    if (lowered && !haystack.includes(lowered)) return false
    if (providerFilter !== 'all' && (key.provider || 'bailian') !== providerFilter)
      return false
    if (statusFilter !== 'all' && key.status !== statusFilter) return false
    if (enabledFilter === 'enabled' && key.disabled) return false
    if (enabledFilter === 'disabled' && !key.disabled) return false
    if (hasKeyFilter === 'yes' && !key.has_key) return false
    if (hasKeyFilter === 'no' && key.has_key) return false
    if (ageFilter !== 'all') {
      const days = Number(ageFilter)
      if (!key.created_at || key.created_at < nowSeconds - 86400 * days)
        return false
    }
    return true
  })
  const totalPages = Math.max(1, Math.ceil(filtered.length / pageSize))
  const currentPage = Math.min(page, totalPages)
  const visible = filtered.slice((currentPage - 1) * pageSize, currentPage * pageSize)
  const hasFilter =
    search ||
    providerFilter !== 'all' ||
    statusFilter !== 'all' ||
    enabledFilter !== 'all' ||
    ageFilter !== 'all' ||
    hasKeyFilter !== 'all'

  const taskTotalPages = Math.max(
    1,
    Math.ceil((taskPage?.total ?? 0) / taskPageSize)
  )

  return (
    <Main>
      <div className='mx-auto flex min-h-0 w-full max-w-7xl flex-1 flex-col gap-4 overflow-y-auto p-4'>
        <div className='flex flex-wrap items-center justify-between gap-3'>
          <div>
            <h1 className='text-xl font-semibold'>官方 Key 管理</h1>
            <p className='text-muted-foreground mt-1 text-xs'>
              当前接入：阿里云百炼；账单数据来自阿里云接口（按计费项拆分），最多缓存 10 分钟
            </p>
            <div className='mt-3 flex gap-1 text-sm'>
              <button
                onClick={() => setTab('usage')}
                className={`rounded-md border px-3 py-1 ${
                  tab === 'usage'
                    ? 'bg-primary text-primary-foreground'
                    : 'hover:bg-muted'
                }`}
              >
                Key 消费
              </button>
              <button
                onClick={() => setTab('tasks')}
                className={`rounded-md border px-3 py-1 ${
                  tab === 'tasks'
                    ? 'bg-primary text-primary-foreground'
                    : 'hover:bg-muted'
                }`}
              >
                任务日志
              </button>
            </div>
          </div>
          <div className='flex items-center gap-2'>
            <select
              value={month}
              onChange={(event) => setMonth(event.target.value)}
              className='bg-background rounded-md border px-2 py-1.5 text-sm'
            >
              {months.map((item) => (
                <option value={item} key={item}>
                  {item}
                </option>
              ))}
            </select>
            <button
              onClick={() => {
                setEditorTarget(null)
                setEditorOpen(true)
              }}
              className='bg-primary text-primary-foreground rounded-md px-3 py-1.5 text-sm'
            >
              + 新增 Key
            </button>
            <button
              onClick={() => void loadOverview(true)}
              className='hover:bg-muted rounded-md border px-3 py-1.5 text-sm'
            >
              刷新账单
            </button>
            <button
              onClick={() => void openSettings()}
              className='hover:bg-muted rounded-md border px-3 py-1.5 text-sm'
            >
              阿里云 AK 设置
            </button>
          </div>
        </div>

        {overview?.warning && (
          <div className='rounded-lg border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-xs text-amber-700'>
            {overview.warning}
          </div>
        )}
        {error && <p className='text-destructive text-sm'>{error}</p>}

        {tab === 'usage' && (
          <>
            <div className='grid grid-cols-2 gap-3 md:grid-cols-4'>
              {[
                ['本月实付成本', money(overview?.total_used ?? 0)],
                ['官方原价合计', money(overview?.total_original ?? 0)],
                ['客户价合计', money(overview?.total_customer ?? 0)],
                ['Key 数量', String(overview?.key_count ?? 0)],
              ].map(([label, value]) => (
                <div className='bg-card rounded-xl border p-4' key={label}>
                  <div className='text-muted-foreground text-xs'>{label}</div>
                  <div className='mt-1 text-lg font-semibold'>{value}</div>
                </div>
              ))}
            </div>

            {loading ? (
              <p className='text-muted-foreground py-10 text-center text-sm'>
                加载中...
              </p>
            ) : (
              <>
                <div className='bg-card flex flex-wrap items-center gap-2 rounded-xl border px-3 py-2 text-xs'>
                  <input
                    value={search}
                    onChange={(event) => {
                      setSearch(event.target.value)
                      setPage(1)
                    }}
                    placeholder='搜索 Key ID / 备注 / 业务空间 / 模型'
                    className='bg-background w-64 rounded border px-2 py-1'
                  />
                  <label className='text-muted-foreground'>类型</label>
                  <select
                    value={providerFilter}
                    onChange={(event) => {
                      setProviderFilter(event.target.value)
                      setPage(1)
                    }}
                    className='bg-background rounded border px-2 py-1'
                  >
                    <option value='all'>全部</option>
                    <option value='bailian'>百炼</option>
                    <option value='volcano'>火山方舟</option>
                    <option value='deepseek'>DeepSeek</option>
                  </select>
                  <label className='text-muted-foreground'>预算状态</label>
                  <select
                    value={statusFilter}
                    onChange={(event) => {
                      setStatusFilter(event.target.value)
                      setPage(1)
                    }}
                    className='bg-background rounded border px-2 py-1'
                  >
                    <option value='all'>全部</option>
                    <option value='正常'>正常</option>
                    <option value='接近预算'>接近预算</option>
                    <option value='已超预算'>已超预算</option>
                    <option value='未设预算'>未设预算</option>
                  </select>
                  <label className='text-muted-foreground'>Key 状态</label>
                  <select
                    value={enabledFilter}
                    onChange={(event) => {
                      setEnabledFilter(event.target.value)
                      setPage(1)
                    }}
                    className='bg-background rounded border px-2 py-1'
                  >
                    <option value='all'>全部</option>
                    <option value='enabled'>启用</option>
                    <option value='disabled'>禁用</option>
                  </select>
                  <label className='text-muted-foreground'>创建时间</label>
                  <select
                    value={ageFilter}
                    onChange={(event) => {
                      setAgeFilter(event.target.value)
                      setPage(1)
                    }}
                    className='bg-background rounded border px-2 py-1'
                  >
                    <option value='all'>全部</option>
                    <option value='7'>最近 7 天</option>
                    <option value='30'>最近 30 天</option>
                    <option value='90'>最近 90 天</option>
                  </select>
                  <label className='text-muted-foreground'>明文 Key</label>
                  <select
                    value={hasKeyFilter}
                    onChange={(event) => {
                      setHasKeyFilter(event.target.value)
                      setPage(1)
                    }}
                    className='bg-background rounded border px-2 py-1'
                  >
                    <option value='all'>全部</option>
                    <option value='yes'>已填</option>
                    <option value='no'>未填</option>
                  </select>
                  {Boolean(hasFilter) && (
                    <button
                      className='hover:bg-muted rounded border px-2 py-1'
                      onClick={() => {
                        setSearch('')
                        setProviderFilter('all')
                        setStatusFilter('all')
                        setEnabledFilter('all')
                        setAgeFilter('all')
                        setHasKeyFilter('all')
                        setPage(1)
                      }}
                    >
                      清除筛选
                    </button>
                  )}
                  <span className='text-muted-foreground ml-auto'>
                    筛选结果 {filtered.length} / {keys.length} 条
                  </span>
                </div>

                <div className='bg-card overflow-x-auto rounded-xl border'>
                  <table className='w-full text-sm'>
                    <thead>
                      <tr className='border-b text-xs'>
                        <th className='px-3 py-2 text-left'>类型</th>
                        <th className='px-3 py-2 text-left'>Key ID</th>
                        <th className='px-3 py-2 text-left'>备注</th>
                        <th className='px-3 py-2 text-right'>预算</th>
                        <th className='px-3 py-2 text-right'>已用</th>
                        <th className='px-3 py-2 text-right'>剩余</th>
                        <th className='px-3 py-2 text-left'>已用占比</th>
                        <th className='px-3 py-2 text-left'>状态</th>
                        <th className='px-3 py-2 text-left'>Key 状态</th>
                        <th className='px-3 py-2 text-left'>创建时间</th>
                        <th className='px-3 py-2 text-right'>操作</th>
                      </tr>
                    </thead>
                    <tbody className='divide-y'>
                      {filtered.length === 0 && (
                        <tr>
                          <td
                            colSpan={11}
                            className='text-muted-foreground px-3 py-8 text-center text-xs'
                          >
                            {keys.length === 0
                              ? '还没有 Key，点「+ 新增 Key」开始'
                              : '没有符合筛选条件的 Key'}
                          </td>
                        </tr>
                      )}
                      {visible.map((key) => (
                        <Fragment key={key.key_id}>
                          <tr
                            className='hover:bg-muted/25 cursor-pointer'
                            key={key.key_id}
                            onClick={() =>
                              setExpanded((prev) => ({
                                ...prev,
                                [key.key_id]: !prev[key.key_id],
                              }))
                            }
                          >
                            <td className='px-3 py-2'>
                              <span className='bg-sky-100 text-sky-700 inline-block whitespace-nowrap rounded px-1.5 py-0.5 text-[11px]'>
                                {providerLabel(key.provider)}
                              </span>
                            </td>
                            <td className='px-3 py-2 font-mono'>
                              {expanded[key.key_id] ? '▾' : '▸'} {key.key_id}
                            </td>
                            <td className='max-w-[280px] truncate px-3 py-2'>
                              {key.note || '—'}
                            </td>
                            <td className='px-3 py-2 text-right'>
                              {key.budget ? money(key.budget) : '未设'}
                            </td>
                            <td className='px-3 py-2 text-right font-medium'>
                              {money(key.used)}
                            </td>
                            <td className='px-3 py-2 text-right'>
                              {key.budget ? money(key.remaining) : '—'}
                            </td>
                            <td className='px-3 py-2'>
                              {key.budget ? (
                                <div className='flex items-center gap-2'>
                                  <div className='bg-muted h-1.5 w-24 overflow-hidden rounded'>
                                    <div
                                      className={`h-full ${
                                        key.ratio >= 100
                                          ? 'bg-red-500'
                                          : key.ratio >= 80
                                            ? 'bg-amber-500'
                                            : 'bg-emerald-500'
                                      }`}
                                      style={{
                                        width: `${Math.min(key.ratio, 100)}%`,
                                      }}
                                    />
                                  </div>
                                  <span className='text-xs'>{key.ratio}%</span>
                                </div>
                              ) : (
                                '—'
                              )}
                            </td>
                            <td
                              className={`px-3 py-2 text-xs ${
                                key.status === '已超预算'
                                  ? 'text-red-600'
                                  : key.status === '接近预算'
                                    ? 'text-amber-600'
                                    : 'text-muted-foreground'
                              }`}
                            >
                              {key.status}
                            </td>
                            <td className='px-3 py-2 text-xs'>
                              {key.disabled ? (
                                <span className='text-red-600'>已禁用</span>
                              ) : (
                                <span className='text-emerald-700'>启用中</span>
                              )}
                              {key.sync_disabled && (
                                <span className='ml-2 rounded bg-amber-100 px-1.5 py-0.5 text-[11px] text-amber-700'>
                                  跳过同步
                                </span>
                              )}
                            </td>
                            <td className='text-muted-foreground px-3 py-2 text-xs'>
                              {key.created_at
                                ? new Date(key.created_at * 1000).toLocaleDateString()
                                : '—'}
                            </td>
                            <td className='px-3 py-2 text-right'>
                              <button
                                className='hover:bg-muted rounded border px-2 py-1 text-xs'
                                onClick={(event) => {
                                  event.stopPropagation()
                                  setEditorTarget(key)
                                  setEditorOpen(true)
                                }}
                              >
                                设置
                              </button>
                              <button
                                className='hover:bg-muted text-destructive ml-2 rounded border px-2 py-1 text-xs'
                                onClick={(event) => {
                                  event.stopPropagation()
                                  void removeKey(key)
                                }}
                              >
                                删除
                              </button>
                            </td>
                          </tr>
                          {expanded[key.key_id] && (
                            <tr key={`${key.key_id}-detail`}>
                              <td colSpan={11} className='bg-muted/20'>
                                <BucketTable models={key.models} />
                              </td>
                            </tr>
                          )}
                        </Fragment>
                      ))}
                    </tbody>
                  </table>
                </div>

                <div className='flex flex-wrap items-center justify-between gap-2 text-xs'>
                  <div className='flex items-center gap-2'>
                    <select
                      value={pageSize}
                      onChange={(event) => {
                        setPageSize(Number(event.target.value))
                        setPage(1)
                      }}
                      className='bg-background rounded border px-1.5 py-1'
                    >
                      {[20, 30, 50, 100].map((size) => (
                        <option value={size} key={size}>
                          {size} 条/页
                        </option>
                      ))}
                    </select>
                    <span className='text-muted-foreground'>
                      {currentPage} / {totalPages} · 共 {overview?.key_count ?? 0} 条
                    </span>
                  </div>
                  <div className='flex items-center gap-2 text-muted-foreground'>
                    <span>
                      账单更新时间：
                      {overview?.generated_at || '—'}
                      {overview?.cached ? '（缓存）' : ''}
                    </span>
                    <button
                      disabled={currentPage <= 1}
                      onClick={() => setPage(currentPage - 1)}
                      className='hover:bg-muted rounded border px-2 py-1 disabled:opacity-40'
                    >
                      上一页
                    </button>
                    <button
                      disabled={currentPage >= totalPages}
                      onClick={() => setPage(currentPage + 1)}
                      className='hover:bg-muted rounded border px-2 py-1 disabled:opacity-40'
                    >
                      下一页
                    </button>
                  </div>
                </div>
              </>
            )}
          </>
        )}

        {tab === 'tasks' && (
          <>
            <div className='flex flex-wrap items-center gap-2'>
              <select
                value={taskKeyId}
                onChange={(event) => setTaskKeyId(event.target.value)}
                className='bg-background w-72 max-w-[22rem] rounded-md border px-2 py-1.5 text-sm'
              >
                <option value=''>全部 Key</option>
                {keyOptions.map((option) => (
                  <option value={option.key_id} key={option.key_id}>
                    {`${providerLabel(option.provider)} · ${option.key_id} · ${
                      option.note || '无备注'
                    }${option.has_key ? '' : ' · 未填明文'}`}
                  </option>
                ))}
              </select>
              <select
                value={taskStatus}
                onChange={(event) => setTaskStatus(event.target.value)}
                className='bg-background rounded-md border px-2 py-1.5 text-sm'
              >
                <option value=''>全部状态</option>
                <option value='SUCCEEDED'>SUCCEEDED</option>
                <option value='FAILED'>FAILED</option>
                <option value='RUNNING'>RUNNING</option>
                <option value='PENDING'>PENDING</option>
                <option value='CANCELED'>CANCELED</option>
              </select>
              <input
                value={taskSearch}
                onChange={(event) => setTaskSearch(event.target.value)}
                onKeyDown={(event) => {
                  if (event.key === 'Enter') {
                    setTaskPageNo(1)
                    void loadTasks(false, 1)
                  }
                }}
                placeholder='搜 task_id / request_id / 模型'
                className='bg-background w-64 rounded-md border px-2 py-1.5 text-sm'
              />
              <button
                onClick={() => {
                  setTaskPageNo(1)
                  void loadTasks(false, 1)
                }}
                className='hover:bg-muted rounded-md border px-3 py-1.5 text-sm'
              >
                查询
              </button>
              <button
                onClick={() => {
                  setTaskPageNo(1)
                  void loadTasks(true, 1)
                }}
                className='hover:bg-muted rounded-md border px-3 py-1.5 text-sm'
              >
                刷新日志
              </button>
              <span className='text-muted-foreground text-xs'>
                共 {taskPage?.total ?? 0} 条 ·
                已填明文 Key {keyOptions.filter((option) => option.has_key).length} 个参与同步
              </span>
            </div>

            {taskError && <p className='text-destructive text-sm'>{taskError}</p>}

            {taskLoading ? (
              <p className='text-muted-foreground py-10 text-center text-sm'>
                加载中...
              </p>
            ) : (
              <div className='bg-card overflow-x-auto rounded-xl border'>
                <table className='w-full text-sm'>
                  <thead>
                    <tr className='border-b text-xs'>
                      <th className='px-3 py-2 text-left'>Task ID</th>
                      <th className='px-3 py-2 text-left'>Request ID</th>
                      <th className='px-3 py-2 text-left'>Key</th>
                      <th className='px-3 py-2 text-left'>模型</th>
                      <th className='px-3 py-2 text-left'>分辨率</th>
                      <th className='px-3 py-2 text-left'>画幅</th>
                      <th className='px-3 py-2 text-right'>fps</th>
                      <th className='px-3 py-2 text-right'>输入秒数</th>
                      <th className='px-3 py-2 text-right'>输出秒数</th>
                      <th className='px-3 py-2 text-left'>状态</th>
                      <th className='px-3 py-2 text-left'>提交时间</th>
                      <th className='px-3 py-2 text-left'>结束时间</th>
                      <th className='px-3 py-2 text-right'>成本</th>
                      <th className='px-3 py-2 text-right'>原价</th>
                      <th className='px-3 py-2 text-right'>客户价</th>
                      <th className='px-3 py-2 text-right'>折扣</th>
                      <th className='px-3 py-2 text-left'>采集时间</th>
                    </tr>
                  </thead>
                  <tbody className='divide-y'>
                    {(taskPage?.items ?? []).length === 0 && (
                      <tr>
                        <td
                          colSpan={17}
                          className='text-muted-foreground px-3 py-8 text-center text-xs'
                        >
                          还没有任务日志
                        </td>
                      </tr>
                    )}
                    {(taskPage?.items ?? []).map((task) => (
                      <tr className='hover:bg-muted/20' key={task.task_id}>
                        <td
                          className='max-w-[260px] truncate px-3 py-2 font-mono text-xs'
                          title={task.task_id}
                        >
                          {task.task_id}
                        </td>
                        <td
                          className='max-w-[260px] truncate px-3 py-2 font-mono text-xs'
                          title={task.request_id}
                        >
                          {task.request_id || '—'}
                        </td>
                        <td className='px-3 py-2 text-xs'>{task.key_id}</td>
                        <td className='px-3 py-2 text-xs'>{task.model || '—'}</td>
                        <td className='px-3 py-2 text-xs'>
                          {task.resolution || '—'}
                        </td>
                        <td className='px-3 py-2 text-xs'>
                          {task.aspect_ratio || '—'}
                        </td>
                        <td className='px-3 py-2 text-right text-xs'>
                          {text(task.fps)}
                        </td>
                        <td className='px-3 py-2 text-right text-xs'>
                          {text(task.input_seconds)}
                        </td>
                        <td className='px-3 py-2 text-right text-xs'>
                          {text(task.output_seconds)}
                        </td>
                        <td
                          className={`px-3 py-2 text-xs ${
                            task.status === 'FAILED'
                              ? 'text-red-600'
                              : task.status === 'SUCCEEDED'
                                ? 'text-emerald-600'
                                : ''
                          }`}
                        >
                          {task.status}
                        </td>
                        <td className='px-3 py-2 text-xs'>
                          {task.submit_time || '—'}
                        </td>
                        <td className='px-3 py-2 text-xs'>
                          {task.end_time || '—'}
                        </td>
                        <td className='px-3 py-2 text-right text-xs'>
                          {money(task.amount)}
                        </td>
                        <td className='px-3 py-2 text-right text-xs'>
                          {money(task.original)}
                        </td>
                        <td className='px-3 py-2 text-right text-xs'>
                          {money(task.customer_price)}
                        </td>
                        <td className='px-3 py-2 text-right text-xs'>
                          {text(task.discount)}
                        </td>
                        <td className='text-muted-foreground px-3 py-2 text-xs'>
                          {task.collected_at || '—'}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}

            <div className='flex flex-wrap items-center justify-between gap-2 text-xs'>
              <div className='flex items-center gap-2'>
                <select
                  value={taskPageSize}
                  onChange={(event) => {
                    setTaskPageSize(Number(event.target.value))
                    setTaskPageNo(1)
                    void loadTasks(false, 1)
                  }}
                  className='bg-background rounded border px-1.5 py-1'
                >
                  {[20, 30, 50, 100].map((size) => (
                    <option value={size} key={size}>
                      {size} 条/页
                    </option>
                  ))}
                </select>
                <span className='text-muted-foreground'>
                  {taskPageNo} / {taskTotalPages} · 共 {taskPage?.total ?? 0} 条
                </span>
              </div>
              <div className='flex items-center gap-2'>
                <button
                  disabled={taskPageNo <= 1}
                  onClick={() => {
                    const next = taskPageNo - 1
                    setTaskPageNo(next)
                    void loadTasks(false, next)
                  }}
                  className='hover:bg-muted rounded border px-2 py-1 disabled:opacity-40'
                >
                  上一页
                </button>
                <button
                  disabled={taskPageNo >= taskTotalPages}
                  onClick={() => {
                    const next = taskPageNo + 1
                    setTaskPageNo(next)
                    void loadTasks(false, next)
                  }}
                  className='hover:bg-muted rounded border px-2 py-1 disabled:opacity-40'
                >
                  下一页
                </button>
              </div>
            </div>
          </>
        )}
      </div>

      {editorOpen && (
        <KeyEditor
          title={editorTarget ? `设置 Key · ${editorTarget.key_id}` : '新增 Key'}
          initial={editorTarget}
          onClose={() => setEditorOpen(false)}
          onSubmit={submitKey}
        />
      )}

      {settingsOpen && (
        <div className='fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4'>
          <div className='bg-card w-full max-w-lg rounded-xl border p-5 shadow-xl'>
            <div className='mb-3 text-lg font-semibold'>阿里云 AK 设置</div>
            <p className='text-muted-foreground mb-3 text-xs'>
              用于查询百炼账单（BSS OpenAPI）。密钥只保存在 options 表，接口不回显。
            </p>
            {settingsError && (
              <p className='text-destructive mb-2 text-sm'>{settingsError}</p>
            )}
            <label className='mb-3 flex flex-col gap-1 text-sm'>
              AccessKeyId
              <input
                value={akId}
                onChange={(event) => setAkId(event.target.value)}
                className='bg-background rounded-md border px-2 py-1.5 font-mono text-sm'
              />
            </label>
            <label className='flex flex-col gap-1 text-sm'>
              AccessKeySecret
              <input
                value={akSecret}
                onChange={(event) => setAkSecret(event.target.value)}
                placeholder='留空表示不修改已保存的密钥'
                className='bg-background rounded-md border px-2 py-1.5 font-mono text-sm'
              />
            </label>
            <div className='mt-5 flex justify-end gap-2'>
              <button
                className='hover:bg-muted rounded-md border px-3 py-1.5 text-sm'
                onClick={() => setSettingsOpen(false)}
              >
                取消
              </button>
              <button
                className='bg-primary text-primary-foreground rounded-md px-4 py-1.5 text-sm'
                onClick={() => void saveSettings()}
              >
                保存
              </button>
            </div>
          </div>
        </div>
      )}
    </Main>
  )
}
