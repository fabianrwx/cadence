import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  AlertTriangle,
  Archive,
  BarChart3,
  BookOpen,
  DollarSign,
  Globe,
  Plus,
  Sparkles,
  TrendingUp,
} from 'lucide-react'
import { api } from '../api'

export function InsightsView({ projectKey }: { projectKey: string }) {
  const qc = useQueryClient()
  const [showNewMem, setShowNewMem] = useState(false)
  const [category, setCategory] = useState('architecture')
  const [filePattern, setFilePattern] = useState('')
  const [lesson, setLesson] = useState('')

  const insightsQuery = useQuery({
    queryKey: ['insights', projectKey],
    queryFn: () => api.getInsights(projectKey),
  })

  const addMemMut = useMutation({
    mutationFn: () =>
      api.createMemory(projectKey, {
        category,
        file_pattern: filePattern,
        lesson,
      }),
    onSuccess: () => {
      setLesson('')
      setFilePattern('')
      setShowNewMem(false)
      void qc.invalidateQueries({ queryKey: ['insights', projectKey] })
    },
  })

  const updateMemMut = useMutation({
    mutationFn: ({ id, payload }: { id: string; payload: Record<string, unknown> }) =>
      api.updateMemory(projectKey, id, payload),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ['insights', projectKey] }),
  })

  if (insightsQuery.isLoading || !insightsQuery.data) {
    return <div className="p-6 text-xs text-[var(--text-muted)]">Loading Fleet Intelligence...</div>
  }

  const { report, memories } = insightsQuery.data
  const cleanPct = Math.round(report.overall_clean_rate * 100)

  return (
    <div className="p-6 space-y-6 overflow-y-auto h-full max-w-6xl">
      <div>
        <h1 className="text-lg font-bold text-[var(--text-primary)]">Fleet Intelligence & Engineering Memory</h1>
        <p className="text-xs text-[var(--text-muted)]">
          Real delivery telemetry measured by <strong>first-pass clean rate</strong> (zero QA rejections, zero merge heals), real runner spend, story-shape friction, and recurrence-pruned lessons.
        </p>
      </div>

      {/* KPI Cards */}
      <div className="grid grid-cols-2 lg:grid-cols-4 gap-4">
        <KpiCard
          icon={TrendingUp}
          label="First-Pass Clean Rate"
          value={report.total_outcomes > 0 ? `${cleanPct}%` : '—'}
          sub={`${report.first_pass_clean} / ${report.total_outcomes} outcomes`}
        />
        <KpiCard
          icon={BarChart3}
          label="Completed Stories"
          value={String(report.total_done)}
          sub={`Trust floor: N ≥ ${report.min_trusted_samples}`}
        />
        <KpiCard
          icon={DollarSign}
          label="Total Real Spend"
          value={`$${report.total_cost_usd.toFixed(2)}`}
          sub={
            report.first_pass_clean > 0
              ? `$${report.cost_per_clean_story.toFixed(2)} / clean story`
              : 'No clean merges yet'
          }
        />
        <KpiCard
          icon={BookOpen}
          label="Active Lessons"
          value={String(memories.length)}
          sub={`${memories.filter((m) => m.scope === 'global').length} globally promoted`}
        />
      </div>

      {/* Provider x Discipline Table */}
      <section className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] overflow-hidden">
        <div className="px-4 py-3 border-b border-[var(--border-subtle)] bg-[var(--bg-sidebar)] flex items-center justify-between">
          <h2 className="text-xs font-bold uppercase tracking-wider text-[var(--text-secondary)]">
            Provider × Discipline Clean Rate
          </h2>
          <span className="text-[11px] text-[var(--text-muted)]">
            Learned routing activates once a bucket reaches N ≥ {report.min_trusted_samples}
          </span>
        </div>

        {report.by_provider_discipline.length === 0 ? (
          <div className="p-8 text-center text-xs text-[var(--text-muted)]">
            No terminal story outcomes yet. Complete stories through the Merge Queue to populate real routing intelligence.
          </div>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-xs text-left">
              <thead className="border-b border-[var(--border-subtle)] text-[10px] uppercase tracking-wider text-[var(--text-muted)] bg-[var(--bg-subtle)]/50">
                <tr>
                  <th className="px-4 py-2.5">Provider / Discipline</th>
                  <th className="px-4 py-2.5">Samples</th>
                  <th className="px-4 py-2.5">First-Pass Clean Rate</th>
                  <th className="px-4 py-2.5">Avg Rework</th>
                  <th className="px-4 py-2.5">Avg Cost</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-[var(--border-subtle)]">
                {report.by_provider_discipline.map((b) => {
                  const pct = Math.round(b.clean_rate * 100)
                  return (
                    <tr key={b.key}>
                      <td className="px-4 py-2.5 font-mono font-semibold text-[var(--text-primary)]">{b.key}</td>
                      <td className="px-4 py-2.5">
                        <span className="font-mono">{b.total}</span>{' '}
                        {!b.trusted && (
                          <span className="ml-1 px-1.5 py-0.5 rounded bg-amber-100 text-amber-800 dark:bg-amber-950 dark:text-amber-300 text-[10px] font-semibold">
                            Low N
                          </span>
                        )}
                      </td>
                      <td className="px-4 py-2.5">
                        <div className="flex items-center gap-2">
                          <div className="w-24 h-1.5 rounded-full bg-[var(--bg-subtle)] overflow-hidden">
                            <div
                              className={`h-full rounded-full ${pct >= 75 ? 'bg-emerald-500' : pct >= 50 ? 'bg-amber-500' : 'bg-red-500'}`}
                              style={{ width: `${pct}%` }}
                            />
                          </div>
                          <span className="font-mono font-semibold">{pct}%</span>
                        </div>
                      </td>
                      <td className="px-4 py-2.5 font-mono text-[var(--text-secondary)]">
                        {b.avg_review_rounds.toFixed(1)} QA · {b.avg_heal_attempts.toFixed(1)} heal
                      </td>
                      <td className="px-4 py-2.5 font-mono text-[var(--text-secondary)]">
                        ${b.avg_cost_usd.toFixed(2)}
                      </td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        )}
      </section>

      {/* Story Shape Friction Digest */}
      {report.by_shape.length > 0 && (
        <section className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] overflow-hidden">
          <div className="px-4 py-3 border-b border-[var(--border-subtle)] bg-[var(--bg-sidebar)]">
            <h2 className="text-xs font-bold uppercase tracking-wider text-[var(--text-secondary)]">
              Story Shape Friction Digest
            </h2>
          </div>
          <div className="divide-y divide-[var(--border-subtle)]">
            {report.by_shape.map((s) => (
              <div key={s.key} className="px-4 py-3 flex items-center justify-between gap-4 text-xs">
                <div className="space-y-0.5">
                  <div className="flex items-center gap-2">
                    <span className="font-mono font-bold text-[var(--text-primary)]">{s.shape_key}</span>
                    <span className="text-[11px] text-[var(--text-muted)]">
                      ({s.total} {s.total === 1 ? 'story' : 'stories'})
                    </span>
                  </div>
                  {s.friction_note && (
                    <div className="inline-flex items-center gap-1.5 text-amber-700 dark:text-amber-300 text-[11px]">
                      <AlertTriangle className="w-3.5 h-3.5 shrink-0" />
                      {s.friction_note}
                    </div>
                  )}
                </div>
                <span className="font-mono font-bold text-[var(--text-primary)]">
                  {Math.round(s.clean_rate * 100)}% clean
                </span>
              </div>
            ))}
          </div>
        </section>
      )}

      {/* Recurrence-Pruned Engineering Memory Fabric */}
      <section className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] overflow-hidden">
        <div className="px-4 py-3 border-b border-[var(--border-subtle)] bg-[var(--bg-sidebar)] flex items-center justify-between">
          <div>
            <h2 className="text-xs font-bold uppercase tracking-wider text-[var(--text-secondary)]">
              Living Engineering Memory Fabric
            </h2>
            <p className="text-[11px] text-[var(--text-muted)]">
              Automatically injected into agent briefings and MCP reads. Recurring failures supersede older lessons in the same category.
            </p>
          </div>
          <button
            onClick={() => setShowNewMem((v) => !v)}
            className="inline-flex items-center gap-1 px-3 py-1.5 rounded text-xs font-semibold bg-[var(--brand)] text-white hover:bg-[var(--brand-hover)]"
          >
            <Plus className="w-3.5 h-3.5" /> Record Lesson
          </button>
        </div>

        {showNewMem && (
          <form
            onSubmit={(e) => {
              e.preventDefault()
              if (lesson.trim()) addMemMut.mutate()
            }}
            className="p-4 border-b border-[var(--border-subtle)] bg-[var(--bg-subtle)]/40 space-y-3 text-xs"
          >
            <div className="grid grid-cols-2 gap-3">
              <input
                value={category}
                onChange={(e) => setCategory(e.target.value)}
                placeholder="Category (e.g., security, git, migrations)"
                className="px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]"
              />
              <input
                value={filePattern}
                onChange={(e) => setFilePattern(e.target.value)}
                placeholder="File/area (e.g., internal/api/)"
                className="px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)] font-mono"
              />
            </div>
            <textarea
              rows={2}
              required
              value={lesson}
              onChange={(e) => setLesson(e.target.value)}
              placeholder="Actionable engineering rule every agent should apply..."
              className="w-full px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]"
            />
            <div className="flex justify-end gap-2">
              <button type="button" onClick={() => setShowNewMem(false)} className="px-3 py-1 rounded hover:bg-[var(--bg-subtle)]">
                Cancel
              </button>
              <button type="submit" className="px-3 py-1 rounded bg-[var(--brand)] text-white font-semibold">
                Save Lesson
              </button>
            </div>
          </form>
        )}

        {memories.length === 0 ? (
          <div className="p-8 text-center text-xs text-[var(--text-muted)]">
            No active engineering memories yet.
          </div>
        ) : (
          <div className="divide-y divide-[var(--border-subtle)]">
            {memories.map((m) => (
              <div key={m.id} className="p-4 flex items-start justify-between gap-4 text-xs">
                <div className="space-y-1 min-w-0">
                  <div className="flex items-center gap-1.5 flex-wrap">
                    <span
                      className={`inline-flex items-center gap-1 px-1.5 py-0.5 rounded text-[10px] font-bold uppercase ${
                        m.scope === 'global'
                          ? 'bg-purple-100 text-purple-800 dark:bg-purple-950 dark:text-purple-300'
                          : 'bg-blue-100 text-blue-800 dark:bg-blue-950 dark:text-blue-300'
                      }`}
                    >
                      {m.scope === 'global' ? <Globe className="w-3 h-3" /> : <Sparkles className="w-3 h-3" />}
                      {m.scope}
                    </span>
                    <span className="px-1.5 py-0.5 rounded bg-[var(--bg-subtle)] font-mono text-[10px] font-bold uppercase">
                      {m.category}
                    </span>
                    {m.file_pattern && (
                      <span className="font-mono text-[11px] text-[var(--text-muted)]">{m.file_pattern}</span>
                    )}
                    <span className="text-[10px] text-[var(--text-muted)]">via {m.source_kind}</span>
                  </div>
                  <p className="text-[var(--text-primary)] font-medium leading-relaxed">{m.lesson}</p>
                  {m.error_evidence && (
                    <p className="text-[11px] font-mono text-[var(--text-muted)] truncate">
                      Evidence: {m.error_evidence}
                    </p>
                  )}
                </div>

                <div className="flex items-center gap-1.5 shrink-0">
                  {m.scope !== 'global' && (
                    <button
                      onClick={() => updateMemMut.mutate({ id: m.id, payload: { promote_global: true } })}
                      className="inline-flex items-center gap-1 px-2 py-1 rounded border border-[var(--border-subtle)] hover:border-[var(--brand)] text-[11px]"
                    >
                      <Globe className="w-3 h-3" /> Promote Global
                    </button>
                  )}
                  <button
                    onClick={() => updateMemMut.mutate({ id: m.id, payload: { effective: false } })}
                    title="Archive / mark ineffective"
                    className="inline-flex items-center gap-1 px-2 py-1 rounded border border-[var(--border-subtle)] hover:text-red-600 text-[11px]"
                  >
                    <Archive className="w-3 h-3" /> Archive
                  </button>
                </div>
              </div>
            ))}
          </div>
        )}
      </section>
    </div>
  )
}

function KpiCard({
  icon: Icon,
  label,
  value,
  sub,
}: {
  icon: React.ComponentType<{ className?: string }>
  label: string
  value: string
  sub: string
}) {
  return (
    <div className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] p-4 space-y-1">
      <div className="flex items-center justify-between text-[var(--text-muted)]">
        <span className="text-[11px] font-bold uppercase tracking-wider">{label}</span>
        <Icon className="w-4 h-4 text-[var(--brand)]" />
      </div>
      <div className="text-2xl font-extrabold text-[var(--text-primary)] font-mono">{value}</div>
      <div className="text-[11px] text-[var(--text-muted)]">{sub}</div>
    </div>
  )
}
