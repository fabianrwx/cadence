import { useMemo, useState } from 'react'
import { ArrowUpDown, Search, X } from 'lucide-react'
import type { Agent, Epic, Issue, IssueStatus, IssueType } from '../types'
import { AgentAvatar, IssueTypeIcon, MergeBadge, PriorityIcon, StatusLozenge } from './Badges'

type SortField = 'number' | 'title' | 'status' | 'story_points' | 'cost_usd'

export function AllIssuesView({
  issues,
  epics,
  agents,
  onSelectIssue,
  onUpdateIssue,
}: {
  issues: Issue[]
  epics: Epic[]
  agents: Agent[]
  onSelectIssue: (key: string) => void
  onUpdateIssue: (key: string, patch: Record<string, unknown>) => void
}) {
  const [search, setSearch] = useState('')
  const [statusFilter, setStatusFilter] = useState<string>('all')
  const [typeFilter, setTypeFilter] = useState<string>('all')
  const [agentFilter, setAgentFilter] = useState<string>('all')
  const [sortBy, setSortBy] = useState<SortField>('number')
  const [sortDesc, setSortDesc] = useState(true)
  const [selectedKeys, setSelectedKeys] = useState<Set<string>>(new Set())

  const epicMap = useMemo(() => new Map(epics.map((e) => [e.id, e])), [epics])
  const agentMap = useMemo(() => new Map(agents.map((a) => [a.id, a])), [agents])

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase()
    const list = issues.filter((i) => {
      if (q && !i.key.toLowerCase().includes(q) && !i.title.toLowerCase().includes(q)) return false
      if (statusFilter !== 'all' && i.status !== statusFilter) return false
      if (typeFilter !== 'all' && i.issue_type !== typeFilter) return false
      if (agentFilter !== 'all') {
        if (agentFilter === 'unassigned' && i.assigned_agent_id) return false
        if (agentFilter !== 'unassigned' && i.assigned_agent_id !== agentFilter) return false
      }
      return true
    })
    return list.sort((a, b) => {
      let cmp = 0
      switch (sortBy) {
        case 'title':
          cmp = a.title.localeCompare(b.title)
          break
        case 'status':
          cmp = a.status.localeCompare(b.status)
          break
        case 'story_points':
          cmp = a.story_points - b.story_points
          break
        case 'cost_usd':
          cmp = a.cost_usd - b.cost_usd
          break
        default:
          cmp = a.number - b.number
      }
      return sortDesc ? -cmp : cmp
    })
  }, [issues, search, statusFilter, typeFilter, agentFilter, sortBy, sortDesc])

  const toggleSort = (field: SortField) => {
    if (sortBy === field) {
      setSortDesc((d) => !d)
    } else {
      setSortBy(field)
      setSortDesc(false)
    }
  }

  const toggleKey = (key: string) => {
    setSelectedKeys((prev) => {
      const next = new Set(prev)
      if (next.has(key)) next.delete(key)
      else next.add(key)
      return next
    })
  }

  const bulkMove = (status: IssueStatus, ready?: boolean) => {
    selectedKeys.forEach((k) => {
      onUpdateIssue(k, { status, ...(ready !== undefined ? { ready } : {}) })
    })
    setSelectedKeys(new Set())
  }

  return (
    <div className="flex flex-col h-full">
      {/* Enterprise Filter Bar */}
      <div className="flex flex-wrap items-center gap-2.5 px-6 py-3 border-b border-[var(--border-subtle)] bg-[var(--bg-canvas)] text-xs">
        <div className="relative">
          <Search className="w-3.5 h-3.5 text-[var(--text-muted)] absolute left-2.5 top-1/2 -translate-y-1/2" />
          <input
            id="all-issues-search"
            name="search"
            aria-label="Search all issues"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            placeholder="Search key or summary..."
            className="pl-8 pr-3 py-1.5 w-56 rounded border border-[var(--border-subtle)] bg-[var(--bg-subtle)] focus:bg-[var(--bg-canvas)] focus:outline-none focus:border-[var(--brand)]"
          />
        </div>

        <select
          aria-label="Filter by status"
          value={statusFilter}
          onChange={(e) => setStatusFilter(e.target.value)}
          className="px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]"
        >
          <option value="all">All Statuses</option>
          {['backlog', 'todo', 'in_progress', 'in_review', 'approved', 'merging', 'done', 'escalated', 'canceled'].map((s) => (
            <option key={s} value={s}>
              {s.replace('_', ' ')}
            </option>
          ))}
        </select>

        <select
          aria-label="Filter by issue type"
          value={typeFilter}
          onChange={(e) => setTypeFilter(e.target.value)}
          className="px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]"
        >
          <option value="all">All Types</option>
          {(['story', 'task', 'bug', 'spike', 'subtask'] as IssueType[]).map((t) => (
            <option key={t} value={t}>
              {t}
            </option>
          ))}
        </select>

        <select
          aria-label="Filter by agent"
          value={agentFilter}
          onChange={(e) => setAgentFilter(e.target.value)}
          className="px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]"
        >
          <option value="all">All Assignees</option>
          <option value="unassigned">Unassigned</option>
          {agents.map((a) => (
            <option key={a.id} value={a.id}>
              {a.name}
            </option>
          ))}
        </select>

        {(search || statusFilter !== 'all' || typeFilter !== 'all' || agentFilter !== 'all') && (
          <button
            onClick={() => {
              setSearch('')
              setStatusFilter('all')
              setTypeFilter('all')
              setAgentFilter('all')
            }}
            className="inline-flex items-center gap-1 text-[var(--text-muted)] hover:text-[var(--text-primary)] px-2 py-1"
          >
            <X className="w-3.5 h-3.5" /> Reset
          </button>
        )}

        {selectedKeys.size > 0 && (
          <div className="ml-auto flex items-center gap-2 bg-[var(--brand-soft)]/50 px-3 py-1 rounded border border-[var(--brand)]/40">
            <span className="font-semibold text-[var(--brand)]">{selectedKeys.size} selected</span>
            <button
              onClick={() => bulkMove('todo', true)}
              className="px-2 py-0.5 rounded bg-[var(--brand)] text-white font-semibold"
            >
              Move to To Do (Ready)
            </button>
            <button
              onClick={() => bulkMove('backlog', false)}
              className="px-2 py-0.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)] font-medium"
            >
              Send to Backlog
            </button>
          </div>
        )}
      </div>

      {/* Table */}
      <div className="flex-1 overflow-auto p-6">
        <div className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] overflow-hidden">
          <table className="w-full text-xs text-left">
            <thead className="bg-[var(--bg-sidebar)] border-b border-[var(--border-subtle)] text-[10px] font-bold uppercase tracking-wider text-[var(--text-muted)]">
              <tr>
                <th className="px-3 py-2.5 w-8">
                  <input
                    type="checkbox"
                    aria-label="Select all visible issues"
                    checked={filtered.length > 0 && selectedKeys.size === filtered.length}
                    onChange={(e) =>
                      setSelectedKeys(e.target.checked ? new Set(filtered.map((i) => i.key)) : new Set())
                    }
                    className="accent-[var(--brand)]"
                  />
                </th>
                <th className="px-3 py-2.5 cursor-pointer" onClick={() => toggleSort('number')}>
                  <span className="inline-flex items-center gap-1">
                    Key <ArrowUpDown className="w-3 h-3" />
                  </span>
                </th>
                <th className="px-3 py-2.5 cursor-pointer" onClick={() => toggleSort('title')}>
                  <span className="inline-flex items-center gap-1">
                    Summary <ArrowUpDown className="w-3 h-3" />
                  </span>
                </th>
                <th className="px-3 py-2.5">Epic</th>
                <th className="px-3 py-2.5 cursor-pointer" onClick={() => toggleSort('status')}>
                  <span className="inline-flex items-center gap-1">
                    Status <ArrowUpDown className="w-3 h-3" />
                  </span>
                </th>
                <th className="px-3 py-2.5">Assignee</th>
                <th className="px-3 py-2.5 cursor-pointer" onClick={() => toggleSort('story_points')}>
                  Pts
                </th>
                <th className="px-3 py-2.5 cursor-pointer text-right" onClick={() => toggleSort('cost_usd')}>
                  Spend
                </th>
              </tr>
            </thead>
            <tbody className="divide-y divide-[var(--border-subtle)]">
              {filtered.length === 0 ? (
                <tr>
                  <td colSpan={8} className="p-10 text-center text-[var(--text-muted)]">
                    No issues match the current filters.
                  </td>
                </tr>
              ) : (
                filtered.map((iss) => {
                  const ep = iss.epic_id ? epicMap.get(iss.epic_id) : undefined
                  const ag = iss.assigned_agent_id ? agentMap.get(iss.assigned_agent_id) : undefined
                  return (
                    <tr
                      key={iss.id}
                      onClick={() => onSelectIssue(iss.key)}
                      className="hover:bg-[var(--bg-subtle)]/60 cursor-pointer transition"
                    >
                      <td className="px-3 py-2.5" onClick={(e) => e.stopPropagation()}>
                        <input
                          type="checkbox"
                          aria-label={`Select ${iss.key}`}
                          checked={selectedKeys.has(iss.key)}
                          onChange={() => toggleKey(iss.key)}
                          className="accent-[var(--brand)]"
                        />
                      </td>
                      <td className="px-3 py-2.5 whitespace-nowrap">
                        <div className="inline-flex items-center gap-1.5">
                          <IssueTypeIcon type={iss.issue_type} />
                          <span className="font-mono font-bold text-[var(--text-muted)]">{iss.key}</span>
                        </div>
                      </td>
                      <td className="px-3 py-2.5 max-w-md">
                        <div className="flex items-center gap-2">
                          <PriorityIcon priority={iss.priority} />
                          <span className="font-medium text-[var(--text-primary)] truncate">{iss.title}</span>
                          <MergeBadge state={iss.merge_state} sha={iss.merged_sha} />
                        </div>
                      </td>
                      <td className="px-3 py-2.5 whitespace-nowrap">
                        {ep ? (
                          <span
                            className="px-1.5 py-0.5 rounded-[3px] text-[10px] font-bold uppercase text-white"
                            style={{ backgroundColor: ep.color }}
                          >
                            {ep.key}
                          </span>
                        ) : (
                          <span className="text-[var(--text-muted)]">—</span>
                        )}
                      </td>
                      <td className="px-3 py-2.5 whitespace-nowrap">
                        <StatusLozenge status={iss.status} />
                      </td>
                      <td className="px-3 py-2.5 whitespace-nowrap">
                        <div className="inline-flex items-center gap-1.5">
                          <AgentAvatar agent={ag} size="xs" />
                          <span className="text-[var(--text-secondary)]">{ag ? ag.name : 'Unassigned'}</span>
                        </div>
                      </td>
                      <td className="px-3 py-2.5 font-mono text-[var(--text-muted)]">
                        {iss.story_points || '—'}
                      </td>
                      <td className="px-3 py-2.5 font-mono text-right text-[var(--text-secondary)]">
                        ${iss.cost_usd.toFixed(2)}
                      </td>
                    </tr>
                  )
                })
              )}
            </tbody>
          </table>
        </div>
      </div>
    </div>
  )
}
