import { useEffect, useRef, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  AlertCircle,
  Bot,
  ChevronDown,
  ChevronRight,
  Coins,
  Link2,
  Loader2,
  MessageSquareCode,
  RotateCcw,
  Send,
  Sparkles,
  Square,
  Terminal,
  Wrench,
} from 'lucide-react'
import { api } from '../api'
import type { ArchitectMessage, LiveStreamItem } from '../types'
import { MarkdownBody } from './Markdown'

const STARTER_PROMPTS = [
  {
    title: 'Inspect Repo Architecture',
    prompt:
      'Inspect this repository and summarize its architecture, tech stack, key packages, and test setup. Do not modify any files.',
  },
  {
    title: 'Plan from requirements.md',
    prompt:
      'Read requirements.md (or README/docs if absent), ask me any clarifying questions, and propose a vertical-slice Epic and story breakdown before creating tickets.',
  },
  {
    title: 'Audit Open Backlog',
    prompt:
      'Call cadence_list_board to review our open issues and Epics. Flag any overly large stories, missing acceptance criteria, or missing dependencies.',
  },
]

function formatTokens(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(2)}M`
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}k`
  return String(n)
}

function streamLineTone(kind: string): string {
  switch (kind) {
    case 'tool_call':
      return 'text-sky-600 dark:text-sky-400'
    case 'tool_result':
      return 'text-emerald-600 dark:text-emerald-400'
    case 'thought':
      return 'text-violet-600 dark:text-violet-400'
    case 'error':
      return 'text-red-600 dark:text-red-400'
    default:
      return 'text-[var(--text-muted)]'
  }
}

export function ArchitectChatView({ projectKey }: { projectKey: string }) {
  const qc = useQueryClient()
  const [draft, setDraft] = useState('')
  const [errMsg, setErrMsg] = useState('')
  const [expandedTools, setExpandedTools] = useState<Record<string, boolean>>({})
  const bottomRef = useRef<HTMLDivElement>(null)

  const stateQuery = useQuery({
    queryKey: ['architect', projectKey],
    queryFn: () => api.getArchitectState(projectKey),
    refetchInterval: (q) => (q.state.data?.active ? 1500 : 10000),
  })

  const state = stateQuery.data
  const messages = state?.messages ?? []
  const active = Boolean(state?.active)
  const activeEvents = state?.active_events ?? []

  useEffect(() => {
    bottomRef.current?.scrollIntoView({ behavior: 'smooth' })
  }, [messages.length, active, activeEvents.length])

  const sendMut = useMutation({
    mutationFn: (text: string) => api.sendArchitectMessage(projectKey, text),
    onMutate: () => setErrMsg(''),
    onSuccess: () => {
      setDraft('')
      void qc.invalidateQueries({ queryKey: ['architect', projectKey] })
    },
    onError: (e: Error) => setErrMsg(e.message),
  })

  const cancelMut = useMutation({
    mutationFn: () => api.cancelArchitectTurn(projectKey),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['architect', projectKey] })
    },
    onError: (e: Error) => setErrMsg(e.message),
  })

  const clearMut = useMutation({
    mutationFn: () => api.clearArchitectThread(projectKey),
    onSuccess: () => {
      setErrMsg('')
      void qc.invalidateQueries({ queryKey: ['architect', projectKey] })
    },
    onError: (e: Error) => setErrMsg(e.message),
  })

  const handleSend = (text?: string) => {
    const body = (text ?? draft).trim()
    if (!body || active || sendMut.isPending) return
    sendMut.mutate(body)
  }

  return (
    <div className="h-full flex flex-col bg-[var(--bg-canvas)]">
      {/* Header */}
      <div className="px-6 py-3.5 border-b border-[var(--border-subtle)] bg-[var(--bg-sidebar)] flex flex-wrap items-center justify-between gap-3 shrink-0">
        <div className="flex items-center gap-3 min-w-0">
          <div className="w-8 h-8 rounded-lg bg-[var(--brand)] text-white inline-flex items-center justify-center shrink-0">
            <MessageSquareCode className="w-4 h-4" />
          </div>
          <div className="min-w-0">
            <div className="flex items-center gap-2 flex-wrap">
              <h1 className="text-sm font-bold text-[var(--text-primary)]">
                Lead Architect Chat
              </h1>
              {state?.agent_name && (
                <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[10px] font-semibold bg-[var(--brand-soft)] text-[var(--brand)]">
                  <Bot className="w-3 h-3" />
                  {state.agent_name}
                  {state.agent_handle ? ` (@${state.agent_handle})` : ''}
                </span>
              )}
              {state?.provider && (
                <span className="font-mono text-[10px] px-1.5 py-0.5 rounded bg-[var(--bg-subtle)] text-[var(--text-muted)]">
                  {state.provider}
                  {state.model ? ` · ${state.model}` : ''}
                </span>
              )}
              {state?.session_id && (
                <span
                  title={`Resuming session ${state.session_id}`}
                  className="inline-flex items-center gap-1 font-mono text-[10px] px-1.5 py-0.5 rounded bg-emerald-50 text-emerald-700 dark:bg-emerald-950/50 dark:text-emerald-300"
                >
                  <Link2 className="w-2.5 h-2.5" />
                  session linked
                </span>
              )}
            </div>
            <p className="text-[11px] text-[var(--text-muted)] truncate">
              Repo-aware planning conversation with full Cadence MCP access to inspect files, brainstorm specs, and create Epics &amp; stories on demand.
            </p>
          </div>
        </div>

        <div className="flex items-center gap-3 text-[11px]">
          {((state?.total_tokens_in ?? 0) + (state?.total_tokens_out ?? 0) > 0 || (state?.total_cost_usd ?? 0) > 0) && (
            <div className="hidden sm:flex items-center gap-2 px-2.5 py-1 rounded border border-[var(--border-subtle)] bg-[var(--bg-card)] text-[var(--text-muted)] font-mono">
              <Terminal className="w-3 h-3" />
              <span>
                {formatTokens((state?.total_tokens_in ?? 0) + (state?.total_tokens_out ?? 0))} tok
              </span>
              {(state?.total_cost_usd ?? 0) > 0 && (
                <>
                  <span>·</span>
                  <span className="inline-flex items-center gap-0.5 text-[var(--text-primary)] font-semibold">
                    <Coins className="w-3 h-3 text-amber-500" />${(state?.total_cost_usd ?? 0).toFixed(4)}
                  </span>
                </>
              )}
            </div>
          )}
          <button
            type="button"
            disabled={clearMut.isPending || (messages.length === 0 && !active)}
            onClick={() => {
              if (messages.length === 0 || window.confirm('Start a fresh Lead Architect thread?')) {
                clearMut.mutate()
              }
            }}
            className="inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-card)] hover:border-[var(--border-strong)] text-xs font-semibold text-[var(--text-secondary)] disabled:opacity-40"
          >
            <RotateCcw className="w-3.5 h-3.5" />
            New Thread
          </button>
        </div>
      </div>

      {/* Error banner */}
      {errMsg && (
        <div className="mx-6 mt-3 flex items-center justify-between gap-2 p-2.5 rounded border border-red-300 dark:border-red-900 bg-red-50 dark:bg-red-950/40 text-red-700 dark:text-red-300 text-xs">
          <div className="flex items-center gap-2">
            <AlertCircle className="w-4 h-4 shrink-0" />
            <span>{errMsg}</span>
          </div>
          <button type="button" onClick={() => setErrMsg('')} className="text-[11px] underline">
            Dismiss
          </button>
        </div>
      )}

      {/* Timeline */}
      <div className="flex-1 overflow-y-auto px-6 py-5">
        <div className="max-w-4xl mx-auto space-y-4">
          {messages.length === 0 && !active ? (
            <div className="py-10 text-center space-y-6">
              <div className="space-y-2">
                <div className="w-12 h-12 mx-auto rounded-xl bg-[var(--brand-soft)] text-[var(--brand)] inline-flex items-center justify-center">
                  <Sparkles className="w-6 h-6" />
                </div>
                <h2 className="text-base font-bold text-[var(--text-primary)]">
                  Plan directly with {state?.agent_name || 'your Lead Architect'}
                </h2>
                <p className="text-xs text-[var(--text-muted)] max-w-lg mx-auto leading-relaxed">
                  Brainstorm architecture, point to <code className="font-mono">requirements.md</code>, ask for codebase audits, or tell the Lead Architect to create Epics, vertical stories, and dependencies directly on your board.
                </p>
              </div>

              <div className="grid grid-cols-1 md:grid-cols-3 gap-3 text-left">
                {STARTER_PROMPTS.map((sp) => (
                  <button
                    key={sp.title}
                    type="button"
                    disabled={sendMut.isPending}
                    onClick={() => handleSend(sp.prompt)}
                    className="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-card)] hover:border-[var(--brand)] hover:shadow-sm p-3.5 transition space-y-1.5"
                  >
                    <div className="text-xs font-bold text-[var(--text-primary)] flex items-center gap-1.5">
                      <Sparkles className="w-3.5 h-3.5 text-[var(--brand)] shrink-0" />
                      {sp.title}
                    </div>
                    <p className="text-[11px] text-[var(--text-muted)] line-clamp-3 leading-relaxed">
                      {sp.prompt}
                    </p>
                  </button>
                ))}
              </div>
            </div>
          ) : (
            messages.map((m) => (
              <MessageBubble
                key={m.id}
                msg={m}
                toolsExpanded={Boolean(expandedTools[m.id])}
                onToggleTools={() =>
                  setExpandedTools((prev) => ({ ...prev, [m.id]: !prev[m.id] }))
                }
              />
            ))
          )}

          {/* Live streaming in-flight turn */}
          {active && (
            <div className="rounded-lg border border-[var(--brand)]/40 bg-[var(--bg-card)] overflow-hidden shadow-xs">
              <div className="px-4 py-2.5 bg-[var(--bg-sidebar)] border-b border-[var(--border-subtle)] flex items-center justify-between gap-2">
                <div className="flex items-center gap-2 text-xs font-bold text-[var(--text-primary)]">
                  <Loader2 className="w-3.5 h-3.5 animate-spin text-[var(--brand)]" />
                  <span>{state?.agent_name || 'Lead Architect'} is thinking...</span>
                  <span className="font-mono text-[10px] text-[var(--text-muted)] font-normal">
                    {activeEvents.length} event{activeEvents.length === 1 ? '' : 's'}
                  </span>
                </div>
                <button
                  type="button"
                  disabled={cancelMut.isPending}
                  onClick={() => cancelMut.mutate()}
                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded text-[11px] font-semibold bg-red-50 text-red-700 border border-red-200 hover:bg-red-100 dark:bg-red-950/50 dark:text-red-300 dark:border-red-900"
                >
                  <Square className="w-3 h-3 fill-current" />
                  Stop
                </button>
              </div>
              <div className="p-3.5 max-h-64 overflow-y-auto font-mono text-[11px] space-y-1 bg-[var(--bg-canvas)]">
                {activeEvents.length === 0 ? (
                  <div className="text-[var(--text-muted)]">Starting CLI session inside repository...</div>
                ) : (
                  activeEvents.slice(-30).map((ev: LiveStreamItem) => (
                    <div key={ev.seq} className="flex items-start gap-2 leading-relaxed">
                      <span className={`shrink-0 uppercase text-[10px] font-bold w-20 truncate ${streamLineTone(ev.kind)}`}>
                        {ev.tool_name || ev.kind}
                      </span>
                      <span className="text-[var(--text-secondary)] break-words min-w-0">
                        {ev.tool_input || ev.text || '...'}
                      </span>
                    </div>
                  ))
                )}
              </div>
            </div>
          )}

          <div ref={bottomRef} />
        </div>
      </div>

      {/* Composer */}
      <div className="px-6 py-3.5 border-t border-[var(--border-subtle)] bg-[var(--bg-sidebar)] shrink-0">
        <form
          onSubmit={(e) => {
            e.preventDefault()
            handleSend()
          }}
          className="max-w-4xl mx-auto flex items-end gap-2.5"
        >
          <textarea
            id="architect-chat-input"
            name="architect_message"
            rows={2}
            value={draft}
            disabled={active || sendMut.isPending}
            onChange={(e) => setDraft(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && !e.shiftKey) {
                e.preventDefault()
                handleSend()
              }
            }}
            placeholder={
              active
                ? `${state?.agent_name || 'Lead Architect'} is working... click Stop to interrupt`
                : `Message ${state?.agent_name || 'Lead Architect'} (Enter to send, Shift+Enter for newline)...`
            }
            className="flex-1 resize-none text-xs px-3 py-2 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-canvas)] text-[var(--text-primary)] focus:border-[var(--brand)] focus:outline-none disabled:opacity-60"
          />
          {active ? (
            <button
              type="button"
              disabled={cancelMut.isPending}
              onClick={() => cancelMut.mutate()}
              className="inline-flex items-center gap-1.5 px-4 py-2.5 rounded-md bg-red-600 text-white text-xs font-semibold hover:bg-red-700 shrink-0"
            >
              <Square className="w-3.5 h-3.5 fill-current" />
              Stop
            </button>
          ) : (
            <button
              type="submit"
              disabled={!draft.trim() || sendMut.isPending}
              className="inline-flex items-center gap-1.5 px-4 py-2.5 rounded-md bg-[var(--brand)] text-white text-xs font-semibold hover:bg-[var(--brand-hover)] disabled:opacity-40 shrink-0"
            >
              {sendMut.isPending ? (
                <Loader2 className="w-3.5 h-3.5 animate-spin" />
              ) : (
                <Send className="w-3.5 h-3.5" />
              )}
              Send
            </button>
          )}
        </form>
      </div>
    </div>
  )
}

function MessageBubble({
  msg,
  toolsExpanded,
  onToggleTools,
}: {
  msg: ArchitectMessage
  toolsExpanded: boolean
  onToggleTools: () => void
}) {
  const isUser = msg.role === 'user'
  const toolCalls = msg.tool_calls ?? []
  const totalTok = (msg.tokens_in ?? 0) + (msg.tokens_out ?? 0)

  if (isUser) {
    return (
      <div className="flex justify-end">
        <div className="max-w-2xl rounded-lg px-4 py-3 bg-[var(--brand)] text-white text-xs shadow-xs space-y-1">
          <div className="text-[10px] font-bold opacity-80">{msg.author_name || 'You'}</div>
          <div className="whitespace-pre-wrap leading-relaxed">{msg.content}</div>
        </div>
      </div>
    )
  }

  return (
    <div className="flex justify-start">
      <div
        className={`w-full max-w-3xl rounded-lg border p-4 space-y-2.5 bg-[var(--bg-card)] ${
          msg.status === 'failed'
            ? 'border-red-300 dark:border-red-900'
            : 'border-[var(--border-subtle)]'
        }`}
      >
        <div className="flex items-center justify-between gap-2 text-[11px]">
          <div className="flex items-center gap-2 font-bold text-[var(--text-primary)]">
            <Bot className="w-3.5 h-3.5 text-[var(--brand)]" />
            <span>{msg.author_name || 'Lead Architect'}</span>
            {msg.provider && (
              <span className="font-mono text-[10px] font-normal text-[var(--text-muted)]">
                {msg.provider}
                {msg.model ? ` · ${msg.model}` : ''}
              </span>
            )}
          </div>
          {msg.status !== 'done' && (
            <span
              className={`px-1.5 py-0.5 rounded text-[10px] font-bold uppercase ${
                msg.status === 'failed'
                  ? 'bg-red-100 text-red-700 dark:bg-red-950 dark:text-red-300'
                  : 'bg-slate-100 text-slate-600 dark:bg-slate-800 dark:text-slate-300'
              }`}
            >
              {msg.status}
            </span>
          )}
        </div>

        {toolCalls.length > 0 && (
          <div className="rounded border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/50">
            <button
              type="button"
              onClick={onToggleTools}
              className="w-full px-2.5 py-1.5 flex items-center justify-between text-[11px] font-semibold text-[var(--text-secondary)] hover:text-[var(--text-primary)]"
            >
              <span className="inline-flex items-center gap-1.5">
                <Wrench className="w-3 h-3 text-[var(--brand)]" />
                Used {toolCalls.length} tool{toolCalls.length === 1 ? '' : 's'}
              </span>
              {toolsExpanded ? <ChevronDown className="w-3.5 h-3.5" /> : <ChevronRight className="w-3.5 h-3.5" />}
            </button>
            {toolsExpanded && (
              <div className="px-2.5 pb-2 space-y-1 font-mono text-[10px] border-t border-[var(--border-subtle)] pt-1.5 max-h-48 overflow-y-auto">
                {toolCalls.map((tc, i) => (
                  <div key={i} className="flex items-start gap-2">
                    <span className="text-sky-600 dark:text-sky-400 font-bold shrink-0">{tc.name}</span>
                    {tc.input && <span className="text-[var(--text-muted)] truncate">{tc.input}</span>}
                  </div>
                ))}
              </div>
            )}
          </div>
        )}

        <div className="text-xs text-[var(--text-primary)] leading-relaxed">
          <MarkdownBody text={msg.content} />
        </div>

        {(totalTok > 0 || (msg.cost_usd ?? 0) > 0) && (
          <div className="pt-2 border-t border-[var(--border-subtle)] flex items-center gap-3 text-[10px] font-mono text-[var(--text-muted)]">
            <span>
              {formatTokens(msg.tokens_in ?? 0)} in / {formatTokens(msg.tokens_out ?? 0)} out
            </span>
            {(msg.cache_read_tokens ?? 0) > 0 && (
              <span className="text-emerald-600 dark:text-emerald-400">
                {formatTokens(msg.cache_read_tokens ?? 0)} cached
              </span>
            )}
            {(msg.cost_usd ?? 0) > 0 && <span>${(msg.cost_usd ?? 0).toFixed(4)}</span>}
          </div>
        )}
      </div>
    </div>
  )
}
