# 0050. Complaints and disputes

Status: accepted
Date: 2026-12-07

## Context
Players could complain only by email to support@ (terms, clause 20). Nothing recorded a complaint, its deadline or its
outcome. LN 112 reg 90 asks the operator to keep records of complaints, and the register lists the complaints log as
missing (GCA-21).

## Decision
- A **complaint** (`complaints.complaints`) is lodged by a player in the app (*Account → Help → Complaints*), or logged
  by staff from an email, a call or a letter. Staff log it for a player's account, or with a contact to answer when
  there is no account. It has a reference (`C-<year>-<number>`) to quote, a category, what happened and what it
  concerns (an M-Pesa receipt, a ticket number, a draw).
- **Deadlines:** acknowledge within **48 hours** and answer in writing within **14 days**. These are placeholders
  until the owner and counsel confirm the regulator's timelines. A missed acknowledgement warns
  (`complaint.unacknowledged`); a missed answer pages (`complaint.late`).
- **Steps** (`complaints.events`, append-only, audited as `complaint.<step>`): lodged, acknowledged, assigned, note,
  reply, the player's message, resolved, escalated, reopened. Replies, the outcome and an escalation are shown to the
  player. Notes and who handles the complaint stay with staff, and the player sees staff as "4draws", never by name.
- A reply can **wait for the player** (`awaiting_player`); the player's answer hands it back. Resolving needs the
  outcome with its reasons and whether the complaint was **upheld**. **Escalated** records that it went to the
  regulator. A complaint can be **reopened**: the earlier outcome stays in its steps but no longer stands.
- Every staff member works the queue (*Complaints* in the back office, open ones by the soonest deadline). Players lodge
  at most five complaints a day.

## Consequences
- The terms point players to the app first; email stays open.
- Once this ships, the owner can mark GCA-21 in the register with this as its evidence.
