import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { SettingsSection } from '../components/settings-section'
import {
  listReferrerCommissions,
  type ReferrerCommissionRow,
  updateReferrerCommission,
} from './referrer-commission-api'

const PAGE_SIZE = 20

function percentText(value: number) {
  const percent = (value * 100).toFixed(2).replace(/\.?0+$/, '')
  return `${percent}%`
}

function personLabel(row: ReferrerCommissionRow) {
  const name = row.display_name?.trim() || row.username
  return `${name} · @${row.username} · #${row.referrer_id}`
}

type Draft = {
  referrer_id: number
  username: string
  display_name: string
  tax: string
  commission: string
  remark: string
}

export function ReferrerCommissionSection() {
  const { t } = useTranslation()
  const [rows, setRows] = useState<ReferrerCommissionRow[]>([])
  const [total, setTotal] = useState(0)
  const [page, setPage] = useState(1)
  const [keyword, setKeyword] = useState('')
  const [query, setQuery] = useState('')
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const [draft, setDraft] = useState<Draft | null>(null)
  const [saving, setSaving] = useState(false)
  const [draftError, setDraftError] = useState('')

  const totalPages = Math.max(1, Math.ceil(total / PAGE_SIZE))
  const rangeText = useMemo(() => {
    if (total === 0) return '0'
    const start = (page - 1) * PAGE_SIZE + 1
    const end = Math.min(page * PAGE_SIZE, total)
    return `${start}-${end}`
  }, [page, total])

  async function load(targetPage = page, targetQuery = query) {
    setLoading(true)
    setError('')
    try {
      const data = await listReferrerCommissions({
        page: targetPage,
        page_size: PAGE_SIZE,
        keyword: targetQuery || undefined,
      })
      setRows(data.items ?? [])
      setTotal(data.total ?? 0)
      setPage(data.page ?? targetPage)
    } catch (e) {
      setRows([])
      setTotal(0)
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => {
    void load(1, '')
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  function search() {
    setQuery(keyword.trim())
    void load(1, keyword.trim())
  }

  function openEdit(row: ReferrerCommissionRow) {
    setDraft({
      referrer_id: row.referrer_id,
      username: row.username,
      display_name: row.display_name,
      tax: percentText(row.tax_rate).replace('%', ''),
      commission: percentText(row.commission_rate).replace('%', ''),
      remark: row.remark ?? '',
    })
    setDraftError('')
  }

  async function save() {
    if (!draft) return
    const tax = Number(draft.tax)
    const commission = Number(draft.commission)
    if (!Number.isFinite(tax) || tax < 0 || tax > 100) {
      setDraftError(t('税费点数必须在 0 到 100 之间'))
      return
    }
    if (!Number.isFinite(commission) || commission < 0 || commission > 100) {
      setDraftError(t('提成比例必须在 0 到 100 之间'))
      return
    }
    setSaving(true)
    setDraftError('')
    try {
      await updateReferrerCommission({
        referrer_id: draft.referrer_id,
        tax_rate: tax / 100,
        commission_rate: commission / 100,
        remark: draft.remark,
      })
      setDraft(null)
      await load(page, query)
    } catch (e) {
      setDraftError(e instanceof Error ? e.message : String(e))
    } finally {
      setSaving(false)
    }
  }

  return (
    <SettingsSection title={t('推荐人管理')}>
      <div className='text-muted-foreground text-sm'>
        {t('配置后「我的客户」提成按此比例计算；未配置的推荐人沿用默认 25% / 6.9%。')}
      </div>

      <div className='flex flex-wrap items-center gap-2'>
        <Input
          value={keyword}
          onChange={(e) => setKeyword(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter') search()
          }}
          placeholder={t('搜索推荐人 ID / 用户名 / 显示名称')}
          className='w-80'
        />
        <Button onClick={search} disabled={loading}>
          {t('搜索')}
        </Button>
        <Button
          variant='outline'
          onClick={() => {
            setKeyword('')
            setQuery('')
            void load(1, '')
          }}
          disabled={loading}
        >
          {t('刷新')}
        </Button>
      </div>

      {error ? (
        <div className='text-destructive text-sm'>{error}</div>
      ) : null}

      <div className='overflow-x-auto rounded-md border'>
        <table className='w-full min-w-[960px] text-sm'>
          <thead className='bg-muted/50 text-muted-foreground'>
            <tr>
              <th className='px-3 py-2 text-left'>{t('推荐人')}</th>
              <th className='px-3 py-2 text-right'>{t('被推荐客户')}</th>
              <th className='px-3 py-2 text-right'>{t('税费点数')}</th>
              <th className='px-3 py-2 text-right'>{t('提成比例')}</th>
              <th className='px-3 py-2 text-left'>{t('备注')}</th>
              <th className='px-3 py-2 text-left'>{t('更新时间')}</th>
              <th className='px-3 py-2 text-right'>{t('操作')}</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((row) => (
              <tr key={row.referrer_id} className='border-t'>
                <td className='px-3 py-2'>
                  <div className='font-medium'>{personLabel(row)}</div>
                  {!row.configured ? (
                    <div className='text-muted-foreground text-xs'>
                      {t('默认口径')}
                    </div>
                  ) : null}
                </td>
                <td className='px-3 py-2 text-right'>{row.customer_count}</td>
                <td className='px-3 py-2 text-right'>
                  {percentText(row.tax_rate)}
                </td>
                <td className='px-3 py-2 text-right'>
                  {percentText(row.commission_rate)}
                </td>
                <td className='max-w-[240px] truncate px-3 py-2'>
                  {row.remark || '-'}
                </td>
                <td className='px-3 py-2'>
                  {row.updated_at
                    ? new Date(row.updated_at * 1000).toLocaleString()
                    : '-'}
                </td>
                <td className='px-3 py-2 text-right'>
                  <Button
                    size='sm'
                    variant='outline'
                    onClick={() => openEdit(row)}
                  >
                    {t('编辑')}
                  </Button>
                </td>
              </tr>
            ))}
            {!loading && rows.length === 0 ? (
              <tr>
                <td
                  colSpan={7}
                  className='text-muted-foreground px-3 py-8 text-center'
                >
                  {t('暂无推荐人')}
                </td>
              </tr>
            ) : null}
            {loading ? (
              <tr>
                <td
                  colSpan={7}
                  className='text-muted-foreground px-3 py-8 text-center'
                >
                  {t('加载中...')}
                </td>
              </tr>
            ) : null}
          </tbody>
        </table>
      </div>

      <div className='flex items-center justify-between gap-2'>
        <div className='text-muted-foreground text-sm'>
          {t('共 {{total}} 人，当前 {{range}}', { total, range: rangeText })}
        </div>
        <div className='flex items-center gap-2'>
          <Button
            size='sm'
            variant='outline'
            disabled={loading || page <= 1}
            onClick={() => {
              const next = Math.max(1, page - 1)
              setPage(next)
              void load(next, query)
            }}
          >
            {t('上一页')}
          </Button>
          <div className='text-sm'>
            {page} / {totalPages}
          </div>
          <Button
            size='sm'
            variant='outline'
            disabled={loading || page >= totalPages}
            onClick={() => {
              const next = Math.min(totalPages, page + 1)
              setPage(next)
              void load(next, query)
            }}
          >
            {t('下一页')}
          </Button>
        </div>
      </div>

      {draft ? (
        <div className='fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4'>
          <div className='bg-background w-full max-w-lg rounded-lg border p-5 shadow-lg'>
            <div className='mb-1 text-base font-semibold'>
              {t('编辑推荐人费率')}
            </div>
            <div className='text-muted-foreground mb-4 text-sm'>
              {personLabel({
                referrer_id: draft.referrer_id,
                username: draft.username,
                display_name: draft.display_name,
              } as ReferrerCommissionRow)}
            </div>
            <div className='grid gap-3'>
              <label className='grid gap-1 text-sm'>
                <span>{t('税费点数（%）')}</span>
                <Input
                  value={draft.tax}
                  onChange={(e) =>
                    setDraft({ ...draft, tax: e.target.value })
                  }
                  placeholder='6.9'
                />
              </label>
              <label className='grid gap-1 text-sm'>
                <span>{t('提成比例（%）')}</span>
                <Input
                  value={draft.commission}
                  onChange={(e) =>
                    setDraft({ ...draft, commission: e.target.value })
                  }
                  placeholder='25'
                />
              </label>
              <label className='grid gap-1 text-sm'>
                <span>{t('备注')}</span>
                <Input
                  value={draft.remark}
                  onChange={(e) =>
                    setDraft({ ...draft, remark: e.target.value })
                  }
                  placeholder={t('可选')}
                />
              </label>
              <div className='text-muted-foreground text-xs'>
                {t('提成 = 被推荐用户毛利 × 提成比例 × (1 - 税费点数)。')}
              </div>
              {draftError ? (
                <div className='text-destructive text-sm'>{draftError}</div>
              ) : null}
            </div>
            <div className='mt-5 flex justify-end gap-2'>
              <Button
                variant='outline'
                onClick={() => setDraft(null)}
                disabled={saving}
              >
                {t('取消')}
              </Button>
              <Button onClick={() => void save()} disabled={saving}>
                {saving ? t('保存中...') : t('保存')}
              </Button>
            </div>
          </div>
        </div>
      ) : null}
    </SettingsSection>
  )
}
