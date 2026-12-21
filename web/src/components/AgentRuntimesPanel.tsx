import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  AlertTriangle,
  ArrowRight,
  CheckCircle2,
  Cpu,
  Download,
  KeyRound,
  Loader2,
  Lock,
  RefreshCw,
  Terminal,
  Trash2,
  Wrench,
  X,
} from 'lucide-react'
import { api } from '../api'

export function AgentRuntimesPanel({
  mode,
  onClose,
}: {
  mode: 'onboarding' | 'modal'
  onClose: () => void
}) {
  const qc = useQueryClient()
  const [busyRuntimeId, setBusyRuntimeId] = useState<string | null>(null)
  const [busyToolchainId, setBusyToolchainId] = useState<string | null>(null)
  const [toolchainVersions, setToolchainVersions] = useState<Record<string, string>>({})
  const [keyDrafts, setKeyDrafts] = useState<Record<string, string>>({})
  const [statusMsg, setStatusMsg] = useState('')
  const [errMsg, setErrMsg] = useState('')

  const reportQuery = useQuery({
    queryKey: ['agent-runtimes'],
    queryFn: api.listAgentRuntimes,
  })

  const installMut = useMutation({
    mutationFn: (id: string) => api.installAgentRuntime(id),
    onMutate: (id) => {
      setBusyRuntimeId(id)
      setErrMsg('')
      setStatusMsg('')
    },
    onSuccess: (rt) => {
      setStatusMsg(`${rt.name} installed cleanly into managed tools directory.`)
      void qc.invalidateQueries({ queryKey: ['agent-runtimes'] })
    },
    onError: (e: Error) => setErrMsg(e.message),
    onSettled: () => setBusyRuntimeId(null),
  })

  const uninstallMut = useMutation({
    mutationFn: (id: string) => api.uninstallAgentRuntime(id),
    onMutate: (id) => {
      setBusyRuntimeId(id)
      setErrMsg('')
      setStatusMsg('')
    },
    onSuccess: (rt) => {
      setStatusMsg(`${rt.name} removed from managed tools directory.`)
      void qc.invalidateQueries({ queryKey: ['agent-runtimes'] })
    },
    onError: (e: Error) => setErrMsg(e.message),
    onSettled: () => setBusyRuntimeId(null),
  })

  const installToolchainMut = useMutation({
    mutationFn: ({ id, version }: { id: string; version?: string }) =>
      api.installToolchain(id, version),
    onMutate: ({ id }) => {
      setBusyToolchainId(id)
      setErrMsg('')
      setStatusMsg('')
    },
    onSuccess: (tc) => {
      setStatusMsg(
        `${tc.name}${tc.installed_version ? ` (${tc.installed_version})` : ''} installed into persistent mise storage.`,
      )
      void qc.invalidateQueries({ queryKey: ['agent-runtimes'] })
    },
    onError: (e: Error) => setErrMsg(e.message),
    onSettled: () => setBusyToolchainId(null),
  })

  const uninstallToolchainMut = useMutation({
    mutationFn: (id: string) => api.uninstallToolchain(id),
    onMutate: (id) => {
      setBusyToolchainId(id)
      setErrMsg('')
      setStatusMsg('')
    },
    onSuccess: (tc) => {
      setStatusMsg(`${tc.name} removed from managed mise storage.`)
      void qc.invalidateQueries({ queryKey: ['agent-runtimes'] })
    },
    onError: (e: Error) => setErrMsg(e.message),
    onSettled: () => setBusyToolchainId(null),
  })

  const saveKeyMut = useMutation({
    mutationFn: ({ envVar, value }: { envVar: string; value: string }) =>
      api.setProviderKey(envVar, value),
    onSuccess: (res) => {
      setErrMsg('')
      setKeyDrafts((prev) => ({ ...prev, [res.env_var]: '' }))
      setStatusMsg(`Saved encrypted ${res.env_var} in Cadence vault.`)
      void qc.invalidateQueries({ queryKey: ['agent-runtimes'] })
    },
    onError: (e: Error) => setErrMsg(e.message),
  })

  const deleteKeyMut = useMutation({
    mutationFn: (envVar: string) => api.deleteProviderKey(envVar),
    onSuccess: (_res, envVar) => {
      setErrMsg('')
      setStatusMsg(`Removed stored ${envVar} from Cadence vault.`)
      void qc.invalidateQueries({ queryKey: ['agent-runtimes'] })
    },
    onError: (e: Error) => setErrMsg(e.message),
  })

  const report = reportQuery.data
  const runtimes = report?.runtimes ?? []
  const toolchains = report?.toolchains ?? []
  const providerKeys = report?.provider_keys ?? []

  const body = (
    <div className="p-5 space-y-5 overflow-y-auto flex-1 text-xs">
      {mode === 'onboarding' && (
        <div className="flex items-center gap-3 p-3 rounded border border-emerald-200 dark:border-emerald-900 bg-emerald-50 dark:bg-emerald-950/40 text-emerald-800 dark:text-emerald-200">
          <CheckCircle2 className="w-4 h-4 shrink-0" />
          <div>
            <div className="font-bold">Step 1 complete — Admin account created.</div>
            <div className="text-[11px] opacity-90">
              Step 2 (optional): Choose the coding agent CLIs you want installed and configure their API keys. You can also add or update these anytime from <strong>Runtimes</strong> in the top bar.
            </div>
          </div>
        </div>
      )}

      {statusMsg && (
        <div className="p-2.5 rounded border border-emerald-200 dark:border-emerald-900 bg-emerald-50 dark:bg-emerald-950/50 text-emerald-700 dark:text-emerald-300 font-semibold">
          {statusMsg}
        </div>
      )}
      {errMsg && (
        <div className="p-2.5 rounded border border-red-200 dark:border-red-900 bg-red-50 dark:bg-red-950/50 text-red-700 dark:text-red-300">
          {errMsg}
        </div>
      )}

      {report && !report.npm_available && (
        <div className="flex items-start gap-2 p-3 rounded border border-amber-200 dark:border-amber-900 bg-amber-50 dark:bg-amber-950/40 text-amber-800 dark:text-amber-200">
          <AlertTriangle className="w-4 h-4 shrink-0 mt-0.5" />
          <span>
            <code className="font-mono font-bold">npm</code> was not found on this host&apos;s PATH. One-click CLI installs require Node.js/npm (included in the default Cadence Docker image). CLIs already on PATH are still detected below.
          </span>
        </div>
      )}

      {/* 1. Coding Agent CLIs */}
      <div className="space-y-2.5">
        <div className="flex items-center justify-between gap-2">
          <div>
            <h3 className="text-xs font-bold text-[var(--text-primary)] flex items-center gap-1.5">
              <Terminal className="w-3.5 h-3.5 text-[var(--brand)]" />
              Agent CLIs
            </h3>
            <p className="text-[11px] text-[var(--text-muted)]">
              Installed into persistent managed storage{' '}
              <code className="font-mono">{report?.tools_dir || '<data-dir>/tools'}</code> so CLIs survive container restarts and redeploys.
            </p>
          </div>
          <button
            type="button"
            onClick={() => void reportQuery.refetch()}
            className="inline-flex items-center gap-1 px-2.5 py-1 rounded border border-[var(--border-subtle)] hover:bg-[var(--bg-subtle)] text-[11px] text-[var(--text-secondary)]"
          >
            <RefreshCw className={`w-3 h-3 ${reportQuery.isFetching ? 'animate-spin' : ''}`} />
            Refresh
          </button>
        </div>

        <div className="grid grid-cols-1 md:grid-cols-2 gap-3">
          {runtimes.map((rt) => {
            const isBusy = busyRuntimeId === rt.id
            return (
              <div
                key={rt.id}
                className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] p-3.5 flex flex-col justify-between gap-3"
              >
                <div className="space-y-1.5">
                  <div className="flex items-start justify-between gap-2">
                    <div>
                      <div className="font-bold text-[var(--text-primary)]">{rt.name}</div>
                      <div className="font-mono text-[10px] text-[var(--text-muted)]">
                        {rt.binary}
                        {rt.npm_package ? ` · ${rt.npm_package}` : ''}
                      </div>
                    </div>
                    <span
                      className={`shrink-0 px-2 py-0.5 rounded-full text-[10px] font-bold uppercase ${
                        rt.installed
                          ? 'bg-emerald-100 text-emerald-800 dark:bg-emerald-950 dark:text-emerald-300'
                          : 'bg-slate-100 text-slate-600 dark:bg-slate-800 dark:text-slate-400'
                      }`}
                    >
                      {rt.installed
                        ? rt.install_source === 'managed'
                          ? 'Installed (Managed)'
                          : 'Installed (PATH)'
                        : 'Not Installed'}
                    </span>
                  </div>

                  <p className="text-[11px] text-[var(--text-secondary)]">{rt.description}</p>

                  {rt.required_env_vars.length > 0 && (
                    <div className="flex flex-wrap items-center gap-1.5 pt-0.5">
                      <span
                        className={`inline-flex items-center gap-1 px-2 py-0.5 rounded text-[10px] font-semibold ${
                          rt.auth_ready
                            ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-950/50 dark:text-emerald-300'
                            : 'bg-amber-50 text-amber-800 dark:bg-amber-950/50 dark:text-amber-300'
                        }`}
                      >
                        {rt.auth_ready
                          ? rt.auth_source === 'env'
                            ? 'Key ready (ENV)'
                            : 'Key ready (Vault)'
                          : rt.any_env_var
                            ? 'Needs any 1 API key below'
                            : `Set ${rt.required_env_vars.join(', ')}`}
                      </span>
                    </div>
                  )}
                </div>

                <div className="flex items-center justify-between gap-2 pt-2 border-t border-[var(--border-subtle)]">
                  <span className="text-[10px] text-[var(--text-muted)] truncate" title={rt.binary_path || rt.docs_hint}>
                    {rt.binary_path ? rt.binary_path : rt.docs_hint}
                  </span>

                  {rt.installable ? (
                    <div className="flex items-center gap-1.5 shrink-0">
                      {rt.install_source === 'managed' && (
                        <button
                          type="button"
                          disabled={Boolean(busyRuntimeId)}
                          onClick={() => uninstallMut.mutate(rt.id)}
                          title={`Uninstall managed ${rt.name}`}
                          className="p-1.5 rounded border border-[var(--border-subtle)] text-[var(--text-muted)] hover:text-red-600 hover:border-red-300 disabled:opacity-40"
                        >
                          <Trash2 className="w-3.5 h-3.5" />
                        </button>
                      )}
                      <button
                        type="button"
                        disabled={Boolean(busyRuntimeId) || !report?.npm_available}
                        onClick={() => installMut.mutate(rt.id)}
                        className={`inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded text-[11px] font-semibold transition disabled:opacity-40 ${
                          rt.installed
                            ? 'border border-[var(--border-strong)] bg-[var(--bg-canvas)] hover:border-[var(--brand)] text-[var(--text-primary)]'
                            : 'bg-[var(--brand)] text-white hover:bg-[var(--brand-hover)]'
                        }`}
                      >
                        {isBusy ? (
                          <Loader2 className="w-3 h-3 animate-spin" />
                        ) : (
                          <Download className="w-3 h-3" />
                        )}
                        {isBusy
                          ? 'Working...'
                          : rt.install_source === 'managed'
                            ? 'Update'
                            : rt.installed
                              ? 'Install Managed'
                              : 'Install CLI'}
                      </button>
                    </div>
                  ) : (
                    <span className="text-[10px] font-semibold text-[var(--text-muted)] shrink-0">
                      Host-detected
                    </span>
                  )}
                </div>
              </div>
            )
          })}
        </div>
      </div>

      {/* 2. Language & Build Toolchains (mise) */}
      <div className="space-y-2.5">
        <div>
          <h3 className="text-xs font-bold text-[var(--text-primary)] flex items-center gap-1.5">
            <Wrench className="w-3.5 h-3.5 text-[var(--brand)]" />
            Language &amp; Build Toolchains
          </h3>
          <p className="text-[11px] text-[var(--text-muted)]">
            Install SDKs (Go, Python, Rust, Bun, Java) into persistent{' '}
            <code className="font-mono">{report?.mise_dir || '<data-dir>/mise'}</code> storage via{' '}
            <code className="font-mono">mise</code> so cloned repositories can build and run tests across container redeploys.
          </p>
        </div>

        {report && !report.mise_available && (
          <div className="flex items-start gap-2 p-3 rounded border border-amber-200 dark:border-amber-900 bg-amber-50 dark:bg-amber-950/40 text-amber-800 dark:text-amber-200">
            <AlertTriangle className="w-4 h-4 shrink-0 mt-0.5" />
            <span>
              <code className="font-mono font-bold">mise</code> was not found on this host&apos;s PATH. One-click toolchain installs require <code className="font-mono">mise</code> (pre-installed in the official Cadence Docker image). Toolchains already on PATH are still detected below.
            </span>
          </div>
        )}

        <div className="grid grid-cols-1 md:grid-cols-2 gap-3">
          {toolchains.map((tc) => {
            const isBusy = busyToolchainId === tc.id
            const verDraft = toolchainVersions[tc.id] ?? ''
            return (
              <div
                key={tc.id}
                className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] p-3.5 flex flex-col justify-between gap-3"
              >
                <div className="space-y-1.5">
                  <div className="flex items-start justify-between gap-2">
                    <div>
                      <div className="font-bold text-[var(--text-primary)] flex items-center gap-1.5">
                        <span>{tc.name}</span>
                        {tc.installed_version && (
                          <span className="font-mono text-[10px] font-semibold px-1.5 py-0.5 rounded bg-[var(--bg-subtle)] text-[var(--text-secondary)]">
                            v{tc.installed_version}
                          </span>
                        )}
                      </div>
                      <div className="font-mono text-[10px] text-[var(--text-muted)]">
                        {tc.binary} · {tc.mise_tool}@{verDraft.trim() || tc.default_version}
                      </div>
                    </div>
                    <span
                      className={`shrink-0 px-2 py-0.5 rounded-full text-[10px] font-bold uppercase ${
                        tc.installed
                          ? 'bg-emerald-100 text-emerald-800 dark:bg-emerald-950 dark:text-emerald-300'
                          : 'bg-slate-100 text-slate-600 dark:bg-slate-800 dark:text-slate-400'
                      }`}
                    >
                      {tc.installed
                        ? tc.install_source === 'managed'
                          ? 'Installed (Managed)'
                          : 'Installed (PATH)'
                        : 'Not Installed'}
                    </span>
                  </div>

                  <p className="text-[11px] text-[var(--text-secondary)]">{tc.description}</p>
                </div>

                <div className="flex items-center justify-between gap-2 pt-2 border-t border-[var(--border-subtle)]">
                  <input
                    id={`toolchain-version-${tc.id}`}
                    name={`toolchain-version-${tc.id}`}
                    aria-label={`${tc.name} version`}
                    value={verDraft}
                    onChange={(e) =>
                      setToolchainVersions((prev) => ({ ...prev, [tc.id]: e.target.value }))
                    }
                    placeholder={tc.default_version}
                    disabled={Boolean(busyToolchainId) || !report?.mise_available}
                    className="w-24 font-mono text-[10px] px-2 py-1 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)] text-[var(--text-primary)] focus:border-[var(--brand)] focus:outline-none disabled:opacity-50"
                  />

                  <div className="flex items-center gap-1.5 shrink-0">
                    {tc.install_source === 'managed' && (
                      <button
                        type="button"
                        disabled={Boolean(busyToolchainId)}
                        onClick={() => uninstallToolchainMut.mutate(tc.id)}
                        title={`Uninstall managed ${tc.name}`}
                        className="p-1.5 rounded border border-[var(--border-subtle)] text-[var(--text-muted)] hover:text-red-600 hover:border-red-300 disabled:opacity-40"
                      >
                        <Trash2 className="w-3.5 h-3.5" />
                      </button>
                    )}
                    <button
                      type="button"
                      disabled={Boolean(busyToolchainId) || !report?.mise_available}
                      onClick={() =>
                        installToolchainMut.mutate({
                          id: tc.id,
                          version: verDraft.trim() || undefined,
                        })
                      }
                      className={`inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded text-[11px] font-semibold transition disabled:opacity-40 ${
                        tc.installed
                          ? 'border border-[var(--border-strong)] bg-[var(--bg-canvas)] hover:border-[var(--brand)] text-[var(--text-primary)]'
                          : 'bg-[var(--brand)] text-white hover:bg-[var(--brand-hover)]'
                      }`}
                    >
                      {isBusy ? (
                        <Loader2 className="w-3 h-3 animate-spin" />
                      ) : (
                        <Download className="w-3 h-3" />
                      )}
                      {isBusy
                        ? 'Installing...'
                        : tc.install_source === 'managed'
                          ? 'Update'
                          : tc.installed
                            ? 'Install Managed'
                            : `Install ${tc.name}`}
                    </button>
                  </div>
                </div>
              </div>
            )
          })}
        </div>
      </div>

      {/* 3. Provider API Keys (Env Vars + Encrypted Vault) */}
      <div className="space-y-2.5">
        <div>
          <h3 className="text-xs font-bold text-[var(--text-primary)] flex items-center gap-1.5">
            <KeyRound className="w-3.5 h-3.5 text-[var(--brand)]" />
            Provider API Keys (Env Vars or Encrypted Vault)
          </h3>
          <p className="text-[11px] text-[var(--text-muted)]">
            Set these environment variables in your container host (recommended for immutable deploys), <strong>or</strong> save them below in Cadence&apos;s AES-256-GCM encrypted vault with zero container restarts. Vault keys are write-only and injected strictly into runs for their matching provider.
          </p>
        </div>

        <div className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] divide-y divide-[var(--border-subtle)]">
          {providerKeys.map((pk) => {
            const draft = keyDrafts[pk.env_var] ?? ''
            return (
              <div key={pk.env_var} className="p-3.5 space-y-2">
                <div className="flex items-center justify-between gap-2">
                  <div className="flex items-center gap-2 min-w-0">
                    <code className="font-mono font-bold text-[11px] text-[var(--text-primary)]">
                      {pk.env_var}
                    </code>
                    <span className="text-[11px] text-[var(--text-muted)] truncate">{pk.label}</span>
                  </div>
                  <span
                    className={`shrink-0 inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[10px] font-bold uppercase ${
                      pk.source === 'env'
                        ? 'bg-emerald-100 text-emerald-800 dark:bg-emerald-950 dark:text-emerald-300'
                        : pk.source === 'vault'
                          ? 'bg-blue-100 text-blue-800 dark:bg-blue-950 dark:text-blue-300'
                          : 'bg-slate-100 text-slate-600 dark:bg-slate-800 dark:text-slate-400'
                    }`}
                  >
                    {pk.source === 'vault' && <Lock className="w-2.5 h-2.5" />}
                    {pk.source === 'env'
                      ? 'Configured via ENV'
                      : pk.source === 'vault'
                        ? 'Encrypted in Vault'
                        : 'Not Configured'}
                  </span>
                </div>

                {pk.source === 'env' ? (
                  <div className="text-[11px] text-emerald-700 dark:text-emerald-300">
                    Detected from container environment variable <code className="font-mono">{pk.env_var}</code> (takes precedence over vault).
                  </div>
                ) : (
                  <form
                    onSubmit={(e) => {
                      e.preventDefault()
                      if (draft.trim()) {
                        saveKeyMut.mutate({ envVar: pk.env_var, value: draft.trim() })
                      }
                    }}
                    className="flex items-center gap-2"
                  >
                    <input
                      id={`provider-key-${pk.env_var}`}
                      name={pk.env_var}
                      type="password"
                      autoComplete="off"
                      value={draft}
                      onChange={(e) =>
                        setKeyDrafts((prev) => ({ ...prev, [pk.env_var]: e.target.value }))
                      }
                      placeholder={
                        pk.source === 'vault'
                          ? `Enter new ${pk.env_var} to rotate stored key...`
                          : `Paste ${pk.env_var} (${pk.hint}) or set as container env var...`
                      }
                      className="flex-1 font-mono text-[11px] px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)] focus:border-[var(--brand)] focus:outline-none"
                    />
                    <button
                      type="submit"
                      disabled={!draft.trim() || saveKeyMut.isPending}
                      className="px-3 py-1.5 rounded bg-[var(--brand)] text-white font-semibold hover:bg-[var(--brand-hover)] disabled:opacity-40"
                    >
                      {pk.source === 'vault' ? 'Rotate Key' : 'Save Key'}
                    </button>
                    {pk.source === 'vault' && (
                      <button
                        type="button"
                        disabled={deleteKeyMut.isPending}
                        onClick={() => deleteKeyMut.mutate(pk.env_var)}
                        title={`Remove stored ${pk.env_var}`}
                        className="p-1.5 rounded border border-[var(--border-subtle)] text-[var(--text-muted)] hover:text-red-600 hover:border-red-300 disabled:opacity-40"
                      >
                        <Trash2 className="w-3.5 h-3.5" />
                      </button>
                    )}
                  </form>
                )}
              </div>
            )
          })}
        </div>
      </div>
    </div>
  )

  if (mode === 'onboarding') {
    return (
      <div className="min-h-screen w-screen flex items-center justify-center bg-[var(--bg-subtle)] p-4">
        <div className="w-full max-w-3xl max-h-[90vh] flex flex-col rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] shadow-2xl overflow-hidden">
          <div className="flex items-center justify-between px-5 py-4 border-b border-[var(--border-subtle)] bg-[var(--bg-sidebar)]">
            <div className="flex items-center gap-2.5">
              <div className="w-7 h-7 rounded bg-[var(--brand)] text-white inline-flex items-center justify-center font-black text-xs">
                C
              </div>
              <div>
                <h1 className="text-sm font-bold text-[var(--text-primary)]">
                  Configure Agent Runtimes &amp; API Keys
                </h1>
                <p className="text-[11px] text-[var(--text-muted)]">
                  Step 2 of 2 — Install coding CLIs into persistent storage and verify provider credentials
                </p>
              </div>
            </div>
            <button
              type="button"
              onClick={onClose}
              className="text-xs text-[var(--text-muted)] hover:text-[var(--text-primary)]"
            >
              Skip for now
            </button>
          </div>

          {body}

          <div className="flex items-center justify-between px-5 py-3.5 border-t border-[var(--border-subtle)] bg-[var(--bg-sidebar)] text-xs">
            <span className="text-[11px] text-[var(--text-muted)]">
              You can install more CLIs or rotate keys anytime from <strong>Runtimes</strong> in the header.
            </span>
            <button
              type="button"
              onClick={onClose}
              className="inline-flex items-center gap-1.5 px-4 py-2 rounded bg-[var(--brand)] text-white font-semibold hover:bg-[var(--brand-hover)]"
            >
              Continue to Cadence
              <ArrowRight className="w-3.5 h-3.5" />
            </button>
          </div>
        </div>
      </div>
    )
  }

  return (
    <div className="fixed inset-0 z-50 bg-black/50 flex items-center justify-center p-4" onClick={onClose}>
      <div
        onClick={(e) => e.stopPropagation()}
        className="w-full max-w-3xl max-h-[88vh] flex flex-col rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] shadow-2xl overflow-hidden"
      >
        <div className="flex items-center justify-between px-5 py-3.5 border-b border-[var(--border-subtle)] bg-[var(--bg-sidebar)]">
          <div className="flex items-center gap-2">
            <Cpu className="w-4 h-4 text-[var(--brand)]" />
            <h2 className="text-sm font-bold text-[var(--text-primary)]">
              Agent Runtimes &amp; Provider Keys
            </h2>
          </div>
          <button
            type="button"
            onClick={onClose}
            className="text-[var(--text-muted)] hover:text-[var(--text-primary)]"
          >
            <X className="w-4 h-4" />
          </button>
        </div>
        {body}
      </div>
    </div>
  )
}
