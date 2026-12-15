import { useEffect } from 'react'
import { BrandGlyph } from '../components/BrandGlyph'
import { Loaded } from '../components/ui'
import { useSession } from '../context'
import { kes } from '../format'
import { useLoad } from '../hooks'
import type { DrawDisplay } from '../types'

/**
 * The public screen for the room or the stream (ADR 0060). It shows only what is confirmed: each prize and, once a
 * second official has confirmed it, the number on its slip. No players, no ticket numbers, no controls. Open it on the
 * screen's own browser, signed in as a member who may read draws (an auditor account suits it).
 */
export function DrawDisplayPage({ drawId }: { drawId: string }) {
  const { api } = useSession()
  const load = useLoad((signal) => api.get<DrawDisplay>(`/v1/staff/physical/draws/${drawId}/display`, undefined, { signal }), [drawId])
  const { reload } = load
  useEffect(() => {
    const t = window.setInterval(reload, 2000)
    return () => { window.clearInterval(t) }
  }, [reload])
  return (
    <div className="grid min-h-dvh bg-hero p-[3vw] text-primary-foreground">
      <Loaded load={load} what="the draw">
        {(d) => {
          const current = d.positions.find((p) => p.rank === d.current_rank)
          const banner = d.session_status === 'on_hold' ? 'The draw is on hold' : d.session_status === 'paused' ? 'The draw is paused'
            : d.confirming ? 'Confirming the number drawn…' : d.status === 'conducted' ? 'All prizes drawn · results await official approval'
              : d.status === 'approved' || d.status === 'paid' ? 'Official results' : current ? `Now drawing prize ${current.rank}` : 'Preparing the draw'
          return (
            <div className="grid content-start gap-[3vh]">
              <header className="flex flex-wrap items-center gap-6">
                <span className="flex items-center gap-3 font-display text-[4vh] font-bold"><BrandGlyph className="size-[6vh]" /> 4DRAWS</span>
                <span className="text-[2.6vh] opacity-90">Official physical raffle · <span className="capitalize">{d.draw_type}</span> draw · {d.period_start === d.period_end ? d.period_start : `${d.period_start} – ${d.period_end}`}</span>
                <span className="ml-auto font-mono text-[3vh] tracking-wide">{d.reference}</span>
              </header>
              {d.sandbox ? <p className="m-0 rounded-2xl bg-white/15 px-6 py-3 text-center text-[3vh] font-bold">PRACTICE DRAW · NOT A REAL RESULT</p> : null}
              <p className="m-0 text-center text-[5vh] font-semibold" role="status" aria-live="polite">{banner}</p>
              <ol className="m-0 grid list-none gap-[2vh] p-0">
                {d.positions.map((p) => (
                  <li key={p.rank} className={`flex items-center gap-[3vw] rounded-3xl px-[3vw] py-[2.5vh] ${p.rank === d.current_rank ? 'bg-white text-foreground' : 'bg-white/10'}`}>
                    <span className="text-[4.5vh] font-bold">Prize {p.rank}</span>
                    <span className="text-[4vh] tabular-nums opacity-90">{kes(p.amount_kes)}</span>
                    <span className="ml-auto font-mono text-[9vh] font-black leading-none tracking-[0.12em]" aria-label={p.confirmed ? `Entry ${p.entry_ref ?? ''}` : 'Not yet drawn'}>
                      {p.confirmed ? p.entry_ref : '·'.repeat(6)}
                    </span>
                  </li>
                ))}
              </ol>
              <footer className="flex flex-wrap justify-between gap-4 text-[2.4vh] opacity-90">
                <span>{d.entries.toLocaleString('en-KE')} eligible entries · prize fund {kes(d.prize_fund_kes)}</span>
                <span>Numbers appear once two officials have confirmed them. Results are final once approved.</span>
              </footer>
            </div>
          )
        }}
      </Loaded>
    </div>
  )
}
