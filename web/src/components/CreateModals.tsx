import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Search, X } from 'lucide-react'
import { api } from '../api'
import type { Agent, Discipline, Epic, Issue, IssueStatus, IssueType, Priority } from '../types'
import { IssueTypeIcon, StatusLozenge } from './Badges'

export function CreateIssueModal({
  projectKey,
  defaultStatus = 'todo',
  epics,
  agents,
  onClose,
}: {
  projectKey: string
  defaultStatus?: IssueStatus
  epics: Epic[]
  agents: Agent[]
  onClose: () => void
}) {
  const qc = useQueryClient()
  const [title, setTitle] = useState('')
  const [description, setDescription] = useState('')
  const [issueType, setIssueType] = useState<IssueType>('story')
  const [priority, setPriority] = useState<Priority>('medium')
  const [status, setStatus] = useState<IssueStatus>(defaultStatus)
  const [epicId, setEpicId] = useState('')
  const [agentId, setAgentId] = useState('')
  const [discipline, setDiscipline] = useState<Discipline | ''>('')
  const [points, setPoints] = useState(3)
  const [errMsg, setErrMsg] = useState('')

  const createMut = useMutation({
    mutationFn: () =>
      api.createIssue(projectKey, {
        title,
        description,
        issue_type: issueType,
        priority,
        status,
        epic_id: epicId,
        assigned_agent_id: agentId,
        ...(discipline ? { discipline } : {}),
        story_points: points,
        ready: status !== 'backlog',
      }),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['issues', projectKey] })
      void qc.invalidateQueries({ queryKey: ['epics', projectKey] })
      void qc.invalidateQueries({ queryKey: ['dag', projectKey] })
      onClose()
    },
    onError: (err: Error) => setErrMsg(err.message),
  })

  return (
    <div className="fixed inset-0 z-50 bg-black/50 flex items-center justify-center p-4" onClick={onClose}>
      <form
        onClick={(e) => e.stopPropagation()}
        onSubmit={(e) => {
          e.preventDefault()
          if (title.trim()) createMut.mutate()
        }}
        className="w-full max-w-xl rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] shadow-2xl overflow-hidden"
      >
        <div className="flex items-center justify-between px-5 py-3.5 border-b border-[var(--border-subtle)] bg-[var(--bg-sidebar)]">
          <h2 className="text-sm font-bold text-[var(--text-primary)]">Create Issue in {projectKey}</h2>
          <button type="button" onClick={onClose} className="text-[var(--text-muted)] hover:text-[var(--text-primary)]">
            <X className="w-4 h-4" />
          </button>
        </div>

        <div className="p-5 space-y-4 text-xs">
          {errMsg && <div className="p-2 rounded bg-red-50 text-red-700">{errMsg}</div>}

          <div className="grid grid-cols-3 gap-3">
            <div>
              <label className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">Issue Type</label>
              <select value={issueType} onChange={(e) => setIssueType(e.target.value as IssueType)} className="w-full px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]">
                <option value="story">Story</option>
                <option value="task">Task</option>
                <option value="bug">Bug</option>
                <option value="spike">Spike</option>
              </select>
            </div>
            <div>
              <label className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">Status</label>
              <select value={status} onChange={(e) => setStatus(e.target.value as IssueStatus)} className="w-full px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]">
                <option value="backlog">Backlog</option>
                <option value="todo">To Do</option>
                <option value="in_progress">In Progress</option>
              </select>
            </div>
            <div>
              <label className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">Priority</label>
              <select value={priority} onChange={(e) => setPriority(e.target.value as Priority)} className="w-full px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]">
                <option value="highest">Highest</option>
                <option value="high">High</option>
                <option value="medium">Medium</option>
                <option value="low">Low</option>
              </select>
            </div>
          </div>

          <div>
            <label className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">Summary *</label>
            <input
              autoFocus
              required
              value={title}
              onChange={(e) => setTitle(e.target.value)}
              placeholder="Short, actionable engineering summary..."
              className="w-full px-3 py-2 text-sm rounded border border-[var(--border-strong)] bg-[var(--bg-canvas)] focus:border-[var(--brand)] focus:outline-none"
            />
          </div>

          <div>
            <label className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">Description</label>
            <textarea
              rows={4}
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              placeholder="Context, architecture notes, edge cases..."
              className="w-full px-3 py-2 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)] focus:border-[var(--brand)] focus:outline-none"
            />
          </div>

          <div className="grid grid-cols-2 gap-3">
            <div>
              <label className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">Assignee (Agent)</label>
              <select value={agentId} onChange={(e) => setAgentId(e.target.value)} className="w-full px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]">
                <option value="">Unassigned (Auto-Route)</option>
                {agents.map((a) => (
                  <option key={a.id} value={a.id}>
                    {a.name} (@{a.handle})
                  </option>
                ))}
              </select>
            </div>
            <div>
              <label className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">Epic</label>
              <select value={epicId} onChange={(e) => setEpicId(e.target.value)} className="w-full px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]">
                <option value="">No Epic</option>
                {epics.map((e) => (
                  <option key={e.id} value={e.id}>
                    {e.key}: {e.title}
                  </option>
                ))}
              </select>
            </div>
          </div>

          <div className="grid grid-cols-2 gap-3">
            <div>
              <label className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">Discipline (Auto-suggested if blank)</label>
              <select value={discipline} onChange={(e) => setDiscipline(e.target.value as Discipline | '')} className="w-full px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)] capitalize">
                <option value="">Auto-detect</option>
                {['backend', 'frontend', 'fullstack', 'devops', 'data', 'qa', 'security', 'docs', 'general'].map((d) => (
                  <option key={d} value={d}>
                    {d}
                  </option>
                ))}
              </select>
            </div>
            <div>
              <label className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">Story Points</label>
              <select value={points} onChange={(e) => setPoints(Number(e.target.value))} className="w-full px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]">
                {[0, 1, 2, 3, 5, 8, 13].map((p) => (
                  <option key={p} value={p}>
                    {p === 0 ? 'Unestimated' : `${p} pts`}
                  </option>
                ))}
              </select>
            </div>
          </div>
        </div>

        <div className="flex justify-end gap-2 px-5 py-3.5 border-t border-[var(--border-subtle)] bg-[var(--bg-sidebar)]">
          <button type="button" onClick={onClose} className="px-3 py-1.5 rounded text-xs hover:bg-[var(--bg-subtle)]">
            Cancel
          </button>
          <button
            type="submit"
            disabled={!title.trim() || createMut.isPending}
            className="px-4 py-1.5 rounded text-xs font-semibold bg-[var(--brand)] text-white hover:bg-[var(--brand-hover)] disabled:opacity-40"
          >
            Create Issue
          </button>
        </div>
      </form>
    </div>
  )
}

export function CreateProjectModal({
  onCreated,
  onClose,
}: {
  onCreated: (key: string) => void
  onClose: () => void
}) {
  const qc = useQueryClient()
  const [name, setName] = useState('')
  const [key, setKey] = useState('')
  const [rootDir, setRootDir] = useState('')
  const [seedAgents, setSeedAgents] = useState(true)
  const [errMsg, setErrMsg] = useState('')

  const mut = useMutation({
    mutationFn: () =>
      api.createProject({
        name,
        key: key || name.replace(/[^a-zA-Z0-9]/g, '').slice(0, 4).toUpperCase(),
        root_dir: rootDir,
        seed_starter_agents: seedAgents,
      }),
    onSuccess: (proj) => {
      void qc.invalidateQueries({ queryKey: ['projects'] })
      onCreated(proj.key)
      onClose()
    },
    onError: (err: Error) => setErrMsg(err.message),
  })

  return (
    <div className="fixed inset-0 z-50 bg-black/50 flex items-center justify-center p-4" onClick={onClose}>
      <form
        onClick={(e) => e.stopPropagation()}
        onSubmit={(e) => {
          e.preventDefault()
          if (name.trim()) mut.mutate()
        }}
        className="w-full max-w-md rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] shadow-2xl overflow-hidden text-xs"
      >
        <div className="flex items-center justify-between px-5 py-3.5 border-b border-[var(--border-subtle)] bg-[var(--bg-sidebar)]">
          <h2 className="text-sm font-bold">Create Project</h2>
          <button type="button" onClick={onClose}><X className="w-4 h-4" /></button>
        </div>
        <div className="p-5 space-y-3.5">
          {errMsg && <div className="p-2 rounded bg-red-50 text-red-700">{errMsg}</div>}
          <div>
            <label className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">Project Name *</label>
            <input
              autoFocus
              required
              value={name}
              onChange={(e) => {
                setName(e.target.value)
                if (!key) setKey(e.target.value.replace(/[^a-zA-Z0-9]/g, '').slice(0, 4).toUpperCase())
              }}
              placeholder="e.g., Core Platform"
              className="w-full px-3 py-1.5 rounded border border-[var(--border-strong)] bg-[var(--bg-canvas)]"
            />
          </div>
          <div>
            <label className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">Jira Project Key *</label>
            <input
              required
              value={key}
              onChange={(e) => setKey(e.target.value.toUpperCase())}
              placeholder="CORE"
              maxLength={10}
              className="w-36 font-mono font-bold uppercase px-3 py-1.5 rounded border border-[var(--border-strong)] bg-[var(--bg-canvas)]"
            />
          </div>
          <div>
            <label className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">Local Git Repo Path (optional)</label>
            <input
              value={rootDir}
              onChange={(e) => setRootDir(e.target.value)}
              placeholder="/home/user/code/my-app"
              className="w-full font-mono px-3 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]"
            />
          </div>
          <label className="flex items-center gap-2 pt-1 cursor-pointer">
            <input type="checkbox" checked={seedAgents} onChange={(e) => setSeedAgents(e.target.checked)} className="accent-[var(--brand)]" />
            <span>Seed starter AI engineering team (Architect, Backend, Frontend, QA, DevOps, Security)</span>
          </label>
        </div>
        <div className="flex justify-end gap-2 px-5 py-3 border-t border-[var(--border-subtle)] bg-[var(--bg-sidebar)]">
          <button type="button" onClick={onClose} className="px-3 py-1.5 rounded hover:bg-[var(--bg-subtle)]">Cancel</button>
          <button type="submit" disabled={!name.trim() || mut.isPending} className="px-4 py-1.5 rounded bg-[var(--brand)] text-white font-semibold">
            Create Project
          </button>
        </div>
      </form>
    </div>
  )
}

export function CommandPalette({
  issues,
  onSelectIssue,
  onNavigate,
  onCreateIssue,
  onClose,
}: {
  issues: Issue[]
  onSelectIssue: (key: string) => void
  onNavigate: (view: string) => void
  onCreateIssue: () => void
  onClose: () => void
}) {
  const [q, setQ] = useState('')
  const query = q.trim().toLowerCase()
  const matchedIssues = issues
    .filter((i) => !query || i.key.toLowerCase().includes(query) || i.title.toLowerCase().includes(query))
    .slice(0, 8)

  return (
    <div className="fixed inset-0 z-50 bg-black/50 flex items-start justify-center pt-[14vh] p-4" onClick={onClose}>
      <div
        onClick={(e) => e.stopPropagation()}
        className="w-full max-w-lg rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-strong)] shadow-2xl overflow-hidden"
      >
        <div className="flex items-center gap-2.5 px-4 py-3 border-b border-[var(--border-subtle)]">
          <Search className="w-4 h-4 text-[var(--text-muted)]" />
          <input
            autoFocus
            value={q}
            onChange={(e) => setQ(e.target.value)}
            placeholder="Jump to issue (e.g. CORE-1), view, or action..."
            className="flex-1 text-sm bg-transparent focus:outline-none text-[var(--text-primary)]"
          />
          <kbd className="text-[10px] px-1.5 py-0.5 rounded bg-[var(--bg-subtle)] text-[var(--text-muted)]">ESC</kbd>
        </div>

        <div className="max-h-80 overflow-y-auto p-2 space-y-3 text-xs">
          <div>
            <div className="px-2 py-1 text-[10px] font-bold uppercase text-[var(--text-muted)]">Quick Actions</div>
            <button
              onClick={() => {
                onClose()
                onCreateIssue()
              }}
              className="w-full text-left px-2.5 py-2 rounded hover:bg-[var(--bg-subtle)] font-medium"
            >
              + Create New Issue
            </button>
            {(['board', 'backlog', 'epics', 'inbox', 'delivery', 'agents', 'settings'] as const).map((v) => (
              <button
                key={v}
                onClick={() => {
                  onNavigate(v)
                  onClose()
                }}
                className="w-full text-left px-2.5 py-1.5 rounded hover:bg-[var(--bg-subtle)] capitalize text-[var(--text-secondary)]"
              >
                Go to {v}
              </button>
            ))}
          </div>

          {matchedIssues.length > 0 && (
            <div>
              <div className="px-2 py-1 text-[10px] font-bold uppercase text-[var(--text-muted)]">Issues</div>
              {matchedIssues.map((iss) => (
                <button
                  key={iss.id}
                  onClick={() => {
                    onSelectIssue(iss.key)
                    onClose()
                  }}
                  className="w-full flex items-center gap-2 px-2.5 py-2 rounded hover:bg-[var(--bg-subtle)] text-left"
                >
                  <IssueTypeIcon type={iss.issue_type} />
                  <span className="font-mono font-bold text-[var(--text-muted)]">{iss.key}</span>
                  <span className="flex-1 truncate text-[var(--text-primary)]">{iss.title}</span>
                  <StatusLozenge status={iss.status} />
                </button>
              ))}
            </div>
          )}
        </div>
      </div>
    </div>
  )
}
