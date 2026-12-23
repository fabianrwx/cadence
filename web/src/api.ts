import { useEffect, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import type {
  Agent,
  AgentPreset,
  AgentRuntimesReport,
  AgentRuntimeStatus,
  ArchitectMessage,
  ArchitectState,
  AuditEvent,
  DiffFile,
  EngineeringMemory,
  Epic,
  EpicDecomposeRun,
  IntelligenceReport,
  Issue,
  IssueComment,
  IssueDependency,
  IssueDetailBundle,
  LanguageToolchainStatus,
  MissionControlSnapshot,
  PreviewAnnotation,
  PreviewInstance,
  Project,
  ProjectDAG,
  ProviderKeyStatus,
  SyncGitHubResult,
  SyncResult,
  User,
  UserInvite,
  WorktreeInfo,
} from './types'

async function request<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, {
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json', ...(init?.headers ?? {}) },
    ...init,
  })
  if (!res.ok) {
    let msg = `${res.status} ${res.statusText}`
    try {
      const data = await res.json()
      if (data?.error) msg = data.error
    } catch {
      // ignore non-json error body
    }
    throw new Error(msg)
  }
  return res.json() as Promise<T>
}

export const api = {
  getAuthStatus: () => request<{ auth_mode: string; setup_required: boolean }>('/api/auth/status'),
  getMe: () =>
    request<{ auth_mode: string; user: User; repos_dir?: string; managed_repos_only?: boolean }>('/api/auth/me'),
  completeInitialSetup: (payload: {
    setup_token: string
    username: string
    display_name: string
    email: string
    password: string
  }) =>
    request<{ user: User }>('/api/auth/setup', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  inspectInvite: (token: string) =>
    request<{ email: string; role: string; expires_at: string }>(`/api/auth/invites/${encodeURIComponent(token)}`),
  acceptInvite: (payload: {
    token: string
    username: string
    display_name: string
    email: string
    password: string
  }) =>
    request<{ user: User }>('/api/auth/invites/accept', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  login: (username: string, password: string) =>
    request<{ user: User }>('/api/auth/login', {
      method: 'POST',
      body: JSON.stringify({ username, password }),
    }),
  logout: () => request<{ ok: boolean }>('/api/auth/logout', { method: 'POST' }),
  changeOwnPassword: (current_password: string, new_password: string) =>
    request<{ ok: boolean }>('/api/auth/password', {
      method: 'POST',
      body: JSON.stringify({ current_password, new_password }),
    }),

  listTeamUsers: () => request<User[]>('/api/team/users'),
  deleteTeamUser: (userId: string) =>
    request<{ deleted: boolean }>(`/api/team/users/${userId}`, { method: 'DELETE' }),
  adminResetUserPassword: (userId: string, new_password: string) =>
    request<{ ok: boolean }>(`/api/team/users/${userId}/password`, {
      method: 'POST',
      body: JSON.stringify({ new_password }),
    }),
  adminUpdateUserRole: (userId: string, role: string) =>
    request<User>(`/api/team/users/${userId}/role`, {
      method: 'PATCH',
      body: JSON.stringify({ role }),
    }),
  listTeamInvites: () => request<UserInvite[]>('/api/team/invites'),
  createTeamInvite: (payload: { email?: string; role: string; expires_hours?: number }) =>
    request<{ invite: UserInvite; token: string; invite_path: string }>('/api/team/invites', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  revokeTeamInvite: (inviteId: string) =>
    request<{ deleted: boolean }>(`/api/team/invites/${inviteId}`, { method: 'DELETE' }),

  listAgentRuntimes: () => request<AgentRuntimesReport>('/api/system/agent-runtimes'),
  installAgentRuntime: (id: string) =>
    request<AgentRuntimeStatus>(`/api/system/agent-runtimes/${encodeURIComponent(id)}/install`, {
      method: 'POST',
    }),
  uninstallAgentRuntime: (id: string) =>
    request<AgentRuntimeStatus>(`/api/system/agent-runtimes/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  installToolchain: (id: string, version?: string) =>
    request<LanguageToolchainStatus>(`/api/system/toolchains/${encodeURIComponent(id)}/install`, {
      method: 'POST',
      body: JSON.stringify(version ? { version } : {}),
    }),
  uninstallToolchain: (id: string) =>
    request<LanguageToolchainStatus>(`/api/system/toolchains/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  setProviderKey: (envVar: string, value: string) =>
    request<ProviderKeyStatus>(`/api/system/provider-keys/${encodeURIComponent(envVar)}`, {
      method: 'PUT',
      body: JSON.stringify({ value }),
    }),
  deleteProviderKey: (envVar: string) =>
    request<{ deleted: boolean }>(`/api/system/provider-keys/${encodeURIComponent(envVar)}`, {
      method: 'DELETE',
    }),

  listProjects: () => request<Project[]>('/api/projects'),
  createProject: (payload: Record<string, unknown>) =>
    request<Project>('/api/projects', { method: 'POST', body: JSON.stringify(payload) }),
  updateProject: (key: string, payload: Record<string, unknown>) =>
    request<Project>(`/api/projects/${key}`, { method: 'PATCH', body: JSON.stringify(payload) }),
  syncProjectRepo: (key: string) =>
    request<SyncResult>(`/api/projects/${key}/repo/sync`, { method: 'POST' }),
  syncProjectGitHub: (key: string) =>
    request<SyncGitHubResult>(`/api/projects/${key}/github/sync`, { method: 'POST' }),
  testProjectWebhook: (key: string) =>
    request<{ ok: boolean; status_code: number; format: string; delivery_id: string }>(
      `/api/projects/${key}/webhook/test`,
      { method: 'POST' },
    ),
  deleteProject: (key: string) =>
    request<{ deleted: boolean }>(`/api/projects/${key}`, { method: 'DELETE' }),

  listEpics: (key: string) => request<Epic[]>(`/api/projects/${key}/epics`),
  createEpic: (key: string, payload: Record<string, unknown>) =>
    request<Epic>(`/api/projects/${key}/epics`, { method: 'POST', body: JSON.stringify(payload) }),
  deleteEpic: (key: string, epicId: string) =>
    request<{ deleted: boolean }>(`/api/projects/${key}/epics/${epicId}`, { method: 'DELETE' }),

  getDAG: (key: string, epicId?: string) =>
    request<ProjectDAG>(`/api/projects/${key}/dag${epicId ? `?epic_id=${encodeURIComponent(epicId)}` : ''}`),

  listIssues: (key: string) =>
    request<{ issues: Issue[]; dependencies: IssueDependency[] }>(`/api/projects/${key}/issues`),
  createIssue: (key: string, payload: Record<string, unknown>) =>
    request<Issue>(`/api/projects/${key}/issues`, { method: 'POST', body: JSON.stringify(payload) }),
  getIssueDetail: (key: string, issueKey: string) =>
    request<IssueDetailBundle>(`/api/projects/${key}/issues/${issueKey}`),
  updateIssue: (key: string, issueKey: string, payload: Record<string, unknown>) =>
    request<Issue>(`/api/projects/${key}/issues/${issueKey}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
  deleteIssue: (key: string, issueKey: string) =>
    request<{ deleted: boolean }>(`/api/projects/${key}/issues/${issueKey}`, { method: 'DELETE' }),

  addDependency: (key: string, issueKey: string, dependsOnId: string, linkType = 'blocks') =>
    request<IssueDependency>(`/api/projects/${key}/issues/${issueKey}/dependencies`, {
      method: 'POST',
      body: JSON.stringify({ depends_on_issue_id: dependsOnId, link_type: linkType }),
    }),
  removeDependency: (key: string, issueKey: string, dependsOnId: string) =>
    request<{ deleted: boolean }>(`/api/projects/${key}/issues/${issueKey}/dependencies/${dependsOnId}`, {
      method: 'DELETE',
    }),

  addComment: (key: string, issueKey: string, body: string, filePath = '', lineNumber = 0) =>
    request<{ comment: IssueComment; directed_agents: Agent[]; queued_runs: unknown[] }>(
      `/api/projects/${key}/issues/${issueKey}/comments`,
      {
        method: 'POST',
        body: JSON.stringify({ body, file_path: filePath, line_number: lineNumber }),
      },
    ),

  getIssueDiff: (key: string, issueKey: string) =>
    request<{ diff: string; files: DiffFile[]; target: string; available: boolean; reason?: string }>(
      `/api/projects/${key}/issues/${issueKey}/diff`,
    ),

  getPreview: (key: string, issueKey: string) =>
    request<PreviewInstance>(`/api/projects/${key}/issues/${issueKey}/preview`),
  startPreview: (key: string, issueKey: string) =>
    request<PreviewInstance>(`/api/projects/${key}/issues/${issueKey}/preview/start`, { method: 'POST' }),
  stopPreview: (key: string, issueKey: string) =>
    request<{ status: string }>(`/api/projects/${key}/issues/${issueKey}/preview/stop`, { method: 'POST' }),

  listAnnotations: (key: string, issueKey: string) =>
    request<PreviewAnnotation[]>(`/api/projects/${key}/issues/${issueKey}/annotations`),
  createAnnotation: (key: string, issueKey: string, payload: Record<string, unknown>) =>
    request<PreviewAnnotation>(`/api/projects/${key}/issues/${issueKey}/annotations`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  resolveAnnotation: (key: string, issueKey: string, annId: string, resolved: boolean) =>
    request<{ resolved: boolean }>(`/api/projects/${key}/issues/${issueKey}/annotations/${annId}`, {
      method: 'PATCH',
      body: JSON.stringify({ resolved }),
    }),
  deleteAnnotation: (key: string, issueKey: string, annId: string) =>
    request<{ deleted: boolean }>(`/api/projects/${key}/issues/${issueKey}/annotations/${annId}`, {
      method: 'DELETE',
    }),

  kickMergeQueue: (key: string) =>
    request<{ kicked: boolean }>(`/api/projects/${key}/merge-queue/kick`, { method: 'POST' }),
  advanceUnblocked: (key: string) =>
    request<{ dispatched: number }>(`/api/projects/${key}/orchestrator/advance`, { method: 'POST' }),
  listActiveRuns: (key: string) =>
    request<Array<{ id: string; issue_id: string; agent_name: string; kind: string; status: string }>>(
      `/api/projects/${key}/runs/active`,
    ),
  getMissionControl: (key: string) =>
    request<MissionControlSnapshot>(`/api/projects/${key}/runs`),
  finalizeEpic: (key: string, epicId: string) =>
    request<{ ok: boolean; status?: string; pr_url?: string; pr_number?: number; pr_state?: string }>(
      `/api/projects/${key}/epics/${epicId}/finalize`,
      { method: 'POST' },
    ),
  mergeEpic: (key: string, epicId: string) =>
    request<{ ok: boolean; merged_sha: string; default_branch: string }>(
      `/api/projects/${key}/epics/${epicId}/merge`,
      { method: 'POST' },
    ),
  decomposeEpic: (key: string, epicId: string) =>
    request<{ status: string; agent: string }>(`/api/projects/${key}/epics/${epicId}/decompose`, {
      method: 'POST',
    }),
  cancelDecomposeEpic: (key: string, epicId: string) =>
    request<{ canceled: boolean }>(`/api/projects/${key}/epics/${epicId}/decompose/cancel`, {
      method: 'POST',
    }),
  listDecomposeRuns: (key: string) =>
    request<EpicDecomposeRun[]>(`/api/projects/${key}/epics/decompose-runs`),

  getArchitectState: (key: string) =>
    request<ArchitectState>(`/api/projects/${key}/architect`),
  sendArchitectMessage: (key: string, content: string) =>
    request<ArchitectMessage>(`/api/projects/${key}/architect/messages`, {
      method: 'POST',
      body: JSON.stringify({ content }),
    }),
  cancelArchitectTurn: (key: string) =>
    request<{ canceled: boolean }>(`/api/projects/${key}/architect/cancel`, {
      method: 'POST',
    }),
  clearArchitectThread: (key: string) =>
    request<{ cleared: boolean }>(`/api/projects/${key}/architect`, {
      method: 'DELETE',
    }),
  refineIssueSpec: (key: string, issueKey: string) =>
    request<{ status: string; agent: string }>(`/api/projects/${key}/issues/${issueKey}/refine`, {
      method: 'POST',
    }),

  listAgents: (key: string) => request<Agent[]>(`/api/projects/${key}/agents`),
  listAgentPresets: () => request<AgentPreset[]>('/api/presets/agents'),
  createAgent: (key: string, payload: Record<string, unknown>) =>
    request<Agent>(`/api/projects/${key}/agents`, { method: 'POST', body: JSON.stringify(payload) }),
  updateAgent: (key: string, agentId: string, payload: Record<string, unknown>) =>
    request<Agent>(`/api/projects/${key}/agents/${agentId}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
  bulkSwitchAgentProvider: (key: string, provider: string, model = '') =>
    request<{ updated: number; provider: string }>(`/api/projects/${key}/agents/switch-provider`, {
      method: 'POST',
      body: JSON.stringify({ provider, model }),
    }),
  deleteAgent: (key: string, agentId: string) =>
    request<{ deleted: boolean }>(`/api/projects/${key}/agents/${agentId}`, { method: 'DELETE' }),

  listWorktrees: (key: string) => request<WorktreeInfo[]>(`/api/projects/${key}/worktrees`),
  listAudit: (key: string) => request<AuditEvent[]>(`/api/projects/${key}/audit`),
  dispatchIssue: (key: string, issueKey: string, payload: Record<string, unknown> = {}) =>
    request<Record<string, unknown>>(`/api/projects/${key}/issues/${issueKey}/dispatch`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  cancelRun: (key: string, runId: string) =>
    request<{ canceled: boolean }>(`/api/projects/${key}/runs/${runId}/cancel`, { method: 'POST' }),
  listRunEvents: (key: string, runId: string) =>
    request<Array<{ id: number; run_id: string; seq: number; kind: string; payload: Record<string, unknown>; created_at: string }>>(
      `/api/projects/${key}/runs/${runId}/events`,
    ),
  rotateMCPToken: (key: string) =>
    request<{ token: string; endpoint: string; reconciled_file: boolean; stdio_command: string }>(
      `/api/projects/${key}/mcp/token`,
      { method: 'POST' },
    ),

  getInsights: (key: string) =>
    request<{ report: IntelligenceReport; memories: EngineeringMemory[] }>(`/api/projects/${key}/insights`),
  createMemory: (key: string, payload: Record<string, unknown>) =>
    request<EngineeringMemory>(`/api/projects/${key}/memories`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  updateMemory: (key: string, memId: string, payload: Record<string, unknown>) =>
    request<{ ok: boolean }>(`/api/projects/${key}/memories/${memId}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),
}

/**
 * Connects to Cadence's single per-project SSE stream and invalidates relevant
 * TanStack Query keys immediately whenever state changes (zero polling loops).
 */
export function useProjectEvents(projectKey: string | undefined) {
  const qc = useQueryClient()
  const [connected, setConnected] = useState(false)

  useEffect(() => {
    if (!projectKey) return
    const es = new EventSource(`/api/projects/${projectKey}/events`, { withCredentials: true })

    const refreshIssues = () => {
      void qc.invalidateQueries({ queryKey: ['issues', projectKey] })
      void qc.invalidateQueries({ queryKey: ['dag', projectKey] })
      void qc.invalidateQueries({ queryKey: ['epics', projectKey] })
      void qc.invalidateQueries({ queryKey: ['issue-detail', projectKey] })
    }

    es.addEventListener('connected', () => setConnected(true))
    es.addEventListener('issue.created', refreshIssues)
    es.addEventListener('issue.updated', refreshIssues)
    es.addEventListener('dependency.added', refreshIssues)
    es.addEventListener('comment.created', refreshIssues)
    es.addEventListener('run.queued', () => {
      refreshIssues()
      void qc.invalidateQueries({ queryKey: ['mission-control', projectKey] })
    })
    es.addEventListener('run.started', () => {
      refreshIssues()
      void qc.invalidateQueries({ queryKey: ['active-runs', projectKey] })
      void qc.invalidateQueries({ queryKey: ['mission-control', projectKey] })
    })
    es.addEventListener('run.finished', () => {
      refreshIssues()
      void qc.invalidateQueries({ queryKey: ['active-runs', projectKey] })
      void qc.invalidateQueries({ queryKey: ['mission-control', projectKey] })
    })
    es.addEventListener('epic.decompose.started', (ev: MessageEvent) => {
      refreshIssues()
      void qc.invalidateQueries({ queryKey: ['decompose-runs', projectKey] })
      try {
        window.dispatchEvent(new CustomEvent('cadence:epic-decompose', { detail: { type: 'started', data: JSON.parse(ev.data) } }))
      } catch { /* ignore */ }
    })
    es.addEventListener('epic.decompose.event', () => {
      void qc.invalidateQueries({ queryKey: ['decompose-runs', projectKey] })
    })
    es.addEventListener('epic.decompose.finished', (ev: MessageEvent) => {
      refreshIssues()
      void qc.invalidateQueries({ queryKey: ['epics', projectKey] })
      void qc.invalidateQueries({ queryKey: ['dag', projectKey] })
      void qc.invalidateQueries({ queryKey: ['decompose-runs', projectKey] })
      try {
        window.dispatchEvent(new CustomEvent('cadence:epic-decompose', { detail: { type: 'finished', data: JSON.parse(ev.data) } }))
      } catch { /* ignore */ }
    })
    const refreshArchitect = () => {
      void qc.invalidateQueries({ queryKey: ['architect', projectKey] })
    }
    es.addEventListener('architect.started', refreshArchitect)
    es.addEventListener('architect.event', refreshArchitect)
    es.addEventListener('architect.finished', () => {
      refreshArchitect()
      refreshIssues()
      void qc.invalidateQueries({ queryKey: ['epics', projectKey] })
      void qc.invalidateQueries({ queryKey: ['dag', projectKey] })
    })
    es.addEventListener('architect.cleared', refreshArchitect)
    es.addEventListener('run.event', () => {
      void qc.invalidateQueries({ queryKey: ['run-events', projectKey] })
      void qc.invalidateQueries({ queryKey: ['issue-detail', projectKey] })
      void qc.invalidateQueries({ queryKey: ['mission-control', projectKey] })
    })
    es.addEventListener('budget.alert', refreshIssues)
    es.addEventListener('merge.progress', refreshIssues)
    es.addEventListener('epic.updated', () => {
      void qc.invalidateQueries({ queryKey: ['epics', projectKey] })
    })
    es.addEventListener('epic.created', () => {
      void qc.invalidateQueries({ queryKey: ['epics', projectKey] })
    })
    es.addEventListener('agent.created', () => {
      void qc.invalidateQueries({ queryKey: ['agents', projectKey] })
    })
    es.addEventListener('agent.updated', () => {
      void qc.invalidateQueries({ queryKey: ['agents', projectKey] })
    })
    es.addEventListener('project.updated', () => {
      void qc.invalidateQueries({ queryKey: ['projects'] })
    })
    es.addEventListener('project.synced', () => {
      void qc.invalidateQueries({ queryKey: ['worktrees', projectKey] })
      void qc.invalidateQueries({ queryKey: ['audit', projectKey] })
    })
    es.onerror = () => setConnected(false)

    return () => {
      setConnected(false)
      es.close()
    }
  }, [projectKey, qc])

  return connected
}
