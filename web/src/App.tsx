import { useEffect, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  BarChart3,
  Bot,
  ChevronLeft,
  ChevronRight,
  FileText,
  GitMerge,
  Inbox,
  KanbanSquare,
  ListTodo,
  LogOut,
  Moon,
  Network,
  Plus,
  Search,
  Settings,
  Sun,
  Wifi,
  WifiOff,
} from 'lucide-react'
import { api, useProjectEvents } from './api'
import { AllIssuesView } from './components/AllIssuesView'
import { BacklogView } from './components/BacklogView'
import { BoardView } from './components/BoardView'
import { CommandPalette, CreateIssueModal, CreateProjectModal } from './components/CreateModals'
import { EpicsDagView } from './components/EpicsDagView'
import { InsightsView } from './components/InsightsView'
import { IssueDetailModal } from './components/IssueDetailModal'
import { AgentsView, DeliveryView, InboxView, SettingsView } from './components/SecondaryViews'
import type { Issue, IssueStatus } from './types'

type NavView = 'board' | 'backlog' | 'issues' | 'epics' | 'inbox' | 'delivery' | 'agents' | 'insights' | 'settings'

export function App() {
  const qc = useQueryClient()
  const [dark, setDark] = useState(() => localStorage.getItem('cadence_theme') === 'dark')
  const [sidebarOpen, setSidebarOpen] = useState(true)
  const [view, setView] = useState<NavView>('board')
  const [selectedProjectKey, setSelectedProjectKey] = useState<string>('')
  const [selectedIssueKey, setSelectedIssueKey] = useState<string | null>(null)
  const [createIssueStatus, setCreateIssueStatus] = useState<IssueStatus | null>(null)
  const [showCreateProject, setShowCreateProject] = useState(false)
  const [showPalette, setShowPalette] = useState(false)

  useEffect(() => {
    document.documentElement.classList.toggle('dark', dark)
    localStorage.setItem('cadence_theme', dark ? 'dark' : 'light')
  }, [dark])

  // Global keyboard shortcuts: Cmd/Ctrl+K for palette, Escape to close
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault()
        setShowPalette((v) => !v)
      }
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [])

  const meQuery = useQuery({ queryKey: ['me'], queryFn: api.getMe, retry: false })
  const projectsQuery = useQuery({
    queryKey: ['projects'],
    queryFn: api.listProjects,
    enabled: meQuery.isSuccess,
  })

  const projects = projectsQuery.data ?? []
  const activeProject = projects.find((p) => p.key === selectedProjectKey) ?? projects[0]
  const activeKey = activeProject?.key

  const sseConnected = useProjectEvents(activeKey)

  const issuesQuery = useQuery({
    queryKey: ['issues', activeKey],
    queryFn: () => api.listIssues(activeKey!),
    enabled: Boolean(activeKey),
  })
  const epicsQuery = useQuery({
    queryKey: ['epics', activeKey],
    queryFn: () => api.listEpics(activeKey!),
    enabled: Boolean(activeKey),
  })
  const agentsQuery = useQuery({
    queryKey: ['agents', activeKey],
    queryFn: () => api.listAgents(activeKey!),
    enabled: Boolean(activeKey),
  })
  const activeRunsQuery = useQuery({
    queryKey: ['active-runs', activeKey],
    queryFn: () => api.listActiveRuns(activeKey!),
    enabled: Boolean(activeKey),
  })
  const advanceMut = useMutation({
    mutationFn: () => api.advanceUnblocked(activeKey!),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['issues', activeKey] })
      void qc.invalidateQueries({ queryKey: ['active-runs', activeKey] })
    },
  })
  const logoutMut = useMutation({
    mutationFn: api.logout,
    onSuccess: () => void qc.invalidateQueries({ queryKey: ['me'] }),
  })

  const updateIssueMut = useMutation({
    mutationFn: ({ key, patch }: { key: string; patch: Record<string, unknown> }) =>
      api.updateIssue(activeKey!, key, patch),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['issues', activeKey] })
      void qc.invalidateQueries({ queryKey: ['epics', activeKey] })
      void qc.invalidateQueries({ queryKey: ['dag', activeKey] })
    },
  })

  const quickCreateMut = useMutation({
    mutationFn: ({ title, status, epicId }: { title: string; status: IssueStatus; epicId?: string }) =>
      api.createIssue(activeKey!, { title, status, epic_id: epicId || '' }),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['issues', activeKey] })
      void qc.invalidateQueries({ queryKey: ['epics', activeKey] })
    },
  })

  const issues = issuesQuery.data?.issues ?? []
  const epics = epicsQuery.data ?? []
  const agents = agentsQuery.data ?? []
  const inboxCount = issues.filter(
    (i) => i.needs_human || i.status === 'escalated' || i.merge_state === 'failed',
  ).length

  if (meQuery.isError) {
    return <TeamLoginScreen onLoggedIn={() => void qc.invalidateQueries({ queryKey: ['me'] })} />
  }

  return (
    <div className="h-screen w-screen flex flex-col overflow-hidden bg-[var(--bg-canvas)] text-[var(--text-primary)]">
      {/* ENTERPRISE JIRA TOP NAVIGATION BAR */}
      <header className="h-12 shrink-0 border-b border-[var(--border-subtle)] bg-[var(--bg-canvas)] px-4 flex items-center justify-between gap-4 z-30">
        <div className="flex items-center gap-4">
          <div className="flex items-center gap-2 font-extrabold tracking-tight text-sm text-[var(--text-primary)]">
            <span className="w-6 h-6 rounded bg-[var(--brand)] text-white inline-flex items-center justify-center text-xs font-black">
              C
            </span>
            <span>Cadence</span>
          </div>

          <div className="h-5 w-px bg-[var(--border-subtle)]" />

          {/* Project Switcher */}
          <div className="flex items-center gap-1.5">
            <select
              value={activeKey ?? ''}
              onChange={(e) => setSelectedProjectKey(e.target.value)}
              className="text-xs font-semibold px-2.5 py-1 rounded border border-[var(--border-subtle)] bg-[var(--bg-subtle)] hover:border-[var(--border-strong)]"
            >
              {projects.length === 0 && <option value="">No projects yet</option>}
              {projects.map((p) => (
                <option key={p.id} value={p.key}>
                  {p.key} — {p.name}
                </option>
              ))}
            </select>
            <button
              onClick={() => setShowCreateProject(true)}
              title="New Project"
              className="p-1.5 rounded border border-[var(--border-subtle)] hover:bg-[var(--bg-subtle)] text-[var(--text-secondary)]"
            >
              <Plus className="w-3.5 h-3.5" />
            </button>
          </div>

          {activeKey && (
            <button
              onClick={() => setCreateIssueStatus('todo')}
              className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded text-xs font-semibold bg-[var(--brand)] text-white hover:bg-[var(--brand-hover)] shadow-xs"
            >
              <Plus className="w-3.5 h-3.5" /> Create
            </button>
          )}
          {activeKey && (
            <button
              onClick={() => advanceMut.mutate()}
              disabled={advanceMut.isPending}
              title="Dispatch all unblocked Ready To-Do issues to top-ranked agents"
              className="hidden md:inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded text-xs font-semibold border border-[var(--border-subtle)] hover:border-[var(--brand)] text-[var(--text-secondary)] hover:text-[var(--brand)]"
            >
              Auto-Dispatch Ready
            </button>
          )}
          {(activeRunsQuery.data?.length ?? 0) > 0 && (
            <span className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full bg-blue-100 text-blue-800 dark:bg-blue-950 dark:text-blue-300 text-[11px] font-bold">
              <span className="w-2 h-2 rounded-full bg-blue-600 animate-pulse" />
              {activeRunsQuery.data!.length} Running
            </span>
          )}
        </div>

        {/* Right Controls: Search / Cmd+K, SSE Live Status, Theme, User */}
        <div className="flex items-center gap-2.5">
          {activeKey && (
            <button
              onClick={() => setShowPalette(true)}
              className="hidden sm:flex items-center gap-2 px-3 py-1.5 w-60 rounded border border-[var(--border-subtle)] bg-[var(--bg-subtle)] hover:border-[var(--border-strong)] text-xs text-[var(--text-muted)]"
            >
              <Search className="w-3.5 h-3.5" />
              <span className="flex-1 text-left">Search issues or jump...</span>
              <kbd className="text-[10px] px-1.5 py-0.5 rounded bg-[var(--bg-canvas)] border border-[var(--border-subtle)]">
                ⌘K
              </kbd>
            </button>
          )}

          {activeKey && (
            <span
              title={sseConnected ? 'Live SSE stream connected' : 'Reconnecting live stream...'}
              className={`inline-flex items-center gap-1 px-2 py-1 rounded text-[10px] font-semibold ${
                sseConnected
                  ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-950/50 dark:text-emerald-300'
                  : 'bg-slate-100 text-slate-500 dark:bg-slate-800'
              }`}
            >
              {sseConnected ? <Wifi className="w-3 h-3" /> : <WifiOff className="w-3 h-3" />}
              {sseConnected ? 'Live' : 'Offline'}
            </span>
          )}

          <button
            onClick={() => setDark((d) => !d)}
            title="Toggle Light / Dark theme"
            className="p-1.5 rounded hover:bg-[var(--bg-subtle)] text-[var(--text-secondary)]"
          >
            {dark ? <Sun className="w-4 h-4" /> : <Moon className="w-4 h-4" />}
          </button>

          {meQuery.data?.user && (
            <div className="flex items-center gap-1.5">
              <span
                title={`${meQuery.data.user.display_name} (${meQuery.data.auth_mode} mode)`}
                className="w-7 h-7 rounded-full bg-slate-800 dark:bg-slate-200 text-white dark:text-slate-900 inline-flex items-center justify-center text-[11px] font-bold"
              >
                {meQuery.data.user.avatar_initials}
              </span>
              {meQuery.data.auth_mode === 'team' && (
                <button
                  onClick={() => logoutMut.mutate()}
                  title="Sign out"
                  aria-label="Sign out"
                  className="p-1.5 rounded hover:bg-[var(--bg-subtle)] text-[var(--text-muted)] hover:text-red-600"
                >
                  <LogOut className="w-4 h-4" />
                </button>
              )}
            </div>
          )}
        </div>
      </header>

      {/* BODY: Collapsible Left Project Sidebar + Full-Width Canvas */}
      <div className="flex-1 flex overflow-hidden">
        {activeProject && (
          <aside
            className={`${
              sidebarOpen ? 'w-56' : 'w-14'
            } shrink-0 border-r border-[var(--border-subtle)] bg-[var(--bg-sidebar)] flex flex-col transition-all duration-150`}
          >
            {sidebarOpen && (
              <div className="px-4 py-3.5 border-b border-[var(--border-subtle)]">
                <div className="text-xs font-extrabold text-[var(--text-primary)] truncate">
                  {activeProject.name}
                </div>
                <div className="text-[11px] text-[var(--text-muted)] font-mono">
                  {activeProject.key} · {activeProject.autonomy_mode.replace('_', ' ')}
                </div>
              </div>
            )}

            <nav className="flex-1 p-2 space-y-4 overflow-y-auto">
              <NavGroup label="Planning" open={sidebarOpen}>
                <NavItem
                  icon={Inbox}
                  label="Needs Review"
                  badge={inboxCount}
                  active={view === 'inbox'}
                  open={sidebarOpen}
                  onClick={() => setView('inbox')}
                />
                <NavItem
                  icon={KanbanSquare}
                  label="Active Board"
                  active={view === 'board'}
                  open={sidebarOpen}
                  onClick={() => setView('board')}
                />
                <NavItem
                  icon={ListTodo}
                  label="Backlog"
                  active={view === 'backlog'}
                  open={sidebarOpen}
                  onClick={() => setView('backlog')}
                />
                <NavItem
                  icon={FileText}
                  label="All Issues"
                  active={view === 'issues'}
                  open={sidebarOpen}
                  onClick={() => setView('issues')}
                />
                <NavItem
                  icon={Network}
                  label="Epics & DAG"
                  active={view === 'epics'}
                  open={sidebarOpen}
                  onClick={() => setView('epics')}
                />
              </NavGroup>

              <NavGroup label="Delivery" open={sidebarOpen}>
                <NavItem
                  icon={GitMerge}
                  label="Merge Queue"
                  active={view === 'delivery'}
                  open={sidebarOpen}
                  onClick={() => setView('delivery')}
                />
              </NavGroup>

              <NavGroup label="Fleet" open={sidebarOpen}>
                <NavItem
                  icon={Bot}
                  label="Agents"
                  badge={agents.filter((a) => a.enabled).length}
                  mutedBadge
                  active={view === 'agents'}
                  open={sidebarOpen}
                  onClick={() => setView('agents')}
                />
                <NavItem
                  icon={BarChart3}
                  label="Insights"
                  active={view === 'insights'}
                  open={sidebarOpen}
                  onClick={() => setView('insights')}
                />
                <NavItem
                  icon={Settings}
                  label="Project Settings"
                  active={view === 'settings'}
                  open={sidebarOpen}
                  onClick={() => setView('settings')}
                />
              </NavGroup>
            </nav>

            <button
              onClick={() => setSidebarOpen((o) => !o)}
              className="p-2.5 border-t border-[var(--border-subtle)] flex items-center justify-center text-[var(--text-muted)] hover:text-[var(--text-primary)] hover:bg-[var(--bg-subtle)]"
              title={sidebarOpen ? 'Collapse sidebar' : 'Expand sidebar'}
            >
              {sidebarOpen ? <ChevronLeft className="w-4 h-4" /> : <ChevronRight className="w-4 h-4" />}
            </button>
          </aside>
        )}

        {/* Main Workspace Canvas */}
        <main className="flex-1 overflow-hidden bg-[var(--bg-canvas)]">
          {!activeProject ? (
            <div className="h-full flex items-center justify-center p-6">
              <div className="max-w-md text-center space-y-4">
                <div className="w-12 h-12 rounded-xl bg-[var(--brand)] text-white flex items-center justify-center text-xl font-black mx-auto">
                  C
                </div>
                <h1 className="text-xl font-bold">Welcome to Cadence</h1>
                <p className="text-xs text-[var(--text-muted)] leading-relaxed">
                  Enterprise Jira-grade issue tracking built for autonomous engineering agents. Create your first project to organize Epics, drag cards across the board, and direct agents inside tickets.
                </p>
                <button
                  onClick={() => setShowCreateProject(true)}
                  className="inline-flex items-center gap-1.5 px-4 py-2 rounded text-xs font-semibold bg-[var(--brand)] text-white hover:bg-[var(--brand-hover)]"
                >
                  <Plus className="w-4 h-4" /> Create Your First Project
                </button>
              </div>
            </div>
          ) : view === 'board' ? (
            <BoardView
              issues={issues}
              epics={epics}
              agents={agents}
              onSelectIssue={(k) => setSelectedIssueKey(k)}
              onMoveIssue={(iss: Issue, newStatus: IssueStatus, newRank?: number) =>
                updateIssueMut.mutate({
                  key: iss.key,
                  patch: {
                    status: newStatus,
                    ...(newRank !== undefined ? { rank: newRank } : {}),
                  },
                })
              }
              onQuickCreate={(st) => setCreateIssueStatus(st)}
            />
          ) : view === 'backlog' ? (
            <BacklogView
              issues={issues}
              epics={epics}
              agents={agents}
              onSelectIssue={(k) => setSelectedIssueKey(k)}
              onUpdateIssue={(k, patch) => updateIssueMut.mutate({ key: k, patch })}
              onInlineCreate={(title, status, epicId) => quickCreateMut.mutate({ title, status, epicId })}
            />
          ) : view === 'issues' ? (
            <AllIssuesView
              issues={issues}
              epics={epics}
              agents={agents}
              onSelectIssue={(k) => setSelectedIssueKey(k)}
              onUpdateIssue={(k, patch) => updateIssueMut.mutate({ key: k, patch })}
            />
          ) : view === 'epics' ? (
            <EpicsDagView
              projectKey={activeProject.key}
              epics={epics}
              onSelectIssue={(k) => setSelectedIssueKey(k)}
            />
          ) : view === 'inbox' ? (
            <InboxView
              issues={issues}
              agents={agents}
              onSelectIssue={(k) => setSelectedIssueKey(k)}
              onUpdateIssue={(k, patch) => updateIssueMut.mutate({ key: k, patch })}
            />
          ) : view === 'delivery' ? (
            <DeliveryView
              projectKey={activeProject.key}
              issues={issues}
              onSelectIssue={(k) => setSelectedIssueKey(k)}
            />
          ) : view === 'agents' ? (
            <AgentsView projectKey={activeProject.key} agents={agents} />
          ) : view === 'insights' ? (
            <InsightsView projectKey={activeProject.key} />
          ) : (
            <SettingsView
              key={activeProject.id}
              project={activeProject}
              onDeleted={() => {
                setSelectedProjectKey('')
                setView('board')
              }}
            />
          )}
        </main>
      </div>

      {/* Modals */}
      {activeKey && selectedIssueKey && (
        <IssueDetailModal
          projectKey={activeKey}
          issueKey={selectedIssueKey}
          allIssues={issues}
          epics={epics}
          agents={agents}
          onClose={() => setSelectedIssueKey(null)}
          onSelectIssue={(k) => setSelectedIssueKey(k)}
        />
      )}

      {activeKey && createIssueStatus && (
        <CreateIssueModal
          projectKey={activeKey}
          defaultStatus={createIssueStatus}
          epics={epics}
          agents={agents}
          onClose={() => setCreateIssueStatus(null)}
        />
      )}

      {showCreateProject && (
        <CreateProjectModal
          reposDir={meQuery.data?.repos_dir}
          managedReposOnly={meQuery.data?.managed_repos_only}
          onCreated={(k) => setSelectedProjectKey(k)}
          onClose={() => setShowCreateProject(false)}
        />
      )}

      {showPalette && activeKey && (
        <CommandPalette
          issues={issues}
          onSelectIssue={(k) => setSelectedIssueKey(k)}
          onNavigate={(v) => setView(v as NavView)}
          onCreateIssue={() => setCreateIssueStatus('todo')}
          onClose={() => setShowPalette(false)}
        />
      )}
    </div>
  )
}

function NavGroup({ label, open, children }: { label: string; open: boolean; children: React.ReactNode }) {
  return (
    <div className="space-y-0.5">
      {open && (
        <div className="px-2.5 pb-1 text-[10px] font-bold uppercase tracking-wider text-[var(--text-muted)]">
          {label}
        </div>
      )}
      {children}
    </div>
  )
}

function NavItem({
  icon: Icon,
  label,
  badge,
  mutedBadge,
  active,
  open,
  onClick,
}: {
  icon: React.ComponentType<{ className?: string }>
  label: string
  badge?: number
  mutedBadge?: boolean
  active: boolean
  open: boolean
  onClick: () => void
}) {
  return (
    <button
      onClick={onClick}
      title={!open ? label : undefined}
      className={`w-full flex items-center gap-2.5 px-2.5 py-2 rounded text-xs font-medium transition ${
        active
          ? 'bg-[var(--brand-soft)] text-[var(--brand)] font-semibold'
          : 'text-[var(--text-secondary)] hover:bg-[var(--bg-subtle)]'
      }`}
    >
      <Icon className="w-4 h-4 shrink-0" />
      {open && <span className="flex-1 text-left truncate">{label}</span>}
      {open && badge !== undefined && badge > 0 && (
        <span
          className={`px-1.5 py-0.2 rounded-full text-[10px] font-bold ${
            mutedBadge
              ? 'bg-[var(--border-subtle)] text-[var(--text-secondary)]'
              : 'bg-amber-500 text-white'
          }`}
        >
          {badge}
        </span>
      )}
    </button>
  )
}

function TeamLoginScreen({ onLoggedIn }: { onLoggedIn: () => void }) {
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [err, setErr] = useState('')
  const loginMut = useMutation({
    mutationFn: () => api.login(username, password),
    onSuccess: onLoggedIn,
    onError: (e: Error) => setErr(e.message),
  })

  return (
    <div className="h-screen w-screen flex items-center justify-center bg-[var(--bg-subtle)] p-4">
      <form
        onSubmit={(e) => {
          e.preventDefault()
          loginMut.mutate()
        }}
        className="w-full max-w-sm rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-card)] p-6 shadow-lg space-y-4 text-xs"
      >
        <div className="text-center space-y-1">
          <div className="w-9 h-9 rounded-lg bg-[var(--brand)] text-white inline-flex items-center justify-center font-black text-base">
            C
          </div>
          <h1 className="text-base font-bold">Sign in to Cadence</h1>
          <p className="text-[var(--text-muted)]">Team mode authentication</p>
        </div>
        {err && <div className="p-2 rounded bg-red-50 text-red-700">{err}</div>}
        <input
          required
          value={username}
          onChange={(e) => setUsername(e.target.value)}
          placeholder="Username"
          className="w-full px-3 py-2 rounded border border-[var(--border-strong)] bg-[var(--bg-canvas)]"
        />
        <input
          required
          type="password"
          value={password}
          onChange={(e) => setPassword(e.target.value)}
          placeholder="Password"
          className="w-full px-3 py-2 rounded border border-[var(--border-strong)] bg-[var(--bg-canvas)]"
        />
        <button
          type="submit"
          disabled={loginMut.isPending}
          className="w-full py-2 rounded bg-[var(--brand)] text-white font-semibold hover:bg-[var(--brand-hover)]"
        >
          Sign In
        </button>
      </form>
    </div>
  )
}
