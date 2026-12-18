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
import { useEffect, useMemo, useState } from 'react'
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
  recomputeGrossMarginMonth,
  searchUsersByKeyword,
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

// 明细表每页条数。ai 版是前端分页，这里固定 50 条一页。
const PAGE_SIZE = 50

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

export function ChannelMargin() {
  const { t } = useTranslation()
  const { models } = usePricingData()

  const [month, setMonth] = useState(() => monthOffset(new Date(), -1))
  const [months, setMonths] = useState<GrossMarginMonthMeta[]>([])
  const [recomputing, setRecomputing] = useState(false)
  const [recomputeMessage, setRecomputeMessage] = useState('')
  const [filterChannel, setFilterChannel] = useState('')
  const [dimension, setDimension] =
    useState<GrossMarginDimension>('channel_user')
  const [report, setReport] = useState<GrossMarginReport | null>(null)
  const [reportLoading, setReportLoading] = useState(false)
  const [reportError, setReportError] = useState('')

  // 用户过滤：输入框既接受 ID 也接受用户名，回车后解析成 ID 再查。
  const [filterUserInput, setFilterUserInput] = useState('')
  const [filterUserId, setFilterUserId] = useState<number | undefined>()
  const [filterUserName, setFilterUserName] = useState('')
  const [userFilterMessage, setUserFilterMessage] = useState('')

  // 排除用户：点按钮弹出面板，回车把 ID / 用户名加进名单。
  const [excludeIds, setExcludeIds] = useState<number[]>([])
  const [excludeNames, setExcludeNames] = useState<Record<number, string>>({})
  const [excludeOpen, setExcludeOpen] = useState(false)
  const [excludeInput, setExcludeInput] = useState('')
  const [excludeMessage, setExcludeMessage] = useState('')

  const [filterModel, setFilterModel] = useState('')
  const [page, setPage] = useState(1)

  const [costs, setCosts] = useState<ChannelModelCost[]>([])
  const [costsLoading, setCostsLoading] = useState(false)
  const [channelOptions, setChannelOptions] = useState<
    { id: number; name: string }[]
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

  // 新增/编辑表单
  const [channelId, setChannelId] = useState('')
  const [modelName, setModelName] = useState('')
  const [mode, setMode] = useState<CostMode>('ratio')
  const [ratio, setRatio] = useState('')
  const [inputPrice, setInputPrice] = useState('')
  const [outputPrice, setOutputPrice] = useState('')
  const [remark, setRemark] = useState('')
  const [saving, setSaving] = useState(false)
  const [formMessage, setFormMessage] = useState('')

  const excludeKey = excludeIds.join(',')

  async function loadReport(
    currentMonth: string = month,
    channel: string = filterChannel,
    userId: number | undefined = filterUserId,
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
          { userId, dimension: dim, excludeUserIds: exclude }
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
  }, [month, filterChannel, filterUserId, dimension, excludeKey])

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
    if (!filterModel) return items
    return items.filter((item) => item.model_name === filterModel)
  }, [report, filterModel])

  const totalPages = Math.max(1, Math.ceil(filteredItems.length / PAGE_SIZE))
  const currentPage = Math.min(page, totalPages)
  const pageItems = filteredItems.slice(
    (currentPage - 1) * PAGE_SIZE,
    currentPage * PAGE_SIZE
  )

  // 把「ID 或用户名」解析成 ID：纯数字直接用，否则走一次用户搜索。
  async function resolveUser(raw: string): Promise<{
    id: number
    username: string
  }> {
    const trimmed = raw.trim()
    if (!trimmed) throw new Error(t('请输入用户 ID 或用户名'))
    const asNumber = Number(trimmed)
    if (Number.isFinite(asNumber) && asNumber > 0) {
      return { id: Math.floor(asNumber), username: '' }
    }
    const hits = await searchUsersByKeyword(trimmed)
    if (hits.length === 0) throw new Error(t('没有找到这个用户'))
    return hits[0]
  }

  async function commitUserFilter() {
    setUserFilterMessage('')
    try {
      const user = await resolveUser(filterUserInput)
      setFilterUserId(user.id)
      setFilterUserName(user.username)
      if (user.username) setFilterUserInput(user.username)
    } catch (e) {
      setUserFilterMessage(e instanceof Error ? e.message : String(e))
    }
  }

  function clearUserFilter() {
    setFilterUserInput('')
    setFilterUserId(undefined)
    setFilterUserName('')
    setUserFilterMessage('')
  }

  async function addExcludedUser() {
    setExcludeMessage('')
    try {
      const user = await resolveUser(excludeInput)
      if (user.id === filterUserId) {
        setExcludeMessage(t('不能排除当前正在筛选的用户'))
        return
      }
      setExcludeIds((prev) =>
        prev.includes(user.id) ? prev : [...prev, user.id]
      )
      setExcludeNames((prev) => ({
        ...prev,
        [user.id]: user.username || prev[user.id] || '',
      }))
      setExcludeInput('')
    } catch (e) {
      setExcludeMessage(e instanceof Error ? e.message : String(e))
    }
  }

  function removeExcludedUser(id: number) {
    setExcludeIds((prev) => prev.filter((item) => item !== id))
  }

  async function handleRecompute() {
    if (
      !window.confirm(
        t('确认重算 {{month}} 的毛利明细？跑批在后台进行，完成前页面显示旧数据。', {
          month,
        })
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
      `${item.channel_id} ${item.channel_name || ''}`.trim(),
      item.user_id > 0 ? `${item.user_id} ${item.username || ''}`.trim() : '—',
      item.model_name,
      segmentText(item.segment_start, item.segment_end),
      String(item.requests),
      usd(item.list_quota),
      item.list_quota > 0 ? item.discount_ratio.toFixed(2) : '—',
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
      t('模式'),
      t('进价'),
      t('备注'),
      t('更新时间'),
    ]
    const rows = costs.map((item) => [
      `${item.channel_id} ${channelNameById.get(item.channel_id) ?? ''}`.trim(),
      item.model_name,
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
    setHistoryTarget({ channelId: item.channel_id, modelName: item.model_name })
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

  async function handleSave() {
    const parsedChannel = Number(channelId)
    if (!parsedChannel || !modelName.trim()) {
      setFormMessage(t('渠道 ID 和模型名必填，模型名填 * 表示该渠道全部模型'))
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
      })
      setFormMessage(t('已保存'))
      setModelName('')
      setRatio('')
      setInputPrice('')
      setOutputPrice('')
      setRemark('')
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
    setFormMessage('')
  }

  // 渠道 + 用户 + 模型/时间段/请求/官方原价/折扣/进价折扣/实收/成本/毛利/毛利率
  const columnCount =
    (dimension !== 'user' ? 1 : 0) +
    (dimension !== 'channel' ? 1 : 0) +
    10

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
            <select
              value={filterChannel}
              onChange={(e) => setFilterChannel(e.target.value)}
              className='bg-background rounded-md border px-2 py-1.5 text-sm'
            >
              <option value=''>{t('全部渠道')}</option>
              {channelOptions.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.id} {c.name}
                </option>
              ))}
            </select>

            {/* 用户搜索：ID 或用户名，回车生效 */}
            <div className='relative'>
              <input
                value={filterUserInput}
                onChange={(e) => setFilterUserInput(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') void commitUserFilter()
                }}
                placeholder={t('搜索用户 ID 或用户名')}
                className='bg-background w-44 rounded-md border px-2 py-1.5 text-sm'
              />
              {filterUserId !== undefined && (
                <button
                  onClick={clearUserFilter}
                  className='text-muted-foreground hover:text-foreground absolute top-1/2 right-2 -translate-y-1/2 text-xs'
                  title={t('清除用户筛选')}
                >
                  ×
                </button>
              )}
            </div>
            {filterUserId !== undefined && (
              <span className='bg-muted rounded-md px-2 py-1 text-xs'>
                {t('当前用户')}：{filterUserId}
                {filterUserName ? ` ${filterUserName}` : ''}
              </span>
            )}
            {userFilterMessage && (
              <span className='text-destructive text-xs'>{userFilterMessage}</span>
            )}

            {/* 排除用户 */}
            <div className='relative'>
              <button
                onClick={() => setExcludeOpen((v) => !v)}
                className={`rounded-md border px-3 py-1.5 text-sm ${
                  excludeIds.length > 0
                    ? 'border-amber-500/60 text-amber-700'
                    : 'hover:bg-muted'
                }`}
              >
                {t('排除用户')} ({excludeIds.length})
              </button>
              {excludeOpen && (
                <div className='bg-card absolute left-0 z-20 mt-1 w-72 rounded-lg border p-3 shadow-lg'>
                  <div className='mb-2 flex items-center gap-2'>
                    <input
                      value={excludeInput}
                      onChange={(e) => setExcludeInput(e.target.value)}
                      onKeyDown={(e) => {
                        if (e.key === 'Enter') void addExcludedUser()
                      }}
                      placeholder={t('输入用户 ID 或用户名后回车')}
                      className='bg-background w-full rounded-md border px-2 py-1.5 text-sm'
                    />
                  </div>
                  {excludeMessage && (
                    <p className='text-destructive mb-2 text-xs'>
                      {excludeMessage}
                    </p>
                  )}
                  <div className='flex flex-wrap gap-1'>
                    {excludeIds.map((id) => (
                      <span
                        key={id}
                        className='bg-muted flex items-center gap-1 rounded-md px-2 py-1 text-xs'
                      >
                        {id}
                        {excludeNames[id] ? ` ${excludeNames[id]}` : ''}
                        <button
                          onClick={() => removeExcludedUser(id)}
                          className='text-muted-foreground hover:text-destructive'
                        >
                          ×
                        </button>
                      </span>
                    ))}
                    {excludeIds.length === 0 && (
                      <span className='text-muted-foreground text-xs'>
                        {t('还没有排除任何用户')}
                      </span>
                    )}
                  </div>
                  <p className='text-muted-foreground mt-2 text-[11px]'>
                    {t('被排除的用户不进行，也不计入上方汇总。')}
                  </p>
                </div>
              )}
            </div>

            <select
              value={filterModel}
              onChange={(e) => {
                setFilterModel(e.target.value)
                setPage(1)
              }}
              className='bg-background rounded-md border px-2 py-1.5 text-sm'
            >
              <option value=''>{t('全部模型')}</option>
              {reportModelOptions.map((name) => (
                <option key={name} value={name}>
                  {name}
                </option>
              ))}
            </select>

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
              {t('每月 1 日 05:00 自动跑批上一个自然月，跑批期间不影响线上业务')}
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
                            {row.channel_id} {row.channel_name || ''}
                          </td>
                        )}
                        {dimension !== 'channel' && (
                          <td className='px-3 py-2'>
                            {row.user_id > 0
                              ? `${row.user_id} ${row.username || ''}`
                              : '—'}
                          </td>
                        )}
                        <td className='px-3 py-2'>{row.model_name}</td>
                        <td className='text-muted-foreground px-3 py-2 whitespace-nowrap text-xs'>
                          {segmentText(row.segment_start, row.segment_end)}
                        </td>
                        <td className='px-3 py-2 text-right'>{row.requests}</td>
                        <td className='px-3 py-2 text-right'>
                          {usd(row.list_quota)}
                        </td>
                        <td className='px-3 py-2 text-right'>
                          {row.list_quota > 0
                            ? row.discount_ratio.toFixed(2)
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

          <div className='mb-2 flex flex-wrap items-center justify-between gap-2'>
            <h2 className='font-semibold'>{t('渠道进价配置')}</h2>
            <div className='flex items-center gap-3'>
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
                  <th className='px-3 py-2 text-left'>{t('模式')}</th>
                  <th className='px-3 py-2 text-right'>{t('进价')}</th>
                  <th className='px-3 py-2 text-left'>{t('备注')}</th>
                  <th className='px-3 py-2 text-left'>{t('更新时间')}</th>
                  <th className='px-3 py-2 text-right'>{t('操作')}</th>
                </tr>
              </thead>
              <tbody className='divide-y'>
                {costs.map((item) => (
                  <tr key={`${item.channel_id}-${item.model_name}`}>
                    <td className='px-3 py-2'>
                      {item.channel_id}{' '}
                      {channelNameById.get(item.channel_id) ?? ''}
                    </td>
                    <td className='px-3 py-2'>{item.model_name}</td>
                    <td className='px-3 py-2'>
                      {item.cost_mode === 'price' ? t('绝对单价') : t('官方价折扣')}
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
                        className='hover:underline mr-3 text-xs'
                      >
                        {t('编辑')}
                      </button>
                      <button
                        onClick={() => void openHistory(item)}
                        className='hover:underline mr-3 text-xs'
                      >
                        {t('历史')}
                      </button>
                      <button
                        onClick={() => void handleDelete(item)}
                        className='hover:underline text-destructive text-xs'
                      >
                        {t('删除')}
                      </button>
                    </td>
                  </tr>
                ))}
                {costs.length === 0 && !costsLoading && (
                  <tr>
                    <td
                      colSpan={7}
                      className='text-muted-foreground py-8 text-center'
                    >
                      {t('还没有配置进价')}
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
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
                      {c.id} {c.name}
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
                <div className='text-muted-foreground mb-1'>{t('计费模式')}</div>
                <select
                  value={mode}
                  onChange={(e) => setMode(e.target.value as CostMode)}
                  className='bg-background w-full rounded-md border px-2 py-1.5 text-sm'
                >
                  <option value='ratio'>{t('按官方价打折')}</option>
                  <option value='price'>{t('按绝对单价')}</option>
                </select>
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
              <label className='text-xs md:col-span-3'>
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
                  {historyTarget.channelId} {channelNameById.get(historyTarget.channelId) ?? ''}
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
                        {item.cost_mode === 'price' ? t('绝对单价') : t('官方价折扣')}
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
                          onClick={() => void removeHistory(item.id)}
                          className='hover:underline text-destructive text-xs'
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
    </Main>
  )
}
