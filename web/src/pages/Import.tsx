import { AlertCircle, ArrowLeft, Check, ExternalLink, FileBox, Import as ImportIcon, KeyRound, Loader2, Lock } from 'lucide-react'
import { useAtom } from 'jotai'
import { useState } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router'
import { authAtom } from '../atoms/auth'
import { ApiError, formatBytes } from '../lib/api'
import { previewImport, providerLabel, saveThingiverseToken, startImport, type ImportPreview } from '../lib/imports'

function hostProvider(value: string): 'printables' | 'thingiverse' | null {
  try {
    const host = new URL(value).hostname.toLowerCase()
    if (host === 'printables.com' || host === 'www.printables.com') return 'printables'
    if (host === 'thingiverse.com' || host === 'www.thingiverse.com') return 'thingiverse'
  } catch { /* not a URL yet */ }
  return null
}

export function Import() {
  const [auth] = useAtom(authAtom)
  const navigate = useNavigate()
  const [params] = useSearchParams()
  const [url, setUrl] = useState(params.get('url') ?? '')
  const [preview, setPreview] = useState<ImportPreview | null>(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState('')
  const [tokenNeeded, setTokenNeeded] = useState(false)
  const [token, setToken] = useState('')
  const detected = hostProvider(url)

  if (!auth.user) return null

  async function runPreview() {
    setBusy('preview')
    setError('')
    setPreview(null)
    setTokenNeeded(false)
    try {
      setPreview(await previewImport(url.trim(), auth.csrf))
    } catch (err) {
      if (err instanceof ApiError && (err.code === 'thingiverse_token_required' || err.code === 'thingiverse_token_invalid')) {
        setTokenNeeded(true)
        setError(err.message)
      } else {
        setError(err instanceof ApiError ? err.message : 'Could not read that model.')
      }
    } finally {
      setBusy('')
    }
  }

  async function doPreview() {
    if (!url.trim() || busy) return
    await runPreview()
  }

  async function saveToken(e: React.FormEvent) {
    e.preventDefault()
    if (!token.trim() || busy) return
    setBusy('token')
    setError('')
    try {
      await saveThingiverseToken(token.trim(), auth.csrf)
      setToken('')
      setTokenNeeded(false)
      setBusy('')
      await runPreview()
    } catch (err) {
      setError(err instanceof ApiError ? err.message : 'Could not save the Thingiverse token.')
      setBusy('')
    }
  }

  async function doImport() {
    if (!preview || busy) return
    setBusy('import')
    setError('')
    try {
      const res = await startImport(preview.sourceUrl, auth.csrf)
      navigate(`/model/${res.model.id}/${res.model.slug}?import=${res.job.id}`)
    } catch (err) {
      setError(err instanceof ApiError ? err.message : 'Could not start the import.')
      setBusy('')
    }
  }

  return (
    <main className="container-page max-w-[860px] py-10">
      <Link to="/upload" className="mb-5 inline-flex items-center gap-1 text-xs font-semibold text-muted hover:text-ink"><ArrowLeft className="h-3.5 w-3.5" /> Back to upload</Link>
      <h1 className="text-3xl font-bold text-ink">Import from a link</h1>
      <p className="mt-1 text-sm text-muted">Paste a Printables or Thingiverse model link. The import starts as a private draft so you can review it before publishing.</p>

      {!auth.settings.importEnabled && (
        <div className="mt-6 border border-warning/50 bg-warning/10 px-4 py-3 text-sm text-ink">Import is disabled on this instance.</div>
      )}

      <section className="card-line mt-6 p-5">
        <label className="block">
          <span className="mb-2 flex items-center gap-2 text-[13px] font-bold text-ink"><ImportIcon className="h-4 w-4 text-brand" /> Model URL</span>
          <input
            className="input-line"
            type="url"
            value={url}
            onChange={(e) => { setUrl(e.target.value); setPreview(null); setError(''); setTokenNeeded(false) }}
            placeholder="https://www.printables.com/model/… or https://www.thingiverse.com/thing:…"
            disabled={!auth.settings.importEnabled || busy === 'import'}
          />
        </label>
        <div className="mt-2 flex flex-wrap items-center gap-2 text-[11px] text-muted">
          {detected ? <span className="border border-line bg-canvas px-2 py-0.5 font-semibold text-ink">{providerLabel(detected)}</span> : <span>Supported: Printables and Thingiverse.</span>}
          {detected === 'thingiverse' && <span className="flex items-center gap-1"><KeyRound className="h-3 w-3" /> Your Thingiverse API token is required.</span>}
        </div>
        <div className="mt-4 flex flex-wrap gap-2">
          <button type="button" className="btn-primary" onClick={doPreview} disabled={!url.trim() || !auth.settings.importEnabled || !!busy}>
            {busy === 'preview' ? <><Loader2 className="h-4 w-4 animate-spin" /> Reading model…</> : 'Preview import'}
          </button>
          {preview && <button type="button" className="btn-secondary" onClick={() => { setPreview(null); setError('') }} disabled={!!busy}>Clear</button>}
        </div>
        {error && <div className="mt-4 flex gap-2 border border-danger/30 bg-danger/5 px-3 py-2 text-xs leading-5 text-danger"><AlertCircle className="mt-0.5 h-4 w-4 shrink-0" /> {error}</div>}
      </section>

      {tokenNeeded && (
        <section className="card-line mt-5 p-5">
          <h2 className="flex items-center gap-2 font-display text-lg font-bold text-ink"><KeyRound className="h-4 w-4 text-brand" /> Thingiverse API token</h2>
          <p className="mt-1 text-xs leading-5 text-muted">
            Thingiverse has no anonymous API. Create an App Token at{' '}
            <a href="https://www.thingiverse.com/apps/create" target="_blank" rel="noopener noreferrer" className="font-semibold text-brand-strong hover:underline">thingiverse.com/apps/create</a>{' '}
            and paste it here. It is stored encrypted and only used for your imports.
          </p>
          <form onSubmit={saveToken} className="mt-4 flex flex-wrap items-end gap-2">
            <label className="min-w-[240px] flex-1"><span className="mb-2 block text-[13px] font-bold text-ink">App Token</span><input className="input-line" type="password" value={token} onChange={(e) => setToken(e.target.value)} placeholder="Paste the token" autoComplete="off" /></label>
            <button className="btn-primary" disabled={!token.trim() || !!busy}>{busy === 'token' ? <Loader2 className="h-4 w-4 animate-spin" /> : 'Save and continue'}</button>
          </form>
        </section>
      )}

      {preview && (
        <section className="card-line mt-5 overflow-hidden">
          <div className="flex flex-wrap items-start justify-between gap-3 border-b border-line bg-canvas p-5">
            <div className="min-w-0">
              <p className="text-[11px] font-bold uppercase tracking-wide text-brand-strong">From {providerLabel(preview.provider)}</p>
              <h2 className="mt-1 font-display text-2xl font-bold leading-tight text-ink">{preview.title}</h2>
              <p className="mt-1 text-xs text-muted">
                by {preview.authorUrl ? <a href={preview.authorUrl} target="_blank" rel="noopener noreferrer" className="font-semibold text-ink hover:underline">{preview.authorName}</a> : preview.authorName}
                {preview.categoryName ? ` · ${preview.categoryName}` : ''}
              </p>
            </div>
            <a href={preview.sourceUrl} target="_blank" rel="noopener noreferrer" className="btn-secondary !min-h-8 !px-2 !text-[11px]"><ExternalLink className="h-3.5 w-3.5" /> Original</a>
          </div>

          <div className="grid gap-5 p-5 sm:grid-cols-[1fr_240px]">
            <div>
              <h3 className="text-[13px] font-bold text-ink">Files that will be imported</h3>
              <div className="mt-2 border border-line">
                {preview.files.map((f, i) => (
                  <div key={`${f.name}-${i}`} className="flex items-center gap-2 border-b border-line px-3 py-2 text-xs last:border-0">
                    <FileBox className="h-4 w-4 shrink-0 text-brand" />
                    <span className="min-w-0 flex-1 truncate">{f.name}</span>
                    <span className="shrink-0 text-[10px] font-bold uppercase text-muted">{f.format}</span>
                    {f.sizeBytes > 0 && <span className="shrink-0 text-[10px] text-muted">{formatBytes(f.sizeBytes)}</span>}
                  </div>
                ))}
              </div>
              <p className="mt-2 text-[11px] text-muted">
                {preview.totalFiles} file{preview.totalFiles === 1 ? '' : 's'} · {preview.images.length} image{preview.images.length === 1 ? '' : 's'}
                {preview.totalBytes > 0 ? ` · ~${formatBytes(preview.totalBytes)}` : ''}
                {preview.tags.length > 0 ? ` · ${preview.tags.slice(0, 6).map((t) => `#${t}`).join(' ')}` : ''}
              </p>
            </div>

            <aside className="space-y-3">
              <div className={`border px-3 py-2.5 text-xs leading-5 ${preview.publishAllowed ? 'border-success/40 bg-success/5 text-ink' : 'border-warning/50 bg-warning/10 text-ink'}`}>
                <p className="flex items-center gap-1.5 font-bold">{preview.publishAllowed ? <Check className="h-3.5 w-3.5 text-success" /> : <Lock className="h-3.5 w-3.5" />} {preview.license.name || 'Unknown license'}</p>
                {preview.license.url && <a href={preview.license.url} target="_blank" rel="noopener noreferrer" className="mt-1 block text-[10px] font-semibold text-brand-strong hover:underline">License details</a>}
                <p className="mt-1 text-[10px] text-muted">{preview.publishAllowed ? 'You can publish this import after reviewing it.' : 'This license allows a private copy only. Publishing will be disabled.'}</p>
              </div>
              <div className="border border-line bg-canvas px-3 py-2.5 text-[11px] leading-5 text-muted">
                The model is created as a <strong className="text-ink">private draft</strong>. Files download in the background, then you can edit and publish it.
              </div>
              {preview.existingModelId ? (
                <Link to={`/model/${preview.existingModelId}/${preview.existingModelSlug || '_'}`} className="btn-secondary w-full">Open existing import</Link>
              ) : (
                <button type="button" className="btn-primary w-full" onClick={doImport} disabled={!auth.settings.importEnabled || !!busy}>
                  {busy === 'import' ? <><Loader2 className="h-4 w-4 animate-spin" /> Starting…</> : 'Import as private draft'}
                </button>
              )}
            </aside>
          </div>
          {preview.description && (
            <details className="border-t border-line px-5 py-3 text-xs text-muted">
              <summary className="cursor-pointer font-semibold text-ink">Description preview</summary>
              <p className="mt-2 line-clamp-6 whitespace-pre-wrap leading-5">{preview.description}</p>
            </details>
          )}
        </section>
      )}

      <section className="mt-6 grid gap-4 sm:grid-cols-2">
        <div className="card-line p-4 text-xs leading-5 text-muted">
          <h2 className="font-display text-sm font-bold text-ink">Printables</h2>
          <p className="mt-1">Public models import with no account or token. Paste a <code className="text-ink">/model/…</code> link.</p>
        </div>
        <div className="card-line p-4 text-xs leading-5 text-muted">
          <h2 className="font-display text-sm font-bold text-ink">Thingiverse</h2>
          <p className="mt-1">Needs your own App Token. Paste a <code className="text-ink">/thing:…</code> link after saving the token.</p>
        </div>
      </section>
    </main>
  )
}
