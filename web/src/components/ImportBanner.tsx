import { AlertCircle, CheckCircle2, ChevronRight, Loader2, RefreshCw, Trash2, X } from 'lucide-react'
import { useAtom } from 'jotai'
import { useEffect, useRef, useState } from 'react'
import { Link, useNavigate } from 'react-router'
import { authAtom } from '../atoms/auth'
import { ApiError, del, formatBytes } from '../lib/api'
import { cancelImport, getImportState, providerLabel, retryImport, type ImportState } from '../lib/imports'

const stageLabel: Record<string, string> = {
  queued: 'Waiting to start',
  resolving: 'Reading model metadata',
  downloading: 'Downloading files',
  images: 'Downloading images',
  finalizing: 'Finishing up',
  done: 'Done',
}

export function ImportBanner({ modelId, canEdit, onDone }: { modelId: string; canEdit: boolean; onDone?: () => void }) {
  const [auth] = useAtom(authAtom)
  const navigate = useNavigate()
  const [state, setState] = useState<ImportState | null>(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState('')
  const [tick, setTick] = useState(0)
  const notified = useRef('')

  useEffect(() => {
    if (!canEdit) return
    let cancelled = false
    let timer: number | undefined
    async function load() {
      try {
        const next = await getImportState(modelId)
        if (cancelled) return
        setState(next)
        if (next.job && (next.job.status === 'queued' || next.job.status === 'running')) {
          timer = window.setTimeout(load, 1500)
        } else if (next.job?.status === 'succeeded') {
          const key = `${next.job.id}:${next.job.finishedAt ?? 0}`
          if (notified.current !== key) {
            notified.current = key
            onDone?.()
          }
        }
      } catch {
        if (!cancelled) setState(null)
      }
    }
    load()
    return () => { cancelled = true; if (timer) window.clearTimeout(timer) }
  }, [modelId, canEdit, onDone, tick])

  if (!canEdit || !state?.job) return null
  const job = state.job
  const provenance = state.import
  const active = job.status === 'queued' || job.status === 'running'
  const progress = job.totalFiles > 0 ? Math.min(100, Math.round((job.completedFiles / job.totalFiles) * 100)) : 0

  async function retry() {
    if (!provenance || busy) return
    setBusy('retry')
    setError('')
    try {
      await retryImport(job.id, auth.csrf)
      setState((prev) => prev ? { ...prev, job: { ...prev.job!, status: 'queued', stage: 'queued', completedFiles: 0, bytesDone: 0, errorCode: '', errorMessage: '' } } : prev)
      setTick((n) => n + 1)
    } catch (err) {
      setError(err instanceof ApiError ? err.message : 'Could not retry the import.')
    } finally { setBusy('') }
  }

  async function cancel() {
    if (busy) return
    setBusy('cancel')
    setError('')
    try {
      const res = await cancelImport(job.id, auth.csrf)
      setState((prev) => prev ? { ...prev, job: res.job } : prev)
    } catch (err) {
      setError(err instanceof ApiError ? err.message : 'Could not cancel the import.')
    } finally { setBusy('') }
  }

  async function removeDraft() {
    if (busy || !confirm('Delete this imported draft and its files?')) return
    setBusy('delete')
    setError('')
    try {
      await del(`/api/models/${modelId}`, auth.csrf)
      navigate('/models')
    } catch (err) {
      setError(err instanceof ApiError ? err.message : 'Could not delete the draft.')
      setBusy('')
    }
  }

  if (job.status === 'succeeded') {
    if (state.model?.status === 'published') return null
    return (
      <div className="mb-5 border border-success/40 bg-success/5 p-4">
        <div className="flex flex-wrap items-center gap-3">
          <CheckCircle2 className="h-5 w-5 shrink-0 text-success" />
          <div className="min-w-0 flex-1">
            <p className="text-sm font-bold text-ink">Import finished</p>
            <p className="mt-0.5 text-xs text-muted">
              From {providerLabel(provenance?.provider)} by {provenance?.authorName || 'the original creator'}.
              Review the files and details, then publish when you are ready.
            </p>
          </div>
          <Link to={`/upload?edit=${modelId}`} className="btn-primary !min-h-8 !px-3 !text-[11px]">Review and publish <ChevronRight className="h-3.5 w-3.5" /></Link>
        </div>
        {error && <p className="mt-2 text-[11px] text-danger">{error}</p>}
      </div>
    )
  }

  if (job.status === 'failed' || job.status === 'canceled') {
    return (
      <div className="mb-5 border border-danger/30 bg-danger/5 p-4">
        <div className="flex flex-wrap items-center gap-3">
          <AlertCircle className="h-5 w-5 shrink-0 text-danger" />
          <div className="min-w-0 flex-1">
            <p className="text-sm font-bold text-ink">{job.status === 'canceled' ? 'Import canceled' : 'Import failed'}</p>
            <p className="mt-0.5 text-xs leading-5 text-muted">{job.errorMessage || 'The provider did not return the expected files.'}</p>
          </div>
          <button type="button" onClick={retry} disabled={!!busy} className="btn-secondary !min-h-8 !px-3 !text-[11px]">{busy === 'retry' ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <RefreshCw className="h-3.5 w-3.5" />} Retry</button>
          <button type="button" onClick={removeDraft} disabled={!!busy} className="flex items-center gap-1 text-[11px] font-semibold text-danger hover:underline"><Trash2 className="h-3.5 w-3.5" /> Delete draft</button>
        </div>
        {error && <p className="mt-2 text-[11px] text-danger">{error}</p>}
      </div>
    )
  }

  return (
    <div className="mb-5 border border-brand/30 bg-brand-soft/60 p-4">
      <div className="flex flex-wrap items-center gap-3">
        <Loader2 className="h-5 w-5 shrink-0 animate-spin text-brand-strong" />
        <div className="min-w-0 flex-1">
          <p className="text-sm font-bold text-ink">Importing from {providerLabel(provenance?.provider)}…</p>
          <p className="mt-0.5 text-xs text-muted">
            {stageLabel[job.stage] ?? job.stage}
            {job.totalFiles > 0 ? ` · ${job.completedFiles}/${job.totalFiles} files` : ''}
            {job.bytesDone > 0 ? ` · ${formatBytes(job.bytesDone)}` : ''}
          </p>
          {job.totalFiles > 0 && (
            <div className="mt-2 h-1.5 overflow-hidden bg-surface"><div className="h-full bg-brand transition-[width] duration-500" style={{ width: `${progress}%` }} /></div>
          )}
        </div>
        {active && <button type="button" onClick={cancel} disabled={!!busy} className="btn-secondary !min-h-8 !px-2 !text-[11px]"><X className="h-3.5 w-3.5" /> {busy === 'cancel' ? 'Canceling…' : 'Cancel'}</button>}
      </div>
      {error && <p className="mt-2 text-[11px] text-danger">{error}</p>}
    </div>
  )
}
