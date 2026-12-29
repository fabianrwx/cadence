import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  AlertTriangle,
  ArrowRight,
  Bell,
  Bot,
  CheckCircle2,
  Eye,
  FolderGit2,
  GitMerge,
  Pencil,
  Plus,
  RefreshCw,
  RotateCcw,
  ShieldCheck,
  Sparkles,
  Trash2,
  X,
} from 'lucide-react'
import { api } from '../api'
import type { Agent, AgentPreset, AgentRole, AutonomyMode, Discipline, Issue, Project } from '../types'
import { AgentAvatar, IssueTypeIcon, MergeBadge, StatusLozenge } from './Badges'

// --- 1. Needs Review / Triage Inbox ---

export function InboxView({
  issues,
  agents,
  onSelectIssue,
  onUpdateIssue,
}: {
  issues: Issue[]
  agents: Agent[]
  onSelectIssue: (key: string) => void
  onUpdateIssue: (key: string, patch: Record<string, unknown>) => void
}) {
  const agentMap = new Map(agents.map((a) => [a.id, a]))
  const items = issues.filter(
    (i) => i.needs_human || i.status === 'escalated' || i.merge_state === 'failed' || (i.status === 'approved' && i.merge_state === 'none'),
  )

  return (
    <div className="p-6 max-w-5xl space-y-5 overflow-y-auto h-full">
      <div>
        <h1 className="text-lg font-bold text-[var(--text-primary)]">Needs Your Review</h1>
        <p className="text-xs text-[var(--text-muted)]">
          Unified triage queue for escalated agents, QA-approved issues awaiting merge approval, and failed gates.
        </p>
      </div>

      {items.length === 0 ? (
        <div className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] p-12 text-center space-y-2">
          <CheckCircle2 className="w-8 h-8 text-emerald-500 mx-auto" />
          <div className="text-sm font-bold text-[var(--text-primary)]">Inbox Zero</div>
          <p className="text-xs text-[var(--text-muted)]">No blocked agents, escalations, or pending human approvals.</p>
        </div>
      ) : (
        <div className="space-y-3">
          {items.map((iss) => {
            const ag = iss.assigned_agent_id ? agentMap.get(iss.assigned_agent_id) : undefined
            const isMergeFailed = iss.merge_state === 'failed'
            const isEscalated = !isMergeFailed && iss.status === 'escalated'
            const isReadyForMerge =
              !isMergeFailed &&
              !isEscalated &&
              (iss.status === 'approved' || iss.status === 'in_review')

            const category = isMergeFailed
              ? { label: 'Merge Failed', cls: 'bg-red-100 text-red-700 dark:bg-red-950/60 dark:text-red-300' }
              : isEscalated
                ? { label: 'Escalated / Blocked', cls: 'bg-amber-100 text-amber-800 dark:bg-amber-950/60 dark:text-amber-300' }
                : isReadyForMerge
                  ? { label: 'Ready for Merge', cls: 'bg-emerald-100 text-emerald-800 dark:bg-emerald-950/60 dark:text-emerald-300' }
                  : { label: 'Attention Requested', cls: 'bg-blue-100 text-blue-800 dark:bg-blue-950/60 dark:text-blue-300' }

            return (
              <div
                key={iss.id}
                onClick={() => onSelectIssue(iss.key)}
                className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] hover:border-[var(--brand)] p-4 flex flex-col lg:flex-row lg:items-center justify-between gap-4 cursor-pointer transition"
              >
                <div className="space-y-1.5 min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <IssueTypeIcon type={iss.issue_type} />
                    <span className="font-mono text-xs font-bold text-[var(--text-muted)]">{iss.key}</span>
                    <StatusLozenge status={iss.status} />
                    <MergeBadge state={iss.merge_state} sha={iss.merged_sha} />
                    <span className={`px-2 py-0.5 rounded-full text-[10px] font-bold uppercase ${category.cls}`}>
                      {category.label}
                    </span>
                  </div>
                  <div className="text-sm font-semibold text-[var(--text-primary)]">{iss.title}</div>
                  {iss.human_reason && (
                    <div className="flex items-start gap-1.5 text-xs text-amber-800 dark:text-amber-300 bg-amber-50/70 dark:bg-amber-950/30 border border-amber-200/80 dark:border-amber-900/60 rounded px-2.5 py-2 leading-relaxed">
                      <AlertTriangle className="w-3.5 h-3.5 shrink-0 mt-0.5" />
                      <span className="break-words">{iss.human_reason}</span>
                    </div>
                  )}
                </div>

                <div className="flex flex-wrap items-center gap-2 shrink-0" onClick={(e) => e.stopPropagation()}>
                  <AgentAvatar agent={ag} size="sm" />

                  {isMergeFailed && (
                    <>
                      <button
                        type="button"
                        onClick={() =>
                          onUpdateIssue(iss.key, {
                            status: 'in_progress',
                            merge_state: 'none',
                            needs_human: false,
                            human_reason: '',
                          })
                        }
                        className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded text-xs font-semibold bg-[var(--brand)] text-white hover:bg-[var(--brand-hover)]"
                      >
                        <RotateCcw className="w-3.5 h-3.5" />
                        Return to Dev
                      </button>
                      <button
                        type="button"
                        onClick={() =>
                          onUpdateIssue(iss.key, {
                            status: 'approved',
                            merge_state: 'queued',
                            needs_human: false,
                            human_reason: '',
                          })
                        }
                        className="inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded text-xs font-semibold border border-emerald-300 dark:border-emerald-800 text-emerald-700 dark:text-emerald-300 hover:bg-emerald-50 dark:hover:bg-emerald-950/40"
                      >
                        <GitMerge className="w-3.5 h-3.5" />
                        Retry Merge
                      </button>
                    </>
                  )}

                  {isEscalated && (
                    <>
                      <button
                        type="button"
                        onClick={() =>
                          onUpdateIssue(iss.key, {
                            status: 'todo',
                            merge_state: 'none',
                            needs_human: false,
                            human_reason: '',
                          })
                        }
                        className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded text-xs font-semibold bg-[var(--brand)] text-white hover:bg-[var(--brand-hover)]"
                      >
                        <ArrowRight className="w-3.5 h-3.5" />
                        Move to To Do
                      </button>
                      <button
                        type="button"
                        onClick={() =>
                          onUpdateIssue(iss.key, {
                            status: 'in_progress',
                            merge_state: 'none',
                            needs_human: false,
                            human_reason: '',
                          })
                        }
                        className="inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded text-xs font-medium border border-[var(--border-subtle)] hover:bg-[var(--bg-subtle)] text-[var(--text-primary)]"
                      >
                        <RotateCcw className="w-3.5 h-3.5" />
                        Return to Dev
                      </button>
                    </>
                  )}

                  {isReadyForMerge && (
                    <>
                      <button
                        type="button"
                        onClick={() =>
                          onUpdateIssue(iss.key, {
                            status: 'approved',
                            merge_state: 'queued',
                            needs_human: false,
                            human_reason: '',
                          })
                        }
                        className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded text-xs font-semibold bg-emerald-600 text-white hover:bg-emerald-700"
                      >
                        <GitMerge className="w-3.5 h-3.5" />
                        Approve &amp; Queue Merge
                      </button>
                      <button
                        type="button"
                        onClick={() =>
                          onUpdateIssue(iss.key, {
                            status: 'in_progress',
                            merge_state: 'none',
                            needs_human: false,
                            human_reason: '',
                          })
                        }
                        className="inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded text-xs font-medium border border-[var(--border-subtle)] hover:bg-[var(--bg-subtle)] text-[var(--text-primary)]"
                      >
                        <RotateCcw className="w-3.5 h-3.5" />
                        Return to Dev
                      </button>
                    </>
                  )}

                  {!isMergeFailed && !isEscalated && !isReadyForMerge && (
                    <button
                      type="button"
                      onClick={() => onUpdateIssue(iss.key, { needs_human: false, human_reason: '' })}
                      className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded text-xs font-semibold border border-[var(--border-subtle)] hover:bg-[var(--bg-subtle)] text-[var(--text-primary)]"
                    >
                      <X className="w-3.5 h-3.5" />
                      Dismiss Alert
                    </button>
                  )}

                  <button
                    type="button"
                    onClick={() => onSelectIssue(iss.key)}
                    className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded text-xs font-medium border border-[var(--border-subtle)] hover:bg-[var(--bg-subtle)] text-[var(--text-secondary)]"
                  >
                    <Eye className="w-3.5 h-3.5" />
                    Inspect
                  </button>
                </div>
              </div>
            )
          })}
        </div>
      )}
    </div>
  )
}

// --- 2. Merge Queue & Worktrees Delivery View ---

export function DeliveryView({
  projectKey,
  issues,
  onSelectIssue,
}: {
  projectKey: string
  issues: Issue[]
  onSelectIssue: (key: string) => void
}) {
  const qc = useQueryClient()
  const worktreesQuery = useQuery({
    queryKey: ['worktrees', projectKey],
    queryFn: () => api.listWorktrees(projectKey),
  })
  const kickMut = useMutation({
    mutationFn: () => api.kickMergeQueue(projectKey),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['issues', projectKey] })
      void qc.invalidateQueries({ queryKey: ['worktrees', projectKey] })
    },
  })

  const queued = issues.filter((i) => i.merge_state !== 'none')
  const worktrees = worktreesQuery.data ?? []

  return (
    <div className="p-6 space-y-6 overflow-y-auto h-full max-w-6xl">
      <div className="flex items-center justify-between gap-4">
        <div>
          <h1 className="text-lg font-bold text-[var(--text-primary)]">Merge Queue & Git Worktrees</h1>
          <p className="text-xs text-[var(--text-muted)]">
            QA approval enqueues work into the durable merge queue. Merges execute in a dedicated <code>.worktrees/_integration</code> worktree and record a verified commit SHA.
          </p>
        </div>
        <button
          onClick={() => kickMut.mutate()}
          disabled={kickMut.isPending}
          className="px-3 py-1.5 rounded text-xs font-semibold bg-[var(--brand)] text-white hover:bg-[var(--brand-hover)] shrink-0"
        >
          Process Queue Now
        </button>
      </div>

      <section className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] overflow-hidden">
        <div className="px-4 py-3 border-b border-[var(--border-subtle)] bg-[var(--bg-sidebar)] flex items-center gap-2">
          <GitMerge className="w-4 h-4 text-[var(--brand)]" />
          <h2 className="text-xs font-bold uppercase tracking-wider text-[var(--text-secondary)]">
            Merge Queue ({queued.length})
          </h2>
        </div>
        {queued.length === 0 ? (
          <div className="p-8 text-center text-xs text-[var(--text-muted)]">
            Merge queue is empty. Approve an issue in review to enqueue it for integration.
          </div>
        ) : (
          <div className="divide-y divide-[var(--border-subtle)]">
            {queued.map((iss) => (
              <div
                key={iss.id}
                onClick={() => onSelectIssue(iss.key)}
                className="flex items-center justify-between px-4 py-3 hover:bg-[var(--bg-subtle)]/60 cursor-pointer text-xs"
              >
                <div className="flex items-center gap-3 min-w-0">
                  <span className="font-mono font-bold text-[var(--text-muted)]">{iss.key}</span>
                  <span className="font-semibold text-[var(--text-primary)] truncate">{iss.title}</span>
                  <span className="font-mono text-[11px] text-[var(--text-muted)] truncate">{iss.branch_name}</span>
                </div>
                <div className="flex items-center gap-2 shrink-0">
                  <StatusLozenge status={iss.status} />
                  <MergeBadge state={iss.merge_state} sha={iss.merged_sha} />
                </div>
              </div>
            ))}
          </div>
        )}
      </section>

      <section className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] overflow-hidden">
        <div className="px-4 py-3 border-b border-[var(--border-subtle)] bg-[var(--bg-sidebar)] flex items-center gap-2">
          <FolderGit2 className="w-4 h-4 text-[var(--brand)]" />
          <h2 className="text-xs font-bold uppercase tracking-wider text-[var(--text-secondary)]">
            Active Local Worktrees ({worktrees.length})
          </h2>
        </div>
        {worktrees.length === 0 ? (
          <div className="p-8 text-center text-xs text-[var(--text-muted)]">
            Configure a local Git repository path in Project Settings to inspect live worktrees.
          </div>
        ) : (
          <div className="divide-y divide-[var(--border-subtle)]">
            {worktrees.map((w) => (
              <div key={w.path} className="flex items-center justify-between px-4 py-3 text-xs">
                <div className="space-y-0.5 min-w-0">
                  <div className="font-mono font-semibold text-[var(--text-primary)] truncate">{w.branch || '(detached)'}</div>
                  <div className="font-mono text-[11px] text-[var(--text-muted)] truncate">{w.path}</div>
                </div>
                <div className="flex items-center gap-2 shrink-0">
                  <span className="font-mono text-[11px] text-[var(--text-muted)]">{w.head_sha.slice(0, 7)}</span>
                  <span
                    className={`px-2 py-0.5 rounded text-[10px] font-bold uppercase ${
                      w.dirty
                        ? 'bg-amber-100 text-amber-800 dark:bg-amber-950 dark:text-amber-300'
                        : 'bg-emerald-100 text-emerald-800 dark:bg-emerald-950 dark:text-emerald-300'
                    }`}
                  >
                    {w.dirty ? 'Dirty' : 'Clean'}
                  </span>
                </div>
              </div>
            ))}
          </div>
        )}
      </section>
    </div>
  )
}

// --- 3. Agents Fleet Roster ---

export function AgentsView({
  projectKey,
  agents,
  canManage = true,
}: {
  projectKey: string
  agents: Agent[]
  canManage?: boolean
}) {
  const qc = useQueryClient()
  const [showPresets, setShowPresets] = useState(false)
  const [editingAgent, setEditingAgent] = useState<Agent | 'new' | null>(null)
  const [bulkProvider, setBulkProvider] = useState('claude')
  const [bulkModel, setBulkModel] = useState('')
  const [bannerMsg, setBannerMsg] = useState('')
  const [errMsg, setErrMsg] = useState('')
  const presetsQuery = useQuery({
    queryKey: ['agent-presets'],
    queryFn: api.listAgentPresets,
    enabled: showPresets,
  })

  const hireMut = useMutation({
    mutationFn: (p: AgentPreset) =>
      api.createAgent(projectKey, {
        name: p.name,
        handle: p.handle,
        provider: p.provider,
        model: p.model,
        cli_command: p.cli_command,
        role: p.role,
        discipline: p.discipline,
        effort_tier: p.effort_tier,
        avatar_color: p.avatar_color,
        system_prompt: p.system_prompt,
      }),
    onSuccess: () => {
      setErrMsg('')
      void qc.invalidateQueries({ queryKey: ['agents', projectKey] })
    },
    onError: (e: Error) => setErrMsg(e.message),
  })

  const toggleMut = useMutation({
    mutationFn: ({ id, enabled }: { id: string; enabled: boolean }) =>
      api.updateAgent(projectKey, id, { enabled }),
    onSuccess: () => {
      setErrMsg('')
      void qc.invalidateQueries({ queryKey: ['agents', projectKey] })
    },
    onError: (e: Error) => setErrMsg(e.message),
  })

  const bulkSwitchMut = useMutation({
    mutationFn: () => api.bulkSwitchAgentProvider(projectKey, bulkProvider, bulkModel.trim()),
    onSuccess: (res) => {
      setErrMsg('')
      setBannerMsg(`Switched ${res.updated} agent(s) to ${res.provider}${bulkModel.trim() ? ` (${bulkModel.trim()})` : ''}.`)
      void qc.invalidateQueries({ queryKey: ['agents', projectKey] })
      setTimeout(() => setBannerMsg(''), 3500)
    },
    onError: (e: Error) => setErrMsg(e.message),
  })

  const deleteMut = useMutation({
    mutationFn: (id: string) => api.deleteAgent(projectKey, id),
    onSuccess: () => {
      setErrMsg('')
      void qc.invalidateQueries({ queryKey: ['agents', projectKey] })
    },
    onError: (e: Error) => setErrMsg(e.message),
  })

  const existingHandles = new Set(agents.map((a) => a.handle.toLowerCase()))

  return (
    <div className="p-6 space-y-5 overflow-y-auto h-full max-w-6xl">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-lg font-bold text-[var(--text-primary)]">Agent Fleet</h1>
          <p className="text-xs text-[var(--text-muted)]">
            Autonomous teammates executing via native headless CLI runners. Tag any agent with <code>@handle</code> in an issue comment to direct them.
          </p>
        </div>
        {canManage && (
          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={() => setEditingAgent('new')}
              className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded text-xs font-semibold border border-[var(--border-strong)] bg-[var(--bg-card)] hover:border-[var(--brand)] text-[var(--text-primary)]"
            >
              <Plus className="w-3.5 h-3.5" /> New Agent
            </button>
            <button
              type="button"
              onClick={() => setShowPresets((v) => !v)}
              className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded text-xs font-semibold bg-[var(--brand)] text-white hover:bg-[var(--brand-hover)]"
            >
              <Sparkles className="w-3.5 h-3.5" /> {showPresets ? 'Hide Presets' : 'Hire from Presets'}
            </button>
          </div>
        )}
      </div>

      {bannerMsg && (
        <div className="p-2.5 rounded border border-emerald-200 dark:border-emerald-900 bg-emerald-50 dark:bg-emerald-950/50 text-emerald-700 dark:text-emerald-300 text-xs font-semibold">
          {bannerMsg}
        </div>
      )}
      {errMsg && (
        <div className="p-2.5 rounded border border-red-200 dark:border-red-900 bg-red-50 dark:bg-red-950/50 text-red-700 dark:text-red-300 text-xs">
          {errMsg}
        </div>
      )}

      {canManage && agents.length > 0 && (
        <div className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] p-3.5 flex flex-wrap items-center justify-between gap-3 text-xs">
          <div>
            <div className="font-bold text-[var(--text-primary)]">Quick Fleet Provider Switch</div>
            <div className="text-[11px] text-[var(--text-muted)]">
              Switch all {agents.length} project agents to one installed CLI provider (and optional model) in one click.
            </div>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <select
              id="bulk-agent-provider"
              name="bulk_provider"
              aria-label="Bulk switch provider"
              value={bulkProvider}
              onChange={(e) => setBulkProvider(e.target.value)}
              className="px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)] font-semibold"
            >
              <option value="claude">Claude Code (claude)</option>
              <option value="gemini">Gemini CLI (gemini)</option>
              <option value="codex">OpenAI Codex (codex)</option>
              <option value="pi">Pi Coding Agent (pi)</option>
              <option value="agy">Antigravity (agy)</option>
            </select>
            <input
              id="bulk-agent-model"
              name="bulk_model"
              aria-label="Optional model for all agents"
              value={bulkModel}
              onChange={(e) => setBulkModel(e.target.value)}
              placeholder="Optional model (blank = CLI default)"
              className="w-56 font-mono text-[11px] px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]"
            />
            <button
              type="button"
              disabled={bulkSwitchMut.isPending}
              onClick={() => bulkSwitchMut.mutate()}
              className="px-3 py-1.5 rounded bg-[var(--brand)] text-white font-semibold hover:bg-[var(--brand-hover)] disabled:opacity-40"
            >
              {bulkSwitchMut.isPending ? 'Switching...' : 'Apply to All'}
            </button>
          </div>
        </div>
      )}

      {showPresets && (
        <div className="rounded-md border border-[var(--brand)]/40 bg-[var(--brand-soft)]/20 p-4 space-y-3">
          <div className="text-xs font-bold text-[var(--text-primary)]">Starter Agent Archetypes</div>
          <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-3">
            {(presetsQuery.data ?? []).map((p) => {
              const hired = existingHandles.has(p.handle.toLowerCase())
              return (
                <div key={p.slug} className="rounded border border-[var(--border-subtle)] bg-[var(--bg-card)] p-3 flex flex-col justify-between gap-2 text-xs">
                  <div>
                    <div className="flex items-center justify-between mb-1">
                      <span className="font-bold text-[var(--text-primary)]">{p.name}</span>
                      <span className="px-1.5 py-0.5 rounded bg-[var(--bg-subtle)] text-[10px] uppercase font-bold">
                        {p.role}
                      </span>
                    </div>
                    <div className="text-[11px] font-mono text-[var(--text-muted)] mb-1.5">
                      @{p.handle} · {p.provider} ({p.model})
                    </div>
                    <p className="text-[11px] text-[var(--text-secondary)]">{p.description}</p>
                  </div>
                  <button
                    disabled={hired || hireMut.isPending}
                    onClick={() => hireMut.mutate(p)}
                    className="inline-flex items-center justify-center gap-1 py-1.5 rounded text-xs font-semibold bg-[var(--brand)] text-white disabled:opacity-40"
                  >
                    <Plus className="w-3.5 h-3.5" /> {hired ? 'Already in Fleet' : 'Add to Project'}
                  </button>
                </div>
              )
            })}
          </div>
        </div>
      )}

      <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-4">
        {agents.map((a) => (
          <div
            key={a.id}
            className={`rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] p-4 space-y-3 ${
              !a.enabled ? 'opacity-60' : ''
            }`}
          >
            <div className="flex items-start justify-between">
              <div className="flex items-center gap-2.5">
                <AgentAvatar agent={a} size="md" />
                <div>
                  <div className="text-sm font-bold text-[var(--text-primary)]">{a.name}</div>
                  <div className="text-xs font-mono text-[var(--brand)]">@{a.handle}</div>
                </div>
              </div>
              {canManage && (
                <div className="flex items-center gap-1">
                  <button
                    type="button"
                    title={`Edit ${a.name}`}
                    onClick={() => setEditingAgent(a)}
                    className="text-[var(--text-muted)] hover:text-[var(--brand)] p-1"
                  >
                    <Pencil className="w-3.5 h-3.5" />
                  </button>
                  <button
                    type="button"
                    title={`Remove ${a.name}`}
                    onClick={() => {
                      if (window.confirm(`Remove ${a.name} from project?`)) deleteMut.mutate(a.id)
                    }}
                    className="text-[var(--text-muted)] hover:text-red-600 p-1"
                  >
                    <Trash2 className="w-3.5 h-3.5" />
                  </button>
                </div>
              )}
            </div>

            <div className="flex flex-wrap gap-1.5 text-[10px] font-bold uppercase">
              <span className="px-1.5 py-0.5 rounded bg-[var(--bg-subtle)] text-[var(--text-secondary)]">{a.role}</span>
              <span className="px-1.5 py-0.5 rounded bg-[var(--bg-subtle)] text-[var(--text-secondary)]">{a.discipline}</span>
              <span className="px-1.5 py-0.5 rounded bg-blue-100 text-blue-800 dark:bg-blue-950 dark:text-blue-300">
                {a.provider}
              </span>
            </div>

            <div className="text-[11px] font-mono text-[var(--text-muted)] truncate">
              CLI: {a.cli_command} {a.model ? `(${a.model})` : ''}
            </div>

            <div className="pt-2 border-t border-[var(--border-subtle)] flex items-center justify-between text-xs">
              <span className="inline-flex items-center gap-1.5 text-[var(--text-muted)] capitalize">
                <Bot className="w-3.5 h-3.5" /> {a.status}
              </span>
              <label className="inline-flex items-center gap-1.5 cursor-pointer text-[11px] font-medium">
                <input
                  type="checkbox"
                  disabled={!canManage}
                  checked={a.enabled}
                  onChange={(e) => toggleMut.mutate({ id: a.id, enabled: e.target.checked })}
                  className="accent-[var(--brand)]"
                />
                Enabled
              </label>
            </div>
          </div>
        ))}
      </div>

      {editingAgent && (
        <AgentEditorModal
          projectKey={projectKey}
          agent={editingAgent === 'new' ? null : editingAgent}
          onClose={() => setEditingAgent(null)}
        />
      )}
    </div>
  )
}

function AgentEditorModal({
  projectKey,
  agent,
  onClose,
}: {
  projectKey: string
  agent: Agent | null
  onClose: () => void
}) {
  const qc = useQueryClient()
  const [name, setName] = useState(agent?.name ?? '')
  const [handle, setHandle] = useState(agent?.handle ?? '')
  const [provider, setProvider] = useState(agent?.provider ?? 'claude')
  const [model, setModel] = useState(agent?.model ?? '')
  const [cliCommand, setCliCommand] = useState(agent?.cli_command ?? 'claude')
  const [role, setRole] = useState<AgentRole>(agent?.role ?? 'developer')
  const [discipline, setDiscipline] = useState<Discipline>(agent?.discipline ?? 'fullstack')
  const [effortTier, setEffortTier] = useState(agent?.effort_tier ?? 'medium')
  const [systemPrompt, setSystemPrompt] = useState(agent?.system_prompt ?? '')
  const [errMsg, setErrMsg] = useState('')

  const saveMut = useMutation({
    mutationFn: () => {
      const payload = {
        name: name.trim(),
        handle: handle.trim().replace(/^@/, ''),
        provider,
        model: model.trim(),
        cli_command: cliCommand.trim(),
        role,
        discipline,
        effort_tier: effortTier,
        system_prompt: systemPrompt,
      }
      if (agent) {
        return api.updateAgent(projectKey, agent.id, payload)
      }
      return api.createAgent(projectKey, payload)
    },
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['agents', projectKey] })
      onClose()
    },
    onError: (e: Error) => setErrMsg(e.message),
  })

  return (
    <div className="fixed inset-0 z-50 bg-black/50 flex items-center justify-center p-4" onClick={onClose}>
      <form
        onClick={(e) => e.stopPropagation()}
        onSubmit={(e) => {
          e.preventDefault()
          if (name.trim()) saveMut.mutate()
        }}
        className="w-full max-w-xl rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] shadow-2xl overflow-hidden text-xs"
      >
        <div className="flex items-center justify-between px-5 py-3.5 border-b border-[var(--border-subtle)] bg-[var(--bg-sidebar)]">
          <h2 className="text-sm font-bold text-[var(--text-primary)]">
            {agent ? `Edit Agent — ${agent.name}` : 'Create Custom Agent'}
          </h2>
          <button type="button" onClick={onClose} className="text-[var(--text-muted)] hover:text-[var(--text-primary)]">
            <X className="w-4 h-4" />
          </button>
        </div>

        <div className="p-5 space-y-3.5 max-h-[75vh] overflow-y-auto">
          {errMsg && (
            <div className="p-2.5 rounded border border-red-200 dark:border-red-900 bg-red-50 dark:bg-red-950/50 text-red-700 dark:text-red-300">
              {errMsg}
            </div>
          )}

          <div className="grid grid-cols-2 gap-3">
            <div>
              <label htmlFor="agent-name" className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">
                Display Name *
              </label>
              <input
                id="agent-name"
                name="name"
                required
                autoFocus
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="e.g., Nova (Backend)"
                className="w-full px-3 py-1.5 rounded border border-[var(--border-strong)] bg-[var(--bg-canvas)]"
              />
            </div>
            <div>
              <label htmlFor="agent-handle" className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">
                @Handle
              </label>
              <input
                id="agent-handle"
                name="handle"
                value={handle}
                onChange={(e) => setHandle(e.target.value)}
                placeholder="nova-backend"
                className="w-full font-mono px-3 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]"
              />
            </div>
          </div>

          <div className="grid grid-cols-3 gap-3">
            <div>
              <label htmlFor="agent-provider" className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">
                CLI Provider *
              </label>
              <select
                id="agent-provider"
                name="provider"
                value={provider}
                onChange={(e) => {
                  const next = e.target.value
                  setProvider(next)
                  if (next !== 'custom') setCliCommand(next)
                }}
                className="w-full px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]"
              >
                <option value="claude">Claude Code</option>
                <option value="gemini">Gemini CLI</option>
                <option value="codex">OpenAI Codex</option>
                <option value="pi">Pi Coding Agent</option>
                <option value="agy">Antigravity (agy)</option>
                <option value="custom">Custom CLI</option>
              </select>
            </div>
            <div>
              <label htmlFor="agent-model" className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">
                Model (optional)
              </label>
              <input
                id="agent-model"
                name="model"
                value={model}
                onChange={(e) => setModel(e.target.value)}
                placeholder="CLI default"
                className="w-full font-mono px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]"
              />
            </div>
            <div>
              <label htmlFor="agent-cli-cmd" className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">
                CLI Command
              </label>
              <input
                id="agent-cli-cmd"
                name="cli_command"
                value={cliCommand}
                onChange={(e) => setCliCommand(e.target.value)}
                placeholder="claude"
                className="w-full font-mono px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]"
              />
            </div>
          </div>

          <div className="grid grid-cols-3 gap-3">
            <div>
              <label htmlFor="agent-role" className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">
                Role
              </label>
              <select
                id="agent-role"
                name="role"
                value={role}
                onChange={(e) => setRole(e.target.value as AgentRole)}
                className="w-full px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)] capitalize"
              >
                <option value="lead">Lead</option>
                <option value="developer">Developer</option>
                <option value="reviewer">Reviewer</option>
              </select>
            </div>
            <div>
              <label htmlFor="agent-discipline" className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">
                Discipline
              </label>
              <select
                id="agent-discipline"
                name="discipline"
                value={discipline}
                onChange={(e) => setDiscipline(e.target.value as Discipline)}
                className="w-full px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)] capitalize"
              >
                {['backend', 'frontend', 'fullstack', 'devops', 'data', 'qa', 'security', 'docs', 'general'].map((d) => (
                  <option key={d} value={d}>
                    {d}
                  </option>
                ))}
              </select>
            </div>
            <div>
              <label htmlFor="agent-effort" className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">
                Effort Tier
              </label>
              <select
                id="agent-effort"
                name="effort_tier"
                value={effortTier}
                onChange={(e) => setEffortTier(e.target.value)}
                className="w-full px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)] capitalize"
              >
                <option value="low">Low</option>
                <option value="medium">Medium</option>
                <option value="high">High</option>
              </select>
            </div>
          </div>

          <div>
            <label htmlFor="agent-prompt" className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">
              System Prompt / Persona Instructions
            </label>
            <textarea
              id="agent-prompt"
              name="system_prompt"
              rows={4}
              value={systemPrompt}
              onChange={(e) => setSystemPrompt(e.target.value)}
              placeholder="Specific engineering standards, review criteria, or repo guidance..."
              className="w-full px-3 py-2 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]"
            />
          </div>
        </div>

        <div className="flex justify-end gap-2 px-5 py-3 border-t border-[var(--border-subtle)] bg-[var(--bg-sidebar)]">
          <button type="button" onClick={onClose} className="px-3 py-1.5 rounded hover:bg-[var(--bg-subtle)]">
            Cancel
          </button>
          <button
            type="submit"
            disabled={!name.trim() || saveMut.isPending}
            className="px-4 py-1.5 rounded bg-[var(--brand)] text-white font-semibold hover:bg-[var(--brand-hover)] disabled:opacity-40"
          >
            {saveMut.isPending ? 'Saving...' : agent ? 'Save Changes' : 'Create Agent'}
          </button>
        </div>
      </form>
    </div>
  )
}

// --- 4. Tabbed Enterprise Project Settings ---

export function SettingsView({ project, onDeleted }: { project: Project; onDeleted?: () => void }) {
  const qc = useQueryClient()
  const [tab, setTab] = useState<'general' | 'workflow' | 'git' | 'notifications' | 'mcp' | 'audit'>('general')
  const [confirmDeleteKey, setConfirmDeleteKey] = useState('')
  const deleteProjectMut = useMutation({
    mutationFn: () => api.deleteProject(project.key),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['projects'] })
      onDeleted?.()
    },
    onError: (err: Error) => setErrMsg(err.message),
  })
  const [mcpTokenInfo, setMcpTokenInfo] = useState<{
    token: string
    endpoint: string
    reconciled_file: boolean
    stdio_command: string
  } | null>(null)
  const [copiedKey, setCopiedKey] = useState('')
  const copyText = (key: string, value: string) => {
    void navigator.clipboard?.writeText(value)
    setCopiedKey(key)
    setTimeout(() => setCopiedKey(''), 1800)
  }
  const rotateMcpMut = useMutation({
    mutationFn: () => api.rotateMCPToken(project.key),
    onSuccess: (res) => {
      setErrMsg('')
      setMcpTokenInfo(res)
    },
    onError: (err: Error) => setErrMsg(err.message),
  })
  const [name, setName] = useState(project.name)
  const [desc, setDesc] = useState(project.description)
  const [rootDir, setRootDir] = useState(project.root_dir)
  const [defaultBranch, setDefaultBranch] = useState(project.default_branch)
  const [autonomy, setAutonomy] = useState<AutonomyMode>(project.autonomy_mode)
  const [maxConcurrent, setMaxConcurrent] = useState(project.max_concurrent_runs)
  const [budgetLimit, setBudgetLimit] = useState(project.budget_limit_usd)
  const [issueBudget, setIssueBudget] = useState(project.default_issue_budget_usd)
  const [applyIssueBudgetToOpen, setApplyIssueBudgetToOpen] = useState(false)
  const [testCmd, setTestCmd] = useState(project.test_command)
  const [previewCmd, setPreviewCmd] = useState(project.preview_command)
  const [preQAGate, setPreQAGate] = useState(project.pre_qa_gate_enabled ?? true)
  const [repoURL, setRepoURL] = useState(project.repo_url)
  const [gitUser, setGitUser] = useState(project.git_username)
  const [gitToken, setGitToken] = useState('')
  const [allowedHosts, setAllowedHosts] = useState(project.allowed_hosts.join(', '))
  const [ghSyncEnabled, setGhSyncEnabled] = useState(project.github_sync_enabled ?? false)
  const [ghSyncLabel, setGhSyncLabel] = useState(project.github_sync_label || 'cadence')
  const [webhookURL, setWebhookURL] = useState(project.webhook_url || '')
  const [webhookSecret, setWebhookSecret] = useState('')
  const [webhookEvents, setWebhookEvents] = useState<string[]>(
    project.webhook_events?.length
      ? project.webhook_events
      : ['needs_human', 'merge_failed', 'epic_pr_opened', 'budget_alert'],
  )
  const [savedMsg, setSavedMsg] = useState('')
  const [errMsg, setErrMsg] = useState('')

  const auditQuery = useQuery({
    queryKey: ['audit', project.key],
    queryFn: () => api.listAudit(project.key),
    enabled: tab === 'audit',
  })

  const saveMut = useMutation({
    mutationFn: (payload: Record<string, unknown>) => api.updateProject(project.key, payload),
    onSuccess: (_data, payload) => {
      setErrMsg('')
      const appliedOpen = Boolean(payload.apply_issue_budget_to_open)
      setSavedMsg(
        appliedOpen
          ? `Settings saved — updated existing open issues to $${Number(payload.default_issue_budget_usd ?? issueBudget).toFixed(2)}.`
          : 'Settings saved.',
      )
      setApplyIssueBudgetToOpen(false)
      setGitToken('')
      void qc.invalidateQueries({ queryKey: ['projects'] })
      void qc.invalidateQueries({ queryKey: ['issues', project.key] })
      void qc.invalidateQueries({ queryKey: ['issue-detail', project.key] })
      void qc.invalidateQueries({ queryKey: ['mission', project.key] })
      setTimeout(() => setSavedMsg(''), 3500)
    },
    onError: (err: Error) => {
      setSavedMsg('')
      setErrMsg(err.message)
    },
  })

  const syncMut = useMutation({
    mutationFn: () => api.syncProjectRepo(project.key),
    onSuccess: (res) => {
      setErrMsg('')
      const shortSHA = res.head_sha ? res.head_sha.slice(0, 7) : ''
      const suffix = res.fast_forwarded
        ? `Fast-forwarded ${res.branch || 'HEAD'} to ${shortSHA}.`
        : `Fetched origin (${res.branch || 'HEAD'} at ${shortSHA}).`
      setSavedMsg(`Repository synced. ${suffix}`)
      void qc.invalidateQueries({ queryKey: ['worktrees', project.key] })
      void qc.invalidateQueries({ queryKey: ['audit', project.key] })
      setTimeout(() => setSavedMsg(''), 4000)
    },
    onError: (err: Error) => {
      setSavedMsg('')
      setErrMsg(err.message)
    },
  })

  const ghSyncMut = useMutation({
    mutationFn: () => api.syncProjectGitHub(project.key),
    onSuccess: (res) => {
      setErrMsg('')
      setSavedMsg(
        `GitHub synced: imported ${res.imported_issues} issue(s), pulled ${res.imported_reviews} PR review(s), woke ${res.woken_agents} agent(s).`,
      )
      void qc.invalidateQueries({ queryKey: ['issues', project.key] })
      void qc.invalidateQueries({ queryKey: ['projects'] })
      void qc.invalidateQueries({ queryKey: ['audit', project.key] })
      setTimeout(() => setSavedMsg(''), 5000)
    },
    onError: (err: Error) => {
      setSavedMsg('')
      setErrMsg(err.message)
    },
  })

  const testWebhookMut = useMutation({
    mutationFn: () => api.testProjectWebhook(project.key),
    onSuccess: (res) => {
      setErrMsg('')
      setSavedMsg(`Test notification delivered (${res.format.toUpperCase()}, HTTP ${res.status_code}).`)
      void qc.invalidateQueries({ queryKey: ['audit', project.key] })
      setTimeout(() => setSavedMsg(''), 4500)
    },
    onError: (err: Error) => {
      setSavedMsg('')
      setErrMsg(err.message)
    },
  })

  const detectWebhookFormat = (urlStr: string): string => {
    const low = urlStr.toLowerCase()
    if (low.includes('hooks.slack.com') || low.includes('hooks.slack-gov.com')) return 'Slack Block Kit'
    if (low.includes('discord.com/api/webhooks/') || low.includes('discordapp.com/api/webhooks/')) return 'Discord Embed'
    return 'Signed JSON'
  }

  return (
    <div className="p-6 max-w-4xl space-y-5 overflow-y-auto h-full">
      <div>
        <h1 className="text-lg font-bold text-[var(--text-primary)]">Project Settings — {project.key}</h1>
        <p className="text-xs text-[var(--text-muted)]">Cleanly separated governance, Git security, and audit controls.</p>
      </div>

      <div className="flex items-center gap-1 border-b border-[var(--border-subtle)] pb-2">
        {(
          [
            ['general', 'General'],
            ['workflow', 'Workflow & Budgets'],
            ['git', 'Git & Credentials'],
            ['notifications', 'Webhooks'],
            ['mcp', 'MCP & Agent API'],
            ['audit', 'Security Audit Log'],
          ] as const
        ).map(([id, label]) => (
          <button
            key={id}
            onClick={() => setTab(id)}
            className={`px-3 py-1.5 rounded text-xs font-semibold transition ${
              tab === id
                ? 'bg-[var(--brand-soft)] text-[var(--brand)]'
                : 'text-[var(--text-secondary)] hover:bg-[var(--bg-subtle)]'
            }`}
          >
            {label}
          </button>
        ))}
      </div>

      {savedMsg && <div className="p-2.5 rounded bg-emerald-50 dark:bg-emerald-950/50 text-emerald-700 dark:text-emerald-300 text-xs font-semibold">{savedMsg}</div>}
      {errMsg && <div className="p-2.5 rounded bg-red-50 dark:bg-red-950/50 text-red-700 dark:text-red-300 text-xs">{errMsg}</div>}

      {tab === 'general' && (
        <div className="space-y-5">
          <div className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] p-5 space-y-4 text-xs">
            <Field label="Project Name" htmlFor="proj-name">
              <input id="proj-name" name="name" value={name} onChange={(e) => setName(e.target.value)} className="w-full px-3 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]" />
            </Field>
            <Field label="Description" htmlFor="proj-desc">
              <textarea id="proj-desc" name="description" rows={3} value={desc} onChange={(e) => setDesc(e.target.value)} className="w-full px-3 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]" />
            </Field>
            <Field label="Local Repository Root Directory" htmlFor="proj-root-dir">
              <input id="proj-root-dir" name="root_dir" value={rootDir} onChange={(e) => setRootDir(e.target.value)} placeholder="/path/to/repo" className="w-full font-mono px-3 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]" />
            </Field>
            <Field label="Default Integration Branch" htmlFor="proj-branch">
              <input id="proj-branch" name="default_branch" value={defaultBranch} onChange={(e) => setDefaultBranch(e.target.value)} className="w-48 font-mono px-3 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]" />
            </Field>
            <button
              onClick={() => saveMut.mutate({ name, description: desc, root_dir: rootDir, default_branch: defaultBranch })}
              className="px-4 py-2 rounded bg-[var(--brand)] text-white font-semibold hover:bg-[var(--brand-hover)]"
            >
              Save General Settings
            </button>
          </div>

          <div className="rounded-md border border-red-300 dark:border-red-900 bg-red-50/40 dark:bg-red-950/20 p-5 space-y-3 text-xs">
            <div className="text-sm font-bold text-red-700 dark:text-red-400">Danger Zone — Delete Project</div>
            <p className="text-[var(--text-secondary)]">
              Permanently deletes project <strong>{project.key}</strong>, all epics, issues, runs, and comments from Cadence (your local Git repository on disk is never deleted). Type <code className="font-mono font-bold">{project.key}</code> to confirm.
            </p>
            <div className="flex items-center gap-2">
              <input
                id="confirm-delete-project"
                name="confirm_delete"
                aria-label="Confirm project key to delete"
                value={confirmDeleteKey}
                onChange={(e) => setConfirmDeleteKey(e.target.value.toUpperCase())}
                placeholder={project.key}
                className="w-40 font-mono uppercase px-3 py-1.5 rounded border border-red-300 dark:border-red-800 bg-[var(--bg-canvas)]"
              />
              <button
                disabled={confirmDeleteKey !== project.key || deleteProjectMut.isPending}
                onClick={() => deleteProjectMut.mutate()}
                className="px-3.5 py-1.5 rounded bg-red-600 text-white font-semibold hover:bg-red-700 disabled:opacity-40"
              >
                Delete {project.key}
              </button>
            </div>
          </div>
        </div>
      )}

      {tab === 'workflow' && (
        <div className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] p-5 space-y-4 text-xs">
          <Field label="Autonomy & Merge Policy">
            <select value={autonomy} onChange={(e) => setAutonomy(e.target.value as AutonomyMode)} className="w-64 px-3 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]">
              <option value="manual">Manual — Every merge requires human click</option>
              <option value="risk_gated">Risk-Gated — Auto-merge safe changes; hold migrations/deps</option>
              <option value="full_auto">Full Auto — Auto-enqueue every QA-approved issue</option>
            </select>
          </Field>
          <div className="grid grid-cols-3 gap-4">
            <Field label="Max Concurrent Runs">
              <input type="number" min={1} max={16} value={maxConcurrent} onChange={(e) => setMaxConcurrent(Number(e.target.value))} className="w-full px-3 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]" />
            </Field>
            <Field label="Project Budget Limit ($)">
              <input
                id="proj-budget-limit"
                name="budget_limit_usd"
                type="number"
                min="0.01"
                step="any"
                value={budgetLimit}
                onChange={(e) => setBudgetLimit(Number(e.target.value))}
                className="w-full px-3 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]"
              />
            </Field>
            <Field label="Default Issue Budget ($)">
              <input
                id="proj-default-issue-budget"
                name="default_issue_budget_usd"
                type="number"
                min="0.01"
                step="any"
                value={issueBudget}
                onChange={(e) => {
                  const next = Number(e.target.value)
                  setIssueBudget(next)
                  if (next !== project.default_issue_budget_usd) {
                    setApplyIssueBudgetToOpen(true)
                  }
                }}
                className="w-full px-3 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]"
              />
            </Field>
          </div>
          <label className="flex items-start gap-2.5 p-3 rounded border border-[var(--border-subtle)] bg-[var(--bg-subtle)] cursor-pointer">
            <input
              id="proj-apply-budget-open"
              name="apply_issue_budget_to_open"
              type="checkbox"
              checked={applyIssueBudgetToOpen}
              onChange={(e) => setApplyIssueBudgetToOpen(e.target.checked)}
              className="mt-0.5 accent-[var(--brand)]"
            />
            <div>
              <div className="font-bold text-[var(--text-primary)]">
                Apply Default Issue Budget to existing open issues
              </div>
              <div className="text-[11px] text-[var(--text-muted)]">
                Updates the per-story budget cap on all non-done stories in this project (and clears paused budget-cap alerts when the new budget exceeds current spend). Uncheck to apply only to future issues.
              </div>
            </div>
          </label>
          <Field label="Custom Pre/Post-Merge Test Command">
            <input value={testCmd} onChange={(e) => setTestCmd(e.target.value)} placeholder="e.g., go test ./... -race" className="w-full font-mono px-3 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]" />
          </Field>
          <Field label="Ephemeral Live Preview Command ($PORT injected automatically)">
            <input value={previewCmd} onChange={(e) => setPreviewCmd(e.target.value)} placeholder="e.g., npm run dev -- --port $PORT" className="w-full font-mono px-3 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]" />
          </Field>
          <label className="flex items-start gap-2.5 p-3 rounded border border-[var(--border-subtle)] bg-[var(--bg-subtle)] cursor-pointer">
            <input
              id="proj-pre-qa-gate"
              name="pre_qa_gate_enabled"
              type="checkbox"
              checked={preQAGate}
              onChange={(e) => setPreQAGate(e.target.checked)}
              className="mt-0.5 accent-[var(--brand)]"
            />
            <div>
              <div className="font-bold text-[var(--text-primary)]">Deterministic Pre-QA Verification Gate</div>
              <div className="text-[11px] text-[var(--text-muted)]">
                Automatically run build/test checks inside the issue worktree before waking a QA Reviewer agent. Failing checks bounce directly back to the developer with the exact compiler/test output — saving QA tokens.
              </div>
            </div>
          </label>
          <button
            onClick={() =>
              saveMut.mutate({
                autonomy_mode: autonomy,
                max_concurrent_runs: maxConcurrent,
                budget_limit_usd: budgetLimit,
                default_issue_budget_usd: issueBudget,
                apply_issue_budget_to_open: applyIssueBudgetToOpen,
                test_command: testCmd,
                preview_command: previewCmd,
                pre_qa_gate_enabled: preQAGate,
              })
            }
            className="px-4 py-2 rounded bg-[var(--brand)] text-white font-semibold hover:bg-[var(--brand-hover)]"
          >
            Save Workflow &amp; Budget Policy
          </button>
        </div>
      )}

      {tab === 'git' && (
        <div className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] p-5 space-y-4 text-xs">
          <div className="flex items-center gap-2 p-3 rounded bg-[var(--bg-subtle)] text-[var(--text-secondary)]">
            <ShieldCheck className="w-4 h-4 text-emerald-600 shrink-0" />
            <span>
              Git credentials are encrypted at rest with versioned AES-256-GCM and strictly pinned to your HTTPS host allowlist.
              {project.has_git_credential ? ' (Credential stored)' : ' (No token stored)'}
            </span>
          </div>
          <Field label="Remote Repository URL">
            <input value={repoURL} onChange={(e) => setRepoURL(e.target.value)} placeholder="https://github.com/org/repo.git" className="w-full font-mono px-3 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]" />
          </Field>
          <div className="grid grid-cols-2 gap-4">
            <Field label="Git HTTPS Username">
              <input value={gitUser} onChange={(e) => setGitUser(e.target.value)} placeholder="x-access-token" className="w-full px-3 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]" />
            </Field>
            <Field label="New PAT / Token (leave blank to keep)">
              <input type="password" value={gitToken} onChange={(e) => setGitToken(e.target.value)} placeholder="ghp_..." className="w-full px-3 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]" />
            </Field>
          </div>
          <Field label="Allowed HTTPS Hosts (comma-separated, fail-closed)">
            <input value={allowedHosts} onChange={(e) => setAllowedHosts(e.target.value)} placeholder="https://github.com" className="w-full font-mono px-3 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]" />
          </Field>

          {/* Bidirectional GitHub Issue & PR Review Sync */}
          <div className="rounded border border-[var(--border-subtle)] bg-[var(--bg-subtle)] p-3.5 space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div>
                <div className="font-bold text-[var(--text-primary)]">Bidirectional GitHub Issue &amp; PR Review Sync</div>
                <div className="text-[11px] text-[var(--text-muted)]">
                  Imports labeled GitHub Issues onto the Cadence board, posts tracking &amp; PR links back to GitHub, and pulls PR review comments to automatically wake agents.
                </div>
              </div>
              <button
                type="button"
                disabled={ghSyncMut.isPending || !project.repo_url || !project.has_git_credential}
                onClick={() => ghSyncMut.mutate()}
                className="shrink-0 inline-flex items-center gap-1.5 px-3 py-1.5 rounded border border-[var(--border-strong)] bg-[var(--bg-canvas)] hover:border-[var(--brand)] hover:text-[var(--brand)] font-semibold disabled:opacity-40"
              >
                <RefreshCw className={`w-3.5 h-3.5 ${ghSyncMut.isPending ? 'animate-spin' : ''}`} />
                {ghSyncMut.isPending ? 'Syncing GitHub...' : 'Sync GitHub Now'}
              </button>
            </div>
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 items-center">
              <label className="flex items-center gap-2 cursor-pointer">
                <input
                  id="proj-gh-sync-enabled"
                  name="github_sync_enabled"
                  type="checkbox"
                  checked={ghSyncEnabled}
                  onChange={(e) => setGhSyncEnabled(e.target.checked)}
                  className="accent-[var(--brand)]"
                />
                <span className="font-medium text-[var(--text-primary)]">Auto-sync every 60 seconds</span>
              </label>
              <Field label="Import Issue Label Filter (blank = all open issues)" htmlFor="proj-gh-sync-label">
                <input
                  id="proj-gh-sync-label"
                  name="github_sync_label"
                  value={ghSyncLabel}
                  onChange={(e) => setGhSyncLabel(e.target.value)}
                  placeholder="cadence"
                  className="w-full font-mono px-2.5 py-1 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]"
                />
              </Field>
            </div>
            {project.github_last_synced_at && (
              <div className="text-[10px] text-[var(--text-muted)]">
                Last GitHub sync: {new Date(project.github_last_synced_at).toLocaleString()}
              </div>
            )}
          </div>

          {project.root_dir && (
            <div className="flex items-center justify-between gap-3 p-3 rounded border border-[var(--border-subtle)] bg-[var(--bg-subtle)]">
              <div className="min-w-0">
                <div className="text-[11px] font-bold text-[var(--text-muted)]">Local Checkout Directory</div>
                <div className="font-mono text-[11px] text-[var(--text-primary)] truncate">{project.root_dir}</div>
              </div>
              {project.repo_url && (
                <button
                  type="button"
                  disabled={syncMut.isPending}
                  onClick={() => syncMut.mutate()}
                  className="shrink-0 inline-flex items-center gap-1.5 px-3 py-1.5 rounded border border-[var(--border-strong)] bg-[var(--bg-canvas)] hover:border-[var(--brand)] hover:text-[var(--brand)] font-semibold disabled:opacity-40"
                >
                  <RefreshCw className={`w-3.5 h-3.5 ${syncMut.isPending ? 'animate-spin' : ''}`} />
                  {syncMut.isPending ? 'Syncing...' : 'Sync from Remote'}
                </button>
              )}
            </div>
          )}
          <button
            onClick={() =>
              saveMut.mutate({
                repo_url: repoURL,
                git_username: gitUser,
                ...(gitToken.trim() ? { git_token: gitToken.trim() } : {}),
                allowed_hosts: allowedHosts
                  .split(',')
                  .map((s) => s.trim())
                  .filter(Boolean),
                github_sync_enabled: ghSyncEnabled,
                github_sync_label: ghSyncLabel.trim(),
              })
            }
            className="px-4 py-2 rounded bg-[var(--brand)] text-white font-semibold hover:bg-[var(--brand-hover)]"
          >
            Save Git Security Settings
          </button>
        </div>
      )}

      {tab === 'notifications' && (
        <div className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] p-5 space-y-4 text-xs">
          <div className="flex items-start gap-2.5 p-3 rounded bg-[var(--bg-subtle)] text-[var(--text-secondary)]">
            <Bell className="w-4 h-4 text-[var(--brand)] shrink-0 mt-0.5" />
            <div>
              <div className="font-bold text-[var(--text-primary)]">Outbound Human-in-the-Loop Webhooks</div>
              <p className="text-[11px] text-[var(--text-muted)]">
                Automatically formats payloads for <strong>Slack</strong>, <strong>Discord</strong>, or custom <strong>HMAC-SHA256 signed JSON</strong> endpoints (<code className="font-mono">X-Cadence-Signature-256</code>).
              </p>
            </div>
          </div>

          <Field label="Webhook URL (Slack, Discord, or HTTPS JSON endpoint)" htmlFor="proj-webhook-url">
            <div className="flex items-center gap-2">
              <input
                id="proj-webhook-url"
                name="webhook_url"
                value={webhookURL}
                onChange={(e) => setWebhookURL(e.target.value)}
                placeholder="https://hooks.slack.com/services/..."
                className="flex-1 font-mono px-3 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]"
              />
              {webhookURL.trim() && (
                <span className="shrink-0 px-2 py-1 rounded bg-[var(--brand-soft)] text-[var(--brand)] font-bold text-[10px] uppercase">
                  {detectWebhookFormat(webhookURL)}
                </span>
              )}
            </div>
          </Field>

          <Field
            label={`HMAC-SHA256 Signing Secret (optional${project.has_webhook_secret ? ' · Secret stored' : ''})`}
            htmlFor="proj-webhook-secret"
          >
            <input
              id="proj-webhook-secret"
              name="webhook_secret"
              type="password"
              autoComplete="off"
              value={webhookSecret}
              onChange={(e) => setWebhookSecret(e.target.value)}
              placeholder={project.has_webhook_secret ? 'Leave blank to keep stored secret...' : 'Optional shared secret for X-Cadence-Signature-256'}
              className="w-full font-mono px-3 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]"
            />
          </Field>

          <div className="space-y-2">
            <div className="text-[11px] font-bold text-[var(--text-muted)]">Notify On High-Signal Events</div>
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
              {(
                [
                  ['needs_human', 'Needs Human / Escalated', 'Issue flagged for human review or escalated'],
                  ['merge_failed', 'Merge / Pre-QA Failed', 'Merge queue or Pre-QA deterministic check failed'],
                  ['epic_pr_opened', 'Epic PR Opened', 'Consolidated GitHub Pull Request created'],
                  ['budget_alert', 'Budget Cap Alert', 'Issue or project hit USD spend threshold'],
                ] as const
              ).map(([evId, label, desc]) => {
                const checked = webhookEvents.includes(evId)
                return (
                  <label
                    key={evId}
                    className="flex items-start gap-2 p-2.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-subtle)] cursor-pointer"
                  >
                    <input
                      type="checkbox"
                      checked={checked}
                      onChange={(e) => {
                        setWebhookEvents((prev) =>
                          e.target.checked ? [...prev, evId] : prev.filter((x) => x !== evId),
                        )
                      }}
                      className="mt-0.5 accent-[var(--brand)]"
                    />
                    <div>
                      <div className="font-semibold text-[var(--text-primary)]">{label}</div>
                      <div className="text-[10px] text-[var(--text-muted)]">{desc}</div>
                    </div>
                  </label>
                )
              })}
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-2 pt-1">
            <button
              type="button"
              disabled={saveMut.isPending}
              onClick={() => {
                saveMut.mutate({
                  webhook_url: webhookURL.trim(),
                  ...(webhookSecret.trim() ? { webhook_secret: webhookSecret.trim() } : {}),
                  webhook_events: webhookEvents,
                })
                setWebhookSecret('')
              }}
              className="px-4 py-2 rounded bg-[var(--brand)] text-white font-semibold hover:bg-[var(--brand-hover)] disabled:opacity-40"
            >
              Save Webhook Settings
            </button>
            <button
              type="button"
              disabled={testWebhookMut.isPending || !project.webhook_url}
              onClick={() => testWebhookMut.mutate()}
              className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded border border-[var(--border-strong)] bg-[var(--bg-canvas)] hover:border-[var(--brand)] hover:text-[var(--brand)] font-semibold disabled:opacity-40"
            >
              <Bell className="w-3.5 h-3.5" />
              {testWebhookMut.isPending ? 'Sending...' : 'Send Test Notification'}
            </button>
          </div>
        </div>
      )}

      {tab === 'mcp' && (
        <div className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] p-5 space-y-4 text-xs">
          <div>
            <h3 className="text-sm font-bold text-[var(--text-primary)] mb-1">Model Context Protocol (MCP) Server</h3>
            <p className="text-[var(--text-muted)]">
              Connect Claude Code, Gemini CLI, Codex, or custom agents to Cadence&apos;s 12 typed SDLC tools over Streamable HTTP or the daemon-proxied stdio bridge (zero SQLite lock contention).
            </p>
          </div>
          <button
            onClick={() => rotateMcpMut.mutate()}
            disabled={rotateMcpMut.isPending}
            className="px-4 py-2 rounded bg-[var(--brand)] text-white font-semibold hover:bg-[var(--brand-hover)]"
          >
            Generate / Rotate Project MCP Token
          </button>

          {mcpTokenInfo && (
            <div className="space-y-3 pt-2 border-t border-[var(--border-subtle)]">
              <div className="p-3 rounded bg-amber-50 dark:bg-amber-950/40 border border-amber-300 dark:border-amber-800 text-amber-900 dark:text-amber-200">
                Copy this token now — Cadence stores only its SHA-256 digest and will not show it again.
                {mcpTokenInfo.reconciled_file && ' (.mcp.json in your local repo was updated automatically!)'}
              </div>
              <Field label="Streamable HTTP Endpoint">
                <pre className="p-2.5 rounded bg-[var(--bg-subtle)] font-mono overflow-x-auto">{mcpTokenInfo.endpoint}</pre>
              </Field>
              <Field label="Bearer Token">
                <div className="flex items-center gap-2">
                  <pre className="flex-1 p-2.5 rounded bg-[var(--bg-subtle)] font-mono overflow-x-auto">{mcpTokenInfo.token}</pre>
                  <button
                    type="button"
                    onClick={() => copyText('token', mcpTokenInfo.token)}
                    className="px-2.5 py-2 rounded border border-[var(--border-subtle)] hover:bg-[var(--bg-subtle)] font-semibold shrink-0"
                  >
                    {copiedKey === 'token' ? 'Copied!' : 'Copy'}
                  </button>
                </div>
              </Field>
              <Field label=".mcp.json (Daemon-Proxied Stdio)">
                <div className="relative">
                  <button
                    type="button"
                    onClick={() =>
                      copyText(
                        'mcpjson',
                        JSON.stringify(
                          {
                            mcpServers: {
                              cadence: {
                                command: mcpTokenInfo.stdio_command,
                                args: ['mcp', '--url', mcpTokenInfo.endpoint, '--token', mcpTokenInfo.token],
                              },
                            },
                          },
                          null,
                          2,
                        ),
                      )
                    }
                    className="absolute right-2 top-2 px-2 py-1 rounded border border-[var(--border-subtle)] bg-[var(--bg-card)] hover:bg-[var(--bg-subtle)] text-[11px] font-semibold"
                  >
                    {copiedKey === 'mcpjson' ? 'Copied!' : 'Copy'}
                  </button>
                  <pre className="p-3 rounded bg-[var(--bg-subtle)] font-mono overflow-x-auto text-[11px]">
{JSON.stringify(
  {
    mcpServers: {
      cadence: {
        command: mcpTokenInfo.stdio_command,
        args: ['mcp', '--url', mcpTokenInfo.endpoint, '--token', mcpTokenInfo.token],
      },
    },
  },
  null,
  2,
)}
                  </pre>
                </div>
              </Field>
            </div>
          )}
        </div>
      )}

      {tab === 'audit' && (
        <div className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] overflow-hidden text-xs">
          {(auditQuery.data ?? []).length === 0 ? (
            <div className="p-8 text-center text-[var(--text-muted)]">No credential or security audit events recorded yet.</div>
          ) : (
            <div className="divide-y divide-[var(--border-subtle)]">
              {(auditQuery.data ?? []).map((ev) => (
                <div key={ev.id} className="flex items-center justify-between px-4 py-2.5">
                  <div>
                    <span className="font-bold">{ev.action}</span> · <span className="font-mono">{ev.host || '-'}</span>{' '}
                    <span className="text-[var(--text-muted)]">{ev.reason}</span>
                  </div>
                  <div className="flex items-center gap-2">
                    <span className={`px-1.5 py-0.5 rounded uppercase text-[10px] font-bold ${ev.result === 'allowed' ? 'bg-emerald-100 text-emerald-800' : 'bg-red-100 text-red-800'}`}>
                      {ev.result}
                    </span>
                    <span className="text-[10px] text-[var(--text-muted)]">{new Date(ev.created_at).toLocaleString()}</span>
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>
      )}
    </div>
  )
}

function Field({ label, htmlFor, children }: { label: string; htmlFor?: string; children: React.ReactNode }) {
  return (
    <div className="space-y-1">
      <label htmlFor={htmlFor} className="block text-[11px] font-bold uppercase tracking-wider text-[var(--text-muted)]">
        {label}
      </label>
      {children}
    </div>
  )
}
