import { Info } from 'lucide-react'
import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { Main } from '@/components/layout'
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { generateAffiliateLink } from '@/features/wallet/lib'
import { useAuthStore } from '@/stores/auth-store'

import {
  getAffiliateCustomerDiscounts,
  getAffiliateCustomerUsage,
  getAffiliateCustomers,
  getAffiliateSummary,
  setAffiliateCustomerLowBalanceReminder,
} from './api'
import type {
  AffiliateCustomer,
  AffiliateDiscount,
  AffiliateModelUsage,
  AffiliateSummary,
} from './api'

// 站内 quota 与金额的换算基准，与后端 QuotaPerUnit 一致。
const QUOTA_PER_UNIT = 500000
const PAGE_SIZE = 20

function money(quota: number): string {
  return `¥${(quota / QUOTA_PER_UNIT).toFixed(2)}`
}

// 0.069 -> 6.9，0.25 -> 25；用于提成公式提示。
function percentText(ratio: number): string {
  return String(Number((ratio * 100).toFixed(2)))
}

function monthKey(d: Date): string {
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}`
}

function timeText(ts: number): string {
  if (!ts) return '—'
  const d = new Date(ts * 1000)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

// 折扣倍率转展示文案：0.9 -> 9折，0.85 -> 8.5折，0 -> 免费。
function discountText(ratio: number): string {
  if (ratio <= 0) return '免费'
  const fold = Math.round(ratio * 100) / 10
  return `${fold}折`
}

function modelLabel(name: string): string {
  return name === '*' ? '全部模型' : name
}

function statusText(status: number): string {
  if (status === 1) return '正常'
  if (status === 2) return '已禁用'
  return '未知'
}

export function MyCustomers() {
  const { t } = useTranslation()
  const affCode = useAuthStore((s) => s.auth.user?.aff_code || '')
  const inviteLink = useMemo(
    () => (affCode ? generateAffiliateLink(affCode) : ''),
    [affCode]
  )

  const now = new Date()
  const lastMonth = new Date(now.getFullYear(), now.getMonth() - 1, 1)
  const monthOptions = useMemo(
    () => [monthKey(now), monthKey(lastMonth)],
    [
      now.getFullYear(),
      now.getMonth(),
      lastMonth.getFullYear(),
      lastMonth.getMonth(),
    ]
  )

  const [month, setMonth] = useState(monthOptions[0])
  const [page, setPage] = useState(1)
  const [total, setTotal] = useState(0)
  const [customers, setCustomers] = useState<AffiliateCustomer[]>([])
  const [summary, setSummary] = useState<AffiliateSummary | null>(null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')

  const [usageOpen, setUsageOpen] = useState(false)
  const [usageTarget, setUsageTarget] = useState<AffiliateCustomer | null>(null)
  const [usage, setUsage] = useState<AffiliateModelUsage[]>([])
  const [usageLoading, setUsageLoading] = useState(false)
  const [usageError, setUsageError] = useState('')

  const [discountOpen, setDiscountOpen] = useState(false)
  const [discountTarget, setDiscountTarget] =
    useState<AffiliateCustomer | null>(null)
  const [discounts, setDiscounts] = useState<AffiliateDiscount[]>([])
  const [discountLoading, setDiscountLoading] = useState(false)
  const [discountError, setDiscountError] = useState('')

  const [reminderOpen, setReminderOpen] = useState(false)
  const [reminderTarget, setReminderTarget] =
    useState<AffiliateCustomer | null>(null)
  const [reminderEnabled, setReminderEnabled] = useState(false)
  const [reminderThreshold, setReminderThreshold] = useState('10')
  const [reminderSaving, setReminderSaving] = useState(false)
  const [reminderError, setReminderError] = useState('')

  const totalPages = Math.max(1, Math.ceil(total / PAGE_SIZE))

  const load = async (nextPage: number, nextMonth: string) => {
    setLoading(true)
    setError('')
    try {
      const [pageRes, summaryRes] = await Promise.all([
        getAffiliateCustomers(nextPage, PAGE_SIZE, nextMonth),
        getAffiliateSummary(nextMonth),
      ])
      setCustomers(pageRes.items ?? [])
      setTotal(pageRes.total ?? 0)
      setSummary(summaryRes)
    } catch (e: any) {
      setError(e?.message || String(e))
      setCustomers([])
      setTotal(0)
      setSummary(null)
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => {
    void load(page, month)
  }, [page, month])

  const openDiscounts = async (row: AffiliateCustomer) => {
    setDiscountTarget(row)
    setDiscountOpen(true)
    setDiscounts([])
    setDiscountError('')
    setDiscountLoading(true)
    try {
      setDiscounts(await getAffiliateCustomerDiscounts(row.user_id))
    } catch (e: any) {
      setDiscountError(e?.message || String(e))
    } finally {
      setDiscountLoading(false)
    }
  }

  const openUsage = async (row: AffiliateCustomer) => {
    setUsageTarget(row)
    setUsageOpen(true)
    setUsage([])
    setUsageError('')
    setUsageLoading(true)
    try {
      setUsage(await getAffiliateCustomerUsage(row.user_id, month))
    } catch (e: any) {
      setUsageError(e?.message || String(e))
    } finally {
      setUsageLoading(false)
    }
  }

  const openReminder = (row: AffiliateCustomer) => {
    setReminderTarget(row)
    setReminderEnabled(row.low_balance_reminder_threshold > 0)
    setReminderThreshold(
      row.low_balance_reminder_threshold > 0
        ? (row.low_balance_reminder_threshold / QUOTA_PER_UNIT).toFixed(2)
        : '10'
    )
    setReminderError('')
    setReminderOpen(true)
  }

  const saveReminder = async () => {
    if (!reminderTarget) return
    const threshold = Number(reminderThreshold)
    if (reminderEnabled && (!Number.isFinite(threshold) || threshold <= 0)) {
      setReminderError(t('请输入大于 0 的提醒金额'))
      return
    }
    setReminderSaving(true)
    setReminderError('')
    try {
      await setAffiliateCustomerLowBalanceReminder(
        reminderTarget.user_id,
        reminderEnabled,
        reminderEnabled ? threshold : 0
      )
      setReminderOpen(false)
      await load(page, month)
    } catch (e: any) {
      setReminderError(e?.message || String(e))
    } finally {
      setReminderSaving(false)
    }
  }

  const commissionRate = summary?.commission_rate ?? 0.25
  const commissionTaxRate = summary?.commission_tax_rate ?? 0.069
  const commissionHint = t(
    '提成 = 被推荐用户毛利 × {{rate}}% × (1 - {{tax}}%)；其中 {{rate}}% 为提成比例，{{tax}}% 为税费成本。仅统计已配置进价的模型，未配置进价的模型不计入毛利，也不计提成。',
    {
      rate: percentText(commissionRate),
      tax: percentText(commissionTaxRate),
    }
  )

  return (
    <Main>
      {/* Main 自带 overflow-hidden，页面必须在内部提供滚动容器，否则标题会被裁切、内容超出后滚轮无效 */}
      <div className='min-h-0 flex-1 overflow-y-auto px-4 py-6'>
        <div className='mx-auto w-full max-w-6xl space-y-4'>
          <div>
            <h2 className='text-xl font-semibold'>{t('我的客户')}</h2>
            <p className='text-muted-foreground mt-1 text-sm'>
              {t(
                '通过你的邀请码注册的用户。展示余额与所选月份的分模型消费，可设置余额不足邮件提醒。'
              )}
            </p>
          </div>

          <div className='bg-muted/40 flex flex-wrap items-center gap-2 rounded-lg border p-3'>
            <span className='text-sm'>
              {t('我的邀请码')}
              <span className='ml-2 font-mono font-semibold'>
                {affCode || '—'}
              </span>
            </span>
            {inviteLink && (
              <CopyButton
                value={inviteLink}
                variant='outline'
                className='h-8 px-2 text-xs'
                iconClassName='size-3.5'
                tooltip={t('复制注册链接')}
                aria-label={t('复制注册链接')}
              />
            )}
            <span className='text-muted-foreground text-xs'>
              {t('对方通过该链接注册后，会自动出现在下面的客户列表')}
            </span>
          </div>

          <div className='flex flex-wrap items-center gap-2'>
            <label className='text-sm'>{t('月份')}</label>
            <select
              className='bg-background rounded-md border px-2 py-1 text-sm'
              value={month}
              onChange={(e) => {
                setMonth(e.target.value)
                setPage(1)
              }}
            >
              {monthOptions.map((m) => (
                <option key={m} value={m}>
                  {m}
                </option>
              ))}
            </select>
            <button
              className='hover:bg-muted rounded-md border px-3 py-1 text-sm disabled:opacity-50'
              onClick={() => void load(page, month)}
              disabled={loading}
            >
              {t('刷新')}
            </button>
            {error && <span className='text-sm text-red-600'>{error}</span>}
          </div>

          <div className='grid grid-cols-2 gap-3 md:grid-cols-5'>
            <div className='rounded-lg border p-3'>
              <div className='text-muted-foreground text-xs'>{t('客户数')}</div>
              <div className='mt-1 text-lg font-semibold'>
                {summary?.total_customers ?? total}
              </div>
            </div>
            <div className='rounded-lg border p-3'>
              <div className='text-muted-foreground text-xs'>
                {t('本月消费')}
              </div>
              <div className='mt-1 text-lg font-semibold'>
                {money(summary?.month_quota ?? 0)}
              </div>
            </div>
            <div className='rounded-lg border p-3'>
              <div className='text-muted-foreground text-xs'>
                {t('本月请求')}
              </div>
              <div className='mt-1 text-lg font-semibold'>
                {summary?.month_requests ?? 0}
              </div>
            </div>
            <div className='rounded-lg border p-3'>
              <div className='text-muted-foreground text-xs'>
                {t('本月有消费客户')}
              </div>
              <div className='mt-1 text-lg font-semibold'>
                {summary?.active_customers ?? 0}
              </div>
            </div>
            <div className='rounded-lg border p-3'>
              <div className='text-muted-foreground flex items-center gap-1 text-xs'>
                {t('本月提成')}
                <TooltipProvider delay={100}>
                  <Tooltip>
                    <TooltipTrigger className='inline-flex shrink-0 rounded-full focus-visible:ring-2 focus-visible:outline-none'>
                      <Info className='size-3.5' aria-hidden='true' />
                    </TooltipTrigger>
                    <TooltipContent className='max-w-80'>
                      {commissionHint}
                    </TooltipContent>
                  </Tooltip>
                </TooltipProvider>
              </div>
              <div className='mt-1 text-lg font-semibold'>
                {money(summary?.month_commission_quota ?? 0)}
              </div>
            </div>
          </div>

          {!loading && total === 0 && (
            <div className='rounded-lg border border-dashed p-6 text-center'>
              <div className='text-sm font-medium'>{t('还没有客户')}</div>
              <div className='text-muted-foreground mt-1 text-xs'>
                {t(
                  '把你的邀请码发给对方，注册时填写；或直接用上面的注册链接打开，注册成功后即会出现在这里'
                )}
              </div>
            </div>
          )}

          {total > 0 && (
            <>
              {/* 宽屏表格 */}
              <div className='hidden overflow-x-auto rounded-lg border md:block'>
                <table className='w-full min-w-[1100px] text-sm'>
                  <thead className='bg-muted/50'>
                    <tr className='text-left'>
                      <th className='px-3 py-2 whitespace-nowrap'>
                        {t('客户')}
                      </th>
                      <th className='px-3 py-2 whitespace-nowrap'>
                        {t('余额')}
                      </th>
                      <th className='px-3 py-2 whitespace-nowrap'>
                        {t('余额提醒')}
                      </th>
                      <th className='px-3 py-2 whitespace-nowrap'>
                        {t('本月请求')}
                      </th>
                      <th className='px-3 py-2 whitespace-nowrap'>
                        {t('本月消费')}
                      </th>
                      <th className='px-3 py-2 whitespace-nowrap'>
                        {t('本月提成')}
                      </th>
                      <th className='px-3 py-2 whitespace-nowrap'>
                        {t('折扣')}
                      </th>
                      <th className='px-3 py-2 whitespace-nowrap'>
                        {t('最近活跃')}
                      </th>
                      <th className='px-3 py-2 whitespace-nowrap'>
                        {t('注册时间')}
                      </th>
                      <th className='px-3 py-2 whitespace-nowrap'>
                        {t('状态')}
                      </th>
                      <th className='px-3 py-2 whitespace-nowrap'>
                        {t('操作')}
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {loading && (
                      <tr>
                        <td className='px-3 py-6 text-center' colSpan={11}>
                          {t('加载中...')}
                        </td>
                      </tr>
                    )}
                    {!loading &&
                      customers.map((c) => (
                        <tr key={c.user_id} className='border-t'>
                          <td className='px-3 py-2'>
                            <div className='font-medium'>
                              {c.display_name || c.username}
                            </div>
                            <div className='text-muted-foreground text-xs'>
                              @{c.username} · #{c.user_id}
                            </div>
                          </td>
                          <td className='px-3 py-2 whitespace-nowrap'>
                            {money(c.quota)}
                          </td>
                          <td className='px-3 py-2 whitespace-nowrap'>
                            <button
                              className='hover:bg-muted rounded-md border px-2 py-1 text-xs'
                              onClick={() => openReminder(c)}
                            >
                              {c.low_balance_reminder_threshold > 0
                                ? `${money(c.low_balance_reminder_threshold)} · ${t('修改')}`
                                : t('设置')}
                            </button>
                          </td>
                          <td className='px-3 py-2 whitespace-nowrap'>
                            {c.month_requests}
                          </td>
                          <td className='px-3 py-2 whitespace-nowrap'>
                            {money(c.month_quota)}
                          </td>
                          <td className='px-3 py-2 font-medium whitespace-nowrap'>
                            {money(c.month_commission_quota)}
                          </td>
                          <td className='px-3 py-2 whitespace-nowrap'>
                            {c.discount_count > 0 ? (
                              <button
                                className='hover:bg-muted rounded-md border px-2 py-1 text-xs'
                                onClick={() => void openDiscounts(c)}
                              >
                                {t('{{count}} 项 · 最低 {{rate}}', {
                                  count: c.discount_count,
                                  rate: discountText(c.min_discount_ratio),
                                })}
                              </button>
                            ) : (
                              <span className='text-muted-foreground'>—</span>
                            )}
                          </td>
                          <td className='px-3 py-2 whitespace-nowrap'>
                            {timeText(c.last_active_at)}
                          </td>
                          <td className='px-3 py-2 whitespace-nowrap'>
                            {timeText(c.created_at)}
                          </td>
                          <td className='px-3 py-2 whitespace-nowrap'>
                            {statusText(c.status)}
                          </td>
                          <td className='px-3 py-2 whitespace-nowrap'>
                            <button
                              className='hover:bg-muted rounded-md border px-2 py-1 text-xs'
                              onClick={() => void openUsage(c)}
                            >
                              {t('模型消费')}
                            </button>
                          </td>
                        </tr>
                      ))}
                  </tbody>
                </table>
              </div>

              {/* 窄屏卡片列表 */}
              <div className='space-y-3 md:hidden'>
                {loading && (
                  <div className='text-muted-foreground py-6 text-center text-sm'>
                    {t('加载中...')}
                  </div>
                )}
                {!loading &&
                  customers.map((c) => (
                    <div key={c.user_id} className='rounded-lg border p-3'>
                      <div className='flex items-start justify-between gap-2'>
                        <div className='min-w-0'>
                          <div className='truncate font-medium'>
                            {c.display_name || c.username}
                          </div>
                          <div className='text-muted-foreground truncate text-xs'>
                            @{c.username} · #{c.user_id}
                          </div>
                        </div>
                        <span className='text-muted-foreground shrink-0 text-xs'>
                          {statusText(c.status)}
                        </span>
                      </div>
                      <div className='mt-3 grid grid-cols-2 gap-2 text-xs'>
                        <div>
                          <div className='text-muted-foreground'>
                            {t('余额')}
                          </div>
                          <div className='mt-0.5 font-semibold'>
                            {money(c.quota)}
                          </div>
                        </div>
                        <div>
                          <div className='text-muted-foreground'>
                            {t('本月消费')}
                          </div>
                          <div className='mt-0.5 font-semibold'>
                            {money(c.month_quota)}
                          </div>
                        </div>
                        <div>
                          <div className='text-muted-foreground'>
                            {t('本月请求')}
                          </div>
                          <div className='mt-0.5 font-semibold'>
                            {c.month_requests}
                          </div>
                        </div>
                        <div>
                          <div className='text-muted-foreground'>
                            {t('本月提成')}
                          </div>
                          <div className='mt-0.5 font-semibold'>
                            {money(c.month_commission_quota)}
                          </div>
                        </div>
                      </div>
                      <div className='mt-1 text-xs'>
                        {t('余额提醒')}：
                        {c.low_balance_reminder_threshold > 0
                          ? money(c.low_balance_reminder_threshold)
                          : t('未设置')}
                      </div>
                      <div className='text-muted-foreground mt-2 text-xs'>
                        {t('最近活跃')}：{timeText(c.last_active_at)} ·{' '}
                        {t('注册')}：{timeText(c.created_at)}
                      </div>
                      <div className='mt-1 text-xs'>
                        {t('折扣')}：
                        {c.discount_count > 0
                          ? t('{{count}} 项 · 最低 {{rate}}', {
                              count: c.discount_count,
                              rate: discountText(c.min_discount_ratio),
                            })
                          : t('无')}
                      </div>
                      <div className='mt-2 flex gap-2'>
                        <button
                          className='hover:bg-muted rounded-md border px-2 py-1 text-xs'
                          onClick={() => void openUsage(c)}
                        >
                          {t('模型消费')}
                        </button>
                        <button
                          className='hover:bg-muted rounded-md border px-2 py-1 text-xs'
                          onClick={() => openReminder(c)}
                        >
                          {c.low_balance_reminder_threshold > 0
                            ? t('修改余额提醒')
                            : t('设置余额提醒')}
                        </button>
                        {c.discount_count > 0 && (
                          <button
                            className='hover:bg-muted rounded-md border px-2 py-1 text-xs'
                            onClick={() => void openDiscounts(c)}
                          >
                            {t('折扣明细')}
                          </button>
                        )}
                      </div>
                    </div>
                  ))}
              </div>

              <div className='flex items-center gap-2 text-sm'>
                <button
                  className='hover:bg-muted rounded-md border px-2 py-1 disabled:opacity-40'
                  onClick={() => setPage((p) => Math.max(1, p - 1))}
                  disabled={page <= 1}
                >
                  {t('上一页')}
                </button>
                <span>
                  {t('第 {{page}} / {{total}} 页 · 共 {{count}} 条', {
                    page,
                    total: totalPages,
                    count: total,
                  })}
                </span>
                <button
                  className='hover:bg-muted rounded-md border px-2 py-1 disabled:opacity-40'
                  onClick={() => setPage((p) => Math.min(totalPages, p + 1))}
                  disabled={page >= totalPages}
                >
                  {t('下一页')}
                </button>
              </div>
            </>
          )}
        </div>

        {usageOpen && usageTarget && (
          <div className='fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4'>
            <div className='bg-background max-h-[80vh] w-full max-w-2xl overflow-auto rounded-lg border p-4 shadow-xl'>
              <div className='mb-3 flex items-center justify-between'>
                <div>
                  <div className='text-lg font-semibold'>
                    {usageTarget.display_name || usageTarget.username} · {month}
                  </div>
                  <div className='text-muted-foreground text-xs'>
                    {t('按模型统计的当月请求与消费')}
                  </div>
                </div>
                <button
                  className='hover:bg-muted rounded-md border px-2 py-1 text-sm'
                  onClick={() => setUsageOpen(false)}
                >
                  {t('关闭')}
                </button>
              </div>
              {usageLoading && (
                <div className='py-6 text-center text-sm'>{t('加载中...')}</div>
              )}
              {usageError && (
                <div className='text-sm text-red-600'>{usageError}</div>
              )}
              {!usageLoading && !usageError && (
                <div className='overflow-x-auto'>
                  <table className='w-full min-w-[560px] text-sm'>
                    <thead className='bg-muted/50'>
                      <tr className='text-left'>
                        <th className='px-2 py-2'>{t('模型')}</th>
                        <th className='px-2 py-2 whitespace-nowrap'>
                          {t('请求')}
                        </th>
                        <th className='px-2 py-2 whitespace-nowrap'>
                          {t('消费')}
                        </th>
                        <th className='px-2 py-2 whitespace-nowrap'>
                          {t('输入 Token')}
                        </th>
                        <th className='px-2 py-2 whitespace-nowrap'>
                          {t('输出 Token')}
                        </th>
                      </tr>
                    </thead>
                    <tbody>
                      {usage.length === 0 && (
                        <tr>
                          <td className='px-2 py-6 text-center' colSpan={5}>
                            {t('该客户本月还没有消费记录')}
                          </td>
                        </tr>
                      )}
                      {usage.map((u) => (
                        <tr key={u.model_name} className='border-t'>
                          <td className='px-2 py-2 break-all'>
                            {u.model_name}
                          </td>
                          <td className='px-2 py-2'>{u.requests}</td>
                          <td className='px-2 py-2 whitespace-nowrap'>
                            {money(u.quota)}
                          </td>
                          <td className='px-2 py-2'>{u.prompt_tokens}</td>
                          <td className='px-2 py-2'>{u.completion_tokens}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </div>
          </div>
        )}

        {discountOpen && discountTarget && (
          <div className='fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4'>
            <div className='bg-background max-h-[80vh] w-full max-w-2xl overflow-auto rounded-lg border p-4 shadow-xl'>
              <div className='mb-3 flex items-center justify-between'>
                <div>
                  <div className='text-lg font-semibold'>
                    {discountTarget.display_name || discountTarget.username} ·
                    {t('折扣配置')}
                  </div>
                  <div className='text-muted-foreground text-xs'>
                    {t(
                      '倍率表示作用在最终价格上的折扣：1 = 原价，0.9 = 9 折，0 = 免费；* 表示全部模型'
                    )}
                  </div>
                  <div className='text-muted-foreground text-xs'>
                    {t(
                      '标了指定渠道的模型默认锁定该渠道，不可用时直接报错；配置为“允许降级”时才回退默认选渠道'
                    )}
                  </div>
                </div>
                <button
                  className='hover:bg-muted rounded-md border px-2 py-1 text-sm'
                  onClick={() => setDiscountOpen(false)}
                >
                  {t('关闭')}
                </button>
              </div>
              {discountLoading && (
                <div className='py-6 text-center text-sm'>{t('加载中...')}</div>
              )}
              {discountError && (
                <div className='text-sm text-red-600'>{discountError}</div>
              )}
              {!discountLoading && !discountError && (
                <div className='overflow-x-auto'>
                  <table className='w-full min-w-[640px] text-sm'>
                    <thead className='bg-muted/50'>
                      <tr className='text-left'>
                        <th className='px-2 py-2'>{t('模型')}</th>
                        <th className='px-2 py-2 whitespace-nowrap'>
                          {t('折扣')}
                        </th>
                        <th className='px-2 py-2 whitespace-nowrap'>
                          {t('指定渠道')}
                        </th>
                        <th className='px-2 py-2'>{t('备注')}</th>
                        <th className='px-2 py-2 whitespace-nowrap'>
                          {t('状态')}
                        </th>
                        <th className='px-2 py-2 whitespace-nowrap'>
                          {t('更新时间')}
                        </th>
                      </tr>
                    </thead>
                    <tbody>
                      {discounts.length === 0 && (
                        <tr>
                          <td className='px-2 py-6 text-center' colSpan={6}>
                            {t('该客户还没有配置专属折扣，按系统默认价格计费')}
                          </td>
                        </tr>
                      )}
                      {discounts.map((d) => (
                        <tr
                          key={`${d.user_id}-${d.model_name}`}
                          className='border-t'
                        >
                          <td className='px-2 py-2 break-all'>
                            {modelLabel(d.model_name)}
                          </td>
                          <td className='px-2 py-2 font-medium whitespace-nowrap'>
                            {discountText(d.discount_ratio)}
                          </td>
                          <td className='px-2 py-2 whitespace-nowrap'>
                            {d.channel_id > 0
                              ? `#${d.channel_id}${
                                  d.channel_status === 2 ? t('（已停用）') : ''
                                }${
                                  d.channel_fallback
                                    ? t('（可降级）')
                                    : t('（锁定）')
                                }`
                              : t('未指定')}
                          </td>
                          <td className='px-2 py-2 text-xs'>
                            {d.remark || '—'}
                          </td>
                          <td className='px-2 py-2 whitespace-nowrap'>
                            {d.enabled ? t('启用') : t('已停用')}
                          </td>
                          <td className='px-2 py-2 whitespace-nowrap'>
                            {timeText(d.updated_at)}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </div>
          </div>
        )}

        {reminderOpen && reminderTarget && (
          <div className='fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4'>
            <div className='bg-background w-full max-w-md rounded-lg border p-4 shadow-xl'>
              <div className='mb-3 flex items-center justify-between'>
                <div>
                  <div className='text-lg font-semibold'>
                    {reminderTarget.display_name || reminderTarget.username} ·
                    {t('余额提醒')}
                  </div>
                  <div className='text-muted-foreground text-xs'>
                    {t(
                      '余额低于阈值时给该客户发邮件，同一客户每天最多提醒一次'
                    )}
                  </div>
                </div>
                <button
                  className='hover:bg-muted rounded-md border px-2 py-1 text-sm'
                  onClick={() => setReminderOpen(false)}
                >
                  {t('关闭')}
                </button>
              </div>

              <div className='space-y-3'>
                <label className='flex items-center gap-2 text-sm'>
                  <input
                    type='checkbox'
                    className='size-4'
                    checked={reminderEnabled}
                    onChange={(e) => setReminderEnabled(e.target.checked)}
                  />
                  {t('启用余额不足邮件提醒')}
                </label>
                <label className='block text-sm'>
                  <span className='mb-1 block'>{t('余额低于（元）')}</span>
                  <input
                    type='number'
                    min='0.01'
                    step='0.01'
                    className='bg-background w-full rounded-md border px-3 py-2 text-sm disabled:opacity-50'
                    value={reminderThreshold}
                    disabled={!reminderEnabled || reminderSaving}
                    onChange={(e) => setReminderThreshold(e.target.value)}
                  />
                </label>
                <div className='text-muted-foreground text-xs'>
                  {t('当前余额')}：{money(reminderTarget.quota)}
                  {reminderTarget.low_balance_reminder_last_sent_at > 0 && (
                    <>
                      {' · '}
                      {t('上次提醒')}：
                      {timeText(
                        reminderTarget.low_balance_reminder_last_sent_at
                      )}
                    </>
                  )}
                </div>
                <div className='text-muted-foreground text-xs'>
                  {t('邮件发送到客户设置的通知邮箱；未设置时发送到注册邮箱。')}
                </div>
                {reminderError && (
                  <div className='text-sm text-red-600'>{reminderError}</div>
                )}
              </div>

              <div className='mt-4 flex justify-end gap-2'>
                <button
                  className='hover:bg-muted rounded-md border px-3 py-1.5 text-sm'
                  onClick={() => setReminderOpen(false)}
                  disabled={reminderSaving}
                >
                  {t('取消')}
                </button>
                <button
                  className='rounded-md bg-blue-600 px-3 py-1.5 text-sm text-white disabled:opacity-50'
                  onClick={() => void saveReminder()}
                  disabled={reminderSaving}
                >
                  {reminderSaving ? t('保存中...') : t('保存')}
                </button>
              </div>
            </div>
          </div>
        )}
      </div>
    </Main>
  )
}
