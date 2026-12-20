import {
  AlertTriangle,
  ArrowDown,
  ArrowUp,
  Bookmark,
  Bug,
  CheckSquare,
  ChevronDown,
  ChevronUp,
  Equal,
  GitMerge,
  Layers,
  Zap,
} from 'lucide-react'
import type { Agent, IssueStatus, IssueType, MergeState, Priority } from '../types'

export function IssueTypeIcon({ type, className = 'w-4 h-4' }: { type: IssueType; className?: string }) {
  switch (type) {
    case 'story':
      return (
        <span title="Story" className="inline-flex items-center justify-center w-4 h-4 rounded-[3px] bg-emerald-600 text-white shrink-0">
          <Bookmark className="w-2.5 h-2.5 fill-current" />
        </span>
      )
    case 'bug':
      return (
        <span title="Bug" className="inline-flex items-center justify-center w-4 h-4 rounded-[3px] bg-red-600 text-white shrink-0">
          <Bug className="w-2.5 h-2.5" />
        </span>
      )
    case 'spike':
      return (
        <span title="Spike" className="inline-flex items-center justify-center w-4 h-4 rounded-[3px] bg-purple-600 text-white shrink-0">
          <Zap className="w-2.5 h-2.5 fill-current" />
        </span>
      )
    case 'subtask':
      return (
        <span title="Subtask" className="inline-flex items-center justify-center w-4 h-4 rounded-[3px] bg-sky-600 text-white shrink-0">
          <Layers className="w-2.5 h-2.5" />
        </span>
      )
    default:
      return (
        <span title="Task" className={`inline-flex items-center justify-center w-4 h-4 rounded-[3px] bg-blue-600 text-white shrink-0 ${className}`}>
          <CheckSquare className="w-2.5 h-2.5" />
        </span>
      )
  }
}

export function PriorityIcon({ priority }: { priority: Priority }) {
  switch (priority) {
    case 'highest':
      return (
        <span title="Highest priority" className="inline-flex shrink-0">
          <ArrowUp className="w-3.5 h-3.5 text-red-600 dark:text-red-400 stroke-[2.5]" />
        </span>
      )
    case 'high':
      return (
        <span title="High priority" className="inline-flex shrink-0">
          <ChevronUp className="w-4 h-4 text-orange-600 dark:text-orange-400 stroke-[2.5]" />
        </span>
      )
    case 'low':
      return (
        <span title="Low priority" className="inline-flex shrink-0">
          <ChevronDown className="w-4 h-4 text-blue-600 dark:text-blue-400 stroke-[2.5]" />
        </span>
      )
    case 'lowest':
      return (
        <span title="Lowest priority" className="inline-flex shrink-0">
          <ArrowDown className="w-3.5 h-3.5 text-slate-400 stroke-[2.5]" />
        </span>
      )
    default:
      return (
        <span title="Medium priority" className="inline-flex shrink-0">
          <Equal className="w-3.5 h-3.5 text-amber-500 stroke-[2.5]" />
        </span>
      )
  }
}

export const STATUS_META: Record<IssueStatus, { label: string; badge: string }> = {
  backlog: {
    label: 'BACKLOG',
    badge: 'bg-slate-200/80 text-slate-700 dark:bg-slate-700/70 dark:text-slate-200',
  },
  todo: {
    label: 'TO DO',
    badge: 'bg-slate-200 text-slate-800 dark:bg-slate-700 dark:text-slate-100',
  },
  in_progress: {
    label: 'IN PROGRESS',
    badge: 'bg-blue-100 text-blue-800 dark:bg-blue-950 dark:text-blue-300',
  },
  in_review: {
    label: 'IN REVIEW',
    badge: 'bg-purple-100 text-purple-800 dark:bg-purple-950 dark:text-purple-300',
  },
  approved: {
    label: 'APPROVED',
    badge: 'bg-teal-100 text-teal-800 dark:bg-teal-950 dark:text-teal-300',
  },
  merging: {
    label: 'MERGING',
    badge: 'bg-indigo-100 text-indigo-800 dark:bg-indigo-950 dark:text-indigo-300',
  },
  done: {
    label: 'DONE',
    badge: 'bg-emerald-100 text-emerald-800 dark:bg-emerald-950 dark:text-emerald-300',
  },
  escalated: {
    label: 'ESCALATED',
    badge: 'bg-red-100 text-red-800 dark:bg-red-950 dark:text-red-300',
  },
  canceled: {
    label: 'CANCELED',
    badge: 'bg-slate-100 text-slate-500 line-through dark:bg-slate-800 dark:text-slate-400',
  },
}

export function StatusLozenge({ status }: { status: IssueStatus }) {
  const m = STATUS_META[status] ?? STATUS_META.todo
  return (
    <span className={`inline-flex items-center px-1.5 py-0.5 rounded-[3px] text-[10px] font-bold tracking-wider uppercase whitespace-nowrap ${m.badge}`}>
      {m.label}
    </span>
  )
}

export function MergeBadge({ state, sha }: { state: MergeState; sha?: string }) {
  if (state === 'none') return null
  const styles: Record<Exclude<MergeState, 'none'>, string> = {
    queued: 'bg-sky-100 text-sky-800 dark:bg-sky-950 dark:text-sky-300',
    merging: 'bg-indigo-100 text-indigo-800 dark:bg-indigo-950 dark:text-indigo-300 animate-pulse',
    merged: 'bg-emerald-100 text-emerald-800 dark:bg-emerald-950 dark:text-emerald-300',
    failed: 'bg-red-100 text-red-800 dark:bg-red-950 dark:text-red-300',
  }
  return (
    <span className={`inline-flex items-center gap-1 px-1.5 py-0.5 rounded text-[10px] font-semibold ${styles[state]}`}>
      <GitMerge className="w-3 h-3" />
      {state === 'merged' && sha ? sha.slice(0, 7) : state}
    </span>
  )
}

export function AgentAvatar({ agent, size = 'sm' }: { agent?: Agent; size?: 'xs' | 'sm' | 'md' }) {
  const dims = size === 'xs' ? 'w-5 h-5 text-[9px]' : size === 'md' ? 'w-8 h-8 text-xs' : 'w-6 h-6 text-[10px]'
  if (!agent) {
    return (
      <span
        title="Unassigned"
        className={`${dims} rounded-full bg-slate-200 dark:bg-slate-700 text-slate-500 dark:text-slate-300 inline-flex items-center justify-center font-semibold shrink-0`}
      >
        ?
      </span>
    )
  }
  const cleanName = agent.name.replace(/\([^)]*\)/g, '').trim()
  const words = cleanName
    .split(/\s+/)
    .map((w) => w.replace(/[^A-Za-z0-9]/g, ''))
    .filter(Boolean)
  const initials =
    words.length >= 2
      ? (words[0][0] + words[1][0]).toUpperCase()
      : (words[0] || agent.handle || 'AG').slice(0, 2).toUpperCase()
  const dotColor =
    agent.status === 'working'
      ? 'bg-emerald-500'
      : agent.status === 'blocked'
        ? 'bg-red-500'
        : 'bg-slate-400'
  return (
    <span
      title={`${agent.name} (@${agent.handle} · ${agent.provider})`}
      className="relative inline-flex shrink-0"
    >
      <span
        style={{ backgroundColor: agent.avatar_color || '#0052CC' }}
        className={`${dims} rounded-full text-white inline-flex items-center justify-center font-bold tracking-tight`}
      >
        {initials}
      </span>
      <span className={`absolute -bottom-0.5 -right-0.5 w-2 h-2 rounded-full ring-2 ring-[var(--bg-card)] ${dotColor}`} />
    </span>
  )
}

export function NeedsHumanPill({ reason }: { reason?: string }) {
  return (
    <span
      title={reason || 'Needs human attention'}
      className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded bg-amber-100 text-amber-900 dark:bg-amber-950 dark:text-amber-300 text-[10px] font-semibold"
    >
      <AlertTriangle className="w-3 h-3" />
      Needs You
    </span>
  )
}
