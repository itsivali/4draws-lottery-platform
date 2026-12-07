# 0051. The regulator boundary

Status: accepted
Date: 2026-12-07

## Context
The regulations require secure access for the Gambling Regulatory Authority, integration with its central monitoring
system (LN 112 regs 41(e), 44; GCA-11) and a daily check against the national self-exclusion register (regs 68–75;
GCA-07). The Authority has published no interface for either. When it does, the platform should be able to connect
without changes across the codebase, and nothing it will want should be lost in the meantime.

## Decision
- One module, `internal/regulator`, is the only place that talks to the Authority. Two interfaces mark the boundary:
  - **`Reporter`** sends a report and returns the Authority's receipt.
  - **`ExclusionRegister`** answers whether a national ID is on the national register.

  Neither has an implementation, because there is nothing to implement against. Each is one adapter away.
- What the Authority will need is **collected now**, hourly, into an outbox (`regulator.outbox`):
  - **draw results:** each approved draw, with its certificate and the certificate's hash;
  - **daily returns:** each finished Nairobi day: tickets sold and refunded, top-ups, withdrawals, prizes paid, new
    players, time-outs, self-exclusions, complaints lodged and answered;
  - **audit anchors:** the head of the day's last clean audit chain check (ADR 0048), so the Authority can hold the
    log to it;
  - **complaint referrals:** complaints referred to the regulator (ADR 0050).

  Each report is collected once (unique per kind and subject). Its contents are kept byte for byte (`json`, not
  `jsonb`) with their SHA-256, and a trigger refuses any change to them or any deletion.
- **Until an adapter exists**, an admin downloads a report on the back office's *Regulator reports* page, submits it
  as the Authority asks, and records the Authority's reference. A submission is recorded once and audited
  (`regulator.report_submitted`).
- **Once an adapter is configured**, the hourly job sends the waiting reports. A report the Authority refuses stays
  waiting, with its attempt count and error, and is sent again on the next run.

## Consequences
- The daily figures are counts and sums from each module's tables, read-only. They are a starting point: the
  Authority's return will decide the final fields, and the payload is versioned only by its date.
- Nothing calls `ExclusionRegister` yet. When the register exists, sign-up, top-up and purchase checks call it
  alongside the operator's own self-exclusion (`rg`).
