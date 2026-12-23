export type IssueStatus =
  | 'backlog'
  | 'todo'
  | 'in_progress'
  | 'in_review'
  | 'approved'
  | 'merging'
  | 'done'
  | 'escalated'
  | 'canceled'

export type MergeState = 'none' | 'queued' | 'merging' | 'merged' | 'failed'
export type IssueType = 'story' | 'task' | 'bug' | 'spike' | 'subtask'
export type Priority = 'highest' | 'high' | 'medium' | 'low' | 'lowest'
export type Discipline =
  | 'general'
  | 'backend'
  | 'frontend'
  | 'fullstack'
  | 'devops'
  | 'data'
  | 'qa'
  | 'security'
  | 'docs'
export type AgentRole = 'lead' | 'developer' | 'reviewer'
export type AutonomyMode = 'manual' | 'risk_gated' | 'full_auto'

export interface User {
  id: string
  username: string
  display_name: string
  email: string
  avatar_initials: string
  role: string
  created_at?: string
}

export interface UserInvite {
  id: string
  email: string
  role: string
  created_by_user_id: string
  expires_at: string
  used_at: string
  used_by_user_id: string
  created_at: string
}

export interface AgentRuntimeStatus {
  id: string
  name: string
  description: string
  binary: string
  npm_package?: string
  installable: boolean
  required_env_vars: string[]
  any_env_var: boolean
  docs_hint: string
  installed: boolean
  install_source?: 'managed' | 'path' | ''
  binary_path?: string
  auth_ready: boolean
  auth_source: 'env' | 'vault' | 'local_auth' | 'missing'
}

export interface ProviderKeyStatus {
  env_var: string
  label: string
  hint: string
  source: 'env' | 'vault' | 'missing'
  configured: boolean
  updated_at?: string
}

export interface LanguageToolchainStatus {
  id: string
  name: string
  description: string
  binary: string
  mise_tool: string
  default_version: string
  installed: boolean
  install_source?: 'managed' | 'path' | ''
  installed_version?: string
  binary_path?: string
}

export interface AgentRuntimesReport {
  tools_dir: string
  npm_available: boolean
  mise_dir: string
  mise_available: boolean
  runtimes: AgentRuntimeStatus[]
  toolchains: LanguageToolchainStatus[]
  provider_keys: ProviderKeyStatus[]
}

export interface Project {
  id: string
  key: string
  slug: string
  name: string
  description: string
  root_dir: string
  default_branch: string
  stack: string[]
  repo_url: string
  git_username: string
  has_git_credential: boolean
  allowed_hosts: string[]
  autonomy_mode: AutonomyMode
  max_concurrent_runs: number
  max_rework_rounds: number
  max_heal_attempts: number
  protected_globs: string[]
  test_command: string
  preview_command: string
  pre_qa_gate_enabled: boolean
  github_sync_enabled: boolean
  github_sync_label: string
  github_last_synced_at: string
  webhook_url: string
  has_webhook_secret: boolean
  webhook_events: string[]
  budget_limit_usd: number
  default_issue_budget_usd: number
  created_at: string
  updated_at: string
}

export interface SyncResult {
  branch: string
  head_sha: string
  fast_forwarded: boolean
  synced_at: string
}

export interface SyncGitHubResult {
  imported_issues: number
  skipped_existing: number
  imported_reviews: number
  woken_agents: number
  synced_at: string
  notes?: string[]
}

export interface Epic {
  id: string
  project_id: string
  number: number
  key: string
  title: string
  description: string
  color: string
  status: string
  integration_branch: string
  pr_number: number
  pr_url: string
  pr_state: string
  finalized_at: string
  finalize_error: string
  total_issues: number
  done_issues: number
  created_at: string
  updated_at: string
}

export interface Agent {
  id: string
  project_id: string
  name: string
  handle: string
  provider: string
  model: string
  cli_command: string
  role: AgentRole
  discipline: Discipline
  effort_tier: string
  avatar_color: string
  system_prompt: string
  status: 'idle' | 'working' | 'blocked' | 'paused'
  enabled: boolean
  created_at: string
  updated_at: string
}

export interface AgentPreset {
  slug: string
  name: string
  handle: string
  provider: string
  model: string
  cli_command: string
  role: AgentRole
  discipline: Discipline
  effort_tier: string
  avatar_color: string
  description: string
  system_prompt: string
}

export interface AcceptanceCriterion {
  id: string
  text: string
  done: boolean
}

export interface Issue {
  id: string
  project_id: string
  project_key: string
  key: string
  epic_id?: string
  parent_issue_id?: string
  number: number
  issue_type: IssueType
  title: string
  description: string
  acceptance_criteria: AcceptanceCriterion[]
  rank: number
  discipline: Discipline
  story_points: number
  priority: Priority
  labels: string[]
  status: IssueStatus
  merge_state: MergeState
  merged_sha: string
  ready: boolean
  assigned_agent_id?: string
  recommended_agent_id?: string
  assigned_by: string
  branch_name: string
  worktree_path: string
  shape_key: string
  review_rounds: number
  heal_attempts: number
  needs_human: boolean
  human_reason: string
  budget_usd: number
  cost_usd: number
  tokens_in: number
  tokens_out: number
  github_issue_number?: number
  github_issue_url?: string
  created_at: string
  updated_at: string
  completed_at?: string
}

export interface IssueDependency {
  issue_id: string
  depends_on_issue_id: string
  project_id: string
  link_type: 'blocks' | 'relates_to'
  created_at: string
}

export interface IssueComment {
  id: string
  project_id: string
  issue_id: string
  author_name: string
  author_kind: 'user' | 'agent' | 'system'
  author_color?: string
  kind: 'comment' | 'directive' | 'handoff' | 'qa_verdict' | 'system' | 'escalation'
  body: string
  mentions: string[]
  file_path?: string
  line_number?: number
  created_at: string
}

export interface IssueHistory {
  id: string
  actor_name: string
  field: string
  old_value: string
  new_value: string
  created_at: string
}

export interface AgentRun {
  id: string
  issue_id: string
  agent_id?: string
  agent_name?: string
  kind: string
  status: string
  provider: string
  model: string
  cli_session_id?: string
  worktree_path?: string
  prompt_summary: string
  exit_code: number
  error_summary?: string
  tokens_in: number
  tokens_out: number
  cost_usd: number
  started_at: string
  heartbeat_at: string
  finished_at?: string
}

export interface RunEvent {
  id: number
  run_id: string
  seq: number
  kind: string
  payload: Record<string, unknown>
  created_at: string
}

export interface MissionRun extends AgentRun {
  issue_key: string
  issue_title: string
  issue_status: string
  agent_handle: string
  agent_avatar_color: string
  agent_role: string
  events?: RunEvent[]
}

export interface MissionControlSnapshot {
  active_runs: MissionRun[]
  queued_runs: MissionRun[]
  recent_runs: MissionRun[]
  total_spend_usd: number
  budget_limit_usd: number
  total_tokens_in: number
  total_tokens_out: number
  max_concurrent_runs: number
}

export interface LiveStreamItem {
  seq: number
  kind: string
  text?: string
  tool_name?: string
  tool_input?: string
  timestamp: string
}

export interface EpicDecomposeRun {
  epic_id: string
  epic_key: string
  epic_title: string
  project_id: string
  agent_name: string
  agent_handle: string
  provider: string
  model: string
  status: 'running' | 'succeeded' | 'failed' | 'canceled'
  tokens_in: number
  tokens_out: number
  cache_read_tokens: number
  cost_usd: number
  exit_code: number
  error?: string
  started_at: string
  finished_at?: string
  events: LiveStreamItem[]
}

export interface ArchitectToolCall {
  name: string
  input?: string
}

export interface ArchitectMessage {
  id: string
  project_id: string
  role: 'user' | 'assistant' | 'system'
  author_name: string
  content: string
  provider?: string
  model?: string
  cli_session_id?: string
  tokens_in?: number
  tokens_out?: number
  cache_read_tokens?: number
  cost_usd?: number
  tool_calls?: ArchitectToolCall[]
  status: 'running' | 'done' | 'failed' | 'canceled'
  created_at: string
}

export interface ArchitectState {
  agent_name: string
  agent_handle: string
  provider: string
  model: string
  active: boolean
  active_started_at?: string
  active_events: LiveStreamItem[]
  session_id?: string
  messages: ArchitectMessage[]
  total_tokens_in: number
  total_tokens_out: number
  total_cost_usd: number
}

export interface IssueDetailBundle {
  issue: Issue
  comments: IssueComment[]
  history: IssueHistory[]
  runs: AgentRun[]
  blocked_by: IssueDependency[]
  blocks: IssueDependency[]
}

export interface DAGNode {
  issue: Issue
  column: number
  row: number
  downstream_count: number
}

export interface ProjectDAG {
  nodes: DAGNode[]
  edges: IssueDependency[]
}

export interface WorktreeInfo {
  path: string
  branch: string
  head_sha: string
  dirty: boolean
  prunable: boolean
}

export interface AuditEvent {
  id: string
  project_id?: string
  actor_type: string
  actor_id: string
  action: string
  host: string
  result: string
  reason: string
  created_at: string
}

export interface DiffLine {
  type: 'hunk' | 'add' | 'del' | 'context'
  old_line?: number
  new_line?: number
  content: string
}

export interface DiffFile {
  path: string
  additions: number
  deletions: number
  lines: DiffLine[]
}

export interface PreviewInstance {
  issue_key?: string
  port?: number
  proxy_path?: string
  direct_url?: string
  status: 'starting' | 'running' | 'failed' | 'stopped'
  error?: string
  started_at?: string
}

export interface PreviewAnnotation {
  id: string
  project_id: string
  issue_id: string
  viewport: 'desktop' | 'tablet' | 'mobile'
  x_pct: number
  y_pct: number
  url_path: string
  selector: string
  note: string
  resolved: boolean
  created_at: string
}

export interface BucketStats {
  key: string
  provider?: string
  discipline?: string
  shape_key?: string
  total: number
  done: number
  first_pass_clean: number
  clean_rate: number
  trusted: boolean
  total_cost_usd: number
  avg_cost_usd: number
  avg_review_rounds: number
  avg_heal_attempts: number
  friction_note?: string
}

export interface IntelligenceReport {
  min_trusted_samples: number
  total_outcomes: number
  total_done: number
  first_pass_clean: number
  overall_clean_rate: number
  total_cost_usd: number
  cost_per_clean_story: number
  by_provider_discipline: BucketStats[]
  by_provider: BucketStats[]
  by_shape: BucketStats[]
}

export interface EngineeringMemory {
  id: string
  project_id?: string
  scope: 'project' | 'global'
  source_kind: string
  category: string
  file_pattern: string
  error_evidence: string
  lesson: string
  effective: boolean
  created_at: string
}
