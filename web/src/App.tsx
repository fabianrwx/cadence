import { useEffect, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  Activity,
  BarChart3,
  Bot,
  ChevronLeft,
  ChevronRight,
  Cpu,
  FileText,
  GitMerge,
  Inbox,
  KeyRound,
  KanbanSquare,
  ListTodo,
  LogOut,
  MessageSquareCode,
  Moon,
  Network,
  Plus,
  Search,
  Settings,
  ShieldCheck,
  Sun,
  UserPlus,
  Users,
  Wifi,
  WifiOff,
} from 'lucide-react'
import { api, useProjectEvents } from './api'
import { AllIssuesView } from './components/AllIssuesView'
import { ArchitectChatView } from './components/ArchitectChatView'
import { BacklogView } from './components/BacklogView'
import { BoardView } from './components/BoardView'
import { CommandPalette, CreateIssueModal, CreateProjectModal } from './components/CreateModals'
import { EpicsDagView } from './components/EpicsDagView'
import { InsightsView } from './components/InsightsView'
import { IssueDetailModal } from './components/IssueDetailModal'
import { MissionControlView } from './components/MissionControlView'
import { AgentsView, DeliveryView, InboxView, SettingsView } from './components/SecondaryViews'
import { AgentRuntimesPanel } from './components/AgentRuntimesPanel'
import { TeamModal } from './components/TeamModal'
import type { Issue, IssueStatus } from './types'

function extractInviteTokenFromURL(): string {
  const pathMatch = window.location.pathname.match(/^\/invite\/([^/?#]+)/)
  if (pathMatch?.[1]) return decodeURIComponent(pathMatch[1])
  const qp = new URLSearchParams(window.location.search).get('invite')
  return qp ? qp.trim() : ''
}

type NavView = 'board' | 'backlog' | 'issues' | 'epics' | 'architect' | 'inbox' | 'mission' | 'delivery' | 'agents' | 'insights' | 'settings'

export function App() {
  const qc = useQueryClient()
  const [dark, setDark] = useState(() => localStorage.getItem('cadence_theme') === 'dark')
  const [sidebarOpen, setSidebarOpen] = useState(true)
  const [view, setView] = useState<NavView>('board')
  const [selectedProjectKey, setSelectedProjectKey] = useState<string>('')
  const [selectedIssueKey, setSelectedIssueKey] = useState<string | null>(null)
  const [createIssueStatus, setCreateIssueStatus] = useState<IssueStatus | null>(null)
  const [showCreateProject, setShowCreateProject] = useState(false)
  const [showTeamModal, setShowTeamModal] = useState(false)
  const [showRuntimesModal, setShowRuntimesModal] = useState(false)
  const [showPasswordModal, setShowPasswordModal] = useState(false)
  const [showOnboardingRuntimes, setShowOnboardingRuntimes] = useState(false)
  const [showPalette, setShowPalette] = useState(false)
  const [urlInviteToken, setUrlInviteToken] = useState(() => extractInviteTokenFromURL())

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

  const authStatusQuery = useQuery({
    queryKey: ['auth-status'],
    queryFn: api.getAuthStatus,
    retry: false,
  })
  const setupRequired = Boolean(authStatusQuery.data?.setup_required)
  const meQuery = useQuery({
    queryKey: ['me'],
    queryFn: api.getMe,
    retry: false,
    enabled: authStatusQuery.isSuccess && !setupRequired && !urlInviteToken,
  })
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

  if (setupRequired || urlInviteToken || meQuery.isError) {
    return (
      <TeamAuthScreen
        setupRequired={setupRequired}
        initialInviteToken={urlInviteToken}
        onAuthenticated={(source) => {
          if (source === 'setup') {
            setShowOnboardingRuntimes(true)
          }
          if (urlInviteToken) {
            setUrlInviteToken('')
            window.history.replaceState({}, '', '/')
          }
          void qc.invalidateQueries({ queryKey: ['auth-status'] })
          void qc.invalidateQueries({ queryKey: ['me'] })
        }}
        onCancelInvite={() => {
          setUrlInviteToken('')
          window.history.replaceState({}, '', '/')
        }}
      />
    )
  }

  if (showOnboardingRuntimes && meQuery.data?.user?.role === 'admin') {
    return <AgentRuntimesPanel mode="onboarding" onClose={() => setShowOnboardingRuntimes(false)} />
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
              id="project-switcher"
              name="project"
              aria-label="Active project"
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
            {(meQuery.data?.auth_mode !== 'team' || meQuery.data?.user?.role === 'admin') && (
              <button
                onClick={() => setShowCreateProject(true)}
                title="New Project"
                className="p-1.5 rounded border border-[var(--border-subtle)] hover:bg-[var(--bg-subtle)] text-[var(--text-secondary)]"
              >
                <Plus className="w-3.5 h-3.5" />
              </button>
            )}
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
            <button
              type="button"
              onClick={() => setView('mission')}
              title="Open Live Mission Control"
              className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full bg-blue-100 text-blue-800 dark:bg-blue-950 dark:text-blue-300 text-[11px] font-bold hover:ring-2 hover:ring-blue-400"
            >
              <span className="w-2 h-2 rounded-full bg-blue-600 animate-pulse" />
              {activeRunsQuery.data!.length} Running
            </button>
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
              {meQuery.data.user.role === 'admin' && (
                <button
                  onClick={() => setShowRuntimesModal(true)}
                  title="Install coding agent CLIs and manage LLM provider API keys"
                  className="inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded text-xs font-semibold border border-[var(--border-subtle)] hover:border-[var(--brand)] text-[var(--text-secondary)] hover:text-[var(--brand)]"
                >
                  <Cpu className="w-3.5 h-3.5" />
                  <span className="hidden sm:inline">Runtimes</span>
                </button>
              )}
              {meQuery.data.auth_mode === 'team' && meQuery.data.user.role === 'admin' && (
                <button
                  onClick={() => setShowTeamModal(true)}
                  title="Manage team members and invite links"
                  className="inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded text-xs font-semibold border border-[var(--border-subtle)] hover:border-[var(--brand)] text-[var(--text-secondary)] hover:text-[var(--brand)]"
                >
                  <Users className="w-3.5 h-3.5" />
                  <span className="hidden sm:inline">Team</span>
                </button>
              )}
              {meQuery.data.auth_mode === 'team' ? (
                <button
                  type="button"
                  onClick={() => setShowPasswordModal(true)}
                  title={`${meQuery.data.user.display_name} (${meQuery.data.user.role}) — Click to change password`}
                  aria-label="Account and password settings"
                  className="w-7 h-7 rounded-full bg-slate-800 dark:bg-slate-200 text-white dark:text-slate-900 inline-flex items-center justify-center text-[11px] font-bold hover:ring-2 hover:ring-[var(--brand)]"
                >
                  {meQuery.data.user.avatar_initials}
                </button>
              ) : (
                <span
                  title={`${meQuery.data.user.display_name} (${meQuery.data.user.role} · ${meQuery.data.auth_mode} mode)`}
                  className="w-7 h-7 rounded-full bg-slate-800 dark:bg-slate-200 text-white dark:text-slate-900 inline-flex items-center justify-center text-[11px] font-bold"
                >
                  {meQuery.data.user.avatar_initials}
                </span>
              )}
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
                <NavItem
                  icon={MessageSquareCode}
                  label="Lead Architect"
                  active={view === 'architect'}
                  open={sidebarOpen}
                  onClick={() => setView('architect')}
                />
              </NavGroup>

              <NavGroup label="Delivery" open={sidebarOpen}>
                <NavItem
                  icon={Activity}
                  label="Mission Control"
                  badge={activeRunsQuery.data?.length ?? 0}
                  active={view === 'mission'}
                  open={sidebarOpen}
                  onClick={() => setView('mission')}
                />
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
              defaultBranch={activeProject.default_branch || 'main'}
              hasRemote={Boolean(activeProject.repo_url)}
              onSelectIssue={(k) => setSelectedIssueKey(k)}
            />
          ) : view === 'architect' ? (
            <ArchitectChatView projectKey={activeProject.key} />
          ) : view === 'inbox' ? (
            <InboxView
              issues={issues}
              agents={agents}
              onSelectIssue={(k) => setSelectedIssueKey(k)}
              onUpdateIssue={(k, patch) => updateIssueMut.mutate({ key: k, patch })}
            />
          ) : view === 'mission' ? (
            <MissionControlView
              projectKey={activeProject.key}
              onSelectIssue={(k) => setSelectedIssueKey(k)}
            />
          ) : view === 'delivery' ? (
            <DeliveryView
              projectKey={activeProject.key}
              issues={issues}
              onSelectIssue={(k) => setSelectedIssueKey(k)}
            />
          ) : view === 'agents' ? (
            <AgentsView
              projectKey={activeProject.key}
              agents={agents}
              canManage={meQuery.data?.auth_mode !== 'team' || meQuery.data?.user?.role === 'admin'}
            />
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

      {showTeamModal && meQuery.data?.user && (
        <TeamModal currentUser={meQuery.data.user} onClose={() => setShowTeamModal(false)} />
      )}

      {showRuntimesModal && meQuery.data?.user?.role === 'admin' && (
        <AgentRuntimesPanel mode="modal" onClose={() => setShowRuntimesModal(false)} />
      )}

      {showPasswordModal && meQuery.data?.auth_mode === 'team' && (
        <ChangePasswordModal
          username={meQuery.data.user.username}
          onClose={() => setShowPasswordModal(false)}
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

function TeamAuthScreen({
  setupRequired,
  initialInviteToken,
  onAuthenticated,
  onCancelInvite,
}: {
  setupRequired: boolean
  initialInviteToken: string
  onAuthenticated: (source: 'setup' | 'invite' | 'login') => void
  onCancelInvite: () => void
}) {
  const [mode, setMode] = useState<'setup' | 'invite' | 'login'>(() =>
    initialInviteToken ? 'invite' : setupRequired ? 'setup' : 'login',
  )
  const [token, setToken] = useState(initialInviteToken)
  const [username, setUsername] = useState('')
  const [displayName, setDisplayName] = useState('')
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [err, setErr] = useState('')

  useEffect(() => {
    if (initialInviteToken) {
      setMode('invite')
      setToken(initialInviteToken)
    } else if (setupRequired) {
      setMode('setup')
    } else if (mode === 'setup') {
      setMode('login')
    }
  }, [initialInviteToken, setupRequired])

  const inviteMeta = useQuery({
    queryKey: ['inspect-invite', token],
    queryFn: () => api.inspectInvite(token),
    enabled: mode === 'invite' && token.trim().length >= 16,
    retry: false,
  })

  useEffect(() => {
    if (inviteMeta.data?.email && !email) {
      setEmail(inviteMeta.data.email)
    }
  }, [inviteMeta.data?.email])

  const setupMut = useMutation({
    mutationFn: () =>
      api.completeInitialSetup({
        setup_token: token.trim(),
        username: username.trim(),
        display_name: displayName.trim(),
        email: email.trim(),
        password,
      }),
    onSuccess: () => onAuthenticated('setup'),
    onError: (e: Error) => setErr(e.message),
  })

  const inviteMut = useMutation({
    mutationFn: () =>
      api.acceptInvite({
        token: token.trim(),
        username: username.trim(),
        display_name: displayName.trim(),
        email: email.trim(),
        password,
      }),
    onSuccess: () => onAuthenticated('invite'),
    onError: (e: Error) => setErr(e.message),
  })

  const loginMut = useMutation({
    mutationFn: () => api.login(username.trim(), password),
    onSuccess: () => onAuthenticated('login'),
    onError: (e: Error) => setErr(e.message),
  })

  const isPending = setupMut.isPending || inviteMut.isPending || loginMut.isPending

  return (
    <div className="h-screen w-screen flex items-center justify-center bg-[var(--bg-subtle)] p-4">
      <form
        onSubmit={(e) => {
          e.preventDefault()
          setErr('')
          if (mode === 'setup') setupMut.mutate()
          else if (mode === 'invite') inviteMut.mutate()
          else loginMut.mutate()
        }}
        className="w-full max-w-md rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-card)] p-6 shadow-lg space-y-4 text-xs"
      >
        <div className="text-center space-y-1">
          <div className="w-9 h-9 rounded-lg bg-[var(--brand)] text-white inline-flex items-center justify-center font-black text-base">
            C
          </div>
          <h1 className="text-base font-bold text-[var(--text-primary)]">
            {mode === 'setup'
              ? 'First-Run Admin Setup'
              : mode === 'invite'
                ? 'Accept Team Invitation'
                : 'Sign in to Cadence'}
          </h1>
          <p className="text-[var(--text-muted)]">
            {mode === 'setup'
              ? 'Paste the one-time setup token from your server startup logs to create the initial admin account.'
              : mode === 'invite'
                ? 'Choose your username and password to join this Cadence workspace.'
                : 'Team mode authentication'}
          </p>
        </div>

        {mode === 'setup' && (
          <div className="flex items-start gap-2 p-3 rounded border border-blue-200 dark:border-blue-900 bg-blue-50 dark:bg-blue-950/40 text-blue-800 dark:text-blue-200">
            <ShieldCheck className="w-4 h-4 shrink-0 mt-0.5" />
            <span>
              Check your container or terminal logs for <strong className="font-mono">One-time admin setup token</strong>. It expires immediately after creating your admin user.
            </span>
          </div>
        )}

        {mode === 'invite' && inviteMeta.isSuccess && (
          <div className="flex items-center gap-2 p-2.5 rounded border border-emerald-200 dark:border-emerald-900 bg-emerald-50 dark:bg-emerald-950/40 text-emerald-800 dark:text-emerald-300">
            <UserPlus className="w-4 h-4 shrink-0" />
            <span>
              Valid single-use invite for role <strong className="uppercase">{inviteMeta.data.role}</strong>
              {inviteMeta.data.email ? ` (${inviteMeta.data.email})` : ''}.
            </span>
          </div>
        )}

        {mode === 'invite' && inviteMeta.isError && (
          <div className="p-2.5 rounded border border-red-200 dark:border-red-900 bg-red-50 dark:bg-red-950/50 text-red-700 dark:text-red-300">
            This invite token is invalid, expired, or has already been used.
          </div>
        )}

        {err && (
          <div className="p-2.5 rounded border border-red-200 dark:border-red-900 bg-red-50 dark:bg-red-950/50 text-red-700 dark:text-red-300">
            {err}
          </div>
        )}

        {(mode === 'setup' || mode === 'invite') && (
          <div>
            <label htmlFor="auth-token" className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">
              {mode === 'setup' ? 'One-Time Setup Token *' : 'Invite Token *'}
            </label>
            <div className="relative">
              <KeyRound className="w-3.5 h-3.5 text-[var(--text-muted)] absolute left-3 top-2.5" />
              <input
                id="auth-token"
                name="token"
                required
                autoFocus={mode === 'setup' || !initialInviteToken}
                value={token}
                onChange={(e) => setToken(e.target.value)}
                placeholder="Paste token..."
                autoComplete="off"
                className="w-full font-mono pl-8 pr-3 py-2 rounded border border-[var(--border-strong)] bg-[var(--bg-canvas)] focus:border-[var(--brand)] focus:outline-none"
              />
            </div>
          </div>
        )}

        <div>
          <label htmlFor="auth-username" className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">
            Username *
          </label>
          <input
            id="auth-username"
            name="username"
            required
            autoFocus={mode === 'login' || (mode === 'invite' && Boolean(initialInviteToken))}
            value={username}
            onChange={(e) => setUsername(e.target.value)}
            placeholder={mode === 'login' ? 'username' : 'e.g., alex'}
            autoComplete="username"
            className="w-full px-3 py-2 rounded border border-[var(--border-strong)] bg-[var(--bg-canvas)] focus:border-[var(--brand)] focus:outline-none"
          />
        </div>

        {(mode === 'setup' || mode === 'invite') && (
          <div className="grid grid-cols-2 gap-3">
            <div>
              <label htmlFor="auth-display-name" className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">
                Display Name
              </label>
              <input
                id="auth-display-name"
                name="display_name"
                value={displayName}
                onChange={(e) => setDisplayName(e.target.value)}
                placeholder="Alex Rivera"
                autoComplete="name"
                className="w-full px-3 py-2 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)] focus:border-[var(--brand)] focus:outline-none"
              />
            </div>
            <div>
              <label htmlFor="auth-email" className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">
                Email
              </label>
              <input
                id="auth-email"
                name="email"
                type="email"
                value={email}
                onChange={(e) => setEmail(e.target.value)}
                placeholder="alex@company.com"
                autoComplete="email"
                className="w-full px-3 py-2 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)] focus:border-[var(--brand)] focus:outline-none"
              />
            </div>
          </div>
        )}

        <div>
          <label htmlFor="auth-password" className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">
            Password *{mode !== 'login' && ' (min 8 chars)'}
          </label>
          <input
            id="auth-password"
            name="password"
            required
            minLength={mode === 'login' ? 1 : 8}
            type="password"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            placeholder="••••••••••••"
            autoComplete={mode === 'login' ? 'current-password' : 'new-password'}
            className="w-full px-3 py-2 rounded border border-[var(--border-strong)] bg-[var(--bg-canvas)] focus:border-[var(--brand)] focus:outline-none"
          />
        </div>

        <button
          type="submit"
          disabled={isPending}
          className="w-full py-2 rounded bg-[var(--brand)] text-white font-semibold hover:bg-[var(--brand-hover)] disabled:opacity-40"
        >
          {isPending
            ? mode === 'setup'
              ? 'Creating Admin Account...'
              : mode === 'invite'
                ? 'Creating Account...'
                : 'Signing In...'
            : mode === 'setup'
              ? 'Create Admin Account'
              : mode === 'invite'
                ? 'Join Workspace'
                : 'Sign In'}
        </button>

        {!setupRequired && (
          <div className="text-center pt-1">
            {mode === 'login' ? (
              <button
                type="button"
                onClick={() => {
                  setErr('')
                  setMode('invite')
                }}
                className="text-[11px] text-[var(--brand)] hover:underline"
              >
                Have an invite token? Create your account
              </button>
            ) : (
              <button
                type="button"
                onClick={() => {
                  setErr('')
                  setToken('')
                  onCancelInvite()
                  setMode('login')
                }}
                className="text-[11px] text-[var(--brand)] hover:underline"
              >
                Back to Sign In
              </button>
            )}
          </div>
        )}
      </form>
    </div>
  )
}

function ChangePasswordModal({ username, onClose }: { username: string; onClose: () => void }) {
  const [currentPassword, setCurrentPassword] = useState('')
  const [newPassword, setNewPassword] = useState('')
  const [confirmPassword, setConfirmPassword] = useState('')
  const [okMsg, setOkMsg] = useState('')
  const [errMsg, setErrMsg] = useState('')

  const mut = useMutation({
    mutationFn: () => api.changeOwnPassword(currentPassword, newPassword),
    onSuccess: () => {
      setErrMsg('')
      setCurrentPassword('')
      setNewPassword('')
      setConfirmPassword('')
      setOkMsg('Password updated cleanly. All other sessions have been signed out.')
    },
    onError: (e: Error) => {
      setOkMsg('')
      setErrMsg(e.message)
    },
  })

  return (
    <div className="fixed inset-0 z-50 bg-black/50 flex items-center justify-center p-4" onClick={onClose}>
      <form
        onClick={(e) => e.stopPropagation()}
        onSubmit={(e) => {
          e.preventDefault()
          setErrMsg('')
          if (newPassword !== confirmPassword) {
            setErrMsg('New passwords do not match.')
            return
          }
          mut.mutate()
        }}
        className="w-full max-w-sm rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] shadow-2xl overflow-hidden text-xs"
      >
        <div className="flex items-center justify-between px-5 py-3.5 border-b border-[var(--border-subtle)] bg-[var(--bg-sidebar)]">
          <h2 className="text-sm font-bold text-[var(--text-primary)]">Change Password (@{username})</h2>
          <button type="button" onClick={onClose} className="text-[var(--text-muted)] hover:text-[var(--text-primary)]">
            ✕
          </button>
        </div>
        <div className="p-5 space-y-3">
          {okMsg && (
            <div className="p-2.5 rounded border border-emerald-200 dark:border-emerald-900 bg-emerald-50 dark:bg-emerald-950/50 text-emerald-700 dark:text-emerald-300 font-semibold">
              {okMsg}
            </div>
          )}
          {errMsg && (
            <div className="p-2.5 rounded border border-red-200 dark:border-red-900 bg-red-50 dark:bg-red-950/50 text-red-700 dark:text-red-300">
              {errMsg}
            </div>
          )}
          <div>
            <label htmlFor="pw-current" className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">
              Current Password *
            </label>
            <input
              id="pw-current"
              name="current_password"
              type="password"
              required
              autoFocus
              autoComplete="current-password"
              value={currentPassword}
              onChange={(e) => setCurrentPassword(e.target.value)}
              className="w-full px-3 py-1.5 rounded border border-[var(--border-strong)] bg-[var(--bg-canvas)]"
            />
          </div>
          <div>
            <label htmlFor="pw-new" className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">
              New Password * (min 8 chars)
            </label>
            <input
              id="pw-new"
              name="new_password"
              type="password"
              required
              minLength={8}
              autoComplete="new-password"
              value={newPassword}
              onChange={(e) => setNewPassword(e.target.value)}
              className="w-full px-3 py-1.5 rounded border border-[var(--border-strong)] bg-[var(--bg-canvas)]"
            />
          </div>
          <div>
            <label htmlFor="pw-confirm" className="block text-[11px] font-bold text-[var(--text-muted)] mb-1">
              Confirm New Password *
            </label>
            <input
              id="pw-confirm"
              name="confirm_password"
              type="password"
              required
              minLength={8}
              autoComplete="new-password"
              value={confirmPassword}
              onChange={(e) => setConfirmPassword(e.target.value)}
              className="w-full px-3 py-1.5 rounded border border-[var(--border-strong)] bg-[var(--bg-canvas)]"
            />
          </div>
        </div>
        <div className="flex justify-end gap-2 px-5 py-3 border-t border-[var(--border-subtle)] bg-[var(--bg-sidebar)]">
          <button type="button" onClick={onClose} className="px-3 py-1.5 rounded hover:bg-[var(--bg-subtle)]">
            Close
          </button>
          <button
            type="submit"
            disabled={mut.isPending || newPassword.length < 8}
            className="px-4 py-1.5 rounded bg-[var(--brand)] text-white font-semibold hover:bg-[var(--brand-hover)] disabled:opacity-40"
          >
            {mut.isPending ? 'Updating...' : 'Update Password'}
          </button>
        </div>
      </form>
    </div>
  )
}
