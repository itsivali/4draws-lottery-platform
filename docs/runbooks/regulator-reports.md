# Runbook: reports for the regulator (ADR 0051)

The platform collects, every hour, what the Gambling Regulatory Authority will receive:

| Report | When | What |
|---|---|---|
| Draw result | when a draw is approved | the draw, its period and its certificate with the certificate's hash |
| Daily return | for each finished Nairobi day | tickets sold and refunded, top-ups, withdrawals, prizes paid, new players, time-outs, self-exclusions, complaints lodged and answered |
| Audit log anchor | for each day with a clean audit chain check | the chain's head: holding it pins the audit log up to that day (ADR 0048) |
| Complaint referred | when a complaint is referred to the regulator | its reference, category, dates and what was referred |

**Until the Authority publishes an interface, nothing is sent automatically.** On *Administration → Regulator
reports* (admins):

1. **Waiting** lists what has not been submitted. **View** shows a report. **Download** gives the file exactly as it
   was collected; its SHA-256 is shown with it, and the file will always match it.
2. Submit the file as the Authority asks (its portal, email or letter).
3. **Record submission** with the reference the Authority gave. It moves to **Submitted**. It cannot be recorded
   twice or changed, and it is audited.

A report's contents never change. If something was wrong in what the platform recorded, correct it at the source
(for example, refund a ticket) and explain it to the Authority with the next day's return. The old report stays as it
was.

**When the Authority publishes its interface,** an engineer implements `regulator.Reporter` (and
`regulator.ExclusionRegister` for the national self-exclusion register) and configures it. From then on, the hourly
job sends what is waiting; a report the Authority refuses stays *Waiting* with the error and is sent again.
