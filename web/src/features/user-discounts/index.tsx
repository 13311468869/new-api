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
import { Pencil, Search } from 'lucide-react'
import { useCallback, useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Main } from '@/components/layout'
import { Button } from '@/components/ui/button'
import { Combobox } from '@/components/ui/combobox'
import { Input } from '@/components/ui/input'
import { UserDiscountSheet } from '@/features/user-pricing/components/user-discount-sheet'
import { cn } from '@/lib/utils'

import { getChannelOptions, listUserDiscountOverview } from './api'
import type { UserDiscountOverviewRow } from './api'

const PAGE_SIZE = 50

type Query = {
  keyword: string
  model: string
  channelId: number
  onlyWithChannel: boolean
}

const EMPTY_QUERY: Query = {
  keyword: '',
  model: '',
  channelId: 0,
  onlyWithChannel: false,
}

// 倍率转展示文案：1 为原价，0.8 显示 8折，0 显示免费。
function ratioLabel(ratio: number | null | undefined): string {
  if (ratio == null) return '原价'
  const value = Number(ratio)
  if (!Number.isFinite(value) || value >= 1) return '原价'
  if (value <= 0) return '免费'
  return `${Math.round(value * 100) / 10}折`
}

export function UserDiscounts() {
  const { t } = useTranslation()
  const [draft, setDraft] = useState<Query>(EMPTY_QUERY)
  const [applied, setApplied] = useState<Query>(EMPTY_QUERY)
  const [page, setPage] = useState(1)
  const [rows, setRows] = useState<UserDiscountOverviewRow[]>([])
  const [total, setTotal] = useState(0)
  const [loading, setLoading] = useState(true)
  const [channelOptions, setChannelOptions] = useState<
    { id: number; name: string }[]
  >([])
  const [editingUser, setEditingUser] = useState<{
    id: number
    username?: string
  } | null>(null)

  useEffect(() => {
    getChannelOptions().then(setChannelOptions)
  }, [])

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const data = await listUserDiscountOverview({
        keyword: applied.keyword.trim() || undefined,
        model: applied.model.trim() || undefined,
        channelId: applied.channelId || undefined,
        onlyWithChannel: applied.onlyWithChannel,
        page,
        pageSize: PAGE_SIZE,
      })
      setRows(data.items)
      setTotal(data.total)
    } catch {
      setRows([])
      setTotal(0)
    } finally {
      setLoading(false)
    }
  }, [applied, page])

  useEffect(() => {
    load()
  }, [load])

  const channelSelectOptions = useMemo(
    () => [
      { value: '0', label: t('全部渠道') },
      ...channelOptions.map((channel) => ({
        value: String(channel.id),
        label: `#${channel.id} ${channel.name}`,
      })),
    ],
    [channelOptions, t]
  )

  const applyFilter = () => {
    setApplied(draft)
    setPage(1)
  }

  const totalPages = Math.max(1, Math.ceil(total / PAGE_SIZE))

  return (
    <Main>
      <div className='min-h-0 flex-1 overflow-y-auto px-3 py-4 sm:px-5 sm:py-6'>
        <div className='mx-auto w-full max-w-[1400px] space-y-4'>
          <div>
            <h1 className='text-2xl font-bold tracking-tight sm:text-3xl'>
              {t('客户折扣总览')}
            </h1>
            <p className='text-muted-foreground mt-1 text-sm'>
              {t(
                '查看每个客户在各模型上的专属倍率，以及指定的渠道。客户自己的「我的定价」页面不会显示渠道。'
              )}
            </p>
          </div>

          <div className='flex flex-wrap items-center gap-2'>
            <div className='relative'>
              <Search className='text-muted-foreground pointer-events-none absolute top-1/2 left-3 size-3.5 -translate-y-1/2' />
              <input
                value={draft.keyword}
                onChange={(event) =>
                  setDraft((prev) => ({ ...prev, keyword: event.target.value }))
                }
                onKeyDown={(event) => {
                  if (event.key === 'Enter') applyFilter()
                }}
                placeholder={t('用户名 / 显示名称 / 用户 ID')}
                className='bg-card focus:border-primary h-9 w-64 rounded-full border pr-3 pl-8 text-sm outline-none'
              />
            </div>
            <Input
              value={draft.model}
              onChange={(event) =>
                setDraft((prev) => ({ ...prev, model: event.target.value }))
              }
              onKeyDown={(event) => {
                if (event.key === 'Enter') applyFilter()
              }}
              placeholder={t('模型名（精确匹配）')}
              className='h-9 w-52'
            />
            <Combobox
              options={channelSelectOptions}
              value={draft.channelId > 0 ? String(draft.channelId) : '0'}
              onValueChange={(value) =>
                setDraft((prev) => ({
                  ...prev,
                  channelId: Number(value ?? 0) || 0,
                }))
              }
              placeholder={t('全部渠道')}
              searchPlaceholder={t('搜索渠道 ID 或名称')}
            />
            <button
              type='button'
              onClick={() =>
                setDraft((prev) => ({
                  ...prev,
                  onlyWithChannel: !prev.onlyWithChannel,
                }))
              }
              className={cn(
                'h-9 rounded-full border px-3 text-sm transition-colors',
                draft.onlyWithChannel
                  ? 'border-primary text-foreground bg-primary/10'
                  : 'text-muted-foreground hover:text-foreground'
              )}
            >
              {t('只看指定渠道')}
            </button>
            <Button onClick={applyFilter} className='h-9'>
              {t('查询')}
            </Button>
            <Button
              variant='outline'
              onClick={() => {
                setDraft(EMPTY_QUERY)
                setApplied(EMPTY_QUERY)
                setPage(1)
              }}
              className='h-9'
            >
              {t('重置')}
            </Button>
            <span className='text-muted-foreground text-xs'>
              {t('共 {{total}} 条', { total })}
            </span>
          </div>

          {loading ? (
            <p className='text-muted-foreground py-16 text-center text-sm'>
              {t('加载中...')}
            </p>
          ) : rows.length === 0 ? (
            <div className='bg-card text-muted-foreground rounded-xl border py-20 text-center text-sm'>
              {t('没有符合条件的折扣配置')}
            </div>
          ) : (
            <div className='bg-card overflow-hidden rounded-xl border shadow-sm'>
              <div className='overflow-x-auto'>
                <table className='w-full text-sm'>
                  <thead>
                    <tr className='text-foreground border-b text-xs font-medium'>
                      <th className='px-4 py-3 text-left'>{t('客户')}</th>
                      <th className='px-4 py-3 text-left'>{t('模型')}</th>
                      <th className='w-24 px-4 py-3 text-left'>{t('倍率')}</th>
                      <th className='px-4 py-3 text-left'>{t('指定渠道')}</th>
                      <th className='px-4 py-3 text-left'>{t('备注')}</th>
                      <th className='w-44 px-4 py-3 text-left'>{t('更新时间')}</th>
                      <th className='w-20 px-4 py-3 text-right'>{t('操作')}</th>
                    </tr>
                  </thead>
                  <tbody className='divide-y'>
                    {rows.map((row) => {
                      const channelMissing =
                        row.channel_id > 0 && !row.channel_name
                      const channelDisabled =
                        row.channel_id > 0 &&
                        !channelMissing &&
                        row.channel_status != null &&
                        row.channel_status !== 1
                      return (
                        <tr
                          key={`${row.user_id}-${row.model_name}`}
                          className='hover:bg-muted/25'
                        >
                          <td className='px-4 py-3 align-middle'>
                            <div className='text-sm font-semibold'>
                              {row.username || `#${row.user_id}`}
                            </div>
                            <div className='text-muted-foreground text-xs'>
                              ID: {row.user_id}
                              {row.display_name ? ` · ${row.display_name}` : ''}
                            </div>
                          </td>
                          <td className='px-4 py-3 align-middle'>
                            <span className='font-mono text-sm'>
                              {row.model_name === '*'
                                ? t('全部模型（*）')
                                : row.model_name}
                            </span>
                          </td>
                          <td className='px-4 py-3 align-middle'>
                            <span
                              className={cn(
                                'rounded-full border px-2 py-0.5 text-xs font-medium',
                                (row.discount_ratio ?? 1) >= 1
                                  ? 'text-muted-foreground border-muted-foreground/30'
                                  : 'border-emerald-500/50 text-emerald-600 dark:text-emerald-400'
                              )}
                            >
                              {ratioLabel(row.discount_ratio)}
                            </span>
                          </td>
                          <td className='px-4 py-3 align-middle'>
                            {row.channel_id > 0 ? (
                              <div>
                                <div className='text-sm'>
                                  #{row.channel_id}{' '}
                                  <span className='text-muted-foreground text-xs'>
                                    {row.channel_fallback
                                      ? t('（可降级）')
                                      : t('（锁定）')}
                                  </span>
                                  {channelMissing && (
                                    <span className='text-muted-foreground text-xs'>
                                      {t('渠道不存在')}
                                    </span>
                                  )}
                                </div>
                                {channelDisabled && (
                                  <div className='text-destructive text-xs'>
                                    {row.channel_fallback
                                      ? t('渠道已停用，会降级到其它渠道')
                                      : t('渠道已停用，该模型请求会直接报错')}
                                  </div>
                                )}
                              </div>
                            ) : (
                              <span className='text-muted-foreground text-sm'>
                                {t('不指定（默认优先级）')}
                              </span>
                            )}
                          </td>
                          <td className='text-muted-foreground px-4 py-3 align-middle'>
                            {row.remark?.trim() || '—'}
                          </td>
                          <td className='text-muted-foreground px-4 py-3 align-middle text-xs'>
                            {row.updated_at && row.updated_at > 0
                              ? new Date(row.updated_at * 1000).toLocaleString(
                                  'zh-CN',
                                  { hour12: false }
                                )
                              : '—'}
                          </td>
                          <td className='px-4 py-3 text-right align-middle'>
                            <Button
                              variant='ghost'
                              size='sm'
                              onClick={() =>
                                setEditingUser({
                                  id: row.user_id,
                                  username: row.username,
                                })
                              }
                            >
                              <Pencil className='mr-1 h-3.5 w-3.5' />
                              {t('编辑')}
                            </Button>
                          </td>
                        </tr>
                      )
                    })}
                  </tbody>
                </table>
              </div>
              <div className='text-muted-foreground flex items-center justify-between border-t px-4 py-2 text-xs'>
                <span>
                  {t('第 {{page}} / {{pages}} 页', { page, pages: totalPages })}
                </span>
                <div className='flex gap-2'>
                  <Button
                    variant='outline'
                    size='sm'
                    disabled={page <= 1}
                    onClick={() => setPage((prev) => Math.max(1, prev - 1))}
                  >
                    {t('上一页')}
                  </Button>
                  <Button
                    variant='outline'
                    size='sm'
                    disabled={page >= totalPages}
                    onClick={() =>
                      setPage((prev) => Math.min(totalPages, prev + 1))
                    }
                  >
                    {t('下一页')}
                  </Button>
                </div>
              </div>
            </div>
          )}
        </div>
      </div>
      <UserDiscountSheet
        open={!!editingUser}
        onOpenChange={(open) => {
          if (!open) setEditingUser(null)
        }}
        user={editingUser}
        onSuccess={load}
      />
    </Main>
  )
}
