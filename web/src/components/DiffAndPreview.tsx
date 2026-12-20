import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  CheckCircle2,
  ExternalLink,
  MessageSquarePlus,
  Monitor,
  Pin,
  Play,
  Send,
  Smartphone,
  Square,
  Tablet,
  Trash2,
  X,
} from 'lucide-react'
import { api } from '../api'
import type { DiffFile, IssueComment } from '../types'

// --- 1. Interactive GitHub/Jira Diff Viewer with Inline Line Comments ---

export function InteractiveDiffViewer({
  projectKey,
  issueKey,
  branchName,
  comments,
  onCommentAdded,
}: {
  projectKey: string
  issueKey: string
  branchName: string
  comments: IssueComment[]
  onCommentAdded: () => void
}) {
  const [activeFile, setActiveFile] = useState<string>('')
  const [commentTarget, setCommentTarget] = useState<{ filePath: string; line: number } | null>(null)
  const [draft, setDraft] = useState('')

  const diffQuery = useQuery({
    queryKey: ['issue-diff', projectKey, issueKey],
    queryFn: () => api.getIssueDiff(projectKey, issueKey),
  })

  const inlineCommentMut = useMutation({
    mutationFn: ({ filePath, line, body }: { filePath: string; line: number; body: string }) =>
      api.addComment(projectKey, issueKey, body, filePath, line),
    onSuccess: () => {
      setDraft('')
      setCommentTarget(null)
      onCommentAdded()
    },
  })

  if (diffQuery.isLoading) {
    return <div className="p-4 text-xs text-[var(--text-muted)]">Loading structured diff...</div>
  }

  const files: DiffFile[] = diffQuery.data?.files ?? []
  if (!diffQuery.data?.available || files.length === 0) {
    return (
      <div className="rounded-md border border-dashed border-[var(--border-subtle)] p-6 text-center text-xs text-[var(--text-muted)]">
        No commits on branch <code className="font-mono">{branchName}</code> relative to{' '}
        <code className="font-mono">{diffQuery.data?.target || 'main'}</code> yet.
      </div>
    )
  }

  const shownFiles = activeFile ? files.filter((f) => f.path === activeFile) : files
  const inlineCommentsByKey = new Map<string, IssueComment[]>()
  for (const c of comments) {
    if (c.file_path && c.line_number) {
      const k = `${c.file_path}:${c.line_number}`
      inlineCommentsByKey.set(k, [...(inlineCommentsByKey.get(k) ?? []), c])
    }
  }

  return (
    <div className="space-y-3">
      {/* File Jump Bar */}
      <div className="flex flex-wrap items-center gap-1.5">
        <button
          onClick={() => setActiveFile('')}
          className={`px-2 py-1 rounded text-[11px] font-semibold border ${
            activeFile === ''
              ? 'border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand)]'
              : 'border-[var(--border-subtle)] text-[var(--text-secondary)]'
          }`}
        >
          All Files ({files.length})
        </button>
        {files.map((f) => (
          <button
            key={f.path}
            onClick={() => setActiveFile(activeFile === f.path ? '' : f.path)}
            className={`inline-flex items-center gap-1.5 px-2 py-1 rounded text-[11px] font-mono border ${
              activeFile === f.path
                ? 'border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand)]'
                : 'border-[var(--border-subtle)] text-[var(--text-secondary)] hover:bg-[var(--bg-subtle)]'
            }`}
          >
            <span>{f.path}</span>
            <span className="text-emerald-600 dark:text-emerald-400">+{f.additions}</span>
            <span className="text-red-600 dark:text-red-400">-{f.deletions}</span>
          </button>
        ))}
      </div>

      {/* File Diff Blocks */}
      {shownFiles.map((file) => (
        <div key={file.path} className="rounded-md border border-[var(--border-subtle)] overflow-hidden">
          <div className="flex items-center justify-between px-3 py-2 bg-[var(--bg-sidebar)] border-b border-[var(--border-subtle)] text-xs font-mono">
            <span className="font-semibold text-[var(--text-primary)]">{file.path}</span>
            <span className="text-[11px]">
              <span className="text-emerald-600 dark:text-emerald-400 mr-2">+{file.additions}</span>
              <span className="text-red-600 dark:text-red-400">-{file.deletions}</span>
            </span>
          </div>

          <div className="overflow-x-auto font-mono text-[11px] leading-5 bg-[var(--bg-canvas)]">
            {file.lines.map((ln, idx) => {
              const lineNum = ln.new_line || ln.old_line || 0
              const key = `${file.path}:${lineNum}`
              const lineComments = lineNum > 0 ? inlineCommentsByKey.get(key) ?? [] : []
              const isCommenting =
                commentTarget?.filePath === file.path && commentTarget?.line === lineNum && lineNum > 0

              const rowBg =
                ln.type === 'add'
                  ? 'bg-emerald-50/80 dark:bg-emerald-950/35'
                  : ln.type === 'del'
                    ? 'bg-red-50/80 dark:bg-red-950/35'
                    : ln.type === 'hunk'
                      ? 'bg-blue-50/60 dark:bg-blue-950/30 text-[var(--text-muted)]'
                      : ''

              return (
                <div key={idx}>
                  <div className={`group flex items-stretch ${rowBg} hover:brightness-95 dark:hover:brightness-110`}>
                    <span className="w-10 shrink-0 text-right pr-2 select-none text-[var(--text-muted)] border-r border-[var(--border-subtle)]/50">
                      {ln.old_line || ''}
                    </span>
                    <span className="w-10 shrink-0 text-right pr-2 select-none text-[var(--text-muted)] border-r border-[var(--border-subtle)]/50">
                      {ln.new_line || ''}
                    </span>
                    <span className="w-6 shrink-0 flex items-center justify-center">
                      {ln.type !== 'hunk' && lineNum > 0 && (
                        <button
                          type="button"
                          title={`Comment on ${file.path}:${lineNum}`}
                          onClick={() => setCommentTarget({ filePath: file.path, line: lineNum })}
                          className="opacity-0 group-hover:opacity-100 text-[var(--brand)] p-0.5"
                        >
                          <MessageSquarePlus className="w-3.5 h-3.5" />
                        </button>
                      )}
                    </span>
                    <span className="flex-1 whitespace-pre px-2">
                      {ln.type === 'add' ? '+' : ln.type === 'del' ? '-' : ln.type === 'context' ? ' ' : ''}
                      {ln.content}
                    </span>
                  </div>

                  {/* Inline comments attached to this exact line */}
                  {lineComments.map((c) => (
                    <div
                      key={c.id}
                      className="mx-6 my-1.5 p-2.5 rounded border border-[var(--brand)]/40 bg-[var(--brand-soft)]/25 font-sans text-xs"
                    >
                      <div className="flex items-center justify-between mb-1">
                        <span className="font-bold text-[var(--text-primary)]">{c.author_name}</span>
                        <span className="text-[10px] text-[var(--text-muted)]">
                          {file.path}:{lineNum}
                        </span>
                      </div>
                      <p className="text-[var(--text-secondary)] whitespace-pre-wrap">{c.body}</p>
                    </div>
                  ))}

                  {/* Inline comment composer */}
                  {isCommenting && (
                    <div className="mx-6 my-2 p-3 rounded border border-[var(--brand)] bg-[var(--bg-card)] font-sans text-xs space-y-2">
                      <div className="flex items-center justify-between text-[11px] font-semibold text-[var(--text-muted)]">
                        <span>
                          Inline comment on <code>{file.path}:{lineNum}</code> (tip: tag @agent to request a fix)
                        </span>
                        <button onClick={() => setCommentTarget(null)}>
                          <X className="w-3.5 h-3.5" />
                        </button>
                      </div>
                      <textarea
                        rows={2}
                        autoFocus
                        value={draft}
                        onChange={(e) => setDraft(e.target.value)}
                        placeholder="Leave review feedback or @marcus-backend please handle nil case..."
                        className="w-full p-2 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)] focus:outline-none focus:border-[var(--brand)]"
                      />
                      <div className="flex justify-end gap-2">
                        <button
                          onClick={() => setCommentTarget(null)}
                          className="px-2.5 py-1 rounded hover:bg-[var(--bg-subtle)]"
                        >
                          Cancel
                        </button>
                        <button
                          disabled={!draft.trim() || inlineCommentMut.isPending}
                          onClick={() =>
                            inlineCommentMut.mutate({ filePath: file.path, line: lineNum, body: draft })
                          }
                          className="inline-flex items-center gap-1 px-3 py-1 rounded bg-[var(--brand)] text-white font-semibold disabled:opacity-40"
                        >
                          <Send className="w-3 h-3" /> Post Inline Comment
                        </button>
                      </div>
                    </div>
                  )}
                </div>
              )
            })}
          </div>
        </div>
      ))}
    </div>
  )
}

// --- 2. Ephemeral Live Preview + Persisted Visual Review Annotations ---

export function LivePreviewPane({ projectKey, issueKey }: { projectKey: string; issueKey: string }) {
  const qc = useQueryClient()
  const [viewport, setViewport] = useState<'desktop' | 'tablet' | 'mobile'>('desktop')
  const [pinMode, setPinMode] = useState(false)
  const [pendingPin, setPendingPin] = useState<{ x: number; y: number } | null>(null)
  const [pinNote, setPinNote] = useState('')
  const [errMsg, setErrMsg] = useState('')

  const previewQuery = useQuery({
    queryKey: ['preview', projectKey, issueKey],
    queryFn: () => api.getPreview(projectKey, issueKey),
  })

  const annotationsQuery = useQuery({
    queryKey: ['annotations', projectKey, issueKey],
    queryFn: () => api.listAnnotations(projectKey, issueKey),
  })

  const startMut = useMutation({
    mutationFn: () => api.startPreview(projectKey, issueKey),
    onSuccess: () => {
      setErrMsg('')
      void qc.invalidateQueries({ queryKey: ['preview', projectKey, issueKey] })
    },
    onError: (e: Error) => setErrMsg(e.message),
  })

  const stopMut = useMutation({
    mutationFn: () => api.stopPreview(projectKey, issueKey),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ['preview', projectKey, issueKey] }),
  })

  const addPinMut = useMutation({
    mutationFn: (payload: { x: number; y: number; note: string }) =>
      api.createAnnotation(projectKey, issueKey, {
        viewport,
        x_pct: payload.x,
        y_pct: payload.y,
        url_path: '/',
        note: payload.note,
      }),
    onSuccess: () => {
      setPendingPin(null)
      setPinNote('')
      setPinMode(false)
      void qc.invalidateQueries({ queryKey: ['annotations', projectKey, issueKey] })
    },
  })

  const resolveMut = useMutation({
    mutationFn: ({ id, resolved }: { id: string; resolved: boolean }) =>
      api.resolveAnnotation(projectKey, issueKey, id, resolved),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ['annotations', projectKey, issueKey] }),
  })

  const deleteMut = useMutation({
    mutationFn: (id: string) => api.deleteAnnotation(projectKey, issueKey, id),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ['annotations', projectKey, issueKey] }),
  })

  const inst = previewQuery.data
  const running = inst?.status === 'running'
  const isLoopback = window.location.hostname === '127.0.0.1' || window.location.hostname === 'localhost'
  const previewSrc = running ? ((isLoopback && inst.direct_url) || inst.proxy_path || '') : ''
  const annotations = annotationsQuery.data ?? []
  const frameWidth = viewport === 'mobile' ? '390px' : viewport === 'tablet' ? '768px' : '100%'

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          {running ? (
            <button
              onClick={() => stopMut.mutate()}
              className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded text-xs font-semibold bg-red-600 text-white hover:bg-red-700"
            >
              <Square className="w-3 h-3 fill-current" /> Stop Preview
            </button>
          ) : (
            <button
              onClick={() => startMut.mutate()}
              disabled={startMut.isPending}
              className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded text-xs font-semibold bg-[var(--brand)] text-white hover:bg-[var(--brand-hover)] disabled:opacity-50"
            >
              <Play className="w-3 h-3" /> {startMut.isPending ? 'Starting...' : 'Start Preview Server'}
            </button>
          )}

          {running && previewSrc && (
            <a
              href={previewSrc}
              target="_blank"
              rel="noreferrer"
              className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded text-xs border border-[var(--border-subtle)] hover:bg-[var(--bg-subtle)]"
            >
              Open Tab <ExternalLink className="w-3 h-3" />
            </a>
          )}
        </div>

        <div className="flex items-center gap-1.5">
          {(
            [
              ['desktop', Monitor],
              ['tablet', Tablet],
              ['mobile', Smartphone],
            ] as const
          ).map(([vp, Icon]) => (
            <button
              key={vp}
              onClick={() => setViewport(vp)}
              title={vp}
              className={`p-1.5 rounded border ${
                viewport === vp
                  ? 'border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand)]'
                  : 'border-[var(--border-subtle)] text-[var(--text-muted)]'
              }`}
            >
              <Icon className="w-3.5 h-3.5" />
            </button>
          ))}

          <button
            onClick={() => {
              setPinMode((v) => !v)
              setPendingPin(null)
            }}
            className={`inline-flex items-center gap-1 px-2.5 py-1.5 rounded text-xs font-semibold border ${
              pinMode
                ? 'border-amber-500 bg-amber-50 text-amber-900 dark:bg-amber-950/60 dark:text-amber-300'
                : 'border-[var(--border-subtle)] text-[var(--text-secondary)] hover:bg-[var(--bg-subtle)]'
            }`}
          >
            <Pin className="w-3.5 h-3.5" /> {pinMode ? 'Click Preview to Pin' : 'Add Pin'}
          </button>
        </div>
      </div>

      {errMsg && (
        <div className="p-2.5 rounded bg-red-50 dark:bg-red-950/40 text-red-700 dark:text-red-300 text-xs">{errMsg}</div>
      )}
      {inst?.status === 'failed' && inst.error && (
        <div className="p-2.5 rounded bg-red-50 dark:bg-red-950/40 text-red-700 dark:text-red-300 text-xs font-mono">
          {inst.error}
        </div>
      )}

      {/* Preview Viewport Frame + Pin Overlay */}
      <div className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-subtle)] p-3 flex justify-center overflow-x-auto">
        <div
          style={{ width: frameWidth }}
          className="relative h-[400px] bg-[var(--bg-canvas)] border border-[var(--border-strong)] rounded overflow-hidden shadow-sm transition-all"
        >
          {running && previewSrc ? (
            <iframe
              src={previewSrc}
              title={`Preview ${issueKey}`}
              className="w-full h-full border-0 bg-white"
            />
          ) : (
            <div className="w-full h-full flex items-center justify-center text-xs text-[var(--text-muted)] p-6 text-center">
              Configure a Preview Command in Project Settings → Workflow &amp; Budgets (e.g.,{' '}
              <code className="mx-1 font-mono">npm run dev -- --port $PORT</code>) and click Start Preview Server.
            </div>
          )}

          {/* Click capture overlay when pinning */}
          {pinMode && (
            <div
              onClick={(e) => {
                const rect = e.currentTarget.getBoundingClientRect()
                const x = Math.round(((e.clientX - rect.left) / rect.width) * 1000) / 10
                const y = Math.round(((e.clientY - rect.top) / rect.height) * 1000) / 10
                setPendingPin({ x, y })
              }}
              className="absolute inset-0 cursor-crosshair bg-amber-500/5"
            />
          )}

          {/* Persisted numbered pins */}
          {annotations.map((ann, idx) => (
            <div
              key={ann.id}
              style={{ left: `${ann.x_pct}%`, top: `${ann.y_pct}%` }}
              title={ann.note}
              className={`absolute -translate-x-1/2 -translate-y-1/2 w-5 h-5 rounded-full text-[10px] font-bold flex items-center justify-center shadow ring-2 ring-white ${
                ann.resolved ? 'bg-emerald-600 text-white' : 'bg-amber-500 text-white'
              }`}
            >
              {idx + 1}
            </div>
          ))}
        </div>
      </div>

      {/* New Pin Form */}
      {pendingPin && (
        <div className="p-3 rounded-md border border-amber-400 bg-amber-50/50 dark:bg-amber-950/30 space-y-2 text-xs">
          <div className="font-semibold text-[var(--text-primary)]">
            New Visual Pin at ({pendingPin.x}%, {pendingPin.y}%) on {viewport}
          </div>
          <div className="flex gap-2">
            <input
              autoFocus
              value={pinNote}
              onChange={(e) => setPinNote(e.target.value)}
              placeholder="Describe the UI tweak needed here..."
              className="flex-1 px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]"
            />
            <button
              disabled={!pinNote.trim() || addPinMut.isPending}
              onClick={() => addPinMut.mutate({ x: pendingPin.x, y: pendingPin.y, note: pinNote })}
              className="px-3 py-1.5 rounded bg-[var(--brand)] text-white font-semibold disabled:opacity-40"
            >
              Save Pin
            </button>
            <button onClick={() => setPendingPin(null)} className="px-2.5 py-1.5 rounded hover:bg-[var(--bg-subtle)]">
              Cancel
            </button>
          </div>
        </div>
      )}

      {/* Annotations List */}
      {annotations.length > 0 && (
        <div className="space-y-1.5">
          <div className="text-[11px] font-bold uppercase tracking-wider text-[var(--text-muted)]">
            Visual Review Pins ({annotations.filter((a) => !a.resolved).length} open)
          </div>
          {annotations.map((ann, idx) => (
            <div
              key={ann.id}
              className="flex items-center justify-between gap-2 px-3 py-2 rounded border border-[var(--border-subtle)] bg-[var(--bg-card)] text-xs"
            >
              <div className="flex items-center gap-2 min-w-0">
                <span className={`w-5 h-5 rounded-full text-[10px] font-bold inline-flex items-center justify-center shrink-0 text-white ${ann.resolved ? 'bg-emerald-600' : 'bg-amber-500'}`}>
                  {idx + 1}
                </span>
                <span className={`truncate ${ann.resolved ? 'line-through text-[var(--text-muted)]' : 'text-[var(--text-primary)]'}`}>
                  {ann.note}
                </span>
                <span className="text-[10px] font-mono text-[var(--text-muted)] shrink-0">
                  {ann.viewport} ({ann.x_pct}%, {ann.y_pct}%)
                </span>
              </div>
              <div className="flex items-center gap-1.5 shrink-0">
                <button
                  onClick={() => resolveMut.mutate({ id: ann.id, resolved: !ann.resolved })}
                  className="inline-flex items-center gap-1 px-2 py-1 rounded border border-[var(--border-subtle)] hover:bg-[var(--bg-subtle)] text-[11px]"
                >
                  <CheckCircle2 className="w-3 h-3 text-emerald-600" />
                  {ann.resolved ? 'Reopen' : 'Resolve'}
                </button>
                <button onClick={() => deleteMut.mutate(ann.id)} className="p-1 text-[var(--text-muted)] hover:text-red-600">
                  <Trash2 className="w-3.5 h-3.5" />
                </button>
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  )
}
