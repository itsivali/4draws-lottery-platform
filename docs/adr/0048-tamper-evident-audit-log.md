# 0048. A tamper-evident audit log

Status: accepted
Date: 2026-12-07

## Context
The audit log (`audit.audit_log`) is append-only: triggers refuse updates and deletes, and the application roles
cannot change it. Someone with the database's owner credentials can still turn the triggers off and change, remove or
add rows, and nothing would show it. The brief's compliance controls ask for an audit hash chain, so that any such
change is detected.

## Decision
- Audit rows are **sealed** into a separate append-only chain (`audit.audit_chain`). Each link is
  HMAC-SHA256(key, previous link ‖ the row), where the row is every column, length-prefixed, so no two rows encode
  alike. The key is derived from the deployment's `AUTH_KEY` (`audit.ChainKey`). Someone with only database access
  cannot compute a link, so they cannot forge the chain again after a change.
- Sealing happens **after commit**, in a job that runs every minute and takes rows in the order it finds them, not in
  each audited transaction. Writing an audit row never waits on a global lock, so purchases, top-ups and sign-ins are
  not slowed. One sealer runs at a time (an advisory lock). A row written by a transaction that commits late is still
  sealed, by the next run, if it is dated within an hour of the last seal.
- The chain is **verified** every day, on request by an admin (*Activity log* → *Tamper check*, audited as
  `audit.chain.verified`) and by `lotteryctl audit verify`. A check recomputes every link from the rows and stores its
  result (`audit.audit_chain_checks`). It reports:
  - a row changed after it was sealed;
  - a row removed;
  - links missing;
  - rows older than an hour that were never sealed (slipped in with an old date).
  Each change is reported once: a link is checked against both the stored link before it and the one that should
  have been there.
- The **head** (the last link) is shown after each check. Kept outside the platform by the owner, it pins the log up
  to that point even against someone who has both the database and the key.

## Consequences
- Audit rows are tamper-evident from a minute after they are written. The last minute's rows are protected only by
  the append-only triggers until the next seal.
- A new `AUTH_KEY` makes the existing chain unverifiable. Rotating it needs a re-seal from a checked head, which is
  a deliberate operation still to be written; the secrets runbook says so.
- The GRA adapter boundary (still to come) can carry the head to the regulator as an external anchor.
