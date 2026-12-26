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
import { useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Main } from '@/components/layout'
import { Combobox } from '@/components/ui/combobox'
import { usePricingData } from '@/features/pricing/hooks/use-pricing-data'

import {
  deleteChannelCost,
  deleteChannelCostHistory,
  getChannelCostHistory,
  getChannelCosts,
  getChannelOptions,
  getGrossMarginMonths,
  getGrossMarginReport,
  listAllUsers,
  recomputeGrossMarginMonth,
  updateChannelCostHistory,
  upsertChannelCost,
} from './api'
import type {
  ChannelModelCost,
  ChannelModelCostHistory,
  CostMode,
  GrossMarginDimension,
  GrossMarginMonthMeta,
  GrossMarginReport,
} from './api'

// 站内 quota 与美元的换算基准，与后端 QuotaPerUnit 一致。
const QUOTA_PER_USD = 500000

// 明细表分页：默认 50，支持 20/50/100。
const PAGE_SIZE_OPTIONS = [20, 50, 100]
const DEFAULT_PAGE_SIZE = 50

function usd(quota: number): string {
  return `¥${(quota / QUOTA_PER_USD).toFixed(2)}`
}

function percent(v: number): string {
  return `${(v * 100).toFixed(1)}%`
}

// 自然月键，和前端月份下拉、后端跑批共用 YYYY-MM。
function monthKey(d: Date): string {
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}`
}

function monthOffset(base: Date, offset: number): string {
  return monthKey(new Date(base.getFullYear(), base.getMonth() + offset, 1))
}

function formatTimestamp(ts: number): string {
  if (!ts) return '—'
  const d = new Date(ts * 1000)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

// 进价生效时间：0 是升级前的存量配置，按「未设置（一直生效）」展示。
function formatEffectiveTime(ts: number): string {
  return ts > 0 ? formatTimestamp(ts) : '未设置（一直生效）'
}

// 历史编辑用 datetime-local 输入，来回都按浏览器本地时区换算。
function toDatetimeLocal(ts: number): string {
  if (!ts) return ''
  const d = new Date(ts * 1000)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`
}

function fromDatetimeLocal(value: string): number {
  if (!value) return 0
  const ms = new Date(value).getTime()
  return Number.isFinite(ms) ? Math.floor(ms / 1000) : 0
}

// 时间段：跑批按进价窗口切片时才有值；没有就沿用 ai 版的提示文案。
function segmentText(start: string, end: string): string {
  if (!start || !end) return '重算该月后显示'
  return `${start} ~ ${end}`
}

// 进价折扣：按单价模式显示「按单价」，按比例模式显示折扣，未配成本显示「—」。
function costDiscountText(row: {
  has_cost: boolean
  cost_mode: CostMode
  cost_ratio: number
}): string {
  if (!row.has_cost) return '—'
  if (row.cost_mode === 'price') return '按单价'
  return row.cost_ratio.toFixed(2)
}

function csvCell(value: string): string {
  if (/[",\r\n]/.test(value)) {
    return `"${value.replace(/"/g, '""')}"`
  }
  return value
}

// 纯前端生成 CSV：BOM + CRLF，Excel 打开不乱码。
function downloadCsv(
  filename: string,
  header: string[],
  rows: string[][]
): void {
  const lines = [header, ...rows].map((cols) => cols.map(csvCell).join(','))
  const blob = new Blob([`\uFEFF${lines.join('\r\n')}`], {
    type: 'text/csv;charset=utf-8;',
  })
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = filename
  document.body.appendChild(link)
  link.click()
  document.body.removeChild(link)
  URL.revokeObjectURL(url)
}

// 用户多选面板：搜索框 + 勾选列表。搜索用户与排除用户共用。
type UserOption = {
  id: number
  username: string
  display_name?: string
  remark?: string
}

let userOptionsCache: UserOption[] | null = null
let userOptionsCachedAt = 0
// 用户列表变化不频繁，缓存 30 秒；过期后重新拉取，避免上次空结果一直卡住。
const USER_OPTIONS_CACHE_TTL = 30_000

function UserMultiPicker({
  label,
  ids,
  names,
  onChange,
  disabledIds = [],
  tone = 'default',
  hint,
}: {
  label: string
  ids: number[]
  names: Record<number, string>
  onChange: (ids: number[], names: Record<number, string>) => void
  disabledIds?: number[]
  tone?: 'default' | 'warn'
  hint: string
}) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const [keyword, setKeyword] = useState('')
  const [users, setUsers] = useState<UserOption[]>(userOptionsCache ?? [])
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const rootRef = useRef<HTMLDivElement>(null)
  const inputRef = useRef<HTMLInputElement>(null)

  // 点击面板外或按 Esc 关闭，行为与页面其它下拉一致。
  useEffect(() => {
    if (!open) return
    const onPointerDown = (event: MouseEvent) => {
      if (rootRef.current && !rootRef.current.contains(event.target as Node)) {
        setOpen(false)
      }
    }
    document.addEventListener('mousedown', onPointerDown)
    return () => document.removeEventListener('mousedown', onPointerDown)
  }, [open])

  useEffect(() => {
    if (!open) return
    setKeyword('')
    setError('')
    if (
      userOptionsCache &&
      userOptionsCache.length > 0 &&
      Date.now() - userOptionsCachedAt < USER_OPTIONS_CACHE_TTL
    ) {
      setUsers(userOptionsCache)
      setLoading(false)
      return
    }
    let cancelled = false
    setLoading(true)
    listAllUsers()
      .then((list) => {
        // 只缓存非空结果，避免一次异常空响应把面板永久卡成空列表。
        if (list.length > 0) {
          userOptionsCache = list
          userOptionsCachedAt = Date.now()
        }
        if (!cancelled) setUsers(list)
      })
      .catch((e) => {
        if (!cancelled) setError(e instanceof Error ? e.message : String(e))
      })
      .finally(() => {
        if (!cancelled) setLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [open])

  useEffect(() => {
    if (!open) return
    const timer = window.setTimeout(() => inputRef.current?.focus(), 0)
    return () => window.clearTimeout(timer)
  }, [open])

  function toggle(user: UserOption) {
    if (disabledIds.includes(user.id)) return
    if (ids.includes(user.id)) {
      const nextNames = { ...names }
      delete nextNames[user.id]
      onChange(
        ids.filter((id) => id !== user.id),
        nextNames
      )
      return
    }
    const displayName = (user.display_name ?? '').trim()
    onChange([...ids, user.id], {
      ...names,
      [user.id]: displayName || user.username,
    })
  }

  const query = keyword.trim().toLowerCase()
  const matched = users.filter(
    (user) =>
      !query ||
      String(user.id).includes(query) ||
      user.username.toLowerCase().includes(query) ||
      (user.display_name ?? '').toLowerCase().includes(query) ||
      (user.remark ?? '').toLowerCase().includes(query)
  )
  // 名单里可能有用户列表还没加载到的 ID（比如手工输入），也要能显示并取消。
  const extras = ids
    .filter((id) => !users.some((user) => user.id === id))
    .filter((id) => !query || String(id).includes(query))
    .map((id) => ({
      id,
      username: names[id] ?? '',
      display_name: '',
      remark: '',
    }))
  const options = [...matched, ...extras]

  function commitTyped() {
    const raw = keyword.trim()
    if (!raw) return
    const exact = users.find(
      (user) =>
        String(user.id) === raw ||
        user.username.toLowerCase() === raw.toLowerCase() ||
        (user.display_name ?? '').toLowerCase() === raw.toLowerCase()
    )
    if (exact) {
      toggle(exact)
      setKeyword('')
      return
    }
    const asNumber = Number(raw)
    if (!Number.isInteger(asNumber) || asNumber <= 0) return
    toggle({ id: asNumber, username: names[asNumber] ?? '' })
    setKeyword('')
  }

  return (
    <div ref={rootRef} className='relative'>
      <button
        type='button'
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
        className={`rounded-md border px-3 py-1.5 text-sm ${
          ids.length > 0
            ? tone === 'warn'
              ? 'border-amber-500/60 text-amber-700'
              : 'border-primary/60 text-primary'
            : 'hover:bg-muted'
        }`}
      >
        {label} ({ids.length})
      </button>
      {open && (
        <div className='bg-card absolute top-full left-0 z-30 mt-1 w-96 rounded-lg border p-3 shadow-lg'>
          {ids.length > 0 && (
            <div className='mb-2 flex flex-wrap gap-1'>
              {ids.map((id) => (
                <span
                  key={id}
                  className='bg-muted inline-flex max-w-full items-center gap-1 rounded px-1.5 py-0.5 text-xs'
                >
                  <span className='max-w-44 truncate'>
                    {names[id] || `#${id}`}
                  </span>
                  <button
                    type='button'
                    onClick={() => toggle({ id, username: names[id] ?? '' })}
                    className='text-muted-foreground hover:text-foreground shrink-0'
                    aria-label={t('移除')}
                  >
                    ×
                  </button>
                </span>
              ))}
            </div>
          )}
          <input
            ref={inputRef}
            value={keyword}
            onChange={(e) => setKeyword(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter') commitTyped()
              if (e.key === 'Escape') setOpen(false)
            }}
            placeholder={t('搜索用户 ID / 用户名 / 显示名 / 备注')}
            className='bg-background mb-2 w-full rounded-md border px-2 py-1.5 text-sm'
          />
          {error && <p className='text-destructive mb-2 text-xs'>{error}</p>}
          <div className='max-h-64 overflow-y-auto'>
            {loading ? (
              <p className='text-muted-foreground py-4 text-center text-xs'>
                {t('加载用户列表...')}
              </p>
            ) : options.length === 0 ? (
              <p className='text-muted-foreground py-4 text-center text-xs'>
                {t('没有匹配的用户，输入用户 ID 后回车可直接添加')}
              </p>
            ) : (
              options.map((user) => {
                const checked = ids.includes(user.id)
                const disabled = disabledIds.includes(user.id)
                const displayName = (user.display_name ?? '').trim()
                const title = displayName || user.username || t('未命名用户')
                const showUsername =
                  Boolean(displayName) && displayName !== user.username
                return (
                  <button
                    type='button'
                    key={user.id}
                    onClick={() => toggle(user)}
                    disabled={disabled}
                    className={`hover:bg-muted flex w-full items-center gap-2 rounded px-1 py-1.5 text-left text-sm ${
                      disabled ? 'cursor-not-allowed opacity-40' : ''
                    }`}
                  >
                    <span
                      className={`inline-flex h-4 w-4 shrink-0 items-center justify-center rounded border text-[10px] ${
                        checked
                          ? 'border-primary bg-primary text-primary-foreground'
                          : ''
                      }`}
                    >
                      {checked ? '✓' : ''}
                    </span>
                    <span className='min-w-0 flex-1'>
                      <span className='block truncate'>{title}</span>
                      {(showUsername || user.remark) && (
                        <span className='text-muted-foreground block text-[11px] leading-4'>
                          {showUsername && (
                            <span className='block truncate'>
                              用户名 {user.username}
                            </span>
                          )}
                          {user.remark && (
                            <span className='block break-words'>
                              备注 {user.remark}
                            </span>
                          )}
                        </span>
                      )}
                    </span>
                    <span className='text-muted-foreground shrink-0 text-xs'>
                      {user.id}
                    </span>
                  </button>
                )
              })
            )}
          </div>
          <div className='mt-2 flex items-center justify-between gap-2'>
            <p className='text-muted-foreground text-[11px]'>{hint}</p>
            <button
              type='button'
              onClick={() => onChange([], {})}
              disabled={ids.length === 0}
              className='hover:bg-muted shrink-0 rounded-md border px-2 py-1 text-xs disabled:opacity-40'
            >
              {t('清除全部')}
            </button>
          </div>
        </div>
      )}
    </div>
  )
}

function ChannelPicker({
  value,
  options,
  onChange,
}: {
  value: string
  options: { id: number; name: string }[]
  onChange: (value: string) => void
}) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const [keyword, setKeyword] = useState('')
  const rootRef = useRef<HTMLDivElement>(null)
  const inputRef = useRef<HTMLInputElement>(null)
  const currentId = Number(value) || 0
  const current = options.find((item) => item.id === currentId)
  const buttonText = current
    ? `${current.id} ${current.name}`
    : currentId > 0
      ? `#${currentId}`
      : t('全部渠道')

  useEffect(() => {
    if (!open) return
    const onPointerDown = (event: MouseEvent) => {
      if (rootRef.current && !rootRef.current.contains(event.target as Node)) {
        setOpen(false)
        setKeyword('')
      }
    }
    document.addEventListener('mousedown', onPointerDown)
    return () => document.removeEventListener('mousedown', onPointerDown)
  }, [open])

  useEffect(() => {
    if (!open) return
    const timer = window.setTimeout(() => inputRef.current?.focus(), 0)
    return () => window.clearTimeout(timer)
  }, [open])

  const query = keyword.trim().toLowerCase()
  const matched = options.filter(
    (item) =>
      !query ||
      String(item.id).includes(query) ||
      item.name.toLowerCase().includes(query)
  )

  function choose(channelId: number) {
    onChange(channelId > 0 ? String(channelId) : '')
    setOpen(false)
    setKeyword('')
  }

  function commitTyped() {
    const raw = keyword.trim()
    if (!raw || raw === t('全部渠道')) {
      choose(0)
      return
    }
    const asNumber = Number(raw)
    if (Number.isInteger(asNumber) && asNumber > 0) {
      choose(asNumber)
      return
    }
    const exact = options.find(
      (item) => item.name.toLowerCase() === raw.toLowerCase()
    )
    const candidate = exact ?? matched[0]
    if (candidate) {
      choose(candidate.id)
    }
  }

  return (
    <div ref={rootRef} className='relative'>
      <button
        type='button'
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
        className='hover:bg-muted rounded-md border px-3 py-1.5 text-sm'
      >
        {buttonText}
      </button>
      {open && (
        <div className='bg-card absolute top-full left-0 z-30 mt-1 w-72 rounded-lg border p-3 shadow-lg'>
          <input
            ref={inputRef}
            value={keyword}
            onChange={(e) => setKeyword(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter') commitTyped()
              if (e.key === 'Escape') {
                setOpen(false)
                setKeyword('')
              }
            }}
            placeholder={t('输入渠道 ID 或名称，回车选择')}
            className='bg-background mb-2 w-full rounded-md border px-2 py-1.5 text-sm'
          />
          <div className='max-h-64 overflow-y-auto'>
            {!query && (
              <button
                type='button'
                onClick={() => choose(0)}
                className='hover:bg-muted flex w-full items-center gap-2 rounded px-1 py-1.5 text-left text-sm'
              >
                <span className='flex-1'>{t('全部渠道')}</span>
              </button>
            )}
            {matched.length === 0 ? (
              <p className='text-muted-foreground py-4 text-center text-xs'>
                {t('没有匹配的渠道，可直接输入渠道 ID 后回车')}
              </p>
            ) : (
              matched.map((item) => (
                <button
                  type='button'
                  key={item.id}
                  onClick={() => choose(item.id)}
                  className={`hover:bg-muted flex w-full items-center gap-2 rounded px-1 py-1.5 text-left text-sm ${
                    item.id === currentId ? 'bg-muted' : ''
                  }`}
                >
                  <span className='min-w-0 flex-1 truncate'>{item.name}</span>
                  <span className='text-muted-foreground text-xs'>
                    {item.id}
                  </span>
                </button>
              ))
            )}
          </div>
          <p className='text-muted-foreground mt-2 text-[11px]'>
            {t('支持输入渠道 ID 或名称筛选，未选择表示全部渠道。')}
          </p>
        </div>
      )}
    </div>
  )
}

export function ChannelMargin() {
  const { t } = useTranslation()
  const { models } = usePricingData()

  // 默认看当月；若当月还没跑批，页面会提示并给出「重算该月」入口。
  const [month, setMonth] = useState(() => monthOffset(new Date(), 0))
  const [months, setMonths] = useState<GrossMarginMonthMeta[]>([])
  const [recomputing, setRecomputing] = useState(false)
  const [recomputeMessage, setRecomputeMessage] = useState('')
  const [filterChannel, setFilterChannel] = useState('')
  const [dimension, setDimension] =
    useState<GrossMarginDimension>('channel_user')
  const [report, setReport] = useState<GrossMarginReport | null>(null)
  const [reportLoading, setReportLoading] = useState(false)
  const [reportError, setReportError] = useState('')

  // 用户筛选：多选，勾选的用户才计入报表；不勾选表示全部用户。
  const [filterUserIds, setFilterUserIds] = useState<number[]>([])
  const [filterUserNames, setFilterUserNames] = useState<
    Record<number, string>
  >({})

  // 排除用户：多选，被排除的用户不计入明细，也不计入汇总。
  const [excludeIds, setExcludeIds] = useState<number[]>([])
  const [excludeNames, setExcludeNames] = useState<Record<number, string>>({})

  const [filterModel, setFilterModel] = useState('')
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(DEFAULT_PAGE_SIZE)

  const [costs, setCosts] = useState<ChannelModelCost[]>([])
  const [costsLoading, setCostsLoading] = useState(false)
  // 进价配置筛选：渠道 ID、渠道名、模型、备注分开输入，避免一个关键词互相干扰。
  const [costChannelKeyword, setCostChannelKeyword] = useState('')
  const [costNameKeyword, setCostNameKeyword] = useState('')
  const [costModelKeyword, setCostModelKeyword] = useState('')
  const [costRemarkKeyword, setCostRemarkKeyword] = useState('')
  const [costPage, setCostPage] = useState(1)
  const [costPageSize, setCostPageSize] = useState(20)
  const [channelOptions, setChannelOptions] = useState<
    { id: number; name: string; remark?: string }[]
  >([])

  // 进价变更历史弹层
  const [historyTarget, setHistoryTarget] = useState<{
    channelId: number
    modelName: string
  } | null>(null)
  const [historyItems, setHistoryItems] = useState<ChannelModelCostHistory[]>(
    []
  )
  const [historyLoading, setHistoryLoading] = useState(false)
  const [historyError, setHistoryError] = useState('')
  // 历史快照编辑：只改这条审计记录，不动当前生效进价。
  const [editingHistory, setEditingHistory] =
    useState<ChannelModelCostHistory | null>(null)
  const [editHistoryMode, setEditHistoryMode] = useState<CostMode>('ratio')
  const [editHistoryRatio, setEditHistoryRatio] = useState('')
  const [editHistoryInput, setEditHistoryInput] = useState('')
  const [editHistoryOutput, setEditHistoryOutput] = useState('')
  const [editHistoryRemark, setEditHistoryRemark] = useState('')
  const [editHistoryEffective, setEditHistoryEffective] = useState('')
  const [editHistorySaving, setEditHistorySaving] = useState(false)
  const [editHistoryMessage, setEditHistoryMessage] = useState('')

  // 新增/编辑表单
  const [channelId, setChannelId] = useState('')
  const [modelName, setModelName] = useState('')
  const [mode, setMode] = useState<CostMode>('ratio')
  const [ratio, setRatio] = useState('')
  const [inputPrice, setInputPrice] = useState('')
  const [outputPrice, setOutputPrice] = useState('')
  const [remark, setRemark] = useState('')
  const [effectiveTime, setEffectiveTime] = useState('')
  const [saving, setSaving] = useState(false)
  const [formMessage, setFormMessage] = useState('')

  const excludeKey = excludeIds.join(',')
  const filterUserKey = filterUserIds.join(',')

  async function loadReport(
    currentMonth: string = month,
    channel: string = filterChannel,
    userIds: number[] = filterUserIds,
    dim: GrossMarginDimension = dimension,
    exclude: number[] = excludeIds
  ) {
    setReportLoading(true)
    setReportError('')
    try {
      setReport(
        await getGrossMarginReport(
          currentMonth,
          channel ? Number(channel) : undefined,
          { userIds, dimension: dim, excludeUserIds: exclude }
        )
      )
      setPage(1)
    } catch (e) {
      setReportError(e instanceof Error ? e.message : String(e))
    } finally {
      setReportLoading(false)
    }
  }

  async function loadCosts() {
    setCostsLoading(true)
    try {
      setCosts(await getChannelCosts())
    } catch {
      // 配置列表失败不阻塞报表
    } finally {
      setCostsLoading(false)
    }
  }

  async function loadMonths() {
    try {
      setMonths(await getGrossMarginMonths())
    } catch {
      // 月份列表失败不影响主流程
    }
  }

  useEffect(() => {
    void loadReport()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [month, filterChannel, filterUserKey, dimension, excludeKey])

  useEffect(() => {
    void loadCosts()
    void loadMonths()
    void getChannelOptions().then(setChannelOptions)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  // 月份下拉：既有跑批记录 + 本月 / 上月，按时间倒序，方便直接切到本月看进度。
  const monthOptions = useMemo(() => {
    const now = new Date()
    const set = new Set<string>(months.map((m) => m.month))
    set.add(monthOffset(now, 0))
    set.add(monthOffset(now, -1))
    set.add(month)
    return Array.from(set).sort().reverse()
  }, [months, month])

  const monthStatus = useMemo(
    () => months.find((m) => m.month === month) ?? null,
    [months, month]
  )

  const channelNameById = useMemo(() => {
    const map = new Map<number, string>()
    for (const c of channelOptions) map.set(c.id, c.name)
    return map
  }, [channelOptions])

  const channelRemarkById = useMemo(() => {
    const map = new Map<number, string>()
    for (const c of channelOptions) map.set(c.id, c.remark ?? '')
    return map
  }, [channelOptions])

  // 渠道名兜底：月度表里的 channel_name 可能为空（渠道被删或改名前的旧数据），
  // 再用当前渠道列表补一次；都取不到就明确显示「未命名渠道」，不再只剩一个数字。
  function channelLabel(id: number, name?: string): string {
    const resolved =
      (name ?? '').trim() || (channelNameById.get(id) ?? '').trim()
    return resolved ? `${id} ${resolved}` : `#${id}（未命名渠道）`
  }

  // 进价配置搜索：渠道 ID、渠道名、模型名、备注分开匹配，多个条件同时生效。
  const filteredCosts = useMemo(() => {
    const idQuery = costChannelKeyword.trim()
    const nameQuery = costNameKeyword.trim().toLowerCase()
    const modelQuery = costModelKeyword.trim().toLowerCase()
    const remarkQuery = costRemarkKeyword.trim().toLowerCase()
    return costs.filter((item) => {
      const channelName = (
        channelNameById.get(item.channel_id) ?? ''
      ).toLowerCase()
      if (idQuery && !String(item.channel_id).includes(idQuery)) return false
      if (nameQuery && !channelName.includes(nameQuery)) return false
      if (modelQuery && !item.model_name.toLowerCase().includes(modelQuery)) {
        return false
      }
      if (
        remarkQuery &&
        !(item.remark ?? '').toLowerCase().includes(remarkQuery) &&
        !(channelRemarkById.get(item.channel_id) ?? '')
          .toLowerCase()
          .includes(remarkQuery)
      ) {
        return false
      }
      return true
    })
  }, [
    costs,
    costChannelKeyword,
    costNameKeyword,
    costModelKeyword,
    costRemarkKeyword,
    channelNameById,
    channelRemarkById,
  ])

  const costTotalPages = Math.max(
    1,
    Math.ceil(filteredCosts.length / costPageSize)
  )
  const costCurrentPage = Math.min(costPage, costTotalPages)
  const pageCosts = filteredCosts.slice(
    (costCurrentPage - 1) * costPageSize,
    costCurrentPage * costPageSize
  )
  const hasCostFilter = Boolean(
    costChannelKeyword.trim() ||
    costNameKeyword.trim() ||
    costModelKeyword.trim() ||
    costRemarkKeyword.trim()
  )

  // 模型下拉的候选来自当前报表，和 ai 版一致：只列这个月真跑过的模型。
  const reportModelOptions = useMemo(() => {
    const set = new Set<string>()
    for (const item of report?.items ?? []) set.add(item.model_name)
    return Array.from(set).sort((a, b) => a.localeCompare(b))
  }, [report])

  const modelOptions = useMemo(
    () =>
      models
        .map((m) => ({ value: m.model_name, label: m.model_name }))
        .sort((a, b) => a.value.localeCompare(b.value)),
    [models]
  )

  // 模型筛选 + 分页都在前端做，和 ai 版一致；导出走全量。
  const filteredItems = useMemo(() => {
    const items = report?.items ?? []
    const modelQuery = filterModel.trim().toLowerCase()
    if (!modelQuery) return items
    return items.filter((item) => item.model_name.toLowerCase() === modelQuery)
  }, [report, filterModel])

  const totalPages = Math.max(1, Math.ceil(filteredItems.length / pageSize))
  const currentPage = Math.min(page, totalPages)
  const pageItems = filteredItems.slice(
    (currentPage - 1) * pageSize,
    currentPage * pageSize
  )

  async function handleRecompute() {
    if (
      !window.confirm(
        t(
          '确认重算 {{month}} 的毛利明细？跑批在后台进行，完成前页面显示旧数据。',
          {
            month,
          }
        )
      )
    ) {
      return
    }
    setRecomputing(true)
    setRecomputeMessage('')
    try {
      await recomputeGrossMarginMonth(month)
      setRecomputeMessage(t('已提交重算任务，稍后刷新查看'))
      await loadMonths()
    } catch (e) {
      setRecomputeMessage(e instanceof Error ? e.message : String(e))
    } finally {
      setRecomputing(false)
    }
  }

  // 报表导出：当前筛选条件下的全量明细（不受分页限制）。
  function exportReportCsv() {
    if (!report) return
    const header = [
      t('渠道'),
      t('用户'),
      t('模型'),
      t('时间段'),
      t('请求'),
      t('官方原价'),
      dimension === 'channel' ? t('折扣') : t('出价折扣'),
      t('进价折扣'),
      t('实收'),
      t('成本'),
      t('毛利'),
      t('毛利率'),
    ]
    const rows = filteredItems.map((item) => [
      `${channelLabel(item.channel_id, item.channel_name)}${
        item.channel_remark ? `（${item.channel_remark}）` : ''
      }`,
      item.user_id > 0
        ? `${item.user_id} ${item.username || ''}${
            item.user_remark ? `（${item.user_remark}）` : ''
          }`.trim()
        : '—',
      item.model_name,
      segmentText(item.segment_start, item.segment_end),
      String(item.requests),
      usd(item.list_quota),
      item.list_quota > 0
        ? (dimension === 'channel'
            ? item.discount_ratio
            : item.bid_discount_ratio
          ).toFixed(2)
        : '—',
      costDiscountText(item),
      usd(item.revenue_quota),
      item.has_cost ? usd(item.cost_quota) : '—',
      item.has_cost ? usd(item.gross_quota) : '—',
      item.has_cost ? percent(item.margin_rate) : '—',
    ])
    downloadCsv(`渠道毛利_${month}.csv`, header, rows)
  }

  // 进价配置导出：全量配置，便于离线核对。
  function exportCostsCsv() {
    const header = [
      t('渠道'),
      t('模型'),
      t('生效时间'),
      t('模式'),
      t('进价'),
      t('备注'),
      t('更新时间'),
    ]
    const rows = costs.map((item) => [
      channelLabel(item.channel_id),
      item.model_name,
      formatEffectiveTime(item.effective_time),
      item.cost_mode === 'price' ? t('绝对单价') : t('官方价折扣'),
      item.cost_mode === 'price'
        ? `${item.input_price} / ${item.output_price}`
        : String(item.cost_ratio),
      item.remark ?? '',
      formatTimestamp(item.updated_time),
    ])
    downloadCsv('渠道进价配置.csv', header, rows)
  }

  async function openHistory(item: ChannelModelCost) {
    setHistoryTarget({
      channelId: item.channel_id,
      modelName: item.model_name,
    })
    setHistoryItems([])
    setHistoryError('')
    setHistoryLoading(true)
    try {
      setHistoryItems(
        await getChannelCostHistory(item.channel_id, item.model_name)
      )
    } catch (e) {
      setHistoryError(e instanceof Error ? e.message : String(e))
    } finally {
      setHistoryLoading(false)
    }
  }

  async function removeHistory(id: number) {
    if (!historyTarget) return
    try {
      await deleteChannelCostHistory(id)
      setHistoryItems(
        await getChannelCostHistory(
          historyTarget.channelId,
          historyTarget.modelName
        )
      )
    } catch (e) {
      setHistoryError(e instanceof Error ? e.message : String(e))
    }
  }

  function openHistoryEdit(item: ChannelModelCostHistory) {
    setEditingHistory(item)
    setEditHistoryMode(item.cost_mode)
    setEditHistoryRatio(item.cost_ratio ? String(item.cost_ratio) : '')
    setEditHistoryInput(item.input_price ? String(item.input_price) : '')
    setEditHistoryOutput(item.output_price ? String(item.output_price) : '')
    setEditHistoryRemark(item.remark ?? '')
    setEditHistoryEffective(toDatetimeLocal(item.effective_time))
    setEditHistoryMessage('')
  }

  async function saveHistoryEdit() {
    if (!editingHistory || !historyTarget) return
    const effectiveTime = fromDatetimeLocal(editHistoryEffective)
    if (effectiveTime <= 0) {
      setEditHistoryMessage(t('请选择有效的生效时间'))
      return
    }
    if (editHistoryMode === 'price') {
      if (Number(editHistoryInput) < 0 || Number(editHistoryOutput) < 0) {
        setEditHistoryMessage(t('进价不能为负数'))
        return
      }
    } else if (Number(editHistoryRatio) < 0) {
      setEditHistoryMessage(t('进价折扣不能为负数'))
      return
    }
    setEditHistorySaving(true)
    setEditHistoryMessage('')
    try {
      await updateChannelCostHistory(editingHistory.id, {
        cost_mode: editHistoryMode,
        cost_ratio:
          editHistoryMode === 'ratio' ? Number(editHistoryRatio) || 0 : 0,
        input_price:
          editHistoryMode === 'price' ? Number(editHistoryInput) || 0 : 0,
        output_price:
          editHistoryMode === 'price' ? Number(editHistoryOutput) || 0 : 0,
        remark: editHistoryRemark,
        effective_time: effectiveTime,
      })
      setHistoryItems(
        await getChannelCostHistory(
          historyTarget.channelId,
          historyTarget.modelName
        )
      )
      setEditingHistory(null)
    } catch (e) {
      setEditHistoryMessage(e instanceof Error ? e.message : String(e))
    } finally {
      setEditHistorySaving(false)
    }
  }

  async function handleSave() {
    const parsedChannel = Number(channelId)
    if (!parsedChannel || !modelName.trim()) {
      setFormMessage(t('渠道 ID 和模型名必填，模型名填 * 表示该渠道全部模型'))
      return
    }
    const effective = effectiveTime ? fromDatetimeLocal(effectiveTime) : 0
    if (effectiveTime && effective <= 0) {
      setFormMessage(t('请选择有效的生效时间'))
      return
    }
    setSaving(true)
    setFormMessage('')
    try {
      await upsertChannelCost({
        channel_id: parsedChannel,
        model_name: modelName.trim(),
        cost_mode: mode,
        cost_ratio: Number(ratio) || 0,
        input_price: Number(inputPrice) || 0,
        output_price: Number(outputPrice) || 0,
        remark,
        effective_time: effective,
      })
      setFormMessage(t('已保存'))
      setModelName('')
      setRatio('')
      setInputPrice('')
      setOutputPrice('')
      setRemark('')
      setEffectiveTime('')
      await loadCosts()
      await loadReport()
    } catch (e) {
      setFormMessage(e instanceof Error ? e.message : String(e))
    } finally {
      setSaving(false)
    }
  }

  async function handleDelete(item: ChannelModelCost) {
    if (
      !window.confirm(
        t('确认删除') + ` ${item.channel_id} / ${item.model_name} ?`
      )
    ) {
      return
    }
    try {
      await deleteChannelCost(item.channel_id, item.model_name)
      await loadCosts()
      await loadReport()
    } catch (e) {
      setFormMessage(e instanceof Error ? e.message : String(e))
    }
  }

  function editItem(item: ChannelModelCost) {
    setChannelId(String(item.channel_id))
    setModelName(item.model_name)
    setMode(item.cost_mode)
    setRatio(item.cost_ratio ? String(item.cost_ratio) : '')
    setInputPrice(item.input_price ? String(item.input_price) : '')
    setOutputPrice(item.output_price ? String(item.output_price) : '')
    setRemark(item.remark ?? '')
    setEffectiveTime(
      item.effective_time ? toDatetimeLocal(item.effective_time) : ''
    )
    setFormMessage('')
  }

  // 渠道 + 用户 + 模型/时间段/请求/官方原价/折扣/进价折扣/实收/成本/毛利/毛利率
  const columnCount =
    (dimension !== 'user' ? 1 : 0) + (dimension !== 'channel' ? 1 : 0) + 10

  return (
    <Main>
      {/* Main 自带 overflow-hidden，页面必须在内部提供滚动容器，否则内容超出后滚轮无效 */}
      <div className='min-h-0 flex-1 overflow-y-auto px-4 py-6'>
        <div className='mx-auto w-full max-w-6xl'>
          <div className='mb-4'>
            <h1 className='text-xl font-semibold'>{t('渠道毛利报表')}</h1>
            <p className='text-muted-foreground mt-1 text-xs'>
              {t(
                '成本按「渠道 × 模型」进价计算；原价来自日志记录的实际折扣，折扣改过也不会影响历史流水'
              )}
            </p>
          </div>

          {/* 筛选栏 */}
          <div className='mb-4 flex flex-wrap items-center gap-2'>
            <select
              value={dimension}
              onChange={(e) =>
                setDimension(e.target.value as GrossMarginDimension)
              }
              className='bg-background rounded-md border px-2 py-1.5 text-sm'
            >
              <option value='channel_user'>{t('渠道 × 模型 × 用户')}</option>
              <option value='channel'>{t('渠道 × 模型')}</option>
              <option value='user'>{t('用户 × 模型')}</option>
            </select>
            <ChannelPicker
              value={filterChannel}
              options={channelOptions}
              onChange={(value) => {
                setFilterChannel(value)
                setPage(1)
              }}
            />

            <UserMultiPicker
              label={t('搜索用户')}
              ids={filterUserIds}
              names={filterUserNames}
              onChange={(ids, names) => {
                setFilterUserIds(ids)
                setFilterUserNames(names)
              }}
              disabledIds={excludeIds}
              hint={t('只统计勾选的用户；不勾选表示全部用户。')}
            />

            <UserMultiPicker
              label={t('排除用户')}
              ids={excludeIds}
              names={excludeNames}
              onChange={(ids, names) => {
                setExcludeIds(ids)
                setExcludeNames(names)
              }}
              disabledIds={filterUserIds}
              tone='warn'
              hint={t('被排除的用户不计入明细，也不计入上方汇总。')}
            />

            <div className='relative'>
              <input
                list='cm-report-model-options'
                value={filterModel}
                onChange={(e) => {
                  setFilterModel(e.target.value)
                  setPage(1)
                }}
                placeholder={t('全部模型（可手输）')}
                className='bg-background w-56 rounded-md border px-2 py-1.5 pr-7 text-sm'
              />
              {filterModel && (
                <button
                  type='button'
                  onClick={() => {
                    setFilterModel('')
                    setPage(1)
                  }}
                  className='text-muted-foreground hover:text-foreground absolute top-1/2 right-2 -translate-y-1/2 text-sm'
                  aria-label={t('清除模型筛选')}
                >
                  ×
                </button>
              )}
              <datalist id='cm-report-model-options'>
                {reportModelOptions.map((name) => (
                  <option key={name} value={name} />
                ))}
              </datalist>
            </div>

            <select
              value={month}
              onChange={(e) => setMonth(e.target.value)}
              className='bg-background rounded-md border px-2 py-1.5 text-sm'
            >
              {monthOptions.map((m) => (
                <option key={m} value={m}>
                  {m}
                </option>
              ))}
            </select>
            <button
              onClick={() => void handleRecompute()}
              disabled={recomputing}
              className='hover:bg-muted rounded-md border px-3 py-1.5 text-sm disabled:opacity-50'
            >
              {recomputing ? t('提交中...') : t('重算该月')}
            </button>
            <button
              onClick={() => {
                void loadReport()
                void loadMonths()
              }}
              className='hover:bg-muted rounded-md border px-3 py-1.5 text-sm'
            >
              {t('刷新')}
            </button>
            <button
              onClick={exportReportCsv}
              disabled={!report || filteredItems.length === 0}
              className='hover:bg-muted rounded-md border px-3 py-1.5 text-sm disabled:opacity-50'
            >
              {t('导出 CSV')}
            </button>
          </div>

          <div className='text-muted-foreground mb-4 flex flex-wrap items-center gap-x-4 gap-y-1 text-xs'>
            <span>
              {t(
                '每月 1 日 05:00 自动跑批上一个自然月，跑批期间不影响线上业务'
              )}
            </span>
            <span>
              {t('数据生成时间')}：{formatTimestamp(report?.generated_at ?? 0)}
            </span>
            {monthStatus?.status === 'running' && (
              <span className='text-amber-600'>{t('该月正在跑批')}</span>
            )}
            {monthStatus?.status === 'failed' && (
              <span className='text-destructive'>
                {t('上次跑批失败')}
                {monthStatus.message ? `：${monthStatus.message}` : ''}
              </span>
            )}
            {recomputeMessage && <span>{recomputeMessage}</span>}
          </div>

          {reportLoading ? (
            <p className='text-muted-foreground py-10 text-center text-sm'>
              {t('加载中...')}
            </p>
          ) : reportError ? (
            <p className='text-destructive py-6 text-sm'>{reportError}</p>
          ) : report ? (
            <>
              {!report.generated && (
                <div className='mb-4 rounded-lg border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-xs text-amber-700'>
                  {t(
                    '该月还没有跑批结果，明细可能为空。可点「重算该月」提交后台任务，跑完刷新查看。'
                  )}
                </div>
              )}
              <div className='mb-4 grid grid-cols-2 gap-3 md:grid-cols-5'>
                {[
                  [t('官方原价'), usd(report.total_list_quota)],
                  [t('实收'), usd(report.total_revenue_quota)],
                  [t('成本'), usd(report.total_cost_quota)],
                  [t('毛利'), usd(report.total_gross_quota)],
                  [t('毛利率'), percent(report.total_margin_rate)],
                ].map(([label, value]) => (
                  <div key={label} className='bg-card rounded-xl border p-4'>
                    <div className='text-muted-foreground text-xs'>{label}</div>
                    <div className='mt-1 text-lg font-semibold'>{value}</div>
                  </div>
                ))}
              </div>

              {(report.uncovered_models?.length ?? 0) > 0 && (
                <div className='mb-4 rounded-lg border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-xs text-amber-700'>
                  {t('以下模型还没有配置进价，未计入毛利：')}
                  {' ' + report.uncovered_models.join(', ')}
                </div>
              )}

              <div className='bg-card mb-2 overflow-x-auto rounded-xl border'>
                <table className='w-full text-sm'>
                  <thead>
                    <tr className='border-b text-xs'>
                      {dimension !== 'user' && (
                        <th className='px-3 py-2 text-left'>{t('渠道')}</th>
                      )}
                      {dimension !== 'channel' && (
                        <th className='px-3 py-2 text-left'>{t('用户')}</th>
                      )}
                      <th className='px-3 py-2 text-left'>{t('模型')}</th>
                      <th className='px-3 py-2 text-left'>{t('时间段')}</th>
                      <th className='px-3 py-2 text-right'>{t('请求')}</th>
                      <th className='px-3 py-2 text-right'>{t('官方原价')}</th>
                      <th className='px-3 py-2 text-right'>
                        {dimension === 'channel' ? t('折扣') : t('出价折扣')}
                      </th>
                      <th className='px-3 py-2 text-right'>{t('进价折扣')}</th>
                      <th className='px-3 py-2 text-right'>{t('实收')}</th>
                      <th className='px-3 py-2 text-right'>{t('成本')}</th>
                      <th className='px-3 py-2 text-right'>{t('毛利')}</th>
                      <th className='px-3 py-2 text-right'>{t('毛利率')}</th>
                    </tr>
                  </thead>
                  <tbody className='divide-y'>
                    {pageItems.map((row, idx) => (
                      <tr
                        key={`${row.channel_id}-${row.model_name}-${row.user_id}-${row.segment_start}-${idx}`}
                        className='hover:bg-muted/25'
                      >
                        {dimension !== 'user' && (
                          <td className='px-3 py-2'>
                            <div>
                              {channelLabel(row.channel_id, row.channel_name)}
                            </div>
                            {row.channel_remark && (
                              <div className='text-muted-foreground text-xs'>
                                {row.channel_remark}
                              </div>
                            )}
                          </td>
                        )}
                        {dimension !== 'channel' && (
                          <td className='px-3 py-2'>
                            {row.user_id > 0 ? (
                              <>
                                <div>{`${row.user_id} ${row.username || ''}`}</div>
                                {row.user_remark && (
                                  <div className='text-muted-foreground text-xs'>
                                    {row.user_remark}
                                  </div>
                                )}
                              </>
                            ) : (
                              '—'
                            )}
                          </td>
                        )}
                        <td className='px-3 py-2'>{row.model_name}</td>
                        <td className='text-muted-foreground px-3 py-2 text-xs whitespace-nowrap'>
                          {segmentText(row.segment_start, row.segment_end)}
                        </td>
                        <td className='px-3 py-2 text-right'>{row.requests}</td>
                        <td className='px-3 py-2 text-right'>
                          {usd(row.list_quota)}
                        </td>
                        <td className='px-3 py-2 text-right'>
                          {row.list_quota > 0
                            ? (dimension === 'channel'
                                ? row.discount_ratio
                                : row.bid_discount_ratio
                              ).toFixed(2)
                            : '—'}
                        </td>
                        <td className='px-3 py-2 text-right'>
                          {costDiscountText(row)}
                        </td>
                        <td className='px-3 py-2 text-right'>
                          {usd(row.revenue_quota)}
                        </td>
                        <td className='px-3 py-2 text-right'>
                          {row.has_cost ? usd(row.cost_quota) : '—'}
                        </td>
                        <td className='px-3 py-2 text-right'>
                          {row.has_cost ? usd(row.gross_quota) : '—'}
                        </td>
                        <td
                          className={`px-3 py-2 text-right ${
                            row.has_cost && row.gross_quota < 0
                              ? 'text-destructive'
                              : ''
                          }`}
                        >
                          {row.has_cost ? percent(row.margin_rate) : '—'}
                        </td>
                      </tr>
                    ))}
                    {pageItems.length === 0 && (
                      <tr>
                        <td
                          colSpan={columnCount}
                          className='text-muted-foreground py-10 text-center'
                        >
                          {filterModel
                            ? t('这个模型在该月没有明细')
                            : t('这段时间没有消费记录')}
                        </td>
                      </tr>
                    )}
                  </tbody>
                </table>
              </div>

              {/* 前端分页，和 ai 版一样：第 x / y 页 */}
              <div className='text-muted-foreground mb-8 flex items-center justify-end gap-3 text-xs'>
                <span>{t('每页')}</span>
                <select
                  value={pageSize}
                  onChange={(e) => {
                    setPageSize(Number(e.target.value))
                    setPage(1)
                  }}
                  className='bg-background rounded-md border px-2 py-1 text-xs'
                >
                  {PAGE_SIZE_OPTIONS.map((size) => (
                    <option key={size} value={size}>
                      {size}
                    </option>
                  ))}
                </select>
                <span>
                  {t('第 {{page}} / {{total}} 页', {
                    page: currentPage,
                    total: totalPages,
                  })}
                  {' · '}
                  {t('共 {{count}} 条', { count: filteredItems.length })}
                </span>
                <button
                  onClick={() => setPage((p) => Math.max(1, p - 1))}
                  disabled={currentPage <= 1}
                  className='hover:bg-muted rounded-md border px-2 py-1 disabled:opacity-40'
                >
                  {t('上一页')}
                </button>
                <button
                  onClick={() => setPage((p) => Math.min(totalPages, p + 1))}
                  disabled={currentPage >= totalPages}
                  className='hover:bg-muted rounded-md border px-2 py-1 disabled:opacity-40'
                >
                  {t('下一页')}
                </button>
              </div>
            </>
          ) : null}

          <div className='mb-2 flex flex-wrap items-start justify-between gap-2'>
            <div className='flex flex-wrap items-center gap-2'>
              <h2 className='font-semibold'>{t('渠道进价配置')}</h2>
              <input
                value={costChannelKeyword}
                onChange={(e) => setCostChannelKeyword(e.target.value)}
                placeholder={t('渠道 ID')}
                inputMode='numeric'
                className='bg-background w-24 rounded-md border px-2 py-1.5 text-sm'
              />
              <input
                value={costNameKeyword}
                onChange={(e) => setCostNameKeyword(e.target.value)}
                placeholder={t('渠道名')}
                className='bg-background w-32 rounded-md border px-2 py-1.5 text-sm'
              />
              <input
                value={costModelKeyword}
                onChange={(e) => setCostModelKeyword(e.target.value)}
                placeholder={t('模型')}
                className='bg-background w-40 rounded-md border px-2 py-1.5 text-sm'
              />
              <input
                value={costRemarkKeyword}
                onChange={(e) => setCostRemarkKeyword(e.target.value)}
                placeholder={t('备注')}
                className='bg-background w-32 rounded-md border px-2 py-1.5 text-sm'
              />
            </div>
            <div className='flex items-center gap-3'>
              <span className='text-muted-foreground text-xs'>
                {t('{{shown}} / {{total}} 条', {
                  shown: filteredCosts.length,
                  total: costs.length,
                })}
              </span>
              {costsLoading && (
                <span className='text-muted-foreground text-xs'>
                  {t('加载中...')}
                </span>
              )}
              <button
                onClick={exportCostsCsv}
                disabled={costs.length === 0}
                className='hover:bg-muted rounded-md border px-3 py-1.5 text-sm disabled:opacity-50'
              >
                {t('导出 CSV')}
              </button>
            </div>
          </div>
          <p className='text-muted-foreground mb-3 text-xs'>
            {t(
              'ratio=按官方价打折（0.45 即 4.5 折）；price=按绝对单价，单位 $/百万 token。同一渠道可以给不同模型配不同进价。'
            )}
          </p>

          <div className='bg-card mb-4 overflow-x-auto rounded-xl border'>
            <table className='w-full text-sm'>
              <thead>
                <tr className='border-b text-xs'>
                  <th className='px-3 py-2 text-left'>{t('渠道')}</th>
                  <th className='px-3 py-2 text-left'>{t('模型')}</th>
                  <th className='px-3 py-2 text-left'>{t('生效时间')}</th>
                  <th className='px-3 py-2 text-left'>{t('模式')}</th>
                  <th className='px-3 py-2 text-right'>{t('进价')}</th>
                  <th className='px-3 py-2 text-left'>{t('备注')}</th>
                  <th className='px-3 py-2 text-left'>{t('更新时间')}</th>
                  <th className='px-3 py-2 text-right'>{t('操作')}</th>
                </tr>
              </thead>
              <tbody className='divide-y'>
                {pageCosts.map((item) => (
                  <tr key={`${item.channel_id}-${item.model_name}`}>
                    <td className='px-3 py-2'>
                      <div>{channelLabel(item.channel_id)}</div>
                      {channelRemarkById.get(item.channel_id) && (
                        <div className='text-muted-foreground text-xs'>
                          {channelRemarkById.get(item.channel_id)}
                        </div>
                      )}
                    </td>
                    <td className='px-3 py-2'>{item.model_name}</td>
                    <td className='text-muted-foreground px-3 py-2 text-xs'>
                      {formatEffectiveTime(item.effective_time)}
                    </td>
                    <td className='px-3 py-2'>
                      {item.cost_mode === 'price'
                        ? t('绝对单价')
                        : t('官方价折扣')}
                    </td>
                    <td className='px-3 py-2 text-right'>
                      {item.cost_mode === 'price'
                        ? `$${item.input_price} / $${item.output_price}`
                        : item.cost_ratio}
                    </td>
                    <td className='text-muted-foreground px-3 py-2'>
                      {item.remark}
                    </td>
                    <td className='text-muted-foreground px-3 py-2 text-xs'>
                      {formatTimestamp(item.updated_time)}
                    </td>
                    <td className='px-3 py-2 text-right whitespace-nowrap'>
                      <button
                        onClick={() => editItem(item)}
                        className='mr-3 text-xs hover:underline'
                      >
                        {t('编辑')}
                      </button>
                      <button
                        onClick={() => void openHistory(item)}
                        className='mr-3 text-xs hover:underline'
                      >
                        {t('历史')}
                      </button>
                      <button
                        onClick={() => void handleDelete(item)}
                        className='text-destructive text-xs hover:underline'
                      >
                        {t('删除')}
                      </button>
                    </td>
                  </tr>
                ))}
                {filteredCosts.length === 0 && !costsLoading && (
                  <tr>
                    <td
                      colSpan={8}
                      className='text-muted-foreground py-8 text-center'
                    >
                      {hasCostFilter
                        ? t('没有匹配的进价配置')
                        : t('还没有配置进价')}
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>

          <div className='mb-4 flex flex-wrap items-center justify-end gap-2 text-xs'>
            <span className='text-muted-foreground'>
              {t('第 {{page}} / {{total}} 页', {
                page: costCurrentPage,
                total: costTotalPages,
              })}
              {' · '}
              {t('共 {{count}} 条', { count: filteredCosts.length })}
            </span>
            <select
              value={costPageSize}
              onChange={(e) => {
                setCostPageSize(Number(e.target.value))
                setCostPage(1)
              }}
              className='bg-background rounded-md border px-2 py-1'
            >
              {PAGE_SIZE_OPTIONS.map((size) => (
                <option key={size} value={size}>
                  {t('每页 {{count}} 条', { count: size })}
                </option>
              ))}
            </select>
            <button
              onClick={() => setCostPage((p) => Math.max(1, p - 1))}
              disabled={costCurrentPage <= 1}
              className='hover:bg-muted rounded-md border px-2 py-1 disabled:opacity-40'
            >
              {t('上一页')}
            </button>
            <button
              onClick={() =>
                setCostPage((p) => Math.min(costTotalPages, p + 1))
              }
              disabled={costCurrentPage >= costTotalPages}
              className='hover:bg-muted rounded-md border px-2 py-1 disabled:opacity-40'
            >
              {t('下一页')}
            </button>
          </div>

          <div className='bg-muted/30 rounded-xl border p-4'>
            <div className='mb-3 flex items-center gap-2'>
              <span className='text-sm font-medium'>{t('新增/覆盖配置')}</span>
              {saving && (
                <span className='text-muted-foreground text-xs'>
                  {t('保存中...')}
                </span>
              )}
              {formMessage && (
                <span className='text-xs text-amber-700'>{formMessage}</span>
              )}
            </div>
            <div className='grid grid-cols-2 gap-3 md:grid-cols-4'>
              <label className='text-xs'>
                <div className='text-muted-foreground mb-1'>{t('渠道')}</div>
                <input
                  list='cm-channel-options'
                  value={channelId}
                  onChange={(e) => setChannelId(e.target.value)}
                  placeholder={t('选择或输入渠道 ID')}
                  className='bg-background w-full rounded-md border px-2 py-1.5 text-sm'
                />
                <datalist id='cm-channel-options'>
                  {channelOptions.map((c) => (
                    <option key={c.id} value={c.id}>
                      {channelLabel(c.id, c.name)}
                    </option>
                  ))}
                </datalist>
              </label>
              <label className='text-xs'>
                <div className='text-muted-foreground mb-1'>{t('模型名')}</div>
                <Combobox
                  options={modelOptions}
                  value={modelName}
                  onValueChange={(value) => setModelName(value ?? '')}
                  placeholder={t('选择或输入模型名，* 表示全部')}
                  searchPlaceholder={t('搜索模型')}
                  allowCustomValue
                  className='w-full'
                />
              </label>
              <label className='text-xs'>
                <div className='text-muted-foreground mb-1'>
                  {t('计费模式')}
                </div>
                <select
                  value={mode}
                  onChange={(e) => setMode(e.target.value as CostMode)}
                  className='bg-background w-full rounded-md border px-2 py-1.5 text-sm'
                >
                  <option value='ratio'>{t('按官方价打折')}</option>
                  <option value='price'>{t('按绝对单价')}</option>
                </select>
              </label>
              <label className='text-xs'>
                <div className='text-muted-foreground mb-1'>
                  {t('生效时间')}
                </div>
                <input
                  type='datetime-local'
                  value={effectiveTime}
                  onChange={(e) => setEffectiveTime(e.target.value)}
                  className='bg-background w-full rounded-md border px-2 py-1.5 text-sm'
                />
                <div className='text-muted-foreground mt-1 text-[11px]'>
                  {t('留空=立即生效；改时间会生成新版本')}
                </div>
              </label>
              {mode === 'ratio' ? (
                <label className='text-xs'>
                  <div className='text-muted-foreground mb-1'>
                    {t('进价折扣（0.45=4.5折）')}
                  </div>
                  <input
                    value={ratio}
                    onChange={(e) => setRatio(e.target.value)}
                    placeholder='0.45'
                    className='bg-background w-full rounded-md border px-2 py-1.5 text-sm'
                  />
                </label>
              ) : (
                <div className='grid grid-cols-2 gap-2'>
                  <label className='text-xs'>
                    <div className='text-muted-foreground mb-1'>
                      {t('输入 $/百万')}
                    </div>
                    <input
                      value={inputPrice}
                      onChange={(e) => setInputPrice(e.target.value)}
                      placeholder='5.85'
                      className='bg-background w-full rounded-md border px-2 py-1.5 text-sm'
                    />
                  </label>
                  <label className='text-xs'>
                    <div className='text-muted-foreground mb-1'>
                      {t('输出 $/百万')}
                    </div>
                    <input
                      value={outputPrice}
                      onChange={(e) => setOutputPrice(e.target.value)}
                      placeholder='30.60'
                      className='bg-background w-full rounded-md border px-2 py-1.5 text-sm'
                    />
                  </label>
                </div>
              )}
              <label className='text-xs md:col-span-2'>
                <div className='text-muted-foreground mb-1'>{t('备注')}</div>
                <input
                  value={remark}
                  onChange={(e) => setRemark(e.target.value)}
                  placeholder={t('例如：上游 4.5 折，月结')}
                  className='bg-background w-full rounded-md border px-2 py-1.5 text-sm'
                />
              </label>
              <div className='flex items-end'>
                <button
                  onClick={() => void handleSave()}
                  disabled={saving}
                  className='bg-foreground text-background w-full rounded-md px-3 py-1.5 text-sm disabled:opacity-50'
                >
                  {t('保存')}
                </button>
              </div>
            </div>
          </div>
        </div>
      </div>

      {/* 进价历史弹层 */}
      {historyTarget && (
        <div className='fixed inset-0 z-40 flex items-center justify-center bg-black/40 p-4'>
          <div className='bg-card max-h-[80vh] w-full max-w-2xl overflow-y-auto rounded-xl border p-4 shadow-xl'>
            <div className='mb-3 flex items-start justify-between gap-3'>
              <div>
                <div className='font-semibold'>{t('进价变更历史')}</div>
                <div className='text-muted-foreground mt-1 text-xs'>
                  {channelLabel(historyTarget.channelId)}
                  {' · '}
                  {historyTarget.modelName}
                </div>
              </div>
              <button
                onClick={() => setHistoryTarget(null)}
                className='hover:bg-muted rounded-md border px-2 py-1 text-xs'
              >
                {t('关闭')}
              </button>
            </div>
            {historyLoading ? (
              <p className='text-muted-foreground py-6 text-center text-sm'>
                {t('加载中...')}
              </p>
            ) : historyError ? (
              <p className='text-destructive py-4 text-sm'>{historyError}</p>
            ) : historyItems.length === 0 ? (
              <p className='text-muted-foreground py-6 text-center text-sm'>
                {t('还没有历史记录，改进价后会自动留档')}
              </p>
            ) : (
              <table className='w-full text-sm'>
                <thead>
                  <tr className='border-b text-xs'>
                    <th className='px-2 py-2 text-left'>{t('生效时间')}</th>
                    <th className='px-2 py-2 text-left'>{t('模式')}</th>
                    <th className='px-2 py-2 text-right'>{t('进价')}</th>
                    <th className='px-2 py-2 text-left'>{t('备注')}</th>
                    <th className='px-2 py-2 text-left'>{t('留档时间')}</th>
                    <th className='px-2 py-2 text-right'>{t('操作')}</th>
                  </tr>
                </thead>
                <tbody className='divide-y'>
                  {historyItems.map((item) => (
                    <tr key={item.id}>
                      <td className='text-muted-foreground px-2 py-2 text-xs'>
                        {formatTimestamp(item.effective_time)}
                      </td>
                      <td className='px-2 py-2'>
                        {item.cost_mode === 'price'
                          ? t('绝对单价')
                          : t('官方价折扣')}
                      </td>
                      <td className='px-2 py-2 text-right'>
                        {item.cost_mode === 'price'
                          ? `$${item.input_price} / $${item.output_price}`
                          : item.cost_ratio}
                      </td>
                      <td className='text-muted-foreground px-2 py-2'>
                        {item.remark}
                      </td>
                      <td className='text-muted-foreground px-2 py-2 text-xs'>
                        {formatTimestamp(item.created_time)}
                      </td>
                      <td className='px-2 py-2 text-right'>
                        <button
                          onClick={() => openHistoryEdit(item)}
                          className='mr-3 text-xs hover:underline'
                        >
                          {t('编辑')}
                        </button>
                        <button
                          onClick={() => void removeHistory(item.id)}
                          className='text-destructive text-xs hover:underline'
                        >
                          {t('删除')}
                        </button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
          </div>
        </div>
      )}

      {/* 历史快照编辑弹层：只改审计记录 */}
      {editingHistory && (
        <div className='fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4'>
          <div className='bg-card w-full max-w-lg rounded-xl border p-4 shadow-xl'>
            <div className='mb-1 font-semibold'>{t('编辑进价历史')}</div>
            <div className='text-muted-foreground mb-1 text-xs'>
              {channelLabel(editingHistory.channel_id)} ·{' '}
              {editingHistory.model_name}
            </div>
            <p className='text-muted-foreground mb-3 text-xs'>
              {t(
                '只修正这条历史快照，不影响当前生效进价，也不改变报表成本；如需调整现价请用列表里的「编辑」。'
              )}
            </p>
            <div className='grid gap-3'>
              <label className='grid gap-1 text-sm'>
                <span>{t('生效时间')}</span>
                <input
                  type='datetime-local'
                  value={editHistoryEffective}
                  onChange={(e) => setEditHistoryEffective(e.target.value)}
                  className='bg-background rounded-md border px-2 py-1.5 text-sm'
                />
              </label>
              <label className='grid gap-1 text-sm'>
                <span>{t('模式')}</span>
                <select
                  value={editHistoryMode}
                  onChange={(e) =>
                    setEditHistoryMode(e.target.value as CostMode)
                  }
                  className='bg-background rounded-md border px-2 py-1.5 text-sm'
                >
                  <option value='ratio'>{t('官方价折扣')}</option>
                  <option value='price'>{t('绝对单价')}</option>
                </select>
              </label>
              {editHistoryMode === 'ratio' ? (
                <label className='grid gap-1 text-sm'>
                  <span>{t('进价折扣')}</span>
                  <input
                    type='number'
                    min='0'
                    step='0.01'
                    value={editHistoryRatio}
                    onChange={(e) => setEditHistoryRatio(e.target.value)}
                    className='bg-background rounded-md border px-2 py-1.5 text-sm'
                  />
                </label>
              ) : (
                <div className='grid grid-cols-2 gap-3'>
                  <label className='grid gap-1 text-sm'>
                    <span>{t('输入单价')}</span>
                    <input
                      type='number'
                      min='0'
                      step='0.000001'
                      value={editHistoryInput}
                      onChange={(e) => setEditHistoryInput(e.target.value)}
                      className='bg-background rounded-md border px-2 py-1.5 text-sm'
                    />
                  </label>
                  <label className='grid gap-1 text-sm'>
                    <span>{t('输出单价')}</span>
                    <input
                      type='number'
                      min='0'
                      step='0.000001'
                      value={editHistoryOutput}
                      onChange={(e) => setEditHistoryOutput(e.target.value)}
                      className='bg-background rounded-md border px-2 py-1.5 text-sm'
                    />
                  </label>
                </div>
              )}
              <label className='grid gap-1 text-sm'>
                <span>{t('备注')}</span>
                <input
                  value={editHistoryRemark}
                  onChange={(e) => setEditHistoryRemark(e.target.value)}
                  className='bg-background rounded-md border px-2 py-1.5 text-sm'
                />
              </label>
            </div>
            {editHistoryMessage && (
              <p className='text-destructive mt-3 text-xs'>
                {editHistoryMessage}
              </p>
            )}
            <div className='mt-4 flex justify-end gap-2'>
              <button
                onClick={() => setEditingHistory(null)}
                className='hover:bg-muted rounded-md border px-3 py-1.5 text-sm'
              >
                {t('取消')}
              </button>
              <button
                onClick={() => void saveHistoryEdit()}
                disabled={editHistorySaving}
                className='bg-primary text-primary-foreground rounded-md px-3 py-1.5 text-sm disabled:opacity-50'
              >
                {editHistorySaving ? t('保存中...') : t('保存')}
              </button>
            </div>
          </div>
        </div>
      )}
    </Main>
  )
}
