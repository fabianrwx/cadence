import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { FolderGit2, GitBranch, Loader2, Lock, Search, X } from 'lucide-react'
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

function inferRepoName(repoURL: string): string {
  const trimmed = repoURL.trim()
  try {
    const u = new URL(trimmed)
    if (u.protocol !== 'https:' && u.protocol !== 'http:') return ''
    const parts = u.pathname.split('/').filter(Boolean)
    if (parts.length === 0) return ''
    const seg = parts[parts.length - 1].replace(/\.git$/i, '')
    return seg.replace(/[^a-zA-Z0-9._-]/g, '')
  } catch {
    return ''
  }
}

function suggestProjectKey(source: string): string {
  const letters = source.replace(/[^a-zA-Z0-9]/g, '').toUpperCase()
  const match = letters.match(/[A-Z][A-Z0-9]*/)
  return (match ? match[0] : letters).slice(0, 6)
}

export function CreateProjectModal({
  reposDir,
  managedReposOnly,
  onCreated,
  onClose,
}: {
  reposDir?: string
  managedReposOnly?: boolean
  onCreated: (key: string) => void
  onClose: () => void
}) {
  const qc = useQueryClient()
  const [sourceMode, setSourceMode] = useState<'local' | 'clone'>('local')
  const [name, setName] = useState('')
  const [nameTouched, setNameTouched] = useState(false)
  const [key, setKey] = useState('')
  const [keyTouched, setKeyTouched] = useState(false)
  const [rootDir, setRootDir] = useState('')
  const [repoURL, setRepoURL] = useState('')
  const [gitUsername, setGitUsername] = useState('')
  const [gitToken, setGitToken] = useState('')
  const [seedAgents, setSeedAgents] = useState(true)
  const [errMsg, setErrMsg] = useState('')

  const effectiveKey = key || suggestProjectKey(name)
  const managedPreview = reposDir
    ? `${reposDir.replace(/\/+$/, '')}/${(effectiveKey || 'project').toLowerCase()}`
    : `<data-dir>/repos/${(effectiveKey || 'project').toLowerCase()}`

  const mut = useMutation({
    mutationFn: () => {
      const payload: Record<string, unknown> = {
        name: name.trim(),
        key: effectiveKey,
        seed_starter_agents: seedAgents,
      }
      if (sourceMode === 'clone') {
        payload.clone_repo = true
        payload.repo_url = repoURL.trim()
        if (!managedReposOnly && rootDir.trim()) {
          payload.root_dir = rootDir.trim()
        }
        if (gitUsername.trim()) payload.git_username = gitUsername.trim()
        if (gitToken.trim()) payload.git_token = gitToken.trim()
      } else {
        payload.root_dir = rootDir.trim()
      }
      return api.createProject(payload)
    },
    onSuccess: (proj) => {
      void qc.invalidateQueries({ queryKey: ['projects'] })
      onCreated(proj.key)
      onClose()
    },
    onError: (err: Error) => setErrMsg(err.message),
  })

  const canSubmit =
    Boolean(name.trim()) &&
    Boolean(effectiveKey.trim()) &&
    (sourceMode === 'local' || Boolean(repoURL.trim())) &&
    !mut.isPending

  return (
    <div
      className="fixed inset-0 z-50 bg-black/50 flex items-center justify-center p-4"
      onClick={() => {
        if (!mut.isPending) onClose()
      }}
    >
      <form
        onClick={(e) => e.stopPropagation()}
        onSubmit={(e) => {
          e.preventDefault()
          if (canSubmit) {
            setErrMsg('')
            mut.mutate()
          }
        }}
        className="w-full max-w-lg rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] shadow-2xl overflow-hidden text-xs"
      >
        <div className="flex items-center justify-between px-5 py-3.5 border-b border-[var(--border-subtle)] bg-[var(--bg-sidebar)]">
          <h2 className="text-sm font-bold text-[var(--text-primary)]">Create Project</h2>
          <button
            type="button"
            disabled={mut.isPending}
            onClick={onClose}
            className="text-[var(--text-muted)] hover:text-[var(--text-primary)] disabled:opacity-40"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        <div className="p-5 space-y-3.5 max-h-[75vh] overflow-y-auto">
          {errMsg && (
            <div className="p-2.5 rounded border border-red-200 dark:border-red-900 bg-red-50 dark:bg-red-950/50 text-red-700 dark:text-red-300">
              {errMsg}
            </div>
          )}

          {/* Repository Source Mode Selector */}
          <div>
            <label className="block text-[11px] font-bold text-[var(--text-muted)] mb-1.5">Repository Source</label>
            <div className="grid grid-cols-2 gap-2">
              <button
                type="button"
                disabled={mut.isPending}
                onClick={() => {
                  setSourceMode('local')
                  setErrMsg('')
                }}
                className={`flex items-center justify-center gap-2 px-3 py-2 rounded border text-xs font-semibold transition ${
                  sourceMode === 'local'
                    ? 'border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand)]'
                    : 'border-[var(--border-subtle)] bg-[var(--bg-subtle)] text-[var(--text-secondary)] hover:border-[var(--border-strong)]'
                }`}
              >
                <FolderGit2 className="w-3.5 h-3.5" />
                Local Directory
              </button>
              <button
                type="button"
                disabled={mut.isPending}
                onClick={() => {
                  setSourceMode('clone')
                  setErrMsg('')
                }}
                className={`flex items-center justify-center gap-2 px-3 py-2 rounded border text-xs font-semibold transition ${
                  sourceMode === 'clone'
                    ? 'border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand)]'
                    : 'border-[var(--border-subtle)] bg-[var(--bg-subtle)] text-[var(--text-secondary)] hover:border-[var(--border-strong)]'
                }`}
              >
                <GitBranch className="w-3.5 h-3.5" />
                Clone Remote Repo
              </button>
            </div>
          </div>

          {sourceMode === 'clone' && (
            <div>
              <label htmlFor="create-proj-repo-url" className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">
                Remote Git URL (HTTPS) *
              </label>
              <input
                id="create-proj-repo-url"
                autoFocus
                required
                disabled={mut.isPending}
                value={repoURL}
                onChange={(e) => {
                  const val = e.target.value
                  setRepoURL(val)
                  const inferred = inferRepoName(val)
                  if (!nameTouched) setName(inferred)
                  if (!keyTouched) setKey(inferred ? suggestProjectKey(inferred) : '')
                }}
                placeholder="https://github.com/org/repo.git"
                className="w-full font-mono px-3 py-1.5 rounded border border-[var(--border-strong)] bg-[var(--bg-canvas)] focus:border-[var(--brand)] focus:outline-none"
              />
            </div>
          )}

          <div className="grid grid-cols-3 gap-3">
            <div className="col-span-2">
              <label htmlFor="create-proj-name" className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">
                Project Name *
              </label>
              <input
                id="create-proj-name"
                autoFocus={sourceMode === 'local'}
                required
                disabled={mut.isPending}
                value={name}
                onChange={(e) => {
                  setNameTouched(true)
                  setName(e.target.value)
                  if (!keyTouched) setKey(suggestProjectKey(e.target.value))
                }}
                placeholder="e.g., Core Platform"
                className="w-full px-3 py-1.5 rounded border border-[var(--border-strong)] bg-[var(--bg-canvas)] focus:border-[var(--brand)] focus:outline-none"
              />
            </div>
            <div>
              <label htmlFor="create-proj-key" className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">
                Project Key *
              </label>
              <input
                id="create-proj-key"
                required
                disabled={mut.isPending}
                value={key}
                onChange={(e) => {
                  setKeyTouched(true)
                  setKey(e.target.value.toUpperCase())
                }}
                placeholder="CORE"
                maxLength={10}
                className="w-full font-mono font-bold uppercase px-3 py-1.5 rounded border border-[var(--border-strong)] bg-[var(--bg-canvas)] focus:border-[var(--brand)] focus:outline-none"
              />
            </div>
          </div>

          {sourceMode === 'local' ? (
            <div>
              <label htmlFor="create-proj-root-dir" className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">
                Local Git Repo Path (optional)
              </label>
              <input
                id="create-proj-root-dir"
                disabled={mut.isPending}
                value={rootDir}
                onChange={(e) => setRootDir(e.target.value)}
                placeholder="/home/user/code/my-app"
                className="w-full font-mono px-3 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)] focus:border-[var(--brand)] focus:outline-none"
              />
            </div>
          ) : (
            <>
              <div className="rounded border border-[var(--border-subtle)] bg-[var(--bg-subtle)] p-3 space-y-2.5">
                <div className="flex items-center gap-1.5 text-[11px] font-semibold text-[var(--text-secondary)]">
                  <Lock className="w-3 h-3 text-emerald-600 dark:text-emerald-400" />
                  <span>Private Repository Credentials (optional)</span>
                </div>
                <div className="grid grid-cols-2 gap-2.5">
                  <div>
                    <label htmlFor="create-proj-git-user" className="block text-[10px] font-bold text-[var(--text-muted)] mb-1">
                      HTTPS Username
                    </label>
                    <input
                      id="create-proj-git-user"
                      disabled={mut.isPending}
                      value={gitUsername}
                      onChange={(e) => setGitUsername(e.target.value)}
                      placeholder="x-access-token"
                      className="w-full px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]"
                    />
                  </div>
                  <div>
                    <label htmlFor="create-proj-git-token" className="block text-[10px] font-bold text-[var(--text-muted)] mb-1">
                      Personal Access Token
                    </label>
                    <input
                      id="create-proj-git-token"
                      type="password"
                      disabled={mut.isPending}
                      value={gitToken}
                      onChange={(e) => setGitToken(e.target.value)}
                      placeholder="ghp_..."
                      className="w-full px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]"
                    />
                  </div>
                </div>
                <p className="text-[10px] text-[var(--text-muted)]">
                  Encrypted at rest with AES-256-GCM and strictly pinned to the repository&apos;s HTTPS host allowlist.
                </p>
              </div>

              <div>
                <label htmlFor="create-proj-clone-dir" className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">
                  Clone Destination {managedReposOnly ? '(Managed by server)' : '(optional — defaults to managed path)'}
                </label>
                {managedReposOnly ? (
                  <div className="px-3 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-subtle)] font-mono text-[11px] text-[var(--text-secondary)] truncate">
                    {managedPreview}
                  </div>
                ) : (
                  <input
                    id="create-proj-clone-dir"
                    disabled={mut.isPending}
                    value={rootDir}
                    onChange={(e) => setRootDir(e.target.value)}
                    placeholder={managedPreview}
                    className="w-full font-mono px-3 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)] focus:border-[var(--brand)] focus:outline-none"
                  />
                )}
              </div>
            </>
          )}

          <label className="flex items-center gap-2 pt-1 cursor-pointer">
            <input
              type="checkbox"
              disabled={mut.isPending}
              checked={seedAgents}
              onChange={(e) => setSeedAgents(e.target.checked)}
              className="accent-[var(--brand)]"
            />
            <span>Seed starter AI engineering team (Architect, Backend, Frontend, QA, DevOps, Security)</span>
          </label>
        </div>

        <div className="flex justify-end gap-2 px-5 py-3 border-t border-[var(--border-subtle)] bg-[var(--bg-sidebar)]">
          <button
            type="button"
            disabled={mut.isPending}
            onClick={onClose}
            className="px-3 py-1.5 rounded hover:bg-[var(--bg-subtle)] disabled:opacity-40"
          >
            Cancel
          </button>
          <button
            type="submit"
            disabled={!canSubmit}
            className="inline-flex items-center gap-1.5 px-4 py-1.5 rounded bg-[var(--brand)] text-white font-semibold hover:bg-[var(--brand-hover)] disabled:opacity-40"
          >
            {mut.isPending && <Loader2 className="w-3.5 h-3.5 animate-spin" />}
            {mut.isPending
              ? sourceMode === 'clone'
                ? 'Cloning Repository...'
                : 'Creating...'
              : sourceMode === 'clone'
                ? 'Clone & Create Project'
                : 'Create Project'}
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
