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
import { AlertTriangle, Plus, Save, Star, Trash2 } from 'lucide-react'
import { useCallback, useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import {
  sideDrawerContentClassName,
  sideDrawerFormClassName,
  sideDrawerHeaderClassName,
} from '@/components/drawer-layout'
import { Button } from '@/components/ui/button'
import { Combobox } from '@/components/ui/combobox'
import { Input } from '@/components/ui/input'
import { NativeSelect } from '@/components/ui/native-select'
import { getChannelOptions } from '@/features/channel-margin/api'
import { usePricingData } from '@/features/pricing/hooks/use-pricing-data'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { handleServerError } from '@/lib/handle-server-error'

import { adminGetUserModelDiscounts, adminUpdateUserModelDiscounts } from '../api'
import { WILDCARD_MODEL } from '../types'
import type { ModelDiscountRecord } from '../types'

type EditableRow = {
  key: string
  model_name: string
  discount_ratio: number
  channel_id: number
  channel_fallback: boolean
  remark: string
}

interface Props {
  open: boolean
  onOpenChange: (open: boolean) => void
  user: { id: number; username?: string } | null
  onSuccess?: () => void
}

let rowSeed = 0
function nextKey() {
  rowSeed += 1
  return `row-${rowSeed}`
}

function toEditable(record: ModelDiscountRecord): EditableRow {
  const ratio = Number.isFinite(record.discount_ratio) ? record.discount_ratio : 1
  return {
    key: nextKey(),
    model_name: record.model_name,
    discount_ratio: Math.round(ratio * 10000) / 100,
    channel_id: record.channel_id ?? 0,
    channel_fallback: record.channel_fallback ?? false,
    remark: record.remark ?? '',
  }
}

function emptyRow(modelName = ''): EditableRow {
  return {
    key: nextKey(),
    model_name: modelName,
    discount_ratio: 100,
    channel_id: 0,
    channel_fallback: false,
    remark: '',
  }
}

function clampPercent(value: number): number {
  if (!Number.isFinite(value)) return 100
  return Math.min(100, Math.max(0, value))
}

export function UserDiscountSheet(props: Props) {
  const { t } = useTranslation()
  const { models } = usePricingData()
  const [rows, setRows] = useState<EditableRow[]>([])
  const [channelOptions, setChannelOptions] = useState<
    { value: string; label: string }[]
  >([{ value: '0', label: t('不指定（按默认规则选渠道）') }])
  const [loading, setLoading] = useState(false)
  const [saving, setSaving] = useState(false)

  const modelNames = useMemo(
    () => models.map((model) => model.model_name).sort(),
    [models]
  )
  const knownNames = useMemo(() => new Set(modelNames), [modelNames])
  const modelOptions = useMemo(
    () => modelNames.map((name) => ({ value: name, label: name })),
    [modelNames]
  )

  useEffect(() => {
    let alive = true
    getChannelOptions().then((items) => {
      if (!alive) return
      setChannelOptions([
        { value: '0', label: t('不指定（按默认规则选渠道）') },
        ...items
          .filter((item) => item && item.id > 0)
          .map((item) => ({
            value: String(item.id),
            label: `#${item.id} · ${item.name}`,
          })),
      ])
    })
    return () => {
      alive = false
    }
  }, [t])

  const load = useCallback(async () => {
    if (!props.user?.id) return
    setLoading(true)
    try {
      const data = await adminGetUserModelDiscounts(props.user.id)
      setRows(data.map(toEditable))
    } catch (error) {
      handleServerError(error, t('加载折扣配置失败'))
    } finally {
      setLoading(false)
    }
  }, [props.user?.id, t])

  useEffect(() => {
    if (props.open) {
      load()
    } else {
      setRows([])
    }
  }, [props.open, load])

  const updateRow = (key: string, patch: Partial<EditableRow>) => {
    setRows((prev) =>
      prev.map((row) => (row.key === key ? { ...row, ...patch } : row))
    )
  }

  const handleSave = async () => {
    if (!props.user?.id) return
    const seen = new Set<string>()
    for (const row of rows) {
      const name = row.model_name.trim()
      if (!name) {
        toast.error(t('模型名不能为空'))
        return
      }
      if (seen.has(name)) {
        toast.error(t('模型名重复：{{name}}', { name }))
        return
      }
      seen.add(name)
    }
    setSaving(true)
    try {
      const payload: ModelDiscountRecord[] = rows.map((row) => ({
        model_name: row.model_name.trim(),
        discount_ratio: clampPercent(row.discount_ratio) / 100,
        channel_id: row.channel_id ?? 0,
        channel_fallback: row.channel_fallback ?? false,
        remark: row.remark.trim(),
      }))
      const data = await adminUpdateUserModelDiscounts(props.user.id, payload)
      setRows(data.map(toEditable))
      toast.success(t('折扣配置已保存'))
      props.onSuccess?.()
    } catch (error) {
      handleServerError(error, t('保存折扣配置失败'))
    } finally {
      setSaving(false)
    }
  }

  return (
    <Sheet open={props.open} onOpenChange={props.onOpenChange}>
      <SheetContent className={sideDrawerContentClassName('sm:max-w-3xl')}>
        <SheetHeader className={sideDrawerHeaderClassName()}>
          <SheetTitle>{t('客户定价设置')}</SheetTitle>
          <SheetDescription>
            {props.user?.username || '-'} (ID: {props.user?.id || '-'}) ·{' '}
            {t('客户倍率作用于最终价格，100% 表示原价')}
          </SheetDescription>
        </SheetHeader>

        <div className={sideDrawerFormClassName()}>
          <div className='flex flex-wrap gap-2'>
            <Button
              variant='outline'
              onClick={() => setRows((prev) => [...prev, emptyRow()])}
            >
              <Plus className='mr-1 h-4 w-4' />
              {t('添加模型')}
            </Button>
            <Button
              variant='outline'
              onClick={() => setRows((prev) => [...prev, emptyRow(WILDCARD_MODEL)])}
              disabled={rows.some((row) => row.model_name === WILDCARD_MODEL)}
            >
              <Star className='mr-1 h-4 w-4' />
              {t('添加全模型默认行 (*)')}
            </Button>
            <Button onClick={handleSave} disabled={saving || loading}>
              <Save className='mr-1 h-4 w-4' />
              {saving ? t('保存中...') : t('保存')}
            </Button>
          </div>

          {loading ? (
            <p className='text-muted-foreground text-sm'>{t('加载中...')}</p>
          ) : rows.length === 0 ? (
            <p className='text-muted-foreground text-sm'>
              {t('该客户暂无专属折扣，按标准价计费。')}
            </p>
          ) : (
            <div className='space-y-3'>
              {rows.map((row) => (
                <div key={row.key} className='bg-background/60 rounded-xl border p-3'>
                  <div className='flex items-center gap-2'>
                    <div className='min-w-0 flex-1'>
                      <Combobox
                        options={modelOptions}
                        value={row.model_name}
                        onValueChange={(value) =>
                          updateRow(row.key, { model_name: value ?? '' })
                        }
                        placeholder={t('模型名，例如 gpt-4o；* 表示全部模型')}
                        searchPlaceholder={t('搜索或直接输入模型名')}
                        allowCustomValue
                        className='w-full font-mono'
                      />
                    </div>
                    <Button
                      variant='ghost'
                      size='icon'
                      aria-label={t('删除')}
                      onClick={() =>
                        setRows((prev) => prev.filter((r) => r.key !== row.key))
                      }
                    >
                      <Trash2 className='text-destructive h-4 w-4' />
                    </Button>
                  </div>
                  <div className='mt-1 text-muted-foreground text-xs'>
                    {row.model_name === WILDCARD_MODEL
                      ? t('该客户所有模型的默认倍率')
                      : t('仅对该模型生效的倍率')}
                  </div>
                  {row.model_name !== WILDCARD_MODEL &&
                    row.model_name.trim() !== '' &&
                    !knownNames.has(row.model_name.trim()) && (
                      <p className='text-destructive mt-1 flex items-center gap-1 text-xs'>
                        <AlertTriangle className='h-3.5 w-3.5' />
                        {t('系统中不存在该模型名，这条折扣不会生效')}
                      </p>
                    )}
                  <div className='mt-2 flex flex-wrap items-end gap-2'>
                    <label className='w-32 space-y-1'>
                      <span className='text-muted-foreground text-xs'>
                        {t('客户倍率')} (%)
                      </span>
                      <Input
                        type='number'
                        min={0}
                        max={100}
                        step={1}
                        value={row.discount_ratio}
                        onChange={(e) =>
                          updateRow(row.key, {
                            discount_ratio: Number(e.target.value),
                          })
                        }
                      />
                    </label>
                    <label className='min-w-[220px] flex-1 space-y-1'>
                      <span className='text-muted-foreground text-xs'>
                        {t('指定渠道（选定后锁定）')}
                      </span>
                      <Combobox
                        options={channelOptions}
                        value={String(row.channel_id ?? 0)}
                        onValueChange={(value) =>
                          updateRow(row.key, {
                            channel_id: Number(value ?? 0) || 0,
                          })
                        }
                        placeholder={t('输入渠道 ID')}
                        searchPlaceholder={t('搜索渠道 ID 或名称')}
                        allowCustomValue
                      />
                    </label>
                    <label className='min-w-[200px] flex-1 space-y-1'>
                      <span className='text-muted-foreground text-xs'>
                        {t('指定渠道不可用时')}
                      </span>
                      <NativeSelect
                        className='w-full'
                        value={
                          row.channel_id > 0 && row.channel_fallback
                            ? 'fallback'
                            : 'strict'
                        }
                        disabled={row.channel_id <= 0}
                        onChange={(e) =>
                          updateRow(row.key, {
                            channel_fallback: e.target.value === 'fallback',
                          })
                        }
                      >
                        <option value='strict'>
                          {t('锁定：直接报错，不换渠道')}
                        </option>
                        <option value='fallback'>
                          {t('允许降级：自动换其它渠道')}
                        </option>
                      </NativeSelect>
                    </label>
                    <label className='min-w-[200px] flex-1 space-y-1'>
                      <span className='text-muted-foreground text-xs'>
                        {t('备注（客户可见）')}
                      </span>
                      <Input
                        value={row.remark}
                        maxLength={255}
                        placeholder={t('例如：限时 8 折')}
                        onChange={(e) =>
                          updateRow(row.key, { remark: e.target.value })
                        }
                      />
                    </label>
                  </div>
                </div>
              ))}
            </div>
          )}

          <p className='text-muted-foreground border-t pt-3 text-xs'>
            {t(
              '提示：客户倍率统一作用于最终价格（与分组倍率口径一致），100% 原价、0% 免费，不允许加价；保存后立即影响预扣与实际结算。'
            )}
            {' '}
            {t(
              '指定渠道后，该客户在该模型上只能走这个渠道：渠道停用、不服务该模型、不在客户分组内或不满足请求约束时，请求会直接报错，不会自动切换到其它渠道；留空才按默认优先级选择。'
            )}
          </p>
        </div>
      </SheetContent>
    </Sheet>
  )
}
