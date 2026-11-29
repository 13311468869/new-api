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
  getChannelCosts,
  getChannelOptions,
  getGrossMarginReport,
  upsertChannelCost,
} from './api'
import type { ChannelModelCost, CostMode, GrossMarginReport } from './api'

// 站内 quota 与美元的换算基准，与后端 QuotaPerUnit 一致。
const QUOTA_PER_USD = 500000

function usd(quota: number): string {
  return `$${(quota / QUOTA_PER_USD).toFixed(2)}`
}

function percent(v: number): string {
  return `${(v * 100).toFixed(1)}%`
}

export function ChannelMargin() {
  const { t } = useTranslation()
  const { models } = usePricingData()

  const [days, setDays] = useState(7)
  const [filterChannel, setFilterChannel] = useState('')
  const [report, setReport] = useState<GrossMarginReport | null>(null)
  const [reportLoading, setReportLoading] = useState(false)
  const [reportError, setReportError] = useState('')

  const [costs, setCosts] = useState<ChannelModelCost[]>([])
  const [costsLoading, setCostsLoading] = useState(false)
  const [channelOptions, setChannelOptions] = useState<
    { id: number; name: string }[]
  >([])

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

  async function loadReport(
    currentDays: number = days,
    channel: string = filterChannel
  ) {
    setReportLoading(true)
    setReportError('')
    try {
      setReport(
        await getGrossMarginReport(
          currentDays,
          channel ? Number(channel) : undefined
        )
      )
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

  useEffect(() => {
    void loadReport()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [days, filterChannel])

  useEffect(() => {
    void loadCosts()
    void getChannelOptions().then(setChannelOptions)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  const channelNameById = useMemo(() => {
    const map = new Map<number, string>()
    for (const c of channelOptions) map.set(c.id, c.name)
    return map
  }, [channelOptions])

  const modelOptions = useMemo(
    () =>
      models
        .map((m) => ({ value: m.model_name, label: m.model_name }))
        .sort((a, b) => a.value.localeCompare(b.value)),
    [models]
  )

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

  return (
    <Main>
      {/* Main 自带 overflow-hidden，页面必须在内部提供滚动容器，否则内容超出后滚轮无效 */}
      <div className='min-h-0 flex-1 overflow-y-auto px-4 py-6'>
        <div className='mx-auto w-full max-w-6xl'>
        <div className='mb-4 flex flex-wrap items-center justify-between gap-3'>
          <div>
            <h1 className='text-xl font-semibold'>{t('渠道毛利报表')}</h1>
            <p className='text-muted-foreground mt-1 text-xs'>
              {t(
                '成本按「渠道 × 模型」进价计算，只依赖 token 数，不受客户折扣影响'
              )}
            </p>
          </div>
          <div className='flex flex-wrap items-center gap-2'>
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
            {[7, 30, 90].map((d) => (
              <button
                key={d}
                onClick={() => setDays(d)}
                className={`rounded-md border px-3 py-1.5 text-sm ${
                  days === d
                    ? 'bg-foreground text-background'
                    : 'bg-background hover:bg-muted'
                }`}
              >
                {t('近 {{count}} 天', { count: d })}
              </button>
            ))}
            <button
              onClick={() => void loadReport()}
              className='hover:bg-muted rounded-md border px-3 py-1.5 text-sm'
            >
              {t('刷新')}
            </button>
          </div>
        </div>

        {reportLoading ? (
          <p className='text-muted-foreground py-10 text-center text-sm'>
            {t('加载中...')}
          </p>
        ) : reportError ? (
          <p className='text-destructive py-6 text-sm'>{reportError}</p>
        ) : report ? (
          <>
            <div className='mb-4 grid grid-cols-2 gap-3 md:grid-cols-4'>
              {[
                [t('收入'), usd(report.total_revenue_quota)],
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

            {report.uncovered_models.length > 0 && (
              <div className='mb-4 rounded-lg border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-xs text-amber-700'>
                {t('以下模型还没有配置进价，未计入毛利：')}
                {' ' + report.uncovered_models.join(', ')}
              </div>
            )}

            <div className='bg-card mb-8 overflow-x-auto rounded-xl border'>
              <table className='w-full text-sm'>
                <thead>
                  <tr className='border-b text-xs'>
                    <th className='px-3 py-2 text-left'>{t('渠道')}</th>
                    <th className='px-3 py-2 text-left'>{t('模型')}</th>
                    <th className='px-3 py-2 text-right'>{t('请求')}</th>
                    <th className='px-3 py-2 text-right'>{t('收入')}</th>
                    <th className='px-3 py-2 text-right'>{t('成本')}</th>
                    <th className='px-3 py-2 text-right'>{t('毛利')}</th>
                    <th className='px-3 py-2 text-right'>{t('毛利率')}</th>
                  </tr>
                </thead>
                <tbody className='divide-y'>
                  {report.items.map((row) => (
                    <tr
                      key={`${row.channel_id}-${row.model_name}`}
                      className='hover:bg-muted/25'
                    >
                      <td className='px-3 py-2'>
                        {row.channel_id} {row.channel_name || ''}
                      </td>
                      <td className='px-3 py-2'>{row.model_name}</td>
                      <td className='px-3 py-2 text-right'>{row.requests}</td>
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
                  {report.items.length === 0 && (
                    <tr>
                      <td
                        colSpan={7}
                        className='text-muted-foreground py-10 text-center'
                      >
                        {t('这段时间没有消费记录')}
                      </td>
                    </tr>
                  )}
                </tbody>
              </table>
            </div>
          </>
        ) : null}

        <div className='mb-2 flex items-center justify-between'>
          <h2 className='font-semibold'>{t('渠道进价配置')}</h2>
          {costsLoading && (
            <span className='text-muted-foreground text-xs'>
              {t('加载中...')}
            </span>
          )}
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
                  <td className='px-3 py-2 text-right whitespace-nowrap'>
                    <button
                      onClick={() => editItem(item)}
                      className='hover:underline mr-3 text-xs'
                    >
                      {t('编辑')}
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
                    colSpan={6}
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
    </Main>
  )
}
