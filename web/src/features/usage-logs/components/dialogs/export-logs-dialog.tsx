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
import { getRouteApi } from '@tanstack/react-router'
import { Download, Loader2 } from 'lucide-react'
import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { useStatus } from '@/hooks/use-status'
import { handleServerError } from '@/lib/handle-server-error'
import { getServerErrorMessage } from '@/lib/server-error-message'

import { createLogExportTask, getLogExportTask } from '../../api'
import { buildApiParams, getDefaultTimeRange } from '../../lib/utils'
import { CompactDateTimeRangePicker } from '../compact-date-time-range-picker'
import { useLogsViewScope } from '../usage-logs-provider'

const route = getRouteApi('/_authenticated/usage-logs/$section')
const DAY_MS = 24 * 60 * 60 * 1000
const MAX_LOG_RANGE_DAYS = 15
const DEFAULT_MAX_RANGE_DAYS = MAX_LOG_RANGE_DAYS
const POLL_INTERVAL_MS = 2000

type ExportPhase = 'idle' | 'running' | 'done' | 'failed'

/**
 * Export button for the common logs page. It asks for a time range, queues a
 * background task on the server, then polls its progress and finally hands the
 * user a download link. The browser never holds the whole CSV in memory, which
 * is what used to freeze the page on big ranges.
 */
export function ExportLogsDialog() {
  const { t } = useTranslation()
  const searchParams = route.useSearch()
  const { canManageScope, isAdminView } = useLogsViewScope()
  const { status } = useStatus()
  const [open, setOpen] = useState(false)
  const [range, setRange] = useState<{ start?: Date; end?: Date }>({})
  const [phase, setPhase] = useState<ExportPhase>('idle')
  const [processed, setProcessed] = useState(0)
  const [downloadUrl, setDownloadUrl] = useState('')
  const [note, setNote] = useState<string | null>(null)
  const timerRef = useRef<number | null>(null)

  const stopPolling = useCallback(() => {
    if (timerRef.current !== null) {
      window.clearTimeout(timerRef.current)
      timerRef.current = null
    }
  }, [])

  useEffect(() => stopPolling, [stopPolling])

  if (!canManageScope && status?.log_export_enabled === false) return null

  const maxDays = Math.min(
    status?.log_max_range_days || DEFAULT_MAX_RANGE_DAYS,
    MAX_LOG_RANGE_DAYS
  )
  const startMs = range.start?.getTime()
  const endMs = range.end?.getTime()
  let rangeError: string | null = null
  if (startMs !== undefined && endMs !== undefined) {
    if (endMs < startMs) {
      rangeError = t('End time must be after start time')
    } else if (Math.min(endMs, Date.now()) - startMs > maxDays * DAY_MS) {
      rangeError = t('The time range cannot exceed {{days}} days', {
        days: maxDays,
      })
    }
  }
  const exporting = phase === 'running'
  const canExport =
    startMs !== undefined && endMs !== undefined && !rangeError && !exporting

  const poll = useCallback(
    (taskId: string) => {
      stopPolling()
      const tick = async () => {
        try {
          const task = await getLogExportTask(taskId)
          if (task.status === 'succeeded') {
            setPhase('done')
            setProcessed(task.rows)
            setDownloadUrl(task.download_url)
            setNote(null)
            return
          }
          if (task.status === 'failed') {
            setPhase('failed')
            setNote(task.error || t('Failed to export logs'))
            toast.error(t('Failed to export logs'))
            return
          }
          setProcessed(task.processed)
          timerRef.current = window.setTimeout(tick, POLL_INTERVAL_MS)
        } catch (error) {
          // 429（别人正在导出、间隔太短、每小时次数超限）要把后端文案原样显示。
          const message = getServerErrorMessage(error, t('Failed to export logs'))
          setPhase('failed')
          setNote(message)
          handleServerError(error, message)
        }
      }
      void tick()
    },
    [stopPolling, t]
  )

  const handleOpenChange = (nextOpen: boolean) => {
    if (nextOpen) {
      const defaults = getDefaultTimeRange()
      setRange({
        start: searchParams.startTime
          ? new Date(searchParams.startTime)
          : defaults.start,
        end: searchParams.endTime
          ? new Date(searchParams.endTime)
          : defaults.end,
      })
      setPhase('idle')
      setProcessed(0)
      setDownloadUrl('')
      setNote(null)
    } else {
      // 关闭对话框只停止轮询；后台任务继续跑，重新打开再点导出即可查看进度。
      stopPolling()
    }
    setOpen(nextOpen)
  }

  const handleExport = async () => {
    if (!range.start || !range.end) return
    setPhase('running')
    setProcessed(0)
    setDownloadUrl('')
    setNote(null)
    try {
      const params = {
        ...buildApiParams({
          page: 1,
          pageSize: 1,
          searchParams,
          isAdmin: isAdminView,
        }),
        p: undefined,
        page_size: undefined,
        start_timestamp: Math.floor(range.start.getTime() / 1000),
        end_timestamp: Math.floor(range.end.getTime() / 1000),
      }
      const task = await createLogExportTask(params, isAdminView)
      if (task.status === 'succeeded' && task.download_url) {
        setPhase('done')
        setProcessed(task.rows)
        setDownloadUrl(task.download_url)
        return
      }
      poll(task.task_id)
    } catch (error) {
      const message = getServerErrorMessage(error, t('Failed to export logs'))
      setPhase('failed')
      setNote(message)
      handleServerError(error, message)
    }
  }

  const handleDownload = () => {
    if (!downloadUrl) return
    window.location.href = downloadUrl
  }

  return (
    <Dialog
      open={open}
      onOpenChange={handleOpenChange}
      trigger={
        <Button type='button' variant='outline'>
          {t('Export')}
        </Button>
      }
      title={t('Export logs')}
      description={t(
        'Choose a time range of up to {{days}} days. The other filters on this page also apply.',
        { days: maxDays }
      )}
      contentClassName='sm:max-w-md'
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            onClick={() => handleOpenChange(false)}
          >
            {t('Close')}
          </Button>
          {phase === 'done' ? (
            <Button type='button' onClick={handleDownload}>
              <Download className='size-4' />
              {t('Download CSV')}
            </Button>
          ) : (
            <Button
              type='button'
              onClick={handleExport}
              disabled={!canExport}
              aria-busy={exporting}
            >
              {exporting && <Loader2 className='animate-spin' />}
              {t('Export')}
            </Button>
          )}
        </>
      }
    >
      <div className='space-y-2'>
        <CompactDateTimeRangePicker
          start={range.start}
          end={range.end}
          onChange={setRange}
        />
        {rangeError && (
          <p role='alert' className='text-destructive text-sm'>
            {rangeError}
          </p>
        )}
        {exporting && (
          <p aria-live='polite' className='text-muted-foreground text-sm'>
            {t('Exported {{count}} logs', { count: processed })}
          </p>
        )}
        {phase === 'done' && (
          <p aria-live='polite' className='text-sm'>
            {t('Export finished, {{count}} logs ready to download', {
              count: processed,
            })}
          </p>
        )}
        {phase === 'idle' && (
          <p className='text-muted-foreground text-xs'>
            {t(
              '单次导出最多 100 万行、最长 30 分钟；两次导出至少间隔 5 分钟，每小时最多 3 次。超过上限会自动中止，缩小时间范围或增加筛选条件即可。'
            )}
          </p>
        )}
        {note && <p className='text-destructive text-sm'>{note}</p>}
      </div>
    </Dialog>
  )
}
