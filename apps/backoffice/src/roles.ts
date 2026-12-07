import type { Role } from './types'

export interface Section { path: string; label: string; roles: Role[] }

/**
 * The back office's sections and the role each needs (ADR 0019). `staff` opens every operational queue and the
 * finance dashboard; `admin` opens everything, and only admins see the Staff and App metrics pages. The API checks
 * again on every call.
 */
export const sections: Section[] = [
  { path: '/finance', label: 'Finance', roles: ['staff'] },
  { path: '/metrics', label: 'App metrics', roles: ['admin'] },
  { path: '/players', label: 'Players', roles: ['staff'] },
  { path: '/tickets', label: 'Tickets', roles: ['staff'] },
  { path: '/jackpots', label: 'Jackpots', roles: ['staff', 'jackpot_manager'] },
  { path: '/topups', label: 'Top-ups', roles: ['staff'] },
  { path: '/kyc', label: 'Identity review', roles: ['staff'] },
  { path: '/draws', label: 'Draws', roles: ['staff'] },
  { path: '/raffle', label: 'Live draw', roles: ['staff'] },
  { path: '/payouts', label: 'Payouts', roles: ['staff'] },
  { path: '/payments', label: 'Payments', roles: ['staff'] },
  { path: '/tax', label: 'KRA tax', roles: ['staff'] },
  { path: '/alerts', label: 'Alerts', roles: ['staff'] },
  { path: '/compliance', label: 'Compliance', roles: ['staff'] },
  { path: '/system', label: 'System status', roles: ['staff'] },
  { path: '/register', label: 'Compliance register', roles: ['staff'] },
  { path: '/regulator', label: 'Regulator reports', roles: ['admin'] },
  { path: '/activity', label: 'Activity log', roles: ['admin'] },
  { path: '/closures', label: 'Account closures', roles: ['staff'] },
  { path: '/complaints', label: 'Complaints', roles: ['staff'] },
  { path: '/staff', label: 'Staff', roles: ['admin'] },
]

export const roleLabels: Record<Role, string> = {
  admin: 'Administrator',
  staff: 'Staff',
  jackpot_manager: 'Jackpot manager',
}

export const roleDescriptions: Record<Role, string> = {
  admin: 'Everything staff can do, plus the Staff page (members, roles, passwords), App metrics and the Activity log.',
  staff: 'Identity review, tickets, top-ups, payments, draws, jackpots (to read), payouts, KRA tax, alerts, system status, account closures and the Finance dashboard.',
  jackpot_manager: 'Records manual funding of the four jackpots and reverses entries made by mistake (ADR 0044). Never implied by another role; nobody can grant it to themselves.',
}

/**
 * Whether roles allow something needing one of `needed`. An administrator may do everything staff may; the jackpot
 * manager's funding is never implied, so check it with `holds`.
 */
export function can(roles: Role[], ...needed: Role[]): boolean {
  return (roles.includes('admin') && needed.some((r) => r !== 'jackpot_manager')) || needed.some((r) => roles.includes(r))
}

/** Whether the member holds the role itself (no role implies another). */
export function holds(roles: Role[], role: Role): boolean {
  return roles.includes(role)
}

export function visibleSections(roles: Role[]): Section[] {
  return sections.filter((s) => can(roles, ...s.roles))
}
