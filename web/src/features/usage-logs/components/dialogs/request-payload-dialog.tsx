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
import { Check, Copy, Loader2 } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { ScrollArea } from '@/components/ui/scroll-area'
import { useCopyToClipboard } from '@/hooks/use-copy-to-clipboard'

import { getLogRequestPayload, type RequestPayloadRecord } from '../../api'

interface RequestPayloadDialogProps {
  requestId: string
  open: boolean
  onOpenChange: (open: boolean) => void
}

function formatBody(raw: string): string {
  if (!raw) return ''
  try {
    return JSON.stringify(JSON.parse(raw), null, 2)
  } catch {
    return raw
  }
}

export function RequestPayloadDialog({
  requestId,
  open,
  onOpenChange,
}: RequestPayloadDialogProps) {
  const { t } = useTranslation()
  const { copiedText, copyToClipboard } = useCopyToClipboard({ notify: false })
  const [loading, setLoading] = useState(false)
  const [items, setItems] = useState<RequestPayloadRecord[]>([])
  const [error, setError] = useState('')

  useEffect(() => {
    if (!open || !requestId) return
    let active = true
    setLoading(true)
    setError('')
    getLogRequestPayload(requestId)
      .then((data) => {
        if (active) setItems(data.items ?? [])
      })
      .catch((err: unknown) => {
        if (active) setError(err instanceof Error ? err.message : String(err))
      })
      .finally(() => {
        if (active) setLoading(false)
      })
    return () => {
      active = false
    }
  }, [open, requestId])

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={t('请求报文')}
      description={t('仅保留最近 24 小时的客户请求报文')}
      contentClassName='sm:max-w-3xl'
      contentHeight='min(72dvh, 720px)'
      bodyClassName='space-y-3'
    >
      {loading ? (
        <div className='text-muted-foreground flex items-center gap-2 text-sm'>
          <Loader2 className='size-4 animate-spin' />
          {t('加载中...')}
        </div>
      ) : error ? (
        <p className='text-destructive text-sm'>{error}</p>
      ) : items.length === 0 ? (
        <p className='text-muted-foreground text-sm'>
          {t(
            '没有找到该请求的报文：可能已超过 24 小时保留期，或该请求没有原始报文。'
          )}
        </p>
      ) : (
        <ScrollArea className='max-h-[560px] pr-3'>
          <div className='space-y-3'>
            {items.map((item) => (
              <div key={item.id} className='bg-muted/40 rounded-md border p-3'>
                <div className='text-muted-foreground mb-2 flex flex-wrap gap-x-4 gap-y-1 text-xs'>
                  <span>
                    {item.method} {item.request_path}
                  </span>
                  <span>{item.model_name}</span>
                  <span>{item.content_type || '-'}</span>
                  <span>
                    {t('原始大小')}: {item.body_bytes} B
                  </span>
                  {item.truncated && (
                    <span className='text-destructive'>{t('已截断')}</span>
                  )}
                </div>
                {item.body ? (
                  <div className='relative'>
                    <Button
                      variant='ghost'
                      size='sm'
                      className='absolute top-1 right-1 h-8 w-8 p-0'
                      onClick={() => copyToClipboard(item.body)}
                      title={t('Copy to clipboard')}
                    >
                      {copiedText === item.body ? (
                        <Check className='size-4 text-green-600' />
                      ) : (
                        <Copy className='size-4' />
                      )}
                    </Button>
                    <pre className='max-w-full overflow-x-auto pr-8 font-mono text-xs leading-relaxed whitespace-pre-wrap break-words'>
                      {formatBody(item.body)}
                    </pre>
                  </div>
                ) : (
                  <p className='text-muted-foreground text-xs'>
                    {t('该请求体未保存原始内容')}
                    {item.body_omitted_reason
                      ? ` (${item.body_omitted_reason})`
                      : ''}
                  </p>
                )}
              </div>
            ))}
          </div>
        </ScrollArea>
      )}
    </Dialog>
  )
}
