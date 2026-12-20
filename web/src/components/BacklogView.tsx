import { useMemo, useState } from 'react'
import { ArrowRight, CheckCircle2, Circle, Plus } from 'lucide-react'
import type { Agent, Epic, Issue, IssueStatus } from '../types'
import { AgentAvatar, IssueTypeIcon, PriorityIcon, StatusLozenge } from './Badges'

interface BacklogViewProps {
  issues: Issue[]
  epics: Epic[]
  agents: Agent[]
  onSelectIssue: (issueKey: string) => void
  onUpdateIssue: (issueKey: string, patch: Record<string, unknown>) => void
  onInlineCreate: (title: string, status: IssueStatus, epicId?: string) => void
}

export function BacklogView({
  issues,
  epics,
  agents,
  onSelectIssue,
  onUpdateIssue,
  onInlineCreate,
}: BacklogViewProps) {
  const [selectedEpic, setSelectedEpic] = useState<string>('all')
  const [newTitle, setNewTitle] = useState('')

  const epicMap = useMemo(() => new Map(epics.map((e) => [e.id, e])), [epics])
  const agentMap = useMemo(() => new Map(agents.map((a) => [a.id, a])), [agents])

  const filtered = useMemo(
    () =>
      issues
        .filter((i) => i.status !== 'canceled')
        .filter((i) => {
          if (selectedEpic === 'all') return true
          if (selectedEpic === 'none') return !i.epic_id
          return i.epic_id === selectedEpic
        })
        .sort((a, b) => a.rank - b.rank || a.number - b.number),
    [issues, selectedEpic],
  )

  const activeIssues = filtered.filter((i) => i.status !== 'backlog' && i.status !== 'done')
  const backlogIssues = filtered.filter((i) => i.status === 'backlog')

  const handleCreate = (e: React.FormEvent) => {
    e.preventDefault()
    if (!newTitle.trim()) return
    onInlineCreate(
      newTitle.trim(),
      'backlog',
      selectedEpic !== 'all' && selectedEpic !== 'none' ? selectedEpic : undefined,
    )
    setNewTitle('')
  }

  return (
    <div className="flex h-full overflow-hidden">
      {/* Classic Jira Left Epics Panel */}
      <aside className="w-64 shrink-0 border-r border-[var(--border-subtle)] bg-[var(--bg-sidebar)] p-4 overflow-y-auto">
        <h3 className="text-xs font-bold uppercase tracking-wider text-[var(--text-muted)] mb-3">
          Epics
        </h3>
        <div className="space-y-1.5">
          <button
            onClick={() => setSelectedEpic('all')}
            className={`w-full text-left px-3 py-2 rounded text-xs font-medium transition ${
              selectedEpic === 'all'
                ? 'bg-[var(--brand-soft)] text-[var(--brand)] font-semibold'
                : 'hover:bg-[var(--bg-subtle)] text-[var(--text-secondary)]'
            }`}
          >
            All Issues ({issues.filter((i) => i.status !== 'canceled').length})
          </button>
          <button
            onClick={() => setSelectedEpic('none')}
            className={`w-full text-left px-3 py-2 rounded text-xs font-medium transition ${
              selectedEpic === 'none'
                ? 'bg-[var(--brand-soft)] text-[var(--brand)] font-semibold'
                : 'hover:bg-[var(--bg-subtle)] text-[var(--text-secondary)]'
            }`}
          >
            Issues without Epic ({issues.filter((i) => !i.epic_id && i.status !== 'canceled').length})
          </button>

          <div className="pt-2 space-y-2">
            {epics.map((ep) => {
              const pct = ep.total_issues > 0 ? Math.round((ep.done_issues / ep.total_issues) * 100) : 0
              const active = selectedEpic === ep.id
              return (
                <button
                  key={ep.id}
                  onClick={() => setSelectedEpic(active ? 'all' : ep.id)}
                  className={`w-full text-left p-2.5 rounded border transition ${
                    active
                      ? 'border-[var(--brand)] bg-[var(--brand-soft)]/40'
                      : 'border-[var(--border-subtle)] bg-[var(--bg-card)] hover:border-[var(--border-strong)]'
                  }`}
                >
                  <div className="flex items-center gap-2 mb-1">
                    <span className="w-2.5 h-2.5 rounded-sm shrink-0" style={{ backgroundColor: ep.color }} />
                    <span className="text-[11px] font-mono text-[var(--text-muted)]">{ep.key}</span>
                  </div>
                  <div className="text-xs font-semibold text-[var(--text-primary)] line-clamp-1 mb-2">
                    {ep.title}
                  </div>
                  <div className="w-full h-1.5 rounded-full bg-[var(--bg-subtle)] overflow-hidden">
                    <div
                      className="h-full rounded-full transition-all"
                      style={{ width: `${pct}%`, backgroundColor: ep.color }}
                    />
                  </div>
                  <div className="flex justify-between text-[10px] text-[var(--text-muted)] mt-1">
                    <span>
                      {ep.done_issues}/{ep.total_issues} done
                    </span>
                    <span>{pct}%</span>
                  </div>
                </button>
              )
            })}
          </div>
        </div>
      </aside>

      {/* Main Backlog & Active Sprint Lists */}
      <div className="flex-1 overflow-y-auto p-6 space-y-6">
        {/* Active Board Section */}
        <section className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/60">
          <div className="flex items-center justify-between px-4 py-3 border-b border-[var(--border-subtle)]">
            <div className="flex items-center gap-2">
              <h2 className="text-sm font-bold text-[var(--text-primary)]">Active Delivery Board</h2>
              <span className="text-xs text-[var(--text-muted)]">
                ({activeIssues.length} {activeIssues.length === 1 ? 'issue' : 'issues'})
              </span>
            </div>
          </div>
          <div className="divide-y divide-[var(--border-subtle)] bg-[var(--bg-card)]">
            {activeIssues.length === 0 ? (
              <div className="p-6 text-center text-xs text-[var(--text-muted)]">
                No active issues on the board. Move items from Backlog below to begin execution.
              </div>
            ) : (
              activeIssues.map((iss) => (
                <BacklogRow
                  key={iss.id}
                  issue={iss}
                  epic={iss.epic_id ? epicMap.get(iss.epic_id) : undefined}
                  agent={iss.assigned_agent_id ? agentMap.get(iss.assigned_agent_id) : undefined}
                  onSelect={() => onSelectIssue(iss.key)}
                  onToggleReady={() => onUpdateIssue(iss.key, { ready: !iss.ready })}
                />
              ))
            )}
          </div>
        </section>

        {/* Backlog Section */}
        <section className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/60">
          <div className="flex items-center justify-between px-4 py-3 border-b border-[var(--border-subtle)]">
            <div className="flex items-center gap-2">
              <h2 className="text-sm font-bold text-[var(--text-primary)]">Backlog</h2>
              <span className="text-xs text-[var(--text-muted)]">
                ({backlogIssues.length} {backlogIssues.length === 1 ? 'issue' : 'issues'})
              </span>
            </div>
          </div>
          <div className="divide-y divide-[var(--border-subtle)] bg-[var(--bg-card)]">
            {backlogIssues.map((iss) => (
              <BacklogRow
                key={iss.id}
                issue={iss}
                epic={iss.epic_id ? epicMap.get(iss.epic_id) : undefined}
                agent={iss.assigned_agent_id ? agentMap.get(iss.assigned_agent_id) : undefined}
                onSelect={() => onSelectIssue(iss.key)}
                onToggleReady={() => onUpdateIssue(iss.key, { ready: !iss.ready })}
                onSendToBoard={() => onUpdateIssue(iss.key, { status: 'todo', ready: true })}
              />
            ))}
          </div>

          {/* Jira Inline Issue Creator */}
          <form onSubmit={handleCreate} className="flex items-center gap-2 p-2.5 border-t border-[var(--border-subtle)] bg-[var(--bg-card)] rounded-b-md">
            <Plus className="w-4 h-4 text-[var(--text-muted)] ml-1.5" />
            <input
              value={newTitle}
              onChange={(e) => setNewTitle(e.target.value)}
              placeholder="What needs to be built? Press Enter to add to backlog..."
              className="flex-1 text-xs bg-transparent focus:outline-none py-1 text-[var(--text-primary)] placeholder:text-[var(--text-muted)]"
            />
            <button
              type="submit"
              disabled={!newTitle.trim()}
              className="px-3 py-1 rounded text-xs font-semibold bg-[var(--brand)] text-white disabled:opacity-40 hover:bg-[var(--brand-hover)]"
            >
              Create
            </button>
          </form>
        </section>
      </div>
    </div>
  )
}

function BacklogRow({
  issue,
  epic,
  agent,
  onSelect,
  onToggleReady,
  onSendToBoard,
}: {
  issue: Issue
  epic?: Epic
  agent?: Agent
  onSelect: () => void
  onToggleReady: () => void
  onSendToBoard?: () => void
}) {
  return (
    <div
      onClick={onSelect}
      className="flex items-center gap-3 px-4 py-2.5 hover:bg-[var(--bg-subtle)]/70 cursor-pointer transition text-xs"
    >
      <IssueTypeIcon type={issue.issue_type} />
      <span className="font-mono font-semibold text-[var(--text-muted)] w-16 shrink-0">{issue.key}</span>
      <span className="flex-1 font-medium text-[var(--text-primary)] truncate">{issue.title}</span>

      {epic && (
        <span
          className="px-1.5 py-0.5 rounded-[3px] text-[10px] font-bold uppercase text-white max-w-[130px] truncate"
          style={{ backgroundColor: epic.color }}
        >
          {epic.title}
        </span>
      )}

      <span className="px-1.5 py-0.5 rounded bg-[var(--bg-subtle)] text-[var(--text-muted)] text-[10px] font-medium capitalize">
        {issue.discipline}
      </span>

      <button
        onClick={(e) => {
          e.stopPropagation()
          onToggleReady()
        }}
        title={issue.ready ? 'Ready for agents' : 'Mark ready for agents'}
        className={`inline-flex items-center gap-1 px-2 py-0.5 rounded text-[10px] font-semibold transition ${
          issue.ready
            ? 'bg-emerald-100 text-emerald-800 dark:bg-emerald-950 dark:text-emerald-300'
            : 'bg-[var(--bg-subtle)] text-[var(--text-muted)] hover:text-[var(--text-primary)]'
        }`}
      >
        {issue.ready ? <CheckCircle2 className="w-3 h-3" /> : <Circle className="w-3 h-3" />}
        {issue.ready ? 'Ready' : 'Draft'}
      </button>

      <StatusLozenge status={issue.status} />

      {onSendToBoard && (
        <button
          onClick={(e) => {
            e.stopPropagation()
            onSendToBoard()
          }}
          title="Move to Active Board (To Do)"
          className="inline-flex items-center gap-1 px-2 py-1 rounded border border-[var(--border-subtle)] hover:border-[var(--brand)] hover:text-[var(--brand)] text-[11px] font-medium"
        >
          Board <ArrowRight className="w-3 h-3" />
        </button>
      )}

      <PriorityIcon priority={issue.priority} />
      <AgentAvatar agent={agent} size="xs" />
    </div>
  )
}
