import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  AlertTriangle,
  Bot,
  CheckCircle2,
  FolderGit2,
  GitMerge,
  Plus,
  RefreshCw,
  ShieldCheck,
  Sparkles,
  Trash2,
} from 'lucide-react'
import { api } from '../api'
import type { Agent, AgentPreset, AutonomyMode, Issue, Project } from '../types'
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
        <div className="space-y-2.5">
          {items.map((iss) => {
            const ag = iss.assigned_agent_id ? agentMap.get(iss.assigned_agent_id) : undefined
            return (
              <div
                key={iss.id}
                onClick={() => onSelectIssue(iss.key)}
                className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] hover:border-[var(--brand)] p-4 flex items-center justify-between gap-4 cursor-pointer transition"
              >
                <div className="space-y-1 min-w-0">
                  <div className="flex items-center gap-2">
                    <IssueTypeIcon type={iss.issue_type} />
                    <span className="font-mono text-xs font-bold text-[var(--text-muted)]">{iss.key}</span>
                    <StatusLozenge status={iss.status} />
                    <MergeBadge state={iss.merge_state} sha={iss.merged_sha} />
                  </div>
                  <div className="text-sm font-semibold text-[var(--text-primary)] truncate">{iss.title}</div>
                  {iss.human_reason && (
                    <div className="inline-flex items-center gap-1.5 text-xs text-amber-700 dark:text-amber-300">
                      <AlertTriangle className="w-3.5 h-3.5 shrink-0" />
                      {iss.human_reason}
                    </div>
                  )}
                </div>

                <div className="flex items-center gap-2 shrink-0" onClick={(e) => e.stopPropagation()}>
                  <AgentAvatar agent={ag} size="sm" />
                  <button
                    onClick={() =>
                      onUpdateIssue(iss.key, {
                        status: 'approved',
                        merge_state: 'queued',
                        needs_human: false,
                        human_reason: '',
                      })
                    }
                    className="px-3 py-1.5 rounded text-xs font-semibold bg-emerald-600 text-white hover:bg-emerald-700"
                  >
                    Approve & Queue Merge
                  </button>
                  <button
                    onClick={() => onUpdateIssue(iss.key, { needs_human: false, human_reason: '' })}
                    className="px-2.5 py-1.5 rounded text-xs font-medium border border-[var(--border-subtle)] hover:bg-[var(--bg-subtle)]"
                  >
                    Dismiss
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

export function AgentsView({ projectKey, agents }: { projectKey: string; agents: Agent[] }) {
  const qc = useQueryClient()
  const [showPresets, setShowPresets] = useState(false)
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
    onSuccess: () => void qc.invalidateQueries({ queryKey: ['agents', projectKey] }),
  })

  const toggleMut = useMutation({
    mutationFn: ({ id, enabled }: { id: string; enabled: boolean }) =>
      api.updateAgent(projectKey, id, { enabled }),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ['agents', projectKey] }),
  })

  const deleteMut = useMutation({
    mutationFn: (id: string) => api.deleteAgent(projectKey, id),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ['agents', projectKey] }),
  })

  const existingHandles = new Set(agents.map((a) => a.handle.toLowerCase()))

  return (
    <div className="p-6 space-y-6 overflow-y-auto h-full max-w-6xl">
      <div className="flex items-center justify-between">
        <div>
          <h1 className="text-lg font-bold text-[var(--text-primary)]">Agent Fleet</h1>
          <p className="text-xs text-[var(--text-muted)]">
            Autonomous teammates executing via native headless CLI runners. Tag any agent with <code>@handle</code> in an issue comment to direct them.
          </p>
        </div>
        <button
          onClick={() => setShowPresets((v) => !v)}
          className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded text-xs font-semibold bg-[var(--brand)] text-white hover:bg-[var(--brand-hover)]"
        >
          <Sparkles className="w-3.5 h-3.5" /> {showPresets ? 'Hide Presets' : 'Hire from Presets'}
        </button>
      </div>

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
              <button
                onClick={() => {
                  if (window.confirm(`Remove ${a.name} from project?`)) deleteMut.mutate(a.id)
                }}
                className="text-[var(--text-muted)] hover:text-red-600 p-1"
              >
                <Trash2 className="w-3.5 h-3.5" />
              </button>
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
    </div>
  )
}

// --- 4. Tabbed Enterprise Project Settings ---

export function SettingsView({ project, onDeleted }: { project: Project; onDeleted?: () => void }) {
  const qc = useQueryClient()
  const [tab, setTab] = useState<'general' | 'workflow' | 'git' | 'mcp' | 'audit'>('general')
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
  const [testCmd, setTestCmd] = useState(project.test_command)
  const [previewCmd, setPreviewCmd] = useState(project.preview_command)
  const [repoURL, setRepoURL] = useState(project.repo_url)
  const [gitUser, setGitUser] = useState(project.git_username)
  const [gitToken, setGitToken] = useState('')
  const [allowedHosts, setAllowedHosts] = useState(project.allowed_hosts.join(', '))
  const [savedMsg, setSavedMsg] = useState('')
  const [errMsg, setErrMsg] = useState('')

  const auditQuery = useQuery({
    queryKey: ['audit', project.key],
    queryFn: () => api.listAudit(project.key),
    enabled: tab === 'audit',
  })

  const saveMut = useMutation({
    mutationFn: (payload: Record<string, unknown>) => api.updateProject(project.key, payload),
    onSuccess: () => {
      setErrMsg('')
      setSavedMsg('Settings saved.')
      setGitToken('')
      void qc.invalidateQueries({ queryKey: ['projects'] })
      setTimeout(() => setSavedMsg(''), 2500)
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
              <input type="number" step="1" value={budgetLimit} onChange={(e) => setBudgetLimit(Number(e.target.value))} className="w-full px-3 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]" />
            </Field>
            <Field label="Default Issue Budget ($)">
              <input type="number" step="0.5" value={issueBudget} onChange={(e) => setIssueBudget(Number(e.target.value))} className="w-full px-3 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]" />
            </Field>
          </div>
          <Field label="Custom Pre/Post-Merge Test Command">
            <input value={testCmd} onChange={(e) => setTestCmd(e.target.value)} placeholder="e.g., go test ./... -race" className="w-full font-mono px-3 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]" />
          </Field>
          <Field label="Ephemeral Live Preview Command ($PORT injected automatically)">
            <input value={previewCmd} onChange={(e) => setPreviewCmd(e.target.value)} placeholder="e.g., npm run dev -- --port $PORT" className="w-full font-mono px-3 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]" />
          </Field>
          <button
            onClick={() =>
              saveMut.mutate({
                autonomy_mode: autonomy,
                max_concurrent_runs: maxConcurrent,
                budget_limit_usd: budgetLimit,
                default_issue_budget_usd: issueBudget,
                test_command: testCmd,
                preview_command: previewCmd,
              })
            }
            className="px-4 py-2 rounded bg-[var(--brand)] text-white font-semibold hover:bg-[var(--brand-hover)]"
          >
            Save Workflow & Budget Policy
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
              })
            }
            className="px-4 py-2 rounded bg-[var(--brand)] text-white font-semibold hover:bg-[var(--brand-hover)]"
          >
            Save Git Security Settings
          </button>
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
