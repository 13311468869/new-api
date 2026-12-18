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
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Loader2, Pencil, Plus, Trash2 } from 'lucide-react'
import { useEffect, useState } from 'react'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { handleServerError } from '@/lib/handle-server-error'

import {
  createUpstreamResource,
  deleteUpstreamResource,
  getUpstreamResources,
  updateUpstreamResource,
  type UpstreamResource,
} from './api'

const UPSTREAM_QUERY_KEY = ['upstream-resources'] as const

type FormState = {
  id: number | null
  name: string
  provider: string
  account: string
  base_url: string
  contact: string
  note: string
}

const EMPTY_FORM: FormState = {
  id: null,
  name: '',
  provider: '',
  account: '',
  base_url: '',
  contact: '',
  note: '',
}

type Props = {
  open: boolean
  onOpenChange: (open: boolean) => void
  /** 上游列表变化后回调，便于渠道抽屉刷新下拉选项。 */
  onChanged?: () => void
}

export function UpstreamManagerDialog({ open, onOpenChange, onChanged }: Props) {
  const queryClient = useQueryClient()
  const [form, setForm] = useState<FormState>(EMPTY_FORM)
  const [saving, setSaving] = useState(false)

  const { data, isLoading, refetch } = useQuery({
    queryKey: UPSTREAM_QUERY_KEY,
    queryFn: getUpstreamResources,
    enabled: open,
  })

  useEffect(() => {
    if (!open) {
      setForm(EMPTY_FORM)
    }
  }, [open])

  const items = data ?? []

  const notifyChanged = async () => {
    await queryClient.invalidateQueries({ queryKey: UPSTREAM_QUERY_KEY })
    await refetch()
    onChanged?.()
  }

  const handleSubmit = async () => {
    if (!form.name.trim()) {
      toast.error('上游名称不能为空')
      return
    }
    setSaving(true)
    try {
      const payload = {
        name: form.name.trim(),
        provider: form.provider.trim(),
        account: form.account.trim(),
        base_url: form.base_url.trim(),
        contact: form.contact.trim(),
        note: form.note.trim(),
      }
      if (form.id) {
        await updateUpstreamResource(form.id, payload)
        toast.success('上游资源已更新')
      } else {
        await createUpstreamResource(payload)
        toast.success('上游资源已新增')
      }
      setForm(EMPTY_FORM)
      await notifyChanged()
    } catch (error) {
      handleServerError(error)
    } finally {
      setSaving(false)
    }
  }

  const handleDelete = async (row: UpstreamResource) => {
    if (!window.confirm(`删除上游「${row.name}」？`)) return
    try {
      await deleteUpstreamResource(row.id)
      toast.success('已删除')
      await notifyChanged()
    } catch (error) {
      handleServerError(error)
    }
  }

  const startEdit = (row: UpstreamResource) => {
    setForm({
      id: row.id,
      name: row.name,
      provider: row.provider,
      account: row.account,
      base_url: row.base_url,
      contact: row.contact,
      note: row.note,
    })
  }

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title='上游资源'
      description='一个上游账号/供应商可以对应多个渠道，渠道在编辑时选择归属。'
      contentClassName='sm:max-w-3xl'
    >
      <div className='flex flex-col gap-5'>
        <div className='grid gap-3 sm:grid-cols-2'>
          <div className='flex flex-col gap-1.5'>
            <Label>名称</Label>
            <Input
              value={form.name}
              placeholder='如：阿里云百炼-主账号'
              onChange={(e) => setForm({ ...form, name: e.target.value })}
            />
          </div>
          <div className='flex flex-col gap-1.5'>
            <Label>类型</Label>
            <Input
              value={form.provider}
              placeholder='bailian / volcengine / ds / custom'
              onChange={(e) => setForm({ ...form, provider: e.target.value })}
            />
          </div>
          <div className='flex flex-col gap-1.5'>
            <Label>上游账号</Label>
            <Input
              value={form.account}
              placeholder='阿里云主账号 ID 等'
              onChange={(e) => setForm({ ...form, account: e.target.value })}
            />
          </div>
          <div className='flex flex-col gap-1.5'>
            <Label>接口地址</Label>
            <Input
              value={form.base_url}
              placeholder='https://...'
              onChange={(e) => setForm({ ...form, base_url: e.target.value })}
            />
          </div>
          <div className='flex flex-col gap-1.5'>
            <Label>联系人</Label>
            <Input
              value={form.contact}
              onChange={(e) => setForm({ ...form, contact: e.target.value })}
            />
          </div>
          <div className='flex flex-col gap-1.5'>
            <Label>备注</Label>
            <Input
              value={form.note}
              onChange={(e) => setForm({ ...form, note: e.target.value })}
            />
          </div>
        </div>

        <div className='flex items-center gap-2'>
          <Button onClick={handleSubmit} disabled={saving}>
            {saving ? (
              <Loader2 className='h-4 w-4 animate-spin' />
            ) : (
              <Plus className='h-4 w-4' />
            )}
            {form.id ? '保存修改' : '新增上游'}
          </Button>
          {form.id ? (
            <Button variant='outline' onClick={() => setForm(EMPTY_FORM)}>
              取消编辑
            </Button>
          ) : null}
        </div>

        <div className='rounded-md border'>
          {isLoading ? (
            <div className='flex h-24 items-center justify-center text-sm text-muted-foreground'>
              <Loader2 className='mr-2 h-4 w-4 animate-spin' />
              加载中
            </div>
          ) : items.length === 0 ? (
            <div className='flex h-24 items-center justify-center text-sm text-muted-foreground'>
              还没有上游资源，先在上方新增一个
            </div>
          ) : (
            <table className='w-full text-sm'>
              <thead className='bg-muted/40 text-left'>
                <tr>
                  <th className='px-3 py-2'>名称</th>
                  <th className='px-3 py-2'>类型</th>
                  <th className='px-3 py-2'>上游账号</th>
                  <th className='px-3 py-2'>渠道数</th>
                  <th className='px-3 py-2 text-right'>操作</th>
                </tr>
              </thead>
              <tbody>
                {items.map((row) => (
                  <tr key={row.id} className='border-t'>
                    <td className='px-3 py-2'>
                      <div className='font-medium'>{row.name}</div>
                      {row.note ? (
                        <div className='text-xs text-muted-foreground'>
                          {row.note}
                        </div>
                      ) : null}
                    </td>
                    <td className='px-3 py-2'>{row.provider || '—'}</td>
                    <td className='px-3 py-2'>{row.account || '—'}</td>
                    <td className='px-3 py-2'>{row.channel_count}</td>
                    <td className='px-3 py-2'>
                      <div className='flex justify-end gap-1'>
                        <Button
                          size='sm'
                          variant='ghost'
                          onClick={() => startEdit(row)}
                        >
                          <Pencil className='h-3.5 w-3.5' />
                        </Button>
                        <Button
                          size='sm'
                          variant='ghost'
                          onClick={() => handleDelete(row)}
                        >
                          <Trash2 className='h-3.5 w-3.5' />
                        </Button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </div>
      </div>
    </Dialog>
  )
}

export { UPSTREAM_QUERY_KEY }
