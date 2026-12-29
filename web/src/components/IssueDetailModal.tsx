import { useEffect, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  AlertTriangle,
  AtSign,
  Bot,
  CheckSquare,
  Eye,
  GitBranch,
  History,
  Link2,
  MessageSquare,
  Pencil,
  Play,
  Plus,
  Send,
  Sparkles,
  Square,
  Terminal,
  Trash2,
  X,
} from 'lucide-react'
import { api } from '../api'
import type {
  Agent,
  Discipline,
  Epic,
  Issue,
  IssueStatus,
  IssueType,
  Priority,
} from '../types'
import { AgentAvatar, IssueTypeIcon, MergeBadge, StatusLozenge } from './Badges'
import { InteractiveDiffViewer, LivePreviewPane } from './DiffAndPreview'
import { MarkdownBody } from './Markdown'

interface IssueDetailModalProps {
  projectKey: string
  issueKey: string
  allIssues: Issue[]
  epics: Epic[]
  agents: Agent[]
  onClose: () => void
  onSelectIssue: (issueKey: string) => void
}

type ActivityTab = 'comments' | 'runs' | 'diff' | 'preview' | 'history'

export function IssueDetailModal({
  projectKey,
  issueKey,
  allIssues,
  epics,
  agents,
  onClose,
  onSelectIssue,
}: IssueDetailModalProps) {
  const qc = useQueryClient()
  const [tab, setTab] = useState<ActivityTab>('comments')
  const [editingTitle, setEditingTitle] = useState(false)
  const [titleDraft, setTitleDraft] = useState('')
  const [editingDesc, setEditingDesc] = useState(false)
  const [descDraft, setDescDraft] = useState('')
  const [editingBudget, setEditingBudget] = useState(false)
  const [budgetDraft, setBudgetDraft] = useState('')

  useEffect(() => {
    setEditingBudget(false)
  }, [issueKey])
  const [newAC, setNewAC] = useState('')
  const [newSubtaskTitle, setNewSubtaskTitle] = useState('')
  const [commentBody, setCommentBody] = useState('')
  const [showMentionMenu, setShowMentionMenu] = useState(false)
  const [linkTargetId, setLinkTargetId] = useState('')
  const [expandedRunId, setExpandedRunId] = useState<string>('')
  const [errorMsg, setErrorMsg] = useState('')
  const [infoMsg, setInfoMsg] = useState('')

  const detailQuery = useQuery({
    queryKey: ['issue-detail', projectKey, issueKey],
    queryFn: () => api.getIssueDetail(projectKey, issueKey),
  })

  const runEventsQuery = useQuery({
    queryKey: ['run-events', projectKey, expandedRunId],
    queryFn: () => api.listRunEvents(projectKey, expandedRunId),
    enabled: tab === 'runs' && Boolean(expandedRunId),
  })

  const invalidate = () => {
    void qc.invalidateQueries({ queryKey: ['issue-detail', projectKey, issueKey] })
    void qc.invalidateQueries({ queryKey: ['issues', projectKey] })
    void qc.invalidateQueries({ queryKey: ['epics', projectKey] })
    void qc.invalidateQueries({ queryKey: ['dag', projectKey] })
  }

  const dispatchMut = useMutation({
    mutationFn: () => api.dispatchIssue(projectKey, issueKey, { kind: 'implement', resume_last: true }),
    onSuccess: () => {
      setTab('runs')
      setErrorMsg('')
      invalidate()
    },
    onError: (err: Error) => setErrorMsg(err.message),
  })

  const refineMut = useMutation({
    mutationFn: () => api.refineIssueSpec(projectKey, issueKey),
    onSuccess: (res) => {
      setErrorMsg('')
      setInfoMsg(`Dispatched ${res.agent} to refine spec with repository context.`)
      setTab('runs')
      invalidate()
      setTimeout(() => setInfoMsg(''), 4500)
    },
    onError: (err: Error) => setErrorMsg(err.message),
  })

  const cancelRunMut = useMutation({
    mutationFn: (runId: string) => api.cancelRun(projectKey, runId),
    onSuccess: invalidate,
    onError: (err: Error) => setErrorMsg(err.message),
  })

  const updateMut = useMutation({
    mutationFn: (patch: Record<string, unknown>) => api.updateIssue(projectKey, issueKey, patch),
    onSuccess: () => {
      setErrorMsg('')
      invalidate()
    },
    onError: (err: Error) => setErrorMsg(err.message),
  })

  const commentMut = useMutation({
    mutationFn: (body: string) => api.addComment(projectKey, issueKey, body),
    onSuccess: () => {
      setCommentBody('')
      setShowMentionMenu(false)
      setErrorMsg('')
      invalidate()
    },
    onError: (err: Error) => setErrorMsg(err.message),
  })

  const addDepMut = useMutation({
    mutationFn: (depId: string) => api.addDependency(projectKey, issueKey, depId, 'blocks'),
    onSuccess: () => {
      setLinkTargetId('')
      setErrorMsg('')
      invalidate()
    },
    onError: (err: Error) => setErrorMsg(err.message),
  })

  const removeDepMut = useMutation({
    mutationFn: (depId: string) => api.removeDependency(projectKey, issueKey, depId),
    onSuccess: invalidate,
  })

  const deleteMut = useMutation({
    mutationFn: () => api.deleteIssue(projectKey, issueKey),
    onSuccess: () => {
      invalidate()
      onClose()
    },
  })

  const createSubtaskMut = useMutation({
    mutationFn: (title: string) =>
      api.createIssue(projectKey, {
        parent_issue_id: detailQuery.data?.issue.id,
        epic_id: detailQuery.data?.issue.epic_id || '',
        issue_type: 'subtask',
        title,
        status: 'todo',
        ready: true,
      }),
    onSuccess: () => {
      setNewSubtaskTitle('')
      invalidate()
    },
    onError: (err: Error) => setErrorMsg(err.message),
  })

  if (detailQuery.isLoading || !detailQuery.data) {
    return (
      <div className="fixed inset-0 z-50 bg-black/45 flex items-center justify-center p-4" onClick={onClose}>
        <div
          className="w-full max-w-5xl h-[80vh] rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] flex items-center justify-center text-sm text-[var(--text-muted)]"
          onClick={(e) => e.stopPropagation()}
        >
          Loading {issueKey}...
        </div>
      </div>
    )
  }

  const { issue, comments, history, runs, blocked_by, blocks } = detailQuery.data
  const issueById = new Map(allIssues.map((i) => [i.id, i]))
  const subtasks = allIssues.filter((i) => i.parent_issue_id === issue.id)
  const epic = epics.find((e) => e.id === issue.epic_id)
  const assignedAgent = agents.find((a) => a.id === issue.assigned_agent_id)
  const budgetPct = issue.budget_usd > 0 ? Math.min(100, Math.round((issue.cost_usd / issue.budget_usd) * 100)) : 0
  const budgetCapReached = issue.budget_usd > 0 && issue.cost_usd >= issue.budget_usd

  const openBudgetEditor = (suggested?: number) => {
    const startVal = suggested ?? (issue.budget_usd > 0 ? issue.budget_usd : 5)
    setBudgetDraft(String(Number(startVal.toFixed(2))))
    setEditingBudget(true)
  }

  const saveBudget = () => {
    const parsed = Number(budgetDraft)
    if (!Number.isFinite(parsed) || parsed <= 0) {
      setErrorMsg('Story budget must be greater than $0.')
      return
    }
    updateMut.mutate(
      { budget_usd: parsed },
      {
        onSuccess: () => {
          setEditingBudget(false)
          setInfoMsg(`Story budget updated to $${parsed.toFixed(2)}.`)
          setTimeout(() => setInfoMsg(''), 3500)
        },
      },
    )
  }

  const handleToggleAC = (acId: string) => {
    const next = issue.acceptance_criteria.map((c) => (c.id === acId ? { ...c, done: !c.done } : c))
    updateMut.mutate({ acceptance_criteria: next })
  }

  const handleAddAC = (e: React.FormEvent) => {
    e.preventDefault()
    if (!newAC.trim()) return
    const next = [...issue.acceptance_criteria, { id: '', text: newAC.trim(), done: false }]
    updateMut.mutate({ acceptance_criteria: next })
    setNewAC('')
  }

  const handleRemoveAC = (acId: string) => {
    const next = issue.acceptance_criteria.filter((c) => c.id !== acId)
    updateMut.mutate({ acceptance_criteria: next })
  }

  const insertMention = (handle: string) => {
    const prefix = commentBody.endsWith('@') ? commentBody.slice(0, -1) : commentBody
    const sep = prefix && !prefix.endsWith(' ') ? ' ' : ''
    setCommentBody(`${prefix}${sep}@${handle} `)
    setShowMentionMenu(false)
  }

  return (
    <div className="fixed inset-0 z-50 bg-black/50 backdrop-blur-[1px] flex items-center justify-center p-4" onClick={onClose}>
      <div
        className="w-full max-w-[1140px] h-[88vh] rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] shadow-2xl flex flex-col overflow-hidden"
        onClick={(e) => e.stopPropagation()}
      >
        {/* Top Jira Breadcrumb Header */}
        <header className="flex items-center justify-between px-6 py-3 border-b border-[var(--border-subtle)] bg-[var(--bg-sidebar)] shrink-0">
          <div className="flex items-center gap-2 text-xs text-[var(--text-muted)]">
            <IssueTypeIcon type={issue.issue_type} />
            <span className="font-mono font-bold text-[var(--text-secondary)]">{issue.key}</span>
            {issue.github_issue_number ? (
              <a
                href={issue.github_issue_url || '#'}
                target="_blank"
                rel="noreferrer"
                className="px-1.5 py-0.5 rounded bg-slate-200/80 dark:bg-slate-800 font-mono text-[10px] font-bold text-[var(--text-secondary)] hover:text-[var(--brand)]"
              >
                GitHub #{issue.github_issue_number}
              </a>
            ) : null}
            {epic && (
              <>
                <span>/</span>
                <span
                  className="px-1.5 py-0.5 rounded-[3px] text-[10px] font-bold uppercase text-white"
                  style={{ backgroundColor: epic.color }}
                >
                  {epic.key}: {epic.title}
                </span>
              </>
            )}
            <MergeBadge state={issue.merge_state} sha={issue.merged_sha} />
          </div>

          <div className="flex items-center gap-2">
            {runs.find((r) => r.status === 'running') ? (
              <button
                onClick={() => {
                  const running = runs.find((r) => r.status === 'running')
                  if (running) cancelRunMut.mutate(running.id)
                }}
                disabled={cancelRunMut.isPending}
                className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded text-xs font-semibold bg-red-600 text-white hover:bg-red-700"
              >
                <X className="w-3.5 h-3.5" />
                Stop Run
              </button>
            ) : (
              <>
                {(issue.status === 'backlog' || issue.status === 'todo') && (
                  <button
                    type="button"
                    onClick={() => refineMut.mutate()}
                    disabled={refineMut.isPending}
                    title="Dispatch Lead Architect read-only against the repo to enrich description, acceptance criteria, and estimate"
                    className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded text-xs font-semibold border border-[var(--border-strong)] bg-[var(--bg-canvas)] hover:border-[var(--brand)] hover:text-[var(--brand)] disabled:opacity-40"
                  >
                    <Sparkles className="w-3.5 h-3.5" />
                    {refineMut.isPending ? 'Refining...' : 'Refine Spec'}
                  </button>
                )}
                <button
                  onClick={() => dispatchMut.mutate()}
                  disabled={dispatchMut.isPending || !issue.assigned_agent_id}
                  title={issue.assigned_agent_id ? 'Launch assigned headless agent in worktree' : 'Assign an agent first'}
                  className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded text-xs font-semibold bg-[var(--brand)] text-white hover:bg-[var(--brand-hover)] disabled:opacity-40"
                >
                  <Play className="w-3.5 h-3.5" />
                  Run Agent
                </button>
              </>
            )}
            {issue.needs_human && (
              <button
                onClick={() => updateMut.mutate({ needs_human: false, human_reason: '' })}
                className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded text-xs font-semibold bg-amber-100 text-amber-900 dark:bg-amber-950 dark:text-amber-300 hover:opacity-90"
              >
                <AlertTriangle className="w-3.5 h-3.5" />
                Resolve Flag
              </button>
            )}
            <button
              onClick={() => {
                if (window.confirm(`Delete ${issue.key}?`)) deleteMut.mutate()
              }}
              title="Delete issue"
              className="p-1.5 rounded hover:bg-red-50 dark:hover:bg-red-950/40 text-[var(--text-muted)] hover:text-red-600"
            >
              <Trash2 className="w-4 h-4" />
            </button>
            <button
              onClick={onClose}
              aria-label="Close modal"
              className="p-1.5 rounded hover:bg-[var(--bg-subtle)] text-[var(--text-muted)] hover:text-[var(--text-primary)]"
            >
              <X className="w-4 h-4" />
            </button>
          </div>
        </header>

        {infoMsg && (
          <div className="px-6 py-2 bg-emerald-50 dark:bg-emerald-950/50 border-b border-emerald-200 dark:border-emerald-900 text-xs font-semibold text-emerald-700 dark:text-emerald-300">
            {infoMsg}
          </div>
        )}
        {errorMsg && (
          <div className="px-6 py-2 bg-red-50 dark:bg-red-950/50 text-red-700 dark:text-red-300 text-xs border-b border-red-200 dark:border-red-900">
            {errorMsg}
          </div>
        )}

        {/* Two-Pane Classic Jira Layout */}
        <div className="flex-1 flex overflow-hidden">
          {/* LEFT PANE: Title, Description, AC Checklist, Linked Issues, Activity */}
          <div className="flex-1 overflow-y-auto px-7 py-6 space-y-6 border-r border-[var(--border-subtle)]">
            {/* Inline Editable Title */}
            <div>
              {editingTitle ? (
                <div className="flex items-center gap-2">
                  <input
                    autoFocus
                    value={titleDraft}
                    onChange={(e) => setTitleDraft(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter' && titleDraft.trim()) {
                        updateMut.mutate({ title: titleDraft.trim() })
                        setEditingTitle(false)
                      } else if (e.key === 'Escape') {
                        setEditingTitle(false)
                      }
                    }}
                    className="flex-1 text-xl font-bold px-2.5 py-1 rounded border border-[var(--brand)] bg-[var(--bg-canvas)] focus:outline-none"
                  />
                  <button
                    onClick={() => {
                      if (titleDraft.trim()) updateMut.mutate({ title: titleDraft.trim() })
                      setEditingTitle(false)
                    }}
                    className="px-3 py-1.5 rounded text-xs font-semibold bg-[var(--brand)] text-white"
                  >
                    Save
                  </button>
                </div>
              ) : (
                <h1
                  onClick={() => {
                    setTitleDraft(issue.title)
                    setEditingTitle(true)
                  }}
                  className="text-xl font-bold text-[var(--text-primary)] hover:bg-[var(--bg-subtle)] rounded px-1.5 py-1 -mx-1.5 cursor-text transition"
                >
                  {issue.title}
                </h1>
              )}
            </div>

            {issue.needs_human && issue.human_reason && (
              <div className="flex items-start gap-2.5 p-3 rounded-md bg-amber-50 dark:bg-amber-950/40 border border-amber-300 dark:border-amber-800 text-xs text-amber-950 dark:text-amber-200">
                <AlertTriangle className="w-4 h-4 shrink-0 mt-0.5 text-amber-600" />
                <div>
                  <div className="font-bold mb-0.5">Human Attention Requested</div>
                  <div>{issue.human_reason}</div>
                </div>
              </div>
            )}

            {/* Description */}
            <div>
              <h3 className="text-xs font-bold uppercase tracking-wider text-[var(--text-muted)] mb-2">
                Description
              </h3>
              {editingDesc ? (
                <div className="space-y-2">
                  <textarea
                    rows={5}
                    autoFocus
                    value={descDraft}
                    onChange={(e) => setDescDraft(e.target.value)}
                    className="w-full text-sm p-3 rounded border border-[var(--brand)] bg-[var(--bg-canvas)] focus:outline-none"
                  />
                  <div className="flex gap-2">
                    <button
                      onClick={() => {
                        updateMut.mutate({ description: descDraft })
                        setEditingDesc(false)
                      }}
                      className="px-3 py-1.5 rounded text-xs font-semibold bg-[var(--brand)] text-white"
                    >
                      Save
                    </button>
                    <button
                      onClick={() => setEditingDesc(false)}
                      className="px-3 py-1.5 rounded text-xs font-medium hover:bg-[var(--bg-subtle)]"
                    >
                      Cancel
                    </button>
                  </div>
                </div>
              ) : (
                <div
                  onClick={() => {
                    setDescDraft(issue.description)
                    setEditingDesc(true)
                  }}
                  className="min-h-[60px] p-3 -mx-3 rounded hover:bg-[var(--bg-subtle)]/70 cursor-text text-sm transition"
                >
                  {issue.description ? (
                    <MarkdownBody text={issue.description} />
                  ) : (
                    <span className="text-[var(--text-muted)] italic">Add a description or technical specification...</span>
                  )}
                </div>
              )}
            </div>

            {/* Checkable Acceptance Criteria */}
            <div>
              <div className="flex items-center justify-between mb-2">
                <h3 className="text-xs font-bold uppercase tracking-wider text-[var(--text-muted)]">
                  Acceptance Criteria ({issue.acceptance_criteria.filter((c) => c.done).length}/
                  {issue.acceptance_criteria.length})
                </h3>
              </div>
              <div className="space-y-1.5 mb-2">
                {issue.acceptance_criteria.map((ac) => (
                  <div
                    key={ac.id}
                    className="group flex items-center gap-2.5 px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-card)] text-xs"
                  >
                    <button onClick={() => handleToggleAC(ac.id)} className="text-[var(--brand)]">
                      {ac.done ? <CheckSquare className="w-4 h-4" /> : <Square className="w-4 h-4 text-[var(--text-muted)]" />}
                    </button>
                    <span className={`flex-1 ${ac.done ? 'line-through text-[var(--text-muted)]' : 'text-[var(--text-primary)]'}`}>
                      {ac.text}
                    </span>
                    <button
                      onClick={() => handleRemoveAC(ac.id)}
                      className="opacity-0 group-hover:opacity-100 text-[var(--text-muted)] hover:text-red-600"
                    >
                      <X className="w-3.5 h-3.5" />
                    </button>
                  </div>
                ))}
              </div>
              <form onSubmit={handleAddAC} className="flex items-center gap-2">
                <input
                  id="new-ac-input"
                  name="new_ac"
                  aria-label="Add acceptance criterion"
                  value={newAC}
                  onChange={(e) => setNewAC(e.target.value)}
                  placeholder="Add acceptance criterion..."
                  className="flex-1 text-xs px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-subtle)] focus:bg-[var(--bg-canvas)] focus:outline-none focus:border-[var(--brand)]"
                />
                <button
                  type="submit"
                  disabled={!newAC.trim()}
                  className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded text-xs font-semibold border border-[var(--border-subtle)] hover:bg-[var(--bg-subtle)] disabled:opacity-40"
                >
                  <Plus className="w-3.5 h-3.5" /> Add
                </button>
              </form>
            </div>

            {/* Child Issues / Subtasks */}
            <div>
              <h3 className="text-xs font-bold uppercase tracking-wider text-[var(--text-muted)] mb-2">
                Subtasks ({subtasks.filter((s) => s.status === 'done').length}/{subtasks.length})
              </h3>
              {subtasks.length > 0 && (
                <div className="space-y-1.5 mb-2">
                  {subtasks.map((st) => (
                    <div
                      key={st.id}
                      onClick={() => onSelectIssue(st.key)}
                      className="flex items-center justify-between px-3 py-2 rounded border border-[var(--border-subtle)] bg-[var(--bg-card)] hover:border-[var(--brand)]/60 cursor-pointer text-xs"
                    >
                      <div className="flex items-center gap-2 min-w-0">
                        <IssueTypeIcon type={st.issue_type} />
                        <span className="font-mono font-semibold text-[var(--text-muted)]">{st.key}</span>
                        <span className="text-[var(--text-primary)] truncate">{st.title}</span>
                      </div>
                      <StatusLozenge status={st.status} />
                    </div>
                  ))}
                </div>
              )}
              <form
                onSubmit={(e) => {
                  e.preventDefault()
                  if (newSubtaskTitle.trim()) createSubtaskMut.mutate(newSubtaskTitle.trim())
                }}
                className="flex items-center gap-2"
              >
                <input
                  id="new-subtask-input"
                  name="new_subtask"
                  aria-label="Add child subtask"
                  value={newSubtaskTitle}
                  onChange={(e) => setNewSubtaskTitle(e.target.value)}
                  placeholder="Add child subtask..."
                  className="flex-1 text-xs px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-subtle)] focus:bg-[var(--bg-canvas)] focus:outline-none focus:border-[var(--brand)]"
                />
                <button
                  type="submit"
                  disabled={!newSubtaskTitle.trim() || createSubtaskMut.isPending}
                  className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded text-xs font-semibold border border-[var(--border-subtle)] hover:bg-[var(--bg-subtle)] disabled:opacity-40"
                >
                  <Plus className="w-3.5 h-3.5" /> Add Subtask
                </button>
              </form>
            </div>

            {/* Linked Issues (Dependencies) */}
            <div>
              <h3 className="text-xs font-bold uppercase tracking-wider text-[var(--text-muted)] mb-2 inline-flex items-center gap-1.5">
                <Link2 className="w-3.5 h-3.5" /> Linked Issues
              </h3>
              <div className="space-y-2 mb-2.5">
                {blocked_by.map((d) => {
                  const target = issueById.get(d.depends_on_issue_id)
                  if (!target) return null
                  return (
                    <div
                      key={d.depends_on_issue_id}
                      className="flex items-center justify-between px-3 py-2 rounded border border-[var(--border-subtle)] bg-[var(--bg-card)] text-xs"
                    >
                      <div className="flex items-center gap-2 cursor-pointer" onClick={() => onSelectIssue(target.key)}>
                        <span className="text-[10px] font-bold uppercase text-red-600 dark:text-red-400">Blocked by</span>
                        <IssueTypeIcon type={target.issue_type} />
                        <span className="font-mono font-semibold text-[var(--text-muted)]">{target.key}</span>
                        <span className="text-[var(--text-primary)] hover:underline">{target.title}</span>
                      </div>
                      <div className="flex items-center gap-2">
                        <StatusLozenge status={target.status} />
                        <button
                          onClick={() => removeDepMut.mutate(d.depends_on_issue_id)}
                          className="text-[var(--text-muted)] hover:text-red-600"
                        >
                          <X className="w-3.5 h-3.5" />
                        </button>
                      </div>
                    </div>
                  )
                })}
                {blocks.map((d) => {
                  const target = issueById.get(d.issue_id)
                  if (!target) return null
                  return (
                    <div
                      key={d.issue_id}
                      onClick={() => onSelectIssue(target.key)}
                      className="flex items-center justify-between px-3 py-2 rounded border border-[var(--border-subtle)] bg-[var(--bg-card)] text-xs cursor-pointer hover:bg-[var(--bg-subtle)]/50"
                    >
                      <div className="flex items-center gap-2">
                        <span className="text-[10px] font-bold uppercase text-blue-600 dark:text-blue-400">Blocks</span>
                        <IssueTypeIcon type={target.issue_type} />
                        <span className="font-mono font-semibold text-[var(--text-muted)]">{target.key}</span>
                        <span className="text-[var(--text-primary)]">{target.title}</span>
                      </div>
                      <StatusLozenge status={target.status} />
                    </div>
                  )
                })}
              </div>

              <div className="flex items-center gap-2">
                <select
                  value={linkTargetId}
                  onChange={(e) => setLinkTargetId(e.target.value)}
                  className="flex-1 text-xs px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]"
                >
                  <option value="">Add blocker dependency (this issue is blocked by...)</option>
                  {allIssues
                    .filter((i) => i.id !== issue.id)
                    .map((i) => (
                      <option key={i.id} value={i.id}>
                        {i.key} — {i.title}
                      </option>
                    ))}
                </select>
                <button
                  disabled={!linkTargetId}
                  onClick={() => linkTargetId && addDepMut.mutate(linkTargetId)}
                  className="px-3 py-1.5 rounded text-xs font-semibold bg-[var(--bg-subtle)] border border-[var(--border-subtle)] hover:border-[var(--brand)] disabled:opacity-40"
                >
                  Link
                </button>
              </div>
            </div>

            {/* Activity Tabs: Comments & @Agent Directing | Agent Runs | Diff | History */}
            <div className="pt-2 border-t border-[var(--border-subtle)]">
              <div className="flex items-center gap-1 mb-4">
                {(
                  [
                    { id: 'comments', label: `Comments (${comments.length})`, icon: MessageSquare },
                    { id: 'runs', label: `Agent Runs (${runs.length})`, icon: Terminal },
                    { id: 'diff', label: 'Diff', icon: GitBranch },
                    { id: 'preview', label: 'Live Preview', icon: Eye },
                    { id: 'history', label: `History (${history.length})`, icon: History },
                  ] as const
                ).map((t) => {
                  const Icon = t.icon
                  const active = tab === t.id
                  return (
                    <button
                      key={t.id}
                      onClick={() => setTab(t.id)}
                      className={`inline-flex items-center gap-1.5 px-3 py-1.5 rounded text-xs font-semibold transition ${
                        active
                          ? 'bg-[var(--brand-soft)] text-[var(--brand)]'
                          : 'text-[var(--text-secondary)] hover:bg-[var(--bg-subtle)]'
                      }`}
                    >
                      <Icon className="w-3.5 h-3.5" />
                      {t.label}
                    </button>
                  )
                })}
              </div>

              {tab === 'comments' && (
                <div className="space-y-4">
                  {/* Comment Composer with @Agent Autocomplete */}
                  <div className="relative rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] p-3">
                    <textarea
                      rows={3}
                      value={commentBody}
                      onChange={(e) => {
                        const val = e.target.value
                        setCommentBody(val)
                        setShowMentionMenu(val.endsWith('@'))
                      }}
                      placeholder="Add a comment or type @agent-handle to directly steer an agent on this issue..."
                      className="w-full text-xs bg-transparent focus:outline-none resize-none text-[var(--text-primary)] placeholder:text-[var(--text-muted)]"
                    />

                    {showMentionMenu && agents.length > 0 && (
                      <div className="absolute left-3 bottom-12 z-20 w-72 rounded-md border border-[var(--border-strong)] bg-[var(--bg-canvas)] shadow-lg py-1">
                        <div className="px-2.5 py-1 text-[10px] font-bold uppercase text-[var(--text-muted)]">
                          Direct an Agent
                        </div>
                        {agents.map((a) => (
                          <button
                            key={a.id}
                            type="button"
                            onClick={() => insertMention(a.handle)}
                            className="w-full flex items-center gap-2 px-2.5 py-1.5 hover:bg-[var(--bg-subtle)] text-left text-xs"
                          >
                            <AgentAvatar agent={a} size="xs" />
                            <span className="font-semibold text-[var(--text-primary)]">@{a.handle}</span>
                            <span className="text-[10px] text-[var(--text-muted)] ml-auto">{a.role}</span>
                          </button>
                        ))}
                      </div>
                    )}

                    <div className="flex items-center justify-between pt-2 border-t border-[var(--border-subtle)]">
                      <div className="flex items-center gap-1.5 flex-wrap">
                        <button
                          type="button"
                          onClick={() => setShowMentionMenu((v) => !v)}
                          className="inline-flex items-center gap-1 px-2 py-1 rounded text-[11px] font-medium text-[var(--text-secondary)] hover:bg-[var(--bg-subtle)]"
                        >
                          <AtSign className="w-3.5 h-3.5" /> Mention Agent
                        </button>
                        {assignedAgent && (
                          <button
                            type="button"
                            onClick={() => insertMention(assignedAgent.handle)}
                            className="inline-flex items-center gap-1 px-2 py-1 rounded text-[11px] font-medium bg-[var(--brand-soft)]/60 text-[var(--brand)] hover:bg-[var(--brand-soft)]"
                          >
                            Direct @{assignedAgent.handle}
                          </button>
                        )}
                      </div>
                      <button
                        type="button"
                        disabled={!commentBody.trim() || commentMut.isPending}
                        onClick={() => commentMut.mutate(commentBody)}
                        className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded text-xs font-semibold bg-[var(--brand)] text-white hover:bg-[var(--brand-hover)] disabled:opacity-40"
                      >
                        <Send className="w-3 h-3" /> Send
                      </button>
                    </div>
                  </div>

                  {/* Comments Stream */}
                  <div className="space-y-3">
                    {comments.map((c) => (
                      <div
                        key={c.id}
                        className={`rounded-md p-3.5 border text-xs ${
                          c.kind === 'directive'
                            ? 'border-[var(--brand)]/40 bg-[var(--brand-soft)]/25'
                            : 'border-[var(--border-subtle)] bg-[var(--bg-card)]'
                        }`}
                      >
                        <div className="flex items-center justify-between mb-1.5">
                          <div className="flex items-center gap-2">
                            <span className="font-bold text-[var(--text-primary)]">{c.author_name}</span>
                            {c.kind === 'directive' && (
                              <span className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded bg-[var(--brand)] text-white text-[10px] font-bold uppercase">
                                <Bot className="w-3 h-3" /> Agent Directive
                              </span>
                            )}
                          </div>
                          <span className="text-[10px] text-[var(--text-muted)]">
                            {new Date(c.created_at).toLocaleString()}
                          </span>
                        </div>
                        <div className="text-xs">
                          <MarkdownBody text={c.body} />
                        </div>
                      </div>
                    ))}
                  </div>
                </div>
              )}

              {tab === 'runs' && (
                <div className="space-y-2.5">
                  {runs.length === 0 ? (
                    <div className="p-6 text-center text-xs text-[var(--text-muted)] border border-dashed border-[var(--border-subtle)] rounded">
                      No agent runs yet. Assign an agent and click <strong>Run Agent</strong>, or @mention one in Comments.
                    </div>
                  ) : (
                    runs.map((r) => {
                      const isExpanded = expandedRunId === r.id
                      return (
                        <div
                          key={r.id}
                          className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] text-xs overflow-hidden"
                        >
                          <div
                            onClick={() => setExpandedRunId(isExpanded ? '' : r.id)}
                            className="p-3.5 space-y-1.5 cursor-pointer hover:bg-[var(--bg-subtle)]/50 transition"
                          >
                            <div className="flex items-center justify-between">
                              <div className="flex items-center gap-2">
                                <Play className={`w-3.5 h-3.5 ${r.status === 'running' ? 'text-emerald-500 animate-pulse' : 'text-[var(--brand)]'}`} />
                                <span className="font-bold text-[var(--text-primary)]">
                                  {r.agent_name || r.provider}
                                </span>
                                <span className="px-1.5 py-0.5 rounded bg-[var(--bg-subtle)] text-[10px] uppercase font-bold">
                                  {r.kind}
                                </span>
                                <span className={`px-1.5 py-0.5 rounded text-[10px] font-bold uppercase ${
                                  r.status === 'succeeded'
                                    ? 'bg-emerald-100 text-emerald-800 dark:bg-emerald-950 dark:text-emerald-300'
                                    : r.status === 'failed' || r.status === 'timed_out'
                                      ? 'bg-red-100 text-red-800 dark:bg-red-950 dark:text-red-300'
                                      : 'bg-blue-100 text-blue-800 dark:bg-blue-950 dark:text-blue-300'
                                }`}>
                                  {r.status}
                                </span>
                              </div>
                              <span className="font-mono text-[11px] text-[var(--text-muted)]">
                                ${r.cost_usd.toFixed(3)} · {(r.tokens_in + r.tokens_out).toLocaleString()} tok
                              </span>
                            </div>
                            <p className="text-[var(--text-secondary)] line-clamp-2">{r.prompt_summary}</p>
                            {r.error_summary && (
                              <p className="text-red-600 dark:text-red-400 font-mono text-[11px]">{r.error_summary}</p>
                            )}
                            <div className="flex items-center justify-between text-[10px] text-[var(--text-muted)]">
                              <span>
                                Started {new Date(r.started_at).toLocaleString()}
                                {r.cli_session_id ? ` · Session ${r.cli_session_id.slice(0, 10)}` : ''}
                              </span>
                              <span className="text-[var(--brand)] font-semibold">
                                {isExpanded ? 'Hide Timeline' : 'View Live Events'}
                              </span>
                            </div>
                          </div>

                          {isExpanded && (
                            <div className="border-t border-[var(--border-subtle)] bg-[var(--bg-subtle)]/60 p-3 space-y-1.5 max-h-64 overflow-y-auto font-mono text-[11px]">
                              {runEventsQuery.isLoading ? (
                                <div className="text-[var(--text-muted)]">Loading stream events...</div>
                              ) : (runEventsQuery.data ?? []).length === 0 ? (
                                <div className="text-[var(--text-muted)]">No structured events recorded yet.</div>
                              ) : (
                                (runEventsQuery.data ?? []).map((ev) => (
                                  <div key={ev.id} className="flex items-start gap-2 py-0.5">
                                    <span className="px-1.5 py-0.2 rounded bg-[var(--bg-card)] border border-[var(--border-subtle)] text-[9px] uppercase font-bold shrink-0">
                                      {ev.kind}
                                    </span>
                                    <span className="text-[var(--text-secondary)] break-all">
                                      {String(
                                        ev.payload?.tool_name
                                          ? `${ev.payload.tool_name}(${ev.payload.tool_input ?? ''})`
                                          : ev.payload?.text ?? ev.payload?.message ?? JSON.stringify(ev.payload),
                                      )}
                                    </span>
                                  </div>
                                ))
                              )}
                            </div>
                          )}
                        </div>
                      )
                    })
                  )}
                </div>
              )}

              {tab === 'diff' && (
                <InteractiveDiffViewer
                  projectKey={projectKey}
                  issueKey={issueKey}
                  branchName={issue.branch_name}
                  comments={comments}
                  onCommentAdded={invalidate}
                />
              )}

              {tab === 'preview' && <LivePreviewPane projectKey={projectKey} issueKey={issueKey} />}

              {tab === 'history' && (
                <div className="space-y-2">
                  {history.map((h) => (
                    <div key={h.id} className="flex items-center justify-between text-xs py-1.5 border-b border-[var(--border-subtle)]/60">
                      <div>
                        <span className="font-semibold text-[var(--text-primary)]">{h.actor_name}</span>{' '}
                        {h.field === 'created' ? (
                          <>
                            <span className="text-[var(--text-muted)]">created issue in</span>{' '}
                            <span className="font-semibold text-[var(--brand)]">{h.new_value}</span>
                          </>
                        ) : (
                          <>
                            <span className="text-[var(--text-muted)]">changed</span>{' '}
                            <span className="font-mono font-semibold text-[var(--text-secondary)]">{h.field}</span>
                            {h.old_value && (
                              <>
                                {' '}
                                <span className="line-through text-[var(--text-muted)]">{h.old_value}</span> →
                              </>
                            )}{' '}
                            <span className="font-semibold text-[var(--brand)]">{h.new_value || '(empty)'}</span>
                          </>
                        )}
                      </div>
                      <span className="text-[10px] text-[var(--text-muted)]">
                        {new Date(h.created_at).toLocaleString()}
                      </span>
                    </div>
                  ))}
                </div>
              )}
            </div>
          </div>

          {/* RIGHT INSPECTOR: Classic Enterprise Jira Details Rail */}
          <aside className="w-[360px] shrink-0 overflow-y-auto p-5 bg-[var(--bg-sidebar)] space-y-4 text-xs">
            <div>
              <label className="block text-[11px] font-bold uppercase text-[var(--text-muted)] mb-1">Status</label>
              <select
                value={issue.status}
                onChange={(e) => updateMut.mutate({ status: e.target.value as IssueStatus })}
                className="w-full px-2.5 py-2 rounded border border-[var(--border-strong)] bg-[var(--bg-canvas)] font-semibold"
              >
                <option value="backlog">Backlog</option>
                <option value="todo">To Do</option>
                <option value="in_progress">In Progress</option>
                <option value="in_review">In Review</option>
                <option value="approved">Approved (Merge Queue)</option>
                <option value="merging">Merging</option>
                <option value="done">Done</option>
                <option value="escalated">Escalated</option>
                <option value="canceled">Canceled</option>
              </select>
            </div>

            <div className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] p-3.5 space-y-3">
              <div className="text-[11px] font-bold uppercase tracking-wider text-[var(--text-muted)]">
                Details
              </div>

              <InspectorRow label="Assignee (Agent)">
                <select
                  value={issue.assigned_agent_id || ''}
                  onChange={(e) => updateMut.mutate({ assigned_agent_id: e.target.value })}
                  className="w-full text-xs px-2 py-1 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]"
                >
                  <option value="">Unassigned</option>
                  {agents.map((a) => (
                    <option key={a.id} value={a.id}>
                      {a.name}
                    </option>
                  ))}
                </select>
              </InspectorRow>

              <InspectorRow label="Epic">
                <select
                  value={issue.epic_id || ''}
                  onChange={(e) => updateMut.mutate({ epic_id: e.target.value })}
                  className="w-full text-xs px-2 py-1 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]"
                >
                  <option value="">None</option>
                  {epics.map((e) => (
                    <option key={e.id} value={e.id}>
                      {e.key}: {e.title}
                    </option>
                  ))}
                </select>
              </InspectorRow>

              <InspectorRow label="Priority">
                <select
                  value={issue.priority}
                  onChange={(e) => updateMut.mutate({ priority: e.target.value as Priority })}
                  className="w-full text-xs px-2 py-1 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]"
                >
                  <option value="highest">Highest</option>
                  <option value="high">High</option>
                  <option value="medium">Medium</option>
                  <option value="low">Low</option>
                  <option value="lowest">Lowest</option>
                </select>
              </InspectorRow>

              <InspectorRow label="Type">
                <select
                  value={issue.issue_type}
                  onChange={(e) => updateMut.mutate({ issue_type: e.target.value as IssueType })}
                  className="w-full text-xs px-2 py-1 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]"
                >
                  <option value="story">Story</option>
                  <option value="task">Task</option>
                  <option value="bug">Bug</option>
                  <option value="spike">Spike</option>
                  <option value="subtask">Subtask</option>
                </select>
              </InspectorRow>

              <InspectorRow label="Discipline">
                <select
                  value={issue.discipline}
                  onChange={(e) => updateMut.mutate({ discipline: e.target.value as Discipline })}
                  className="w-full text-xs px-2 py-1 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)] capitalize"
                >
                  {['general', 'backend', 'frontend', 'fullstack', 'devops', 'data', 'qa', 'security', 'docs'].map((d) => (
                    <option key={d} value={d}>
                      {d}
                    </option>
                  ))}
                </select>
              </InspectorRow>

              <InspectorRow label="Story Points">
                <select
                  value={issue.story_points}
                  onChange={(e) => updateMut.mutate({ story_points: Number(e.target.value) })}
                  className="w-full text-xs px-2 py-1 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]"
                >
                  {[0, 1, 2, 3, 5, 8, 13].map((pts) => (
                    <option key={pts} value={pts}>
                      {pts === 0 ? 'Unestimated' : `${pts} pts`}
                    </option>
                  ))}
                </select>
              </InspectorRow>

              <InspectorRow label="Ready for Agents">
                <input
                  type="checkbox"
                  checked={issue.ready}
                  onChange={(e) => updateMut.mutate({ ready: e.target.checked })}
                  className="w-4 h-4 accent-[var(--brand)]"
                />
              </InspectorRow>
            </div>

            {/* Development & Budget Panel */}
            <div className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] p-3.5 space-y-2.5">
              <div className="text-[11px] font-bold uppercase tracking-wider text-[var(--text-muted)]">
                Development & Cost
              </div>
              <div className="flex items-center gap-1.5 text-[11px] font-mono text-[var(--text-secondary)] truncate" title={issue.branch_name}>
                <GitBranch className="w-3.5 h-3.5 shrink-0 text-[var(--text-muted)]" />
                <span className="truncate">{issue.branch_name}</span>
              </div>
              {issue.merged_sha && (
                <div className="text-[11px] text-emerald-700 dark:text-emerald-400 font-mono">
                  Merged SHA: {issue.merged_sha.slice(0, 10)}
                </div>
              )}
              <div className="pt-1 space-y-1.5">
                <div className="flex items-center justify-between gap-2 text-[11px]">
                  <span className="text-[var(--text-muted)]">Budget Spend</span>
                  {!editingBudget ? (
                    <button
                      type="button"
                      onClick={() => openBudgetEditor()}
                      title="Edit story budget cap"
                      className="inline-flex items-center gap-1 font-mono font-semibold text-[var(--text-primary)] hover:text-[var(--brand)] transition"
                    >
                      <span>
                        ${issue.cost_usd.toFixed(2)} / ${issue.budget_usd.toFixed(2)}
                      </span>
                      <Pencil className="w-3 h-3 text-[var(--text-muted)]" />
                    </button>
                  ) : (
                    <span className="font-mono text-[var(--text-muted)]">
                      Spent ${issue.cost_usd.toFixed(2)}
                    </span>
                  )}
                </div>

                {editingBudget && (
                  <div className="rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)] p-2 space-y-2">
                    <div className="flex items-center gap-1.5">
                      <span className="text-xs font-mono text-[var(--text-muted)]">$</span>
                      <input
                        id="issue-budget-usd"
                        name="budget_usd"
                        type="number"
                        min="0.01"
                        step="any"
                        aria-label="Story budget USD"
                        value={budgetDraft}
                        onChange={(e) => setBudgetDraft(e.target.value)}
                        onKeyDown={(e) => {
                          if (e.key === 'Enter') {
                            e.preventDefault()
                            saveBudget()
                          } else if (e.key === 'Escape') {
                            setEditingBudget(false)
                          }
                        }}
                        autoFocus
                        className="w-full min-w-0 font-mono text-xs px-2 py-1 rounded border border-[var(--border-subtle)] bg-[var(--bg-card)] text-[var(--text-primary)]"
                      />
                    </div>
                    <div className="flex items-center gap-1">
                      {[5, 25, 50].map((inc) => (
                        <button
                          key={inc}
                          type="button"
                          onClick={() => {
                            const base = Math.max(Number(budgetDraft) || 0, issue.cost_usd, issue.budget_usd)
                            setBudgetDraft(String(Number((base + inc).toFixed(2))))
                          }}
                          className="flex-1 px-1.5 py-0.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-subtle)] hover:border-[var(--brand)] text-[10px] font-mono font-semibold text-[var(--text-secondary)]"
                        >
                          +${inc}
                        </button>
                      ))}
                    </div>
                    <div className="flex items-center justify-end gap-1.5">
                      <button
                        type="button"
                        onClick={() => setEditingBudget(false)}
                        className="px-2 py-1 rounded text-[11px] font-medium text-[var(--text-secondary)] hover:bg-[var(--bg-subtle)]"
                      >
                        Cancel
                      </button>
                      <button
                        type="button"
                        disabled={updateMut.isPending || !(Number(budgetDraft) > 0)}
                        onClick={saveBudget}
                        className="px-2.5 py-1 rounded text-[11px] font-semibold bg-[var(--brand)] text-white hover:bg-[var(--brand-hover)] disabled:opacity-40"
                      >
                        Save
                      </button>
                    </div>
                  </div>
                )}

                <div className="w-full h-1.5 rounded-full bg-[var(--bg-subtle)] overflow-hidden">
                  <div
                    className={`h-full rounded-full ${budgetCapReached || budgetPct > 85 ? 'bg-red-500' : 'bg-[var(--brand)]'}`}
                    style={{ width: `${budgetPct}%` }}
                  />
                </div>

                {budgetCapReached && !editingBudget && (
                  <div className="flex items-center justify-between gap-2 rounded bg-red-50 dark:bg-red-950/40 border border-red-200 dark:border-red-900/60 px-2 py-1.5 text-[11px] text-red-700 dark:text-red-300">
                    <span className="font-medium">Budget cap reached</span>
                    <button
                      type="button"
                      onClick={() =>
                        openBudgetEditor(Math.max(Math.ceil(issue.cost_usd + 10), Math.ceil(issue.budget_usd * 2)))
                      }
                      className="shrink-0 font-semibold underline hover:no-underline"
                    >
                      Raise
                    </button>
                  </div>
                )}
              </div>
              <div className="flex justify-between text-[11px] text-[var(--text-muted)] pt-1">
                <span>QA Rounds: {issue.review_rounds}</span>
                <span>Heals: {issue.heal_attempts}</span>
              </div>
            </div>
          </aside>
        </div>
      </div>
    </div>
  )
}

function InspectorRow({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="grid grid-cols-[96px_1fr] items-center gap-2">
      <span className="text-[var(--text-muted)] font-medium">{label}</span>
      <div className="min-w-0">{children}</div>
    </div>
  )
}
