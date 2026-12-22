import { useEffect, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { AlertCircle, CheckCircle2, GitBranch, GitPullRequest, Loader2, Plus, Sparkles, Trash2 } from 'lucide-react'
import { api } from '../api'
import type { Epic } from '../types'
import { StatusLozenge } from './Badges'

const EPIC_COLORS = ['#6554C0', '#0052CC', '#00875A', '#FF8B00', '#00A3BF', '#DE350B']

export function EpicsDagView({
  projectKey,
  epics,
  onSelectIssue,
}: {
  projectKey: string
  epics: Epic[]
  onSelectIssue: (issueKey: string) => void
}) {
  const qc = useQueryClient()
  const [selectedEpicId, setSelectedEpicId] = useState<string>('')
  const [showNew, setShowNew] = useState(false)
  const [title, setTitle] = useState('')
  const [description, setDescription] = useState('')
  const [color, setColor] = useState(EPIC_COLORS[0])
  const [statusBanner, setStatusBanner] = useState<{ kind: 'info' | 'success' | 'error'; text: string } | null>(null)
  const [decomposingEpicId, setDecomposingEpicId] = useState<string | null>(null)

  useEffect(() => {
    const onDecompose = (ev: Event) => {
      const detail = (ev as CustomEvent<{ type: string; data?: { entity_id?: string; payload?: { epic_key?: string; agent?: string; exit_code?: number; error?: string } } }>).detail
      if (!detail) return
      const p = detail.data?.payload
      if (detail.type === 'started') {
        if (detail.data?.entity_id) setDecomposingEpicId(detail.data.entity_id)
        setStatusBanner({
          kind: 'info',
          text: `${p?.agent || 'Lead Architect'} is breaking down ${p?.epic_key || 'this Epic'} into stories and dependencies...`,
        })
      } else if (detail.type === 'finished') {
        setDecomposingEpicId(null)
        if ((p?.exit_code ?? 0) !== 0 || p?.error) {
          setStatusBanner({
            kind: 'error',
            text: `Decomposition of ${p?.epic_key || 'Epic'} failed (exit ${p?.exit_code ?? 1}): ${p?.error || 'Check container logs for details.'}`,
          })
        } else {
          setStatusBanner({
            kind: 'success',
            text: `${p?.agent || 'Lead Architect'} finished breaking down ${p?.epic_key || 'Epic'} — new stories and dependencies are now on your board.`,
          })
        }
        void qc.invalidateQueries({ queryKey: ['epics', projectKey] })
        void qc.invalidateQueries({ queryKey: ['issues', projectKey] })
        void qc.invalidateQueries({ queryKey: ['dag', projectKey] })
      }
    }
    window.addEventListener('cadence:epic-decompose', onDecompose)
    return () => window.removeEventListener('cadence:epic-decompose', onDecompose)
  }, [projectKey, qc])

  const decomposeMut = useMutation({
    mutationFn: (epicId: string) => api.decomposeEpic(projectKey, epicId),
    onMutate: (epicId) => setDecomposingEpicId(epicId),
    onSuccess: (res) => {
      setStatusBanner({
        kind: 'info',
        text: `${res.agent} is breaking down this Epic into ranked, dependency-linked stories...`,
      })
    },
    onError: (err: Error) => {
      setDecomposingEpicId(null)
      setStatusBanner({ kind: 'error', text: `Decomposition failed: ${err.message}` })
    },
  })

  const dagQuery = useQuery({
    queryKey: ['dag', projectKey, selectedEpicId],
    queryFn: () => api.getDAG(projectKey, selectedEpicId || undefined),
  })

  const createEpicMut = useMutation({
    mutationFn: () => api.createEpic(projectKey, { title, description, color }),
    onSuccess: () => {
      setTitle('')
      setDescription('')
      setShowNew(false)
      void qc.invalidateQueries({ queryKey: ['epics', projectKey] })
    },
  })

  const deleteEpicMut = useMutation({
    mutationFn: (epicId: string) => api.deleteEpic(projectKey, epicId),
    onSuccess: () => {
      setSelectedEpicId('')
      void qc.invalidateQueries({ queryKey: ['epics', projectKey] })
      void qc.invalidateQueries({ queryKey: ['issues', projectKey] })
    },
  })

  const nodes = dagQuery.data?.nodes ?? []
  const edges = dagQuery.data?.edges ?? []

  // SVG Layout dimensions
  const nodeW = 216
  const nodeH = 74
  const gapX = 72
  const gapY = 26
  const pad = 28

  const maxCol = nodes.reduce((m, n) => Math.max(m, n.column), 0)
  const maxRow = nodes.reduce((m, n) => Math.max(m, n.row), 0)
  const svgW = Math.max(720, pad * 2 + (maxCol + 1) * nodeW + maxCol * gapX)
  const svgH = Math.max(300, pad * 2 + (maxRow + 1) * nodeH + maxRow * gapY)

  const posMap = new Map(
    nodes.map((n) => [
      n.issue.id,
      {
        x: pad + n.column * (nodeW + gapX),
        y: pad + n.row * (nodeH + gapY),
        node: n,
      },
    ]),
  )

  return (
    <div className="p-6 space-y-6 overflow-y-auto h-full">
      {/* Header */}
      <div className="flex items-center justify-between">
        <div>
          <h1 className="text-lg font-bold text-[var(--text-primary)]">Epics & Dependency Graph</h1>
          <p className="text-xs text-[var(--text-muted)]">
            Epic stories integrate into a single epic branch and consolidate into one Pull Request when done.
          </p>
        </div>
        <button
          onClick={() => setShowNew((v) => !v)}
          className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded text-xs font-semibold bg-[var(--brand)] text-white hover:bg-[var(--brand-hover)]"
        >
          <Plus className="w-3.5 h-3.5" /> New Epic
        </button>
      </div>

      {statusBanner && (
        <div
          className={`flex items-center justify-between gap-3 p-3 rounded-md border text-xs font-medium ${
            statusBanner.kind === 'error'
              ? 'border-red-300 dark:border-red-900 bg-red-50 dark:bg-red-950/40 text-red-700 dark:text-red-300'
              : statusBanner.kind === 'success'
                ? 'border-emerald-300 dark:border-emerald-900 bg-emerald-50 dark:bg-emerald-950/40 text-emerald-700 dark:text-emerald-300'
                : 'border-[var(--brand)]/40 bg-[var(--brand-soft)]/30 text-[var(--text-primary)]'
          }`}
        >
          <div className="flex items-center gap-2 min-w-0">
            {statusBanner.kind === 'info' && <Loader2 className="w-3.5 h-3.5 shrink-0 animate-spin text-[var(--brand)]" />}
            {statusBanner.kind === 'success' && <CheckCircle2 className="w-3.5 h-3.5 shrink-0" />}
            {statusBanner.kind === 'error' && <AlertCircle className="w-3.5 h-3.5 shrink-0" />}
            <span>{statusBanner.text}</span>
          </div>
          {statusBanner.kind !== 'info' && (
            <button
              type="button"
              onClick={() => setStatusBanner(null)}
              className="text-[11px] opacity-70 hover:opacity-100 shrink-0"
            >
              Dismiss
            </button>
          )}
        </div>
      )}

      {showNew && (
        <form
          onSubmit={(e) => {
            e.preventDefault()
            if (title.trim()) createEpicMut.mutate()
          }}
          className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] p-4 space-y-3 max-w-xl"
        >
          <input
            autoFocus
            value={title}
            onChange={(e) => setTitle(e.target.value)}
            placeholder="Epic title (e.g., Multi-Tenant Billing)"
            className="w-full text-sm px-3 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)] focus:border-[var(--brand)] focus:outline-none"
          />
          <textarea
            rows={2}
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            placeholder="Epic goal and technical scope..."
            className="w-full text-xs px-3 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)] focus:border-[var(--brand)] focus:outline-none"
          />
          <div className="flex items-center justify-between">
            <div className="flex items-center gap-1.5">
              {EPIC_COLORS.map((c) => (
                <button
                  key={c}
                  type="button"
                  onClick={() => setColor(c)}
                  className={`w-5 h-5 rounded-sm ${color === c ? 'ring-2 ring-offset-2 ring-[var(--brand)]' : ''}`}
                  style={{ backgroundColor: c }}
                />
              ))}
            </div>
            <div className="flex gap-2">
              <button type="button" onClick={() => setShowNew(false)} className="px-3 py-1.5 rounded text-xs hover:bg-[var(--bg-subtle)]">
                Cancel
              </button>
              <button type="submit" className="px-3 py-1.5 rounded text-xs font-semibold bg-[var(--brand)] text-white">
                Create Epic
              </button>
            </div>
          </div>
        </form>
      )}

      {/* Epics Grid */}
      <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-4">
        {epics.map((ep) => {
          const pct = ep.total_issues > 0 ? Math.round((ep.done_issues / ep.total_issues) * 100) : 0
          const active = selectedEpicId === ep.id
          return (
            <div
              key={ep.id}
              onClick={() => setSelectedEpicId(active ? '' : ep.id)}
              className={`rounded-md border p-4 cursor-pointer transition bg-[var(--bg-card)] ${
                active ? 'border-[var(--brand)] ring-2 ring-[var(--brand)]/20' : 'border-[var(--border-subtle)] hover:border-[var(--border-strong)]'
              }`}
            >
              <div className="flex items-start justify-between gap-2 mb-2">
                <div className="flex items-center gap-2">
                  <span className="w-3 h-3 rounded-sm" style={{ backgroundColor: ep.color }} />
                  <span className="text-xs font-mono font-bold text-[var(--text-muted)]">{ep.key}</span>
                  <span className="text-[10px] uppercase font-bold px-1.5 py-0.5 rounded bg-[var(--bg-subtle)] text-[var(--text-secondary)]">
                    {ep.status}
                  </span>
                </div>
                <button
                  onClick={(e) => {
                    e.stopPropagation()
                    if (window.confirm(`Delete epic ${ep.key}? Issues will remain unlinked.`)) {
                      deleteEpicMut.mutate(ep.id)
                    }
                  }}
                  className="text-[var(--text-muted)] hover:text-red-600 p-1"
                >
                  <Trash2 className="w-3.5 h-3.5" />
                </button>
              </div>

              <h3 className="text-sm font-bold text-[var(--text-primary)] mb-1">{ep.title}</h3>
              {ep.description && (
                <p className="text-xs text-[var(--text-muted)] line-clamp-2 mb-3">{ep.description}</p>
              )}

              <div className="w-full h-1.5 rounded-full bg-[var(--bg-subtle)] overflow-hidden mb-1.5">
                <div className="h-full rounded-full" style={{ width: `${pct}%`, backgroundColor: ep.color }} />
              </div>
              <div className="flex items-center justify-between text-[11px] text-[var(--text-muted)] mb-2">
                <span>
                  {ep.done_issues} of {ep.total_issues} issues done
                </span>
                <span className="font-semibold">{pct}%</span>
              </div>

              <div className="pt-2 border-t border-[var(--border-subtle)] flex items-center justify-between gap-2 text-[11px] text-[var(--text-muted)]">
                <span className="inline-flex items-center gap-1 font-mono truncate flex-1 min-w-0" title={ep.integration_branch}>
                  <GitBranch className="w-3 h-3 shrink-0" />
                  <span className="truncate">{ep.integration_branch}</span>
                </span>
                {ep.status === 'open' && (
                  <button
                    onClick={(e) => {
                      e.stopPropagation()
                      decomposeMut.mutate(ep.id)
                    }}
                    disabled={decomposeMut.isPending || decomposingEpicId === ep.id}
                    title="Dispatch Lead Architect to create vertical stories & dependencies for this Epic"
                    className="inline-flex items-center gap-1 px-2 py-0.5 rounded border border-[var(--brand)]/40 bg-[var(--brand-soft)]/40 text-[var(--brand)] font-semibold hover:bg-[var(--brand-soft)] disabled:opacity-50 shrink-0"
                  >
                    {decomposingEpicId === ep.id ? (
                      <Loader2 className="w-3 h-3 animate-spin" />
                    ) : (
                      <Sparkles className="w-3 h-3" />
                    )}
                    {decomposingEpicId === ep.id ? 'Breaking Down...' : 'Break Down'}
                  </button>
                )}
                {ep.pr_url && (
                  <a
                    href={ep.pr_url}
                    target="_blank"
                    rel="noreferrer"
                    onClick={(e) => e.stopPropagation()}
                    className="inline-flex items-center gap-1 text-[var(--brand)] font-semibold hover:underline"
                  >
                    <GitPullRequest className="w-3 h-3" /> PR #{ep.pr_number}
                  </a>
                )}
              </div>
            </div>
          )
        })}
      </div>

      {/* Topological Dependency Graph (SVG) */}
      <section className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] overflow-hidden">
        <div className="flex items-center justify-between px-4 py-3 border-b border-[var(--border-subtle)] bg-[var(--bg-sidebar)]">
          <div>
            <h2 className="text-xs font-bold uppercase tracking-wider text-[var(--text-secondary)]">
              Topological Dependency Graph {selectedEpicId ? '(Filtered to Selected Epic)' : '(Full Project)'}
            </h2>
            <p className="text-[11px] text-[var(--text-muted)]">
              Prerequisites render left of dependents. Highlighted nodes are critical-path bottlenecks.
            </p>
          </div>
          {selectedEpicId && (
            <button
              onClick={() => setSelectedEpicId('')}
              className="text-xs font-semibold text-[var(--brand)] hover:underline"
            >
              Show All Project Issues
            </button>
          )}
        </div>

        {nodes.length === 0 ? (
          <div className="p-10 text-center text-xs text-[var(--text-muted)]">
            No issues in this scope yet. Create issues and link blockers to visualize execution order.
          </div>
        ) : (
          <div className="overflow-x-auto p-2 bg-[var(--bg-subtle)]/40">
            <svg width={svgW} height={svgH} className="block">
              <defs>
                <marker id="arrow" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
                  <path d="M 0 1 L 10 5 L 0 9 z" fill="#8c9bab" />
                </marker>
              </defs>

              {edges.map((e) => {
                const from = posMap.get(e.depends_on_issue_id)
                const to = posMap.get(e.issue_id)
                if (!from || !to) return null
                const x1 = from.x + nodeW
                const y1 = from.y + nodeH / 2
                const x2 = to.x
                const y2 = to.y + nodeH / 2
                const mx = (x1 + x2) / 2
                return (
                  <path
                    key={`${e.depends_on_issue_id}-${e.issue_id}`}
                    d={`M ${x1} ${y1} C ${mx} ${y1}, ${mx} ${y2}, ${x2} ${y2}`}
                    fill="none"
                    stroke="#8c9bab"
                    strokeWidth={1.75}
                    markerEnd="url(#arrow)"
                  />
                )
              })}

              {nodes.map((n) => {
                const p = posMap.get(n.issue.id)!
                const isBottleneck = n.downstream_count >= 2 && n.issue.status !== 'done'
                return (
                  <g
                    key={n.issue.id}
                    transform={`translate(${p.x}, ${p.y})`}
                    onClick={() => onSelectIssue(n.issue.key)}
                    className="cursor-pointer"
                  >
                    <rect
                      width={nodeW}
                      height={nodeH}
                      rx={6}
                      className="fill-[var(--bg-card)]"
                      stroke={isBottleneck ? '#FF8B00' : 'var(--border-strong)'}
                      strokeWidth={isBottleneck ? 2 : 1}
                    />
                    <foreignObject width={nodeW} height={nodeH}>
                      <div className="p-2.5 h-full flex flex-col justify-between text-xs">
                        <div className="flex items-center justify-between gap-1">
                          <span className="font-mono font-bold text-[11px] text-[var(--text-muted)]">
                            {n.issue.key}
                          </span>
                          <StatusLozenge status={n.issue.status} />
                        </div>
                        <div className="font-semibold text-[11px] text-[var(--text-primary)] truncate">
                          {n.issue.title}
                        </div>
                        {n.downstream_count > 0 && (
                          <div className="text-[10px] font-semibold text-amber-600 dark:text-amber-400">
                            Unblocks {n.downstream_count} downstream {n.downstream_count === 1 ? 'issue' : 'issues'}
                          </div>
                        )}
                      </div>
                    </foreignObject>
                  </g>
                )
              })}
            </svg>
          </div>
        )}
      </section>
    </div>
  )
}
