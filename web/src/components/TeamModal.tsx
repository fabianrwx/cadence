import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Check, Copy, KeyRound, Link2, Shield, Trash2, UserPlus, Users, X } from 'lucide-react'
import { api } from '../api'
import type { User } from '../types'

export function TeamModal({ currentUser, onClose }: { currentUser: User; onClose: () => void }) {
  const qc = useQueryClient()
  const [email, setEmail] = useState('')
  const [role, setRole] = useState<'member' | 'admin'>('member')
  const [expiresHours, setExpiresHours] = useState(72)
  const [createdLink, setCreatedLink] = useState<{ url: string; token: string; role: string } | null>(null)
  const [copied, setCopied] = useState(false)
  const [resetUserId, setResetUserId] = useState<string | null>(null)
  const [resetPassword, setResetPassword] = useState('')
  const [statusMsg, setStatusMsg] = useState('')
  const [errMsg, setErrMsg] = useState('')

  const usersQuery = useQuery({ queryKey: ['team-users'], queryFn: api.listTeamUsers })
  const invitesQuery = useQuery({ queryKey: ['team-invites'], queryFn: api.listTeamInvites })

  const createInviteMut = useMutation({
    mutationFn: () => api.createTeamInvite({ email: email.trim(), role, expires_hours: expiresHours }),
    onSuccess: (res) => {
      setErrMsg('')
      setEmail('')
      setCreatedLink({
        url: `${window.location.origin}${res.invite_path}`,
        token: res.token,
        role: res.invite.role,
      })
      void qc.invalidateQueries({ queryKey: ['team-invites'] })
    },
    onError: (e: Error) => setErrMsg(e.message),
  })

  const revokeInviteMut = useMutation({
    mutationFn: (id: string) => api.revokeTeamInvite(id),
    onSuccess: () => {
      setErrMsg('')
      void qc.invalidateQueries({ queryKey: ['team-invites'] })
    },
    onError: (e: Error) => setErrMsg(e.message),
  })

  const deleteUserMut = useMutation({
    mutationFn: (id: string) => api.deleteTeamUser(id),
    onSuccess: () => {
      setErrMsg('')
      setStatusMsg('User removed and sessions revoked.')
      void qc.invalidateQueries({ queryKey: ['team-users'] })
    },
    onError: (e: Error) => setErrMsg(e.message),
  })

  const roleMut = useMutation({
    mutationFn: ({ id, nextRole }: { id: string; nextRole: string }) =>
      api.adminUpdateUserRole(id, nextRole),
    onSuccess: (u) => {
      setErrMsg('')
      setStatusMsg(`Updated @${u.username} role to ${u.role}.`)
      void qc.invalidateQueries({ queryKey: ['team-users'] })
    },
    onError: (e: Error) => setErrMsg(e.message),
  })

  const resetPwMut = useMutation({
    mutationFn: ({ id, pw }: { id: string; pw: string }) =>
      api.adminResetUserPassword(id, pw),
    onSuccess: () => {
      setErrMsg('')
      setResetUserId(null)
      setResetPassword('')
      setStatusMsg('Password reset cleanly and all active sessions for that user were revoked.')
    },
    onError: (e: Error) => setErrMsg(e.message),
  })

  const users = usersQuery.data ?? []
  const invites = invitesQuery.data ?? []

  return (
    <div className="fixed inset-0 z-50 bg-black/50 flex items-center justify-center p-4" onClick={onClose}>
      <div
        onClick={(e) => e.stopPropagation()}
        className="w-full max-w-2xl max-h-[85vh] flex flex-col rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] shadow-2xl overflow-hidden text-xs"
      >
        <div className="flex items-center justify-between px-5 py-3.5 border-b border-[var(--border-subtle)] bg-[var(--bg-sidebar)]">
          <div className="flex items-center gap-2">
            <Users className="w-4 h-4 text-[var(--brand)]" />
            <h2 className="text-sm font-bold text-[var(--text-primary)]">Team &amp; Access Management</h2>
          </div>
          <button
            type="button"
            onClick={onClose}
            className="text-[var(--text-muted)] hover:text-[var(--text-primary)]"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        <div className="p-5 space-y-5 overflow-y-auto">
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

          {/* Create Single-Use Invite */}
          <form
            onSubmit={(e) => {
              e.preventDefault()
              createInviteMut.mutate()
            }}
            className="rounded-md border border-[var(--border-subtle)] bg-[var(--bg-card)] p-4 space-y-3"
          >
            <div className="flex items-center gap-2 font-bold text-[var(--text-primary)]">
              <UserPlus className="w-3.5 h-3.5 text-[var(--brand)]" />
              <span>Generate Single-Use Invite Link</span>
            </div>
            <p className="text-[11px] text-[var(--text-muted)]">
              Share the link with a teammate so they can choose their own username and password. Links are single-use and stored only as SHA-256 hashes.
            </p>
            <div className="grid grid-cols-1 sm:grid-cols-12 gap-2.5">
              <div className="sm:col-span-5">
                <label htmlFor="invite-email" className="block text-[10px] font-bold text-[var(--text-muted)] mb-1">
                  Teammate Email (optional)
                </label>
                <input
                  id="invite-email"
                  type="email"
                  value={email}
                  onChange={(e) => setEmail(e.target.value)}
                  placeholder="alex@company.com"
                  className="w-full px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]"
                />
              </div>
              <div className="sm:col-span-3">
                <label htmlFor="invite-role" className="block text-[10px] font-bold text-[var(--text-muted)] mb-1">
                  Role
                </label>
                <select
                  id="invite-role"
                  value={role}
                  onChange={(e) => setRole(e.target.value as 'member' | 'admin')}
                  className="w-full px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]"
                >
                  <option value="member">Member</option>
                  <option value="admin">Admin</option>
                </select>
              </div>
              <div className="sm:col-span-4">
                <label htmlFor="invite-expiry" className="block text-[10px] font-bold text-[var(--text-muted)] mb-1">
                  Expires In
                </label>
                <select
                  id="invite-expiry"
                  value={expiresHours}
                  onChange={(e) => setExpiresHours(Number(e.target.value))}
                  className="w-full px-2.5 py-1.5 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)]"
                >
                  <option value={24}>24 hours</option>
                  <option value={72}>3 days</option>
                  <option value={168}>7 days</option>
                </select>
              </div>
            </div>
            <div className="flex justify-end">
              <button
                type="submit"
                disabled={createInviteMut.isPending}
                className="inline-flex items-center gap-1.5 px-3.5 py-1.5 rounded bg-[var(--brand)] text-white font-semibold hover:bg-[var(--brand-hover)] disabled:opacity-40"
              >
                <Link2 className="w-3.5 h-3.5" />
                {createInviteMut.isPending ? 'Generating...' : 'Create Invite Link'}
              </button>
            </div>

            {createdLink && (
              <div className="p-3 rounded border border-emerald-200 dark:border-emerald-900 bg-emerald-50 dark:bg-emerald-950/40 space-y-2">
                <div className="flex items-center justify-between gap-2">
                  <span className="font-bold text-emerald-800 dark:text-emerald-300">
                    One-time {createdLink.role} invite ready (copy now — shown only once):
                  </span>
                  <button
                    type="button"
                    onClick={() => {
                      void navigator.clipboard.writeText(createdLink.url)
                      setCopied(true)
                      setTimeout(() => setCopied(false), 2000)
                    }}
                    className="inline-flex items-center gap-1 px-2.5 py-1 rounded bg-emerald-600 text-white font-semibold hover:bg-emerald-700"
                  >
                    {copied ? <Check className="w-3 h-3" /> : <Copy className="w-3 h-3" />}
                    {copied ? 'Copied' : 'Copy Link'}
                  </button>
                </div>
                <input
                  readOnly
                  aria-label="Generated invite link"
                  value={createdLink.url}
                  onFocus={(e) => e.currentTarget.select()}
                  className="w-full font-mono text-[11px] px-2.5 py-1.5 rounded border border-emerald-300 dark:border-emerald-800 bg-[var(--bg-canvas)] text-[var(--text-primary)]"
                />
              </div>
            )}
          </form>

          {/* Team Members */}
          <div className="space-y-2">
            <h3 className="text-xs font-bold text-[var(--text-primary)]">Team Members ({users.length})</h3>
            <div className="rounded-md border border-[var(--border-subtle)] divide-y divide-[var(--border-subtle)] bg-[var(--bg-card)]">
              {users.map((u) => (
                <div key={u.id} className="px-3.5 py-2.5 space-y-2">
                  <div className="flex items-center justify-between gap-3">
                    <div className="flex items-center gap-2.5 min-w-0">
                      <span className="w-7 h-7 rounded-full bg-slate-800 dark:bg-slate-200 text-white dark:text-slate-900 inline-flex items-center justify-center text-[11px] font-bold shrink-0">
                        {u.avatar_initials}
                      </span>
                      <div className="min-w-0">
                        <div className="font-semibold text-[var(--text-primary)] truncate">
                          {u.display_name}{' '}
                          <span className="font-mono font-normal text-[var(--text-muted)]">@{u.username}</span>
                        </div>
                        {u.email && <div className="text-[11px] text-[var(--text-muted)] truncate">{u.email}</div>}
                      </div>
                    </div>
                    <div className="flex items-center gap-1.5 shrink-0">
                      {u.id === currentUser.id ? (
                        <span
                          className={`inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[10px] font-bold uppercase ${
                            u.role === 'admin'
                              ? 'bg-blue-100 text-blue-800 dark:bg-blue-950 dark:text-blue-300'
                              : 'bg-slate-100 text-slate-700 dark:bg-slate-800 dark:text-slate-300'
                          }`}
                        >
                          {u.role === 'admin' && <Shield className="w-2.5 h-2.5" />}
                          {u.role}
                        </span>
                      ) : (
                        <>
                          <select
                            aria-label={`Role for ${u.username}`}
                            value={u.role}
                            disabled={roleMut.isPending}
                            onChange={(e) => roleMut.mutate({ id: u.id, nextRole: e.target.value })}
                            className="px-2 py-1 rounded border border-[var(--border-subtle)] bg-[var(--bg-canvas)] text-[11px] font-semibold uppercase"
                          >
                            <option value="member">Member</option>
                            <option value="admin">Admin</option>
                          </select>
                          <button
                            type="button"
                            title={`Reset password for @${u.username}`}
                            onClick={() => {
                              setResetUserId(resetUserId === u.id ? null : u.id)
                              setResetPassword('')
                            }}
                            className="p-1 rounded text-[var(--text-muted)] hover:text-[var(--brand)] hover:bg-[var(--bg-subtle)]"
                          >
                            <KeyRound className="w-3.5 h-3.5" />
                          </button>
                          <button
                            type="button"
                            title={`Remove @${u.username}`}
                            disabled={deleteUserMut.isPending}
                            onClick={() => deleteUserMut.mutate(u.id)}
                            className="p-1 rounded text-[var(--text-muted)] hover:text-red-600 hover:bg-red-50 dark:hover:bg-red-950/40"
                          >
                            <Trash2 className="w-3.5 h-3.5" />
                          </button>
                        </>
                      )}
                    </div>
                  </div>
                  {resetUserId === u.id && (
                    <form
                      onSubmit={(e) => {
                        e.preventDefault()
                        if (resetPassword.length >= 8) {
                          resetPwMut.mutate({ id: u.id, pw: resetPassword })
                        }
                      }}
                      className="flex items-center gap-2 pt-1"
                    >
                      <input
                        id={`reset-pw-${u.username}`}
                        name="new_password"
                        type="password"
                        minLength={8}
                        required
                        autoFocus
                        value={resetPassword}
                        onChange={(e) => setResetPassword(e.target.value)}
                        placeholder={`New password for @${u.username} (min 8 chars)`}
                        className="flex-1 px-2.5 py-1.5 rounded border border-[var(--border-strong)] bg-[var(--bg-canvas)]"
                      />
                      <button
                        type="submit"
                        disabled={resetPassword.length < 8 || resetPwMut.isPending}
                        className="px-3 py-1.5 rounded bg-[var(--brand)] text-white font-semibold disabled:opacity-40"
                      >
                        Reset Password
                      </button>
                    </form>
                  )}
                </div>
              ))}
            </div>
          </div>

          {/* Pending / Past Invites */}
          {invites.length > 0 && (
            <div className="space-y-2">
              <h3 className="text-xs font-bold text-[var(--text-primary)]">Invitations ({invites.length})</h3>
              <div className="rounded-md border border-[var(--border-subtle)] divide-y divide-[var(--border-subtle)] bg-[var(--bg-card)]">
                {invites.map((inv) => {
                  const used = Boolean(inv.used_at)
                  const expired = !used && new Date(inv.expires_at).getTime() <= Date.now()
                  const statusLabel = used ? 'Used' : expired ? 'Expired' : 'Pending'
                  const statusClass = used
                    ? 'bg-emerald-100 text-emerald-800 dark:bg-emerald-950 dark:text-emerald-300'
                    : expired
                      ? 'bg-slate-100 text-slate-600 dark:bg-slate-800 dark:text-slate-400'
                      : 'bg-amber-100 text-amber-800 dark:bg-amber-950 dark:text-amber-300'
                  return (
                    <div key={inv.id} className="flex items-center justify-between gap-3 px-3.5 py-2">
                      <div className="min-w-0">
                        <div className="font-medium text-[var(--text-primary)] truncate">
                          {inv.email || 'Open invite link'}{' '}
                          <span className="text-[10px] uppercase font-bold text-[var(--text-muted)]">({inv.role})</span>
                        </div>
                        <div className="text-[10px] text-[var(--text-muted)]">
                          Expires {new Date(inv.expires_at).toLocaleString()}
                        </div>
                      </div>
                      <div className="flex items-center gap-2 shrink-0">
                        <span className={`px-2 py-0.5 rounded-full text-[10px] font-bold uppercase ${statusClass}`}>
                          {statusLabel}
                        </span>
                        {!used && (
                          <button
                            type="button"
                            disabled={revokeInviteMut.isPending}
                            onClick={() => revokeInviteMut.mutate(inv.id)}
                            className="px-2 py-1 rounded text-[11px] text-red-600 dark:text-red-400 hover:bg-red-50 dark:hover:bg-red-950/40"
                          >
                            Revoke
                          </button>
                        )}
                      </div>
                    </div>
                  )
                })}
              </div>
            </div>
          )}
        </div>
      </div>
    </div>
  )
}
