# 0049. The compliance register

Status: accepted
Date: 2026-12-07

## Context
The requirements the platform must meet (gambling law, data protection, AML, the app stores) lived in a Markdown
matrix (`docs/compliance/requirements-matrix.md`) and an evidence register beside it. Nobody could see in the back
office where each one stood or who owned it. Nothing reminded anyone when a licence neared expiry or a review was due.
The brief asks for a requirements register and a licence workspace.

## Decision
- The register lives in the database (`compliance.requirements`), **seeded from the matrix** (34 rows, researched
  2026-11-07). Statuses are brought up to 2026-12-07: loss and spending limits and reality checks are built, the audit
  log is tamper-evident, and tax is out of scope (owner).
- A requirement has a status, an owner, a review date, notes and how the platform meets it. The statuses are those of
  the evidence register, plus `counsel`, `owner` and `review` from the matrix. Technical work never makes a
  requirement `externally_approved`: only a document from the regulator, a lab or a store does.
- **Evidence** records what proves a requirement: where it is kept and, for a file, its SHA-256. Evidence is
  append-only; a better document is added, never swapped in.
- **Licences**, permits and registrations (`compliance.licences`) carry their issuer, reference, status, dates and
  where the document is kept. They are seeded with placeholders for the GRA licence and the ODPC registration.
- Every change, to a requirement or a licence, is made by a named staff member **with a reason**. The fields that
  changed are kept (before and after, append-only) and audited (`compliance.requirement.updated`,
  `compliance.evidence.added`, `compliance.licence.added`, `compliance.licence.updated`).
- Every staff member reads the register (*Compliance register* in the back office). Admins change it.
- **Alerts:** a licence held that expires within 60 days warns (`licence.expiring`), one past its expiry pages
  (`licence.expired`), and a requirement past its review date warns (`compliance.review_overdue`).

## Consequences
- The Markdown matrix stays as the research record with its sources. The register is the live state.
- The register records what counsel and the regulator decide; it does not decide what the law requires.
