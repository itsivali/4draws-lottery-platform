import {
  Banknote, Bell, ChartSpline, ChevronsUpDown, Coins, Gauge, History, IdCard, KeyRound, Landmark, LayoutDashboard, LogOut, Receipt, Search, Siren, Smartphone, Ticket,
  ShieldAlert, Sparkles, ClipboardCheck, MessageSquareWarning, Scale, Trophy, UserPen, UserRound, UserX, Users, Wallet,
} from 'lucide-react'
import { useEffect, useState, type ComponentType } from 'react'
import { BrandGlyph } from './components/BrandGlyph'
import { NameDialog } from './components/NameDialog'
import { PasswordDialog } from './components/PasswordDialog'
import { MetricsPage } from './pages/Metrics'
import { Link, NavLink, Navigate, Route, Routes, useLocation, useNavigate } from 'react-router-dom'
import { AlertWatchProvider, useAlertWatch } from './alertWatch'
import { counterTone } from './alertTone'
import { useSession } from './context'
import { ActivityPage } from './pages/Activity'
import { AlertsPage } from './pages/Alerts'
import { ClosuresPage } from './pages/Closures'
import { CompliancePage } from './pages/Compliance'
import { RegisterPage } from './pages/Register'
import { ComplaintsPage } from './pages/Complaints'
import { RafflePage } from './pages/Raffle'
import { DrawDisplayPage } from './pages/DrawDisplay'
import { DrawRoomPage } from './pages/DrawRoom'
import { RegulatorPage } from './pages/Regulator'
import { DrawsPage } from './pages/Draws'
import { FinancePage } from './pages/Finance'
import { KycPage } from './pages/Kyc'
import { OverviewPage } from './pages/Overview'
import { PaymentsPage } from './pages/Payments'
import { PayoutsPage } from './pages/Payouts'
import { PlayersPage } from './pages/Players'
import { JackpotsPage } from './pages/Jackpots'
import { TicketsPage } from './pages/Tickets'
import { StaffPage } from './pages/Staff'
import { SystemPage } from './pages/System'
import { TaxPage } from './pages/Tax'
import { TopUpsPage } from './pages/TopUps'
import { ReviewQueueProvider, useReviewQueue } from './reviewQueue'
import { roleLabels, visibleSections, type Section } from './roles'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from '@/components/ui/breadcrumb'
import { Button } from '@/components/ui/button'
import { CommandDialog, CommandEmpty, CommandGroup, CommandInput, CommandItem, CommandList, CommandSeparator } from '@/components/ui/command'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { Separator } from '@/components/ui/separator'
import {
  Sidebar, SidebarContent, SidebarFooter, SidebarGroup, SidebarGroupContent, SidebarGroupLabel, SidebarHeader, SidebarInset, SidebarMenu, SidebarMenuBadge,
  SidebarMenuButton, SidebarMenuItem, SidebarProvider, SidebarRail, SidebarTrigger, useSidebar,
} from '@/components/ui/sidebar'

const pages: Record<string, () => React.JSX.Element> = {
  '/finance': FinancePage,
  '/metrics': MetricsPage,
  '/staff': StaffPage,
  '/players': PlayersPage,
  '/tickets': TicketsPage,
  '/jackpots': JackpotsPage,
  '/topups': TopUpsPage,
  '/system': SystemPage,
  '/activity': ActivityPage,
  '/kyc': KycPage,
  '/draws': DrawsPage,
  '/raffle': RafflePage,
  '/payouts': PayoutsPage,
  '/payments': PaymentsPage,
  '/tax': TaxPage,
  '/alerts': AlertsPage,
  '/closures': ClosuresPage,
  '/compliance': CompliancePage,
  '/register': RegisterPage,
  '/complaints': ComplaintsPage,
  '/regulator': RegulatorPage,
}

const icons: Record<string, ComponentType<{ className?: string }>> = {
  '/finance': Landmark,
  '/metrics': ChartSpline,
  '/players': UserRound,
  '/tickets': Ticket,
  '/jackpots': Coins,
  '/topups': Smartphone,
  '/system': Gauge,
  '/activity': History,
  '/kyc': IdCard,
  '/draws': Trophy,
  '/raffle': Sparkles,
  '/payouts': Banknote,
  '/payments': Wallet,
  '/tax': Receipt,
  '/alerts': Bell,
  '/closures': UserX,
  '/compliance': ShieldAlert,
  '/register': ClipboardCheck,
  '/complaints': MessageSquareWarning,
  '/regulator': Scale,
  '/staff': Users,
}

/** The navigation's groups, in order; a section appears under the first group that lists it. */
const groups: { label: string; paths: string[] }[] = [
  { label: 'Money', paths: ['/finance', '/topups', '/payments', '/payouts', '/tax'] },
  { label: 'Apps', paths: ['/metrics'] },
  { label: 'Raffle', paths: ['/tickets', '/draws', '/raffle', '/jackpots'] },
  { label: 'Players', paths: ['/players', '/kyc', '/complaints', '/compliance', '/closures'] },
  { label: 'Operations', paths: ['/alerts', '/system'] },
  { label: 'Administration', paths: ['/staff', '/register', '/regulator', '/activity'] },
]

/** The Google account's photo (ADR 0035) over the member's initials, which show when there is none or it fails. */
function Avatar({ initials, photo }: { initials: string; photo?: string | null | undefined }) {
  const [failed, setFailed] = useState(false)
  // only Google's image host, as the server keeps it
  const ok = !!photo && !failed && /^https:\/\/[a-z0-9-]+\.googleusercontent\.com\//.test(photo)
  return (
    <span aria-hidden="true" className="relative flex size-9 shrink-0 items-center justify-center overflow-hidden rounded-full bg-primary-container text-sm font-bold text-primary-container-foreground ring-2 ring-card">
      {initials}
      {ok ? <img src={photo} alt="" referrerPolicy="no-referrer" className="absolute inset-0 size-full object-cover" onError={() => { setFailed(true) }} data-testid="member-photo" /> : null}
    </span>
  )
}

/** The signed-in back office: only the sections the member's roles allow are linked or routed. */
export function App() {
  const { me } = useSession()
  const { pathname } = useLocation()
  // the physical draw room and its public display fill the screen, without the navigation (ADR 0060)
  const full = /^\/raffle\/(room|display)\/([0-9a-f-]{36})$/.exec(pathname)
  if (full?.[2] && visibleSections(me.roles).some((s) => s.path === '/raffle')) {
    return full[1] === 'room' ? <DrawRoomPage drawId={full[2]} /> : <DrawDisplayPage drawId={full[2]} />
  }
  return (
    <ReviewQueueProvider>
      <AlertWatchProvider>
        <SidebarProvider>
          <Layout />
        </SidebarProvider>
      </AlertWatchProvider>
    </ReviewQueueProvider>
  )
}

function Layout() {
  const { me } = useSession()
  const { arrived, dismiss } = useReviewQueue()
  const { open: openAlerts } = useAlertWatch()
  const sections = visibleSections(me.roles)
  const { pathname } = useLocation()
  // a paging alert (or one that freezes payouts) is shown on every page until someone acknowledges it
  const critical = (openAlerts ?? []).filter((a) => a.severity === 'page' || a.freezes_payouts)
  const current = sections.find((s) => pathname === s.path || pathname.startsWith(`${s.path}/`))
  return (
    <>
      <a className="sr-only focus:not-sr-only focus:fixed focus:left-4 focus:top-4 focus:z-50 focus:rounded-lg focus:bg-card focus:px-3 focus:py-2 focus:shadow-float" href="#main">Skip to content</a>
      <AppSidebar sections={sections} />
      <SidebarInset id="main" tabIndex={-1} className="min-w-0 outline-none">
        <header className="sticky top-2 z-20 mx-2 mt-2 flex h-16 shrink-0 items-center gap-2 rounded-3xl border bg-card/90 px-4 shadow-card backdrop-blur supports-[backdrop-filter]:bg-card/75 md:mx-4">
          <SidebarTrigger className="-ml-1" />
          <Separator orientation="vertical" className="mr-1 data-[orientation=vertical]:h-4" />
          <Breadcrumb>
            <BreadcrumbList>
              <BreadcrumbItem>
                {current ? <BreadcrumbLink asChild><Link to="/">Overview</Link></BreadcrumbLink> : <BreadcrumbPage>Overview</BreadcrumbPage>}
              </BreadcrumbItem>
              {current ? (
                <>
                  <BreadcrumbSeparator />
                  <BreadcrumbItem><BreadcrumbPage>{current.label}</BreadcrumbPage></BreadcrumbItem>
                </>
              ) : null}
            </BreadcrumbList>
          </Breadcrumb>
          <div className="ml-auto flex items-center gap-3">
            <CommandMenu sections={sections} />
          </div>
        </header>
        <div className="mx-auto w-full max-w-[1200px] px-4 py-6 md:px-8 md:py-8">
          {arrived > 0 ? (
            <Alert role="status" className="mb-6 border-pending/40 bg-pending/10 [&>svg]:text-pending">
              <IdCard />
              <AlertTitle>{arrived === 1 ? 'A new identity submission is waiting for review.' : `${arrived} new identity submissions are waiting for review.`}</AlertTitle>
              <AlertDescription className="flex flex-wrap items-center gap-2">
                <Button asChild size="sm"><Link to="/kyc" onClick={dismiss}>Review now</Link></Button>
                <Button type="button" size="sm" variant="ghost" onClick={dismiss}>Dismiss</Button>
              </AlertDescription>
            </Alert>
          ) : null}
          {critical.length > 0 && pathname !== '/alerts' ? (
            <Alert role="alert" className="mb-6 border-transparent bg-hero text-primary-foreground shadow-card *:data-[slot=alert-description]:text-primary-foreground/90 [&>svg]:text-primary-foreground">
              <Siren />
              <AlertTitle>{critical.length === 1 ? critical[0]?.summary : `${critical.length} urgent alerts need attention.`}</AlertTitle>
              <AlertDescription className="flex flex-wrap items-center gap-2">
                {critical.some((a) => a.freezes_payouts) ? <span>Payouts are frozen until it is acknowledged.</span> : null}
                <Button asChild size="sm" className="bg-white text-primary hover:bg-white/90"><Link to="/alerts">Open alerts</Link></Button>
              </AlertDescription>
            </Alert>
          ) : null}
          {/* each page fades and rises in when the route changes */}
          <div key={pathname} className="animate-page-in">
          <Routes>
            <Route path="/" element={<OverviewPage />} />
            {sections.map((s) => {
              const Page = pages[s.path]
              return Page ? <Route key={s.path} path={s.path} element={<Page />} /> : null
            })}
            <Route path="*" element={<Navigate to="/" replace />} />
          </Routes>
          </div>
        </div>
      </SidebarInset>
    </>
  )
}

function AppSidebar({ sections }: { sections: Section[] }) {
  const { me, signOut, updateMe } = useSession()
  const { queue } = useReviewQueue()
  const { open: openAlerts } = useAlertWatch()
  const alerting = openAlerts?.length ?? 0
  const alertTone = counterTone(openAlerts ?? [])
  const { pathname } = useLocation()
  const { isMobile, setOpenMobile } = useSidebar()
  const close = () => { if (isMobile) setOpenMobile(false) }
  const waiting = queue && queue.waiting > 0 ? queue.waiting : 0
  const initials = me.name.split(/\s+/).filter(Boolean).slice(0, 2).map((w) => w[0]?.toUpperCase() ?? '').join('')
  const roles = me.roles.map((r) => roleLabels[r]).join(', ') || 'No role'
  const [changing, setChanging] = useState(false)
  const [renaming, setRenaming] = useState(false)
  return (
    <Sidebar collapsible="icon" variant="floating">
      <SidebarHeader>
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton size="lg" asChild tooltip="Overview">
              <Link to="/" onClick={close}>
                <span aria-hidden="true" className="flex size-10 shrink-0 items-center justify-center rounded-xl bg-hero text-primary-foreground shadow-card">
                  <BrandGlyph className="size-6" />
                </span>
                <span className="grid flex-1 text-left leading-tight">
                  <span className="truncate font-display text-lg font-extrabold tracking-tight">4draws</span>
                  <span className="truncate text-xs text-muted-foreground">Back office</span>
                </span>
              </Link>
            </SidebarMenuButton>
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarHeader>
      <SidebarContent>
        <nav aria-label="Back office" className="contents">
          <SidebarGroup>
            <SidebarGroupContent>
              <SidebarMenu>
                <SidebarMenuItem>
                  <SidebarMenuButton asChild isActive={pathname === '/'} tooltip="Overview">
                    <NavLink to="/" end onClick={close}><LayoutDashboard /><span>Overview</span></NavLink>
                  </SidebarMenuButton>
                </SidebarMenuItem>
              </SidebarMenu>
            </SidebarGroupContent>
          </SidebarGroup>
          {groups.map((g) => {
            const items = g.paths.map((p) => sections.find((s) => s.path === p)).filter((s): s is Section => s !== undefined)
            if (items.length === 0) return null
            return (
              <SidebarGroup key={g.label}>
                <SidebarGroupLabel>{g.label}</SidebarGroupLabel>
                <SidebarGroupContent>
                  <SidebarMenu>
                    {items.map((s) => {
                      const Icon = icons[s.path] ?? LayoutDashboard
                      const active = pathname === s.path || pathname.startsWith(`${s.path}/`)
                      return (
                        <SidebarMenuItem key={s.path}>
                          <SidebarMenuButton asChild isActive={active} tooltip={s.label}>
                            <NavLink to={s.path} onClick={close}>
                              <Icon />
                              <span>{s.label}</span>
                              {s.path === '/kyc' && waiting > 0 ? <span className="sr-only">, {waiting} waiting</span> : null}
                              {s.path === '/alerts' && alerting > 0 ? <span className="sr-only">, {alerting} open{alertTone.needs ? `, ${alertTone.needs}` : ''}</span> : null}
                            </NavLink>
                          </SidebarMenuButton>
                          {s.path === '/kyc' && waiting > 0 ? (
                            <SidebarMenuBadge aria-hidden="true" className="rounded-full bg-primary px-1.5 text-primary-foreground">{waiting}</SidebarMenuBadge>
                          ) : null}
                          {s.path === '/alerts' && alerting > 0 ? (
                            <SidebarMenuBadge aria-hidden="true" data-tone={alertTone.tone} className={`rounded-full px-1.5 ${alertTone.className}`}>{alerting}</SidebarMenuBadge>
                          ) : null}
                        </SidebarMenuItem>
                      )
                    })}
                  </SidebarMenu>
                </SidebarGroupContent>
              </SidebarGroup>
            )
          })}
        </nav>
      </SidebarContent>
      <SidebarFooter>
        <SidebarMenu>
          <SidebarMenuItem>
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <SidebarMenuButton size="lg" className="data-[state=open]:bg-sidebar-accent data-[state=open]:text-sidebar-accent-foreground">
                  <Avatar initials={initials} photo={me.photo_url} />
                  <span className="grid flex-1 text-left text-sm leading-tight">
                    <span className="truncate font-medium">{me.name}</span>
                    <span className="truncate text-xs text-muted-foreground">{roles}</span>
                  </span>
                  <ChevronsUpDown aria-hidden="true" className="ml-auto size-4" />
                </SidebarMenuButton>
              </DropdownMenuTrigger>
              <DropdownMenuContent side={isMobile ? 'bottom' : 'right'} align="end" sideOffset={4} className="min-w-56 rounded-lg">
                <DropdownMenuLabel className="font-normal">
                  <span className="block truncate text-xs text-muted-foreground">Signed in with</span>
                  <span className="block truncate font-medium">{me.email}</span>
                </DropdownMenuLabel>
                <DropdownMenuSeparator />
                <DropdownMenuItem onSelect={() => { setRenaming(true) }}><UserPen /> Change name</DropdownMenuItem>
                <DropdownMenuItem onSelect={() => { setChanging(true) }}><KeyRound /> {me.has_password === false ? 'Set a password' : 'Change password'}</DropdownMenuItem>
                <DropdownMenuItem onSelect={signOut}><LogOut /> Sign out</DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
            <PasswordDialog open={changing} onClose={() => { setChanging(false) }} />
            <NameDialog open={renaming} onClose={() => { setRenaming(false) }} onSaved={updateMe} />
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarFooter>
      <SidebarRail />
    </Sidebar>
  )
}


/** ⌘K: jump to a section or sign out. */
function CommandMenu({ sections }: { sections: Section[] }) {
  const [open, setOpen] = useState(false)
  const navigate = useNavigate()
  const { signOut } = useSession()
  useEffect(() => {
    const down = (e: KeyboardEvent) => {
      if (e.key === 'k' && (e.metaKey || e.ctrlKey)) { e.preventDefault(); setOpen((o) => !o) }
    }
    document.addEventListener('keydown', down)
    return () => { document.removeEventListener('keydown', down) }
  }, [])
  const go = (path: string) => { setOpen(false); void navigate(path) }
  return (
    <>
      <Button type="button" variant="outline" size="sm" className="hidden h-10 w-64 justify-start gap-2 bg-background px-4 font-normal text-muted-foreground md:inline-flex" onClick={() => { setOpen(true) }}>
        <Search aria-hidden="true" />
        <span>Jump to a section…</span>
        <kbd aria-hidden="true" className="pointer-events-none ml-auto rounded-md border bg-card px-1.5 font-mono text-[11px] font-medium">⌘K</kbd>
      </Button>
      <Button type="button" variant="ghost" size="icon-sm" className="md:hidden" aria-label="Jump to a section" onClick={() => { setOpen(true) }}><Search /></Button>
      <CommandDialog open={open} onOpenChange={setOpen} title="Jump to" description="Search the back office's sections">
        <CommandInput placeholder="Jump to a section…" />
        <CommandList>
          <CommandEmpty>No section matches.</CommandEmpty>
          <CommandGroup heading="Sections">
            <CommandItem value="Overview" onSelect={() => { go('/') }}><LayoutDashboard /> Overview</CommandItem>
            {sections.map((s) => {
              const Icon = icons[s.path] ?? LayoutDashboard
              return <CommandItem key={s.path} value={s.label} onSelect={() => { go(s.path) }}><Icon /> {s.label}</CommandItem>
            })}
          </CommandGroup>
          <CommandSeparator />
          <CommandGroup heading="Session">
            <CommandItem value="Sign out" onSelect={() => { setOpen(false); signOut() }}><LogOut /> Sign out</CommandItem>
          </CommandGroup>
        </CommandList>
      </CommandDialog>
    </>
  )
}
