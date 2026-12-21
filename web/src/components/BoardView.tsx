import { useMemo, useState } from 'react'
import {
  DndContext,
  DragOverlay,
  PointerSensor,
  closestCorners,
  useDroppable,
  useSensor,
  useSensors,
  type DragEndEvent,
  type DragStartEvent,
} from '@dnd-kit/core'
import { SortableContext, useSortable, verticalListSortingStrategy } from '@dnd-kit/sortable'
import { CSS } from '@dnd-kit/utilities'
import { Filter, Layers, Plus, Search, X } from 'lucide-react'
import type { Agent, Epic, Issue, IssueStatus } from '../types'
import { AgentAvatar, IssueTypeIcon, MergeBadge, NeedsHumanPill, PriorityIcon } from './Badges'

const BOARD_COLUMNS: { id: IssueStatus; title: string; accent: string }[] = [
  { id: 'todo', title: 'TO DO', accent: 'border-t-slate-400' },
  { id: 'in_progress', title: 'IN PROGRESS', accent: 'border-t-blue-600' },
  { id: 'in_review', title: 'IN REVIEW', accent: 'border-t-purple-600' },
  { id: 'approved', title: 'APPROVED / MERGE', accent: 'border-t-teal-600' },
  { id: 'done', title: 'DONE', accent: 'border-t-emerald-600' },
]

type SwimlaneMode = 'none' | 'epic' | 'agent'

interface BoardViewProps {
  issues: Issue[]
  epics: Epic[]
  agents: Agent[]
  onSelectIssue: (issueKey: string) => void
  onMoveIssue: (issue: Issue, newStatus: IssueStatus, newRank?: number) => void
  onQuickCreate: (status: IssueStatus) => void
}

export function BoardView({
  issues,
  epics,
  agents,
  onSelectIssue,
  onMoveIssue,
  onQuickCreate,
}: BoardViewProps) {
  const [search, setSearch] = useState('')
  const [filterAgent, setFilterAgent] = useState<string>('all')
  const [filterEpic, setFilterEpic] = useState<string>('all')
  const [filterNeedsHuman, setFilterNeedsHuman] = useState(false)
  const [swimlane, setSwimlane] = useState<SwimlaneMode>('none')
  const [activeIssue, setActiveIssue] = useState<Issue | null>(null)

  const epicMap = useMemo(() => new Map(epics.map((e) => [e.id, e])), [epics])
  const agentMap = useMemo(() => new Map(agents.map((a) => [a.id, a])), [agents])

  const sensors = useSensors(useSensor(PointerSensor, { activationConstraint: { distance: 5 } }))

  // Active board shows non-backlog, non-canceled issues (escalated surfaces in in_progress or dedicated badge)
  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase()
    return issues
      .filter((i) => i.status !== 'backlog' && i.status !== 'canceled')
      .filter((i) => {
        if (q && !i.title.toLowerCase().includes(q) && !i.key.toLowerCase().includes(q)) return false
        if (filterAgent !== 'all') {
          if (filterAgent === 'unassigned' && i.assigned_agent_id) return false
          if (filterAgent !== 'unassigned' && i.assigned_agent_id !== filterAgent) return false
        }
        if (filterEpic !== 'all') {
          if (filterEpic === 'none' && i.epic_id) return false
          if (filterEpic !== 'none' && i.epic_id !== filterEpic) return false
        }
        if (filterNeedsHuman && !i.needs_human && i.status !== 'escalated') return false
        return true
      })
      .sort((a, b) => a.rank - b.rank || a.number - b.number)
  }, [issues, search, filterAgent, filterEpic, filterNeedsHuman])

  const mapToColumn = (status: IssueStatus): IssueStatus => {
    if (status === 'merging') return 'approved'
    if (status === 'escalated') return 'in_progress'
    return status
  }

  const handleDragStart = (event: DragStartEvent) => {
    const iss = issues.find((i) => i.id === String(event.active.id))
    setActiveIssue(iss ?? null)
  }

  const handleDragEnd = (event: DragEndEvent) => {
    setActiveIssue(null)
    const { active, over } = event
    if (!over) return
    const dragged = issues.find((i) => i.id === String(active.id))
    if (!dragged) return

    const overId = String(over.id)
    // Dropped directly on a column droppable ("col:<status>" or "lane:<laneKey>:<status>")
    if (overId.startsWith('col:')) {
      const targetStatus = overId.split(':')[1] as IssueStatus
      if (mapToColumn(dragged.status) !== targetStatus) {
        onMoveIssue(dragged, targetStatus)
      }
      return
    }
    if (overId.startsWith('lane:')) {
      const parts = overId.split(':')
      const targetStatus = parts[parts.length - 1] as IssueStatus
      if (mapToColumn(dragged.status) !== targetStatus) {
        onMoveIssue(dragged, targetStatus)
      }
      return
    }

    // Dropped onto another card -> adopt its column & interpolate rank
    const targetCard = issues.find((i) => i.id === overId)
    if (!targetCard || targetCard.id === dragged.id) return
    const targetStatus = mapToColumn(targetCard.status)
    const colCards = filtered.filter((i) => mapToColumn(i.status) === targetStatus && i.id !== dragged.id)
    const idx = colCards.findIndex((c) => c.id === targetCard.id)
    let newRank = targetCard.rank - 50
    if (idx > 0) {
      newRank = (colCards[idx - 1].rank + targetCard.rank) / 2
    } else if (idx === 0) {
      newRank = targetCard.rank / 2
    }
    onMoveIssue(dragged, targetStatus, newRank)
  }

  const lanes = useMemo(() => {
    if (swimlane === 'none') {
      return [{ key: 'all', title: '', color: '', items: filtered }]
    }
    if (swimlane === 'epic') {
      const groups = epics.map((e) => ({
        key: e.id,
        title: `${e.key} · ${e.title}`,
        color: e.color,
        items: filtered.filter((i) => i.epic_id === e.id),
      }))
      const noEpic = filtered.filter((i) => !i.epic_id)
      if (noEpic.length > 0) {
        groups.push({ key: 'no-epic', title: 'No Epic', color: '#6b778c', items: noEpic })
      }
      return groups.filter((g) => g.items.length > 0)
    }
    const groups = agents.map((a) => ({
      key: a.id,
      title: `${a.name} (@${a.handle})`,
      color: a.avatar_color,
      items: filtered.filter((i) => i.assigned_agent_id === a.id),
    }))
    const unassigned = filtered.filter((i) => !i.assigned_agent_id)
    if (unassigned.length > 0) {
      groups.push({ key: 'unassigned', title: 'Unassigned', color: '#6b778c', items: unassigned })
    }
    return groups.filter((g) => g.items.length > 0)
  }, [swimlane, filtered, epics, agents])

  const hasFilters = search || filterAgent !== 'all' || filterEpic !== 'all' || filterNeedsHuman

  return (
    <div className="flex flex-col h-full">
      {/* Enterprise Jira Filter Toolbar */}
      <div className="flex flex-wrap items-center gap-2.5 px-6 py-3 border-b border-[var(--border-subtle)] bg-[var(--bg-canvas)]">
        <div className="relative">
          <Search className="w-3.5 h-3.5 text-[var(--text-muted)] absolute left-2.5 top-1/2 -translate-y-1/2" />
          <input
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            placeholder="Search board..."
            className="pl-8 pr-3 py-1.5 w-52 text-xs rounded border border-[var(--border-subtle)] bg-[var(--bg-subtle)] focus:bg-[var(--bg-canvas)] focus:outline-none focus:border-[var(--brand)]"
          />
        </div>

        {/* Agent Avatar Quick Filter */}
        <div className="flex items-center gap-1 pl-1">
          {agents.slice(0, 6).map((a) => {
            const active = filterAgent === a.id
            return (
              <button
                key={a.id}
                onClick={() => setFilterAgent(active ? 'all' : a.id)}
                className={`rounded-full p-0.5 transition ${active ? 'ring-2 ring-[var(--brand)] scale-105' : 'opacity-80 hover:opacity-100'}`}
                title={`Filter by ${a.name}`}
              >
                <AgentAvatar agent={a} size="sm" />
              </button>
            )
          })}
        </div>

        <select
          value={filterEpic}
          onChange={(e) => setFilterEpic(e.target.value)}
          className="text-xs px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)] text-[var(--text-secondary)]"
        >
          <option value="all">All Epics</option>
          <option value="none">No Epic</option>
          {epics.map((e) => (
            <option key={e.id} value={e.id}>
              {e.key}: {e.title}
            </option>
          ))}
        </select>

        <button
          onClick={() => setFilterNeedsHuman((v) => !v)}
          className={`inline-flex items-center gap-1.5 text-xs px-2.5 py-1.5 rounded border font-medium transition ${
            filterNeedsHuman
              ? 'border-amber-500 bg-amber-50 text-amber-900 dark:bg-amber-950/60 dark:text-amber-300'
              : 'border-[var(--border-subtle)] text-[var(--text-secondary)] hover:bg-[var(--bg-subtle)]'
          }`}
        >
          <Filter className="w-3.5 h-3.5" />
          Needs You
        </button>

        {hasFilters && (
          <button
            onClick={() => {
              setSearch('')
              setFilterAgent('all')
              setFilterEpic('all')
              setFilterNeedsHuman(false)
            }}
            className="inline-flex items-center gap-1 text-xs text-[var(--text-muted)] hover:text-[var(--text-primary)] px-2 py-1"
          >
            <X className="w-3.5 h-3.5" />
            Clear filters
          </button>
        )}

        <div className="ml-auto flex items-center gap-2">
          <span className="text-xs text-[var(--text-muted)] inline-flex items-center gap-1">
            <Layers className="w-3.5 h-3.5" /> Group by:
          </span>
          <select
            value={swimlane}
            onChange={(e) => setSwimlane(e.target.value as SwimlaneMode)}
            className="text-xs px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)] font-medium"
          >
            <option value="none">None</option>
            <option value="epic">Epic</option>
            <option value="agent">Assignee (Agent)</option>
          </select>
        </div>
      </div>

      {/* Kanban Columns */}
      <div className="flex-1 overflow-x-auto overflow-y-auto p-5">
        <DndContext
          sensors={sensors}
          collisionDetection={closestCorners}
          onDragStart={handleDragStart}
          onDragEnd={handleDragEnd}
        >
          <div className="space-y-6 min-w-[1040px]">
            {lanes.map((lane) => (
              <div key={lane.key} className="space-y-2.5">
                {swimlane !== 'none' && (
                  <div className="flex items-center gap-2 px-1">
                    <span
                      className="w-2.5 h-2.5 rounded-sm"
                      style={{ backgroundColor: lane.color || '#6b778c' }}
                    />
                    <h3 className="text-xs font-bold uppercase tracking-wider text-[var(--text-secondary)]">
                      {lane.title}
                    </h3>
                    <span className="text-[11px] text-[var(--text-muted)]">({lane.items.length})</span>
                  </div>
                )}

                <div className="grid grid-cols-5 gap-3.5 items-start">
                  {BOARD_COLUMNS.map((col) => {
                    const colIssues = lane.items.filter((i) => mapToColumn(i.status) === col.id)
                    const droppableId = swimlane === 'none' ? `col:${col.id}` : `lane:${lane.key}:${col.id}`
                    return (
                      <BoardColumn
                        key={droppableId}
                        id={droppableId}
                        title={col.title}
                        accent={col.accent}
                        count={colIssues.length}
                        onQuickCreate={() => onQuickCreate(col.id)}
                      >
                        <SortableContext items={colIssues.map((i) => i.id)} strategy={verticalListSortingStrategy}>
                          <div className="space-y-2 min-h-[120px]">
                            {colIssues.map((iss) => (
                              <SortableIssueCard
                                key={iss.id}
                                issue={iss}
                                epic={iss.epic_id ? epicMap.get(iss.epic_id) : undefined}
                                agent={iss.assigned_agent_id ? agentMap.get(iss.assigned_agent_id) : undefined}
                                onClick={() => onSelectIssue(iss.key)}
                              />
                            ))}
                          </div>
                        </SortableContext>
                      </BoardColumn>
                    )
                  })}
                </div>
              </div>
            ))}
          </div>

          <DragOverlay>
            {activeIssue ? (
              <div className="rotate-1 opacity-95 shadow-xl">
                <IssueCardContent
                  issue={activeIssue}
                  epic={activeIssue.epic_id ? epicMap.get(activeIssue.epic_id) : undefined}
                  agent={activeIssue.assigned_agent_id ? agentMap.get(activeIssue.assigned_agent_id) : undefined}
                />
              </div>
            ) : null}
          </DragOverlay>
        </DndContext>
      </div>
    </div>
  )
}

function BoardColumn({
  id,
  title,
  accent,
  count,
  onQuickCreate,
  children,
}: {
  id: string
  title: string
  accent: string
  count: number
  onQuickCreate: () => void
  children: React.ReactNode
}) {
  const { setNodeRef, isOver } = useDroppable({ id })
  return (
    <div
      ref={setNodeRef}
      className={`rounded-md bg-[var(--bg-column)] border border-[var(--border-subtle)] border-t-2 ${accent} p-2.5 transition-colors ${
        isOver ? 'ring-2 ring-[var(--brand)] bg-[var(--brand-soft)]/30' : ''
      }`}
    >
      <div className="flex items-center justify-between mb-2.5 px-1">
        <div className="flex items-center gap-1.5">
          <span className="text-[11px] font-bold tracking-wider text-[var(--text-muted)]">{title}</span>
          <span className="text-[11px] font-semibold px-1.5 py-0.2 rounded-full bg-[var(--border-subtle)] text-[var(--text-secondary)]">
            {count}
          </span>
        </div>
        <button
          onClick={onQuickCreate}
          title={`Create issue in ${title}`}
          className="p-1 rounded hover:bg-[var(--border-subtle)] text-[var(--text-muted)] hover:text-[var(--text-primary)]"
        >
          <Plus className="w-3.5 h-3.5" />
        </button>
      </div>
      {children}
    </div>
  )
}

function SortableIssueCard({
  issue,
  epic,
  agent,
  onClick,
}: {
  issue: Issue
  epic?: Epic
  agent?: Agent
  onClick: () => void
}) {
  const { attributes, listeners, setNodeRef, transform, transition, isDragging } = useSortable({
    id: issue.id,
  })
  const style = {
    transform: CSS.Transform.toString(transform),
    transition,
    opacity: isDragging ? 0.35 : 1,
  }
  return (
    <div ref={setNodeRef} style={style} {...attributes} {...listeners} onClick={onClick}>
      <IssueCardContent issue={issue} epic={epic} agent={agent} />
    </div>
  )
}

function IssueCardContent({ issue, epic, agent }: { issue: Issue; epic?: Epic; agent?: Agent }) {
  const doneAC = issue.acceptance_criteria.filter((c) => c.done).length
  const totalAC = issue.acceptance_criteria.length

  return (
    <div className="group rounded bg-[var(--bg-card)] border border-[var(--border-subtle)] hover:border-[var(--brand)]/60 p-3 shadow-[0_1px_2px_rgba(9,30,66,0.08)] cursor-pointer transition select-none">
      <p className="text-[13px] font-medium text-[var(--text-primary)] leading-snug line-clamp-2 mb-2">
        {issue.title}
      </p>

      {/* Clean Epic & Signal Pills (max 2-3 signals, zero badge soup) */}
      <div className="flex flex-wrap items-center gap-1.5 mb-2.5">
        {epic && (
          <span
            className="inline-block max-w-[155px] truncate px-1.5 py-0.5 rounded-[3px] text-[10px] font-bold uppercase tracking-wide text-white"
            style={{ backgroundColor: epic.color || '#6554C0' }}
            title={`${epic.key}: ${epic.title}`}
          >
            {epic.title}
          </span>
        )}
        {issue.needs_human && <NeedsHumanPill reason={issue.human_reason} />}
        {issue.status === 'escalated' && (
          <span className="px-1.5 py-0.5 rounded bg-red-100 text-red-800 dark:bg-red-950 dark:text-red-300 text-[10px] font-bold uppercase">
            Escalated
          </span>
        )}
        <MergeBadge state={issue.merge_state} sha={issue.merged_sha} />
      </div>

      {/* Classic Jira Card Footer */}
      <div className="flex items-center justify-between gap-2 pt-1.5 border-t border-[var(--border-subtle)]/60">
        <div className="flex items-center gap-1.5 min-w-0">
          <IssueTypeIcon type={issue.issue_type} />
          <span className="text-[11px] font-semibold text-[var(--text-muted)] tracking-tight whitespace-nowrap shrink-0">
            {issue.key}
          </span>
          {issue.github_issue_number ? (
            <a
              href={issue.github_issue_url || '#'}
              target="_blank"
              rel="noreferrer"
              onClick={(e) => e.stopPropagation()}
              title={`Linked GitHub Issue #${issue.github_issue_number}`}
              className="px-1.5 py-0.2 rounded bg-slate-200/80 dark:bg-slate-800 text-[10px] font-mono font-bold text-[var(--text-secondary)] hover:text-[var(--brand)] whitespace-nowrap shrink-0"
            >
              GH #{issue.github_issue_number}
            </a>
          ) : null}
          {totalAC > 0 && (
            <span className="text-[10px] text-[var(--text-muted)] whitespace-nowrap shrink-0">
              {doneAC}/{totalAC}
            </span>
          )}
        </div>

        <div className="flex items-center gap-1.5">
          {issue.story_points > 0 && (
            <span className="text-[10px] font-semibold px-1.5 py-0.5 rounded-full bg-[var(--bg-subtle)] text-[var(--text-secondary)]">
              {issue.story_points}
            </span>
          )}
          {issue.cost_usd > 0 && (
            <span className="text-[10px] font-mono text-[var(--text-muted)]">${issue.cost_usd.toFixed(2)}</span>
          )}
          <PriorityIcon priority={issue.priority} />
          <AgentAvatar agent={agent} size="xs" />
        </div>
      </div>
    </div>
  )
}
