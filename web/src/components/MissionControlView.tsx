import { useEffect, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  Activity,
  AlertTriangle,
  Bot,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Clock,
  Coins,
  ExternalLink,
  Play,
  RotateCcw,
  Send,
  Square,
  Terminal,
  Wrench,
  XCircle,
} from 'lucide-react'
import { api } from '../api'
import type { MissionRun, RunEvent } from '../types'

function formatTokens(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(2)}M`
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}k`
  return String(n)
}

function formatDuration(startedAt: string, finishedAt?: string, nowMs = Date.now()): string {
  const start = Date.parse(startedAt)
  if (Number.isNaN(start)) return '0s'
  const end = finishedAt ? Date.parse(finishedAt) : nowMs
  const sec = Math.max(0, Math.floor((end - start) / 1000))
  const m = Math.floor(sec / 60)
  const s = sec % 60
  return m > 0 ? `${m}m ${String(s).padStart(2, '0')}s` : `${s}s`
}

function eventSummary(ev: RunEvent): { label: string; text: string; tone: string } {
  const p = ev.payload ?? {}
  const toolName = typeof p.tool_name === 'string' ? p.tool_name : ''
  const toolInput = typeof p.tool_input === 'string' ? p.tool_input : ''
  const text = typeof p.text === 'string' ? p.text : ''
  switch (ev.kind) {
    case 'tool_call':
      return {
        label: toolName || 'tool',
        text: toolInput || text || 'invoked tool',
        tone: 'text-sky-600 dark:text-sky-400',
      }
    case 'tool_result':
      return {
        label: toolName ? `${toolName} ok` : 'result',
        text: text || 'completed',
        tone: 'text-emerald-600 dark:text-emerald-400',
      }
    case 'thought':
      return { label: 'thought', text: text || '...', tone: 'text-violet-600 dark:text-violet-400' }
    case 'message':
      return { label: 'agent', text: text || '...', tone: 'text-[var(--text-primary)]' }
    case 'command':
      return { label: 'cmd', text: text || '...', tone: 'text-amber-600 dark:text-amber-400' }
    case 'error':
      return { label: 'error', text: text || 'error', tone: 'text-red-600 dark:text-red-400' }
    case 'usage': {
      const tin = Number(p.tokens_in ?? 0)
      const tout = Number(p.tokens_out ?? 0)
      const cost = Number(p.cost_usd ?? 0)
      return {
        label: 'usage',
        text: `${formatTokens(tin)} in / ${formatTokens(tout)} out${cost > 0 ? ` · $${cost.toFixed(4)}` : ''}`,
        tone: 'text-[var(--text-muted)]',
      }
    }
    default:
      return { label: ev.kind || 'status', text: text || JSON.stringify(p), tone: 'text-[var(--text-muted)]' }
  }
}

export function MissionControlView({
  projectKey,
  onSelectIssue,
}: {
  projectKey: string
  onSelectIssue: (issueKey: string) => void
}) {
  const qc = useQueryClient()
  const [nowMs, setNowMs] = useState(() => Date.now())
  const [expandedRunId, setExpandedRunId] = useState<string | null>(null)
  const [statusMsg, setStatusMsg] = useState('')
  const [errMsg, setErrMsg] = useState('')

  const missionQuery = useQuery({
    queryKey: ['mission-control', projectKey],
    queryFn: () => api.getMissionControl(projectKey),
    refetchInterval: 4000,
  })
  const decomposeQuery = useQuery({
    queryKey: ['decompose-runs', projectKey],
    queryFn: () => api.listDecomposeRuns(projectKey),
    refetchInterval: 3000,
  })
  const cancelDecomposeMut = useMutation({
    mutationFn: (epicId: string) => api.cancelDecomposeEpic(projectKey, epicId),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['decompose-runs', projectKey] })
    },
    onError: (e: Error) => setErrMsg(e.message),
  })

  const activeRuns = missionQuery.data?.active_runs ?? []
  const activeDecomposes = (decomposeQuery.data ?? []).filter((r) => r.status === 'running')
  const queuedRuns = missionQuery.data?.queued_runs ?? []
  const recentRuns = missionQuery.data?.recent_runs ?? []

  // Tick elapsed timer smoothly while any agent run is active.
  useEffect(() => {
    if (activeRuns.length === 0) return
    const t = setInterval(() => setNowMs(Date.now()), 1000)
    return () => clearInterval(t)
  }, [activeRuns.length])

  const advanceMut = useMutation({
    mutationFn: () => api.advanceUnblocked(projectKey),
    onSuccess: (res) => {
      setErrMsg('')
      setStatusMsg(
        res.dispatched > 0
          ? `Dispatched ${res.dispatched} unblocked ready issue(s).`
          : 'No unblocked ready To-Do issues to dispatch right now.',
      )
      void qc.invalidateQueries({ queryKey: ['mission-control', projectKey] })
      void qc.invalidateQueries({ queryKey: ['active-runs', projectKey] })
      setTimeout(() => setStatusMsg(''), 3500)
    },
    onError: (e: Error) => setErrMsg(e.message),
  })

  const cancelMut = useMutation({
    mutationFn: (runId: string) => api.cancelRun(projectKey, runId),
    onSuccess: () => {
      setErrMsg('')
      setStatusMsg('Sent cancellation signal to agent process group.')
      void qc.invalidateQueries({ queryKey: ['mission-control', projectKey] })
      void qc.invalidateQueries({ queryKey: ['active-runs', projectKey] })
      setTimeout(() => setStatusMsg(''), 3000)
    },
    onError: (e: Error) => setErrMsg(e.message),
  })

  const retryMut = useMutation({
    mutationFn: (r: MissionRun) =>
      api.dispatchIssue(projectKey, r.issue_key, {
        agent_id: r.agent_id || undefined,
        kind: r.kind || 'implement',
        resume_last: Boolean(r.cli_session_id),
      }),
    onSuccess: (_res, r) => {
      setErrMsg('')
      setStatusMsg(`Dispatched ${r.agent_name || 'agent'} on ${r.issue_key}.`)
      void qc.invalidateQueries({ queryKey: ['mission-control', projectKey] })
      void qc.invalidateQueries({ queryKey: ['active-runs', projectKey] })
      setTimeout(() => setStatusMsg(''), 3500)
    },
    onError: (e: Error) => setErrMsg(e.message),
  })

  const totalSpend = missionQuery.data?.total_spend_usd ?? 0
  const budgetLimit = missionQuery.data?.budget_limit_usd ?? 50
  const maxConcurrent = missionQuery.data?.max_concurrent_runs ?? 2
  const totalTokens = (missionQuery.data?.total_tokens_in ?? 0) + (missionQuery.data?.total_tokens_out ?? 0)
  const budgetPct = budgetLimit > 0 ? Math.min(100, Math.round((totalSpend / budgetLimit) * 100)) : 0

  return (
    <div className="p-6 space-y-6 overflow-y-auto h-full max-w-7xl">
      {/* Header */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-lg font-bold text-[var(--text-primary)] flex items-center gap-2">
            <Activity className="w-5 h-5 text-[var(--brand)]" />
            Mission Control — Factory Floor
          </h1>
          <p className="text-xs text-[var(--text-muted)]">
            Real-time telemetry, live structured agent streams, mid-run steering, and full run transcripts across project <strong>{projectKey}</strong>.
          </p>
        </div>
        <button
          type="button"
          disabled={advanceMut.isPending}
          onClick={() => advanceMut.mutate()}
          className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded text-xs font-semibold bg-[var(--brand)] text-white hover:bg-[var(--brand-hover)] disabled:opacity-40"
        >
          <Play className="w-3.5 h-3.5" />
          {advanceMut.isPending ? 'Dispatching...' : 'Auto-Dispatch Ready Issues'}
        </button>
      </div>

      {statusMsg && (
        <div className="p-2.5 rounded border border-emerald-200 dark:border-emerald-900 bg-emerald-50 dark:bg-emerald-950/50 text-emerald-700 dark:text-emerald-300 text-xs font-semibold">
          {statusMsg}
        </div>
      )}
      {errMsg && (
        <div className="p-2.5 rounded border border-red-200 dark:border-red-900 bg-red-50 dark:bg-red-950/50 text-red-700 dark:text-red-300 text-xs">
          {errMsg}
        </div>
      )}

      {/* KPI Strip */}
      <div className="grid grid-cols-2 lg:grid-cols-4 gap-3">
        <div className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] p-4">
          <div className="flex items-center justify-between text-[11px] font-bold text-[var(--text-muted)] uppercase">
            <span>Active Runs</span>
            <span
              className={`w-2 h-2 rounded-full ${
                activeRuns.length > 0 ? 'bg-blue-500 animate-pulse' : 'bg-slate-400'
              }`}
            />
          </div>
          <div className="mt-1.5 text-2xl font-extrabold text-[var(--text-primary)]">
            {activeRuns.length}{' '}
            <span className="text-xs font-semibold text-[var(--text-muted)]">/ {maxConcurrent} slots</span>
          </div>
        </div>

        <div className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] p-4">
          <div className="flex items-center justify-between text-[11px] font-bold text-[var(--text-muted)] uppercase">
            <span>Queued Directives</span>
            <Clock className="w-3.5 h-3.5 text-amber-500" />
          </div>
          <div className="mt-1.5 text-2xl font-extrabold text-[var(--text-primary)]">{queuedRuns.length}</div>
        </div>

        <div className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] p-4">
          <div className="flex items-center justify-between text-[11px] font-bold text-[var(--text-muted)] uppercase">
            <span>Project Spend</span>
            <Coins className="w-3.5 h-3.5 text-emerald-500" />
          </div>
          <div className="mt-1.5 text-2xl font-extrabold text-[var(--text-primary)]">
            ${totalSpend.toFixed(2)}{' '}
            <span className="text-xs font-semibold text-[var(--text-muted)]">/ ${budgetLimit.toFixed(0)}</span>
          </div>
          <div className="mt-2 h-1.5 w-full rounded-full bg-[var(--bg-subtle)] overflow-hidden">
            <div
              className={`h-full rounded-full transition-all ${
                budgetPct >= 100 ? 'bg-red-500' : budgetPct >= 80 ? 'bg-amber-500' : 'bg-emerald-500'
              }`}
              style={{ width: `${budgetPct}%` }}
            />
          </div>
        </div>

        <div className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] p-4">
          <div className="flex items-center justify-between text-[11px] font-bold text-[var(--text-muted)] uppercase">
            <span>Tokens (Recent)</span>
            <Terminal className="w-3.5 h-3.5 text-[var(--brand)]" />
          </div>
          <div className="mt-1.5 text-2xl font-extrabold text-[var(--text-primary)]">
            {formatTokens(totalTokens)}
          </div>
          <div className="text-[10px] text-[var(--text-muted)] mt-0.5">
            {formatTokens(missionQuery.data?.total_tokens_in ?? 0)} in ·{' '}
            {formatTokens(missionQuery.data?.total_tokens_out ?? 0)} out
          </div>
        </div>
      </div>

      {/* Live Active Fleet */}
      <section className="space-y-3">
        <h2 className="text-xs font-bold uppercase tracking-wider text-[var(--text-muted)]">
          Live Running Agents ({activeRuns.length + activeDecomposes.length})
        </h2>
        {activeRuns.length === 0 && activeDecomposes.length === 0 ? (
          <div className="rounded-md border border-dashed border-[var(--border-strong)] bg-[var(--bg-card)] p-8 text-center space-y-2">
            <Bot className="w-7 h-7 mx-auto text-[var(--text-muted)]" />
            <div className="text-sm font-bold text-[var(--text-primary)]">Factory floor is idle</div>
            <p className="text-xs text-[var(--text-muted)] max-w-md mx-auto">
              Dispatch an issue from the Board, tag an <code className="font-mono">@agent</code> in any comment, or click <strong>Auto-Dispatch Ready Issues</strong> to watch agents execute side-by-side here.
            </p>
          </div>
        ) : (
          <div className="grid grid-cols-1 xl:grid-cols-2 gap-4">
            {activeDecomposes.map((dr) => (
              <div
                key={`decomp-${dr.epic_id}`}
                className="rounded-lg border border-[var(--brand)]/50 bg-[var(--bg-card)] overflow-hidden flex flex-col"
              >
                <div className="px-4 py-2.5 bg-[var(--bg-sidebar)] border-b border-[var(--border-subtle)] flex items-center justify-between gap-2 text-xs">
                  <div className="min-w-0">
                    <div className="font-bold text-[var(--text-primary)] truncate">
                      <span className="font-mono text-[var(--brand)] mr-1.5">{dr.epic_key}</span>
                      {dr.epic_title}
                    </div>
                    <div className="text-[11px] text-[var(--text-muted)] font-mono">
                      Epic Decomposition · {dr.agent_name} ({dr.provider}) · {formatTokens(dr.tokens_in + dr.tokens_out)} tok
                    </div>
                  </div>
                  <button
                    type="button"
                    disabled={cancelDecomposeMut.isPending}
                    onClick={() => cancelDecomposeMut.mutate(dr.epic_id)}
                    className="inline-flex items-center gap-1 px-2.5 py-1 rounded text-[11px] font-semibold bg-red-50 text-red-700 border border-red-200 hover:bg-red-100 dark:bg-red-950/50 dark:text-red-300 dark:border-red-900 shrink-0"
                  >
                    <Square className="w-3 h-3 fill-current" />
                    Stop
                  </button>
                </div>
                <div className="p-3 h-52 overflow-y-auto font-mono text-[11px] space-y-1 bg-[var(--bg-canvas)]">
                  {dr.events.length === 0 ? (
                    <div className="text-[var(--text-muted)]">Waiting for Lead Architect stream...</div>
                  ) : (
                    dr.events.slice(-40).map((ev) => (
                      <div key={ev.seq} className="flex items-start gap-2">
                        <span className="shrink-0 uppercase text-[10px] font-bold w-20 truncate text-sky-600 dark:text-sky-400">
                          {ev.tool_name || ev.kind}
                        </span>
                        <span className="text-[var(--text-secondary)] break-words min-w-0">
                          {ev.tool_input || ev.text || '...'}
                        </span>
                      </div>
                    ))
                  )}
                </div>
              </div>
            ))}
            {activeRuns.map((run) => (
              <LiveRunCard
                key={run.id}
                projectKey={projectKey}
                run={run}
                nowMs={nowMs}
                onSelectIssue={onSelectIssue}
                onCancel={() => cancelMut.mutate(run.id)}
                canceling={cancelMut.isPending}
              />
            ))}
          </div>
        )}
      </section>

      {/* Queued Directives */}
      {queuedRuns.length > 0 && (
        <section className="space-y-2.5">
          <h2 className="text-xs font-bold uppercase tracking-wider text-[var(--text-muted)]">
            Queued Directives ({queuedRuns.length})
          </h2>
          <div className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] divide-y divide-[var(--border-subtle)] text-xs">
            {queuedRuns.map((r) => (
              <div key={r.id} className="px-4 py-2.5 flex items-center justify-between gap-3">
                <div className="min-w-0">
                  <span className="font-mono font-bold text-[var(--brand)]">{r.issue_key}</span>{' '}
                  <span className="font-semibold text-[var(--text-primary)]">{r.agent_name}</span>{' '}
                  <span className="text-[var(--text-muted)] truncate">— {r.prompt_summary}</span>
                </div>
                <span className="px-2 py-0.5 rounded-full bg-amber-100 text-amber-800 dark:bg-amber-950 dark:text-amber-300 text-[10px] font-bold uppercase shrink-0">
                  Queued
                </span>
              </div>
            ))}
          </div>
        </section>
      )}

      {/* Recent Run History */}
      <section className="space-y-2.5">
        <h2 className="text-xs font-bold uppercase tracking-wider text-[var(--text-muted)]">
          Recent Run History ({recentRuns.length})
        </h2>
        {recentRuns.length === 0 ? (
          <div className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] p-5 text-xs text-[var(--text-muted)]">
            No completed runs recorded for this project yet.
          </div>
        ) : (
          <div className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] divide-y divide-[var(--border-subtle)] text-xs">
            {recentRuns.map((r) => {
              const expanded = expandedRunId === r.id
              return (
                <div key={r.id}>
                  <div className="px-4 py-3 flex flex-wrap items-center justify-between gap-3 hover:bg-[var(--bg-subtle)]/50">
                    <div className="flex items-center gap-2.5 min-w-0">
                      <button
                        type="button"
                        onClick={() => setExpandedRunId(expanded ? null : r.id)}
                        className="p-0.5 rounded hover:bg-[var(--bg-subtle)] text-[var(--text-muted)]"
                        title="Inspect structured run transcript"
                      >
                        {expanded ? <ChevronDown className="w-4 h-4" /> : <ChevronRight className="w-4 h-4" />}
                      </button>
                      <RunStatusBadge status={r.status} />
                      <div className="min-w-0">
                        <div className="flex items-center gap-2 flex-wrap">
                          {r.issue_key && (
                            <button
                              type="button"
                              onClick={() => onSelectIssue(r.issue_key)}
                              className="font-mono font-bold text-[var(--brand)] hover:underline"
                            >
                              {r.issue_key}
                            </button>
                          )}
                          <span className="font-semibold text-[var(--text-primary)] truncate">
                            {r.issue_title || r.prompt_summary}
                          </span>
                        </div>
                        <div className="text-[11px] text-[var(--text-muted)]">
                          {r.agent_name || 'Agent'} · <span className="uppercase">{r.kind}</span> ·{' '}
                          <span className="font-mono">{r.provider}{r.model ? ` (${r.model})` : ''}</span>
                          {r.error_summary && (
                            <span className="text-red-600 dark:text-red-400"> · {r.error_summary}</span>
                          )}
                        </div>
                      </div>
                    </div>

                    <div className="flex items-center gap-3 shrink-0 text-[11px] text-[var(--text-secondary)]">
                      <span className="font-mono">{formatDuration(r.started_at, r.finished_at)}</span>
                      <span className="font-mono">{formatTokens(r.tokens_in + r.tokens_out)} tok</span>
                      <span className="font-mono font-semibold">${r.cost_usd.toFixed(3)}</span>
                      {r.issue_key && (
                        <button
                          type="button"
                          disabled={retryMut.isPending}
                          onClick={() => retryMut.mutate(r)}
                          title="Re-dispatch agent on this issue"
                          className="inline-flex items-center gap-1 px-2 py-1 rounded border border-[var(--border-subtle)] hover:border-[var(--brand)] hover:text-[var(--brand)]"
                        >
                          <RotateCcw className="w-3 h-3" /> Retry
                        </button>
                      )}
                    </div>
                  </div>

                  {expanded && <RunTranscriptDrawer projectKey={projectKey} runId={r.id} />}
                </div>
              )
            })}
          </div>
        )}
      </section>
    </div>
  )
}

function LiveRunCard({
  projectKey,
  run,
  nowMs,
  onSelectIssue,
  onCancel,
  canceling,
}: {
  projectKey: string
  run: MissionRun
  nowMs: number
  onSelectIssue: (key: string) => void
  onCancel: () => void
  canceling: boolean
}) {
  const qc = useQueryClient()
  const [filter, setFilter] = useState<'all' | 'tools' | 'messages' | 'errors'>('all')
  const [steerText, setSteerText] = useState('')
  const [steerSent, setSteerSent] = useState(false)

  const steerMut = useMutation({
    mutationFn: () => {
      const mention = run.agent_handle ? `@${run.agent_handle} ` : ''
      return api.addComment(projectKey, run.issue_key, `${mention}${steerText.trim()}`)
    },
    onSuccess: () => {
      setSteerText('')
      setSteerSent(true)
      void qc.invalidateQueries({ queryKey: ['mission-control', projectKey] })
      setTimeout(() => setSteerSent(false), 2500)
    },
  })

  const events = (run.events ?? []).filter((ev) => {
    if (filter === 'all') return true
    if (filter === 'tools') return ev.kind === 'tool_call' || ev.kind === 'tool_result' || ev.kind === 'command'
    if (filter === 'messages') return ev.kind === 'message' || ev.kind === 'thought'
    return ev.kind === 'error'
  })

  return (
    <div className="rounded-lg border border-blue-300 dark:border-blue-800 bg-[var(--bg-card)] shadow-sm flex flex-col overflow-hidden text-xs">
      {/* Top Bar */}
      <div className="px-4 py-3 border-b border-[var(--border-subtle)] bg-[var(--bg-sidebar)] flex items-center justify-between gap-2">
        <div className="flex items-center gap-2.5 min-w-0">
          <span
            className="w-7 h-7 rounded-full text-white inline-flex items-center justify-center font-bold text-[11px] shrink-0"
            style={{ backgroundColor: run.agent_avatar_color || '#0052CC' }}
          >
            {(run.agent_name || 'A').slice(0, 2).toUpperCase()}
          </span>
          <div className="min-w-0">
            <div className="flex items-center gap-1.5">
              <span className="w-2 h-2 rounded-full bg-blue-500 animate-pulse shrink-0" />
              <span className="font-bold text-[var(--text-primary)] truncate">{run.agent_name}</span>
              <span className="px-1.5 py-0.5 rounded bg-[var(--bg-subtle)] font-mono text-[10px] uppercase">
                {run.provider}
              </span>
              <span className="px-1.5 py-0.5 rounded bg-blue-100 text-blue-800 dark:bg-blue-950 dark:text-blue-300 text-[10px] font-bold uppercase">
                {run.kind}
              </span>
            </div>
            {run.issue_key && (
              <button
                type="button"
                onClick={() => onSelectIssue(run.issue_key)}
                className="inline-flex items-center gap-1 text-[11px] text-[var(--brand)] hover:underline truncate max-w-full"
              >
                <span className="font-mono font-bold">{run.issue_key}</span>
                <span className="truncate">{run.issue_title}</span>
                <ExternalLink className="w-3 h-3 shrink-0" />
              </button>
            )}
          </div>
        </div>

        <div className="flex items-center gap-2 shrink-0">
          <div className="text-right font-mono text-[11px]">
            <div className="font-bold text-[var(--text-primary)]">{formatDuration(run.started_at, undefined, nowMs)}</div>
            <div className="text-[10px] text-[var(--text-muted)]">
              {formatTokens(run.tokens_in + run.tokens_out)} · ${run.cost_usd.toFixed(3)}
            </div>
          </div>
          <button
            type="button"
            disabled={canceling}
            onClick={onCancel}
            title="Cancel this agent run"
            className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded bg-red-600 text-white font-semibold hover:bg-red-700 disabled:opacity-40"
          >
            <Square className="w-3 h-3" /> Stop
          </button>
        </div>
      </div>

      {/* Filter Pills */}
      <div className="px-4 py-1.5 border-b border-[var(--border-subtle)] bg-[var(--bg-canvas)] flex items-center justify-between gap-2">
        <div className="flex items-center gap-1">
          {(['all', 'tools', 'messages', 'errors'] as const).map((f) => (
            <button
              key={f}
              type="button"
              onClick={() => setFilter(f)}
              className={`px-2 py-0.5 rounded text-[10px] font-semibold capitalize ${
                filter === f
                  ? 'bg-[var(--brand-soft)] text-[var(--brand)]'
                  : 'text-[var(--text-muted)] hover:bg-[var(--bg-subtle)]'
              }`}
            >
              {f}
            </button>
          ))}
        </div>
        <span className="text-[10px] font-mono text-[var(--text-muted)]">{events.length} events</span>
      </div>

      {/* Live Stream Console */}
      <div className="p-3 bg-slate-950 text-slate-100 font-mono text-[11px] h-56 overflow-y-auto space-y-1.5">
        {events.length === 0 ? (
          <div className="text-slate-400">Waiting for structured stream events...</div>
        ) : (
          events.map((ev) => {
            const info = eventSummary(ev)
            return (
              <div key={ev.id} className="flex items-start gap-2 leading-relaxed">
                <span className="shrink-0 px-1.5 py-0.2 rounded bg-slate-800 text-slate-300 text-[10px] uppercase">
                  {info.label}
                </span>
                <span className="break-words whitespace-pre-wrap text-slate-200">{info.text}</span>
              </div>
            )
          })
        )}
      </div>

      {/* Steer Bar */}
      {run.issue_key && (
        <form
          onSubmit={(e) => {
            e.preventDefault()
            if (steerText.trim()) steerMut.mutate()
          }}
          className="px-3 py-2 border-t border-[var(--border-subtle)] bg-[var(--bg-sidebar)] flex items-center gap-2"
        >
          <input
            value={steerText}
            onChange={(e) => setSteerText(e.target.value)}
            placeholder={`Steer @${run.agent_handle || 'agent'} (queues follow-up directive)...`}
            className="flex-1 px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)] text-xs focus:border-[var(--brand)] focus:outline-none"
          />
          <button
            type="submit"
            disabled={!steerText.trim() || steerMut.isPending}
            className="inline-flex items-center gap-1 px-3 py-1.5 rounded bg-[var(--brand)] text-white font-semibold hover:bg-[var(--brand-hover)] disabled:opacity-40"
          >
            <Send className="w-3 h-3" /> {steerSent ? 'Queued!' : 'Steer'}
          </button>
        </form>
      )}
    </div>
  )
}

function RunTranscriptDrawer({ projectKey, runId }: { projectKey: string; runId: string }) {
  const evQuery = useQuery({
    queryKey: ['run-events', projectKey, runId],
    queryFn: () => api.listRunEvents(projectKey, runId),
  })
  const evs = evQuery.data ?? []
  return (
    <div className="px-5 py-3 bg-[var(--bg-subtle)]/60 border-t border-[var(--border-subtle)]">
      {evQuery.isLoading ? (
        <div className="text-[11px] text-[var(--text-muted)]">Loading run transcript...</div>
      ) : evs.length === 0 ? (
        <div className="text-[11px] text-[var(--text-muted)]">No structured events captured for this run.</div>
      ) : (
        <div className="max-h-64 overflow-y-auto space-y-1.5 font-mono text-[11px]">
          {evs.map((ev) => {
            const info = eventSummary(ev)
            return (
              <div key={ev.id} className="flex items-start gap-2">
                <span className="shrink-0 inline-flex items-center gap-1 px-1.5 py-0.2 rounded bg-[var(--bg-card)] border border-[var(--border-subtle)] text-[10px] uppercase font-bold text-[var(--text-secondary)]">
                  {ev.kind === 'tool_call' && <Wrench className="w-2.5 h-2.5" />}
                  {info.label}
                </span>
                <span className={`break-words whitespace-pre-wrap ${info.tone}`}>{info.text}</span>
              </div>
            )
          })}
        </div>
      )}
    </div>
  )
}

function RunStatusBadge({ status }: { status: string }) {
  switch (status) {
    case 'succeeded':
    case 'completed':
      return (
        <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-emerald-100 text-emerald-800 dark:bg-emerald-950 dark:text-emerald-300 text-[10px] font-bold uppercase">
          <CheckCircle2 className="w-3 h-3" /> Done
        </span>
      )
    case 'failed':
      return (
        <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-red-100 text-red-800 dark:bg-red-950 dark:text-red-300 text-[10px] font-bold uppercase">
          <XCircle className="w-3 h-3" /> Failed
        </span>
      )
    case 'canceled':
      return (
        <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-slate-200 text-slate-700 dark:bg-slate-800 dark:text-slate-300 text-[10px] font-bold uppercase">
          <AlertTriangle className="w-3 h-3" /> Canceled
        </span>
      )
    default:
      return (
        <span className="px-2 py-0.5 rounded-full bg-blue-100 text-blue-800 dark:bg-blue-950 dark:text-blue-300 text-[10px] font-bold uppercase">
          {status}
        </span>
      )
  }
}
