import type { ColumnDef } from '@tanstack/react-table'
import { KeyRound, ShieldOff, UserPen, UserPlus, Users } from 'lucide-react'
import { useMemo } from 'react'
import { Actions, DataTable, Stack } from '../components/DataTable'
import { useConfirmedAction } from '../components/useConfirmedAction'
import { Empty, Loaded, PageHeader, Pill, type ConfirmField } from '../components/ui'
import { useSession } from '../context'
import { eat } from '../format'
import { useLoad } from '../hooks'
import { roleDescriptions, roleLabels } from '../roles'
import type { Role, StaffMember } from '../types'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'

const roleField: ConfirmField = {
  name: 'role', label: 'Role', type: 'radio', required: true,
  options: [
    ...(['staff', 'admin'] as Role[]).map((r) => ({ value: r, label: roleLabels[r], description: roleDescriptions[r] })),
    { value: 'none', label: 'Only the roles ticked below', description: 'For a draw official or an auditor who works on draws alone.' },
  ],
}

// granted on its own, beside the main role (ADR 0044): an admin is not a jackpot manager unless given it
const managerField: ConfirmField = {
  name: 'jackpot_manager', label: roleLabels.jackpot_manager, type: 'checkbox', help: roleDescriptions.jackpot_manager,
}

// physical draws (ADR 0060): granted on their own, like the jackpot manager
const officialField: ConfirmField = { name: 'draw_official', label: roleLabels.draw_official, type: 'checkbox', help: roleDescriptions.draw_official }
const auditorField: ConfirmField = { name: 'auditor', label: roleLabels.auditor, type: 'checkbox', help: roleDescriptions.auditor }
const extraRoles = ['jackpot_manager', 'draw_official', 'auditor'] as const

/** The roles a dialog's answers stand for: the main role (unless none), and each role ticked. */
const rolesOf = (v: Record<string, string>): Role[] => [
  ...(v.role && v.role !== 'none' ? [v.role as Role] : []),
  ...extraRoles.filter((r) => v[r] === 'true'),
]

/** A member needs at least one role. */
const someRole = (v: Record<string, string>): string | null => (rolesOf(v).length ? null : 'Choose a role, or tick at least one of the roles below.')

/** A member's roles as the dialog's starting answers. */
const answersOf = (roles: Role[]): Record<string, string> => ({
  role: roles.includes('admin') ? 'admin' : roles.includes('staff') ? 'staff' : 'none',
  ...Object.fromEntries(extraRoles.filter((r) => roles.includes(r)).map((r) => [r, 'true'])),
})

const nameField: ConfirmField = { name: 'name', label: 'Name', required: true, help: 'As colleagues know them. The back office shows it in place of their email address.' }

/** How the back office names a member: by name, or by email address only until they have one. */
const who = (m: StaffMember) => m.name || m.email

const passwordHelp = 'Tell it to them in person or by phone, never in a chat that keeps history. They must change it at their first sign-in.'

/** Admins invite members, set their role, give them temporary passwords and disable them (ADR 0019). */
export function StaffPage() {
  const { api, me } = useSession()
  const load = useLoad((signal) => api.get<{ members: StaffMember[] }>('/v1/staff/members', undefined, { signal }))
  const { ask, busy, view } = useConfirmedAction(load.reload)

  const columns = useMemo<ColumnDef<StaffMember>[]>(() => [
    {
      id: 'member', header: 'Member', accessorFn: (m) => `${m.name} ${m.email}`,
      cell: ({ row }) => <Stack primary={<span className={row.original.active ? '' : 'text-muted-foreground'}>{who(row.original)}</span>} secondary={row.original.name ? row.original.email : 'No name yet'} />,
    },
    {
      id: 'role', header: 'Role', accessorFn: (m) => m.roles.map((r) => roleLabels[r]).join(', '),
      cell: ({ row }) => (row.original.roles.length ? <div className="flex flex-wrap gap-1">{row.original.roles.map((r) => <Badge key={r} variant={r === 'admin' ? 'default' : 'secondary'} className="rounded-full">{roleLabels[r]}</Badge>)}</div> : <span className="text-sm text-muted-foreground">No role</span>),
    },
    {
      id: 'signin', header: 'Sign-in', accessorFn: (m) => m.last_sign_in ?? '',
      cell: ({ row }) => {
        const m = row.original
        const ways = [...(m.has_password ? [m.must_change_password ? 'temporary password' : 'password'] : []), ...m.providers]
        return (
          <div className="grid justify-items-start gap-1">
            {m.active ? null : <Pill tone="error">Disabled</Pill>}
            {m.has_password && m.must_change_password ? <Pill tone="pending">Must change password</Pill> : null}
            {m.two_step_since === undefined ? null : m.two_step_since ? <Pill tone="success">Two-step on</Pill> : <Pill tone="pending">Two-step not set up</Pill>}
            {m.last_sign_in ? <Stack primary={<span className="font-normal">Last {eat(m.last_sign_in)}</span>} secondary={ways.join(', ')} /> : <Stack primary={<span className="font-normal text-muted-foreground">Never signed in</span>} secondary={ways.length ? ways.join(', ') : 'no password yet'} />}
          </div>
        )
      },
    },
    {
      id: 'actions', header: () => <span className="sr-only">Actions</span>, enableSorting: false,
      cell: ({ row }) => {
        const m = row.original
        if (m.id === me.id) return <Actions><Badge variant="outline" className="rounded-full">You</Badge></Actions>
        return (
          <Actions>
            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={busy}
              onClick={() => {
                ask({
                  title: `Role of ${who(m)}`,
                  body: <p>Choose what {who(m)} may do. It applies from their next request.</p>,
                  fields: [roleField, managerField, officialField, auditorField],
                  initial: answersOf(m.roles),
                  validate: someRole,
                  confirmLabel: 'Save role',
                  success: `Role of ${who(m)} saved.`,
                  act: (v) => api.put(`/v1/staff/members/${m.id}/roles`, { roles: rolesOf(v) }),
                })
              }}
            >
              Change role
            </Button>
            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={busy}
              onClick={() => {
                ask({
                  title: m.name ? `Rename ${m.name}` : `Name ${m.email}`,
                  body: <p>The back office shows this name for them wherever they appear.</p>,
                  fields: [nameField],
                  initial: { name: m.name },
                  confirmLabel: 'Save name',
                  success: 'Name saved.',
                  act: (v) => api.put(`/v1/staff/members/${m.id}/name`, { name: v.name }),
                })
              }}
            >
              <UserPen aria-hidden="true" /> {m.name ? 'Rename' : 'Add name'}
            </Button>
            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={busy}
              onClick={() => {
                ask({
                  title: `Reset the password of ${who(m)}`,
                  body: <p>Their sessions end at once. They sign in with this temporary password and must choose their own.</p>,
                  fields: [{ name: 'password', label: 'Temporary password', type: 'password', required: true, help: passwordHelp }],
                  confirmLabel: 'Set temporary password',
                  success: `${who(m)} has a temporary password.`,
                  act: (v) => api.post(`/v1/staff/members/${m.id}/password`, { password: v.password }),
                })
              }}
            >
              <KeyRound aria-hidden="true" /> Reset password
            </Button>
            {m.two_step_since ? (
              <Button
                type="button"
                size="sm"
                variant="outline"
                disabled={busy}
                onClick={() => {
                  ask({
                    title: `Reset two-step sign-in of ${who(m)}?`,
                    body: <p>For a lost or replaced phone. Their sessions end at once, and they set up their authenticator app again when they next sign in.</p>,
                    fields: [{ name: 'reason', label: 'Reason', required: true }],
                    confirmLabel: 'Reset two-step',
                    danger: true,
                    success: `${who(m)} sets up two-step sign-in again at their next sign-in.`,
                    act: (v) => api.post(`/v1/staff/members/${m.id}/two-step/reset`, { reason: v.reason }),
                  })
                }}
              >
                <ShieldOff aria-hidden="true" /> Reset two-step
              </Button>
            ) : null}
            <Button
              type="button"
              size="sm"
              variant="outline"
              className={m.active ? 'border-destructive/50 text-destructive hover:bg-destructive/10 hover:text-destructive' : ''}
              disabled={busy}
              onClick={() => {
                ask(m.active ? {
                  title: `Disable ${who(m)}?`,
                  body: <p>Their sessions end at once and they cannot sign in until re-enabled.</p>,
                  confirmLabel: 'Disable',
                  danger: true,
                  success: `${who(m)} is disabled.`,
                  act: () => api.post(`/v1/staff/members/${m.id}/disable`),
                } : {
                  title: `Enable ${who(m)}?`,
                  body: <p>They can sign in again with their role.</p>,
                  confirmLabel: 'Enable',
                  success: `${who(m)} is enabled.`,
                  act: () => api.post(`/v1/staff/members/${m.id}/enable`),
                })
              }}
            >
              {m.active ? 'Disable' : 'Enable'}
            </Button>
          </Actions>
        )
      },
    },
  ], [api, ask, busy, me.id])

  return (
    <section>
      <PageHeader
        title="Staff"
        actions={
          <Button
            type="button"
            disabled={busy}
            onClick={() => {
              ask({
                title: 'Invite a member',
                body: <p>Their email address is their username. Give them a temporary password, or leave it empty if they will sign in with the Google account of that address.</p>,
                fields: [
                  { name: 'email', label: 'Email address', required: true, type: 'email' },
                  { ...nameField },
                  { ...roleField },
                  { ...managerField },
                  officialField,
                  auditorField,
                  { name: 'password', label: 'Temporary password', type: 'password', help: passwordHelp },
                ],
                initial: { role: 'staff' },
                validate: someRole,
                confirmLabel: 'Invite',
                success: 'Invited.',
                act: (v) => api.post('/v1/staff/members', { email: v.email, name: v.name, roles: rolesOf(v), ...(v.password ? { password: v.password } : {}) }),
              })
            }}
          >
            <UserPlus aria-hidden="true" /> Invite a member
          </Button>
        }
      >
        Two roles: <strong>Staff</strong> work every queue and see Finance; <strong>Administrators</strong> also manage
        staff and see App metrics. <strong>Jackpot manager</strong> is given on its own, beside either, to whoever records
        jackpot funding. A role applies from the member’s next request; disabling a member or resetting their
        password ends their sessions at once. Every change is recorded in the audit log.
      </PageHeader>
      {view}
      <Loaded load={load} what="staff">
        {({ members }) =>
          members.length === 0 ? <Empty icon={Users}>No members yet.</Empty> : (
            <DataTable columns={columns} data={members} rowId={(m) => m.id} caption="Staff members, active first" description="Everyone who can sign in to the back office, with their roles and how they sign in. Disabled members are listed after the active ones." filter="Search by name or email" />
          )
        }
      </Loaded>
    </section>
  )
}
