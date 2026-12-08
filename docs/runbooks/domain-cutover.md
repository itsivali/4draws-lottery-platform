# Moving to 4draws.co.ke

The product was renamed 4draws on 2026-11-11 and `4draws.co.ke` was registered with Safaricom the same day. This is
the one-time move from `tajirika.co.ke`. The change that carries this file switches every address in the repository;
**merge it only after steps 1 to 3**, or the web app is built against an API address that does not answer yet.

Nothing here touches player data, the ledger or M-Pesa money. The old addresses keep working throughout.

## 1. Render: add the new custom domains (owner, dashboard)

For each service, *Settings → Custom Domains → Add*:

| Service | Add | Keep |
|---|---|---|
| `lottery-web` | `4draws.co.ke`, `www.4draws.co.ke` | `tajirika.co.ke`, `www.tajirika.co.ke` |
| `lottery-api` | `api.4draws.co.ke` | `api.tajirika.co.ke` |
| `lottery-backoffice` | `backoffice.4draws.co.ke` | `backoffice.tajirika.co.ke` |

Render shows the DNS target for each (a CNAME to the service's `onrender.com` name; an A record for the bare domain).

## 2. Safaricom DNS: point the names (owner, domains.safaricom.co.ke)

Create exactly the records Render shows in step 1:

| Name | Type | Value |
|---|---|---|
| `4draws.co.ke` | A (or ALIAS/ANAME) | the address Render gives for `lottery-web` |
| `www` | CNAME | `lottery-web`'s `onrender.com` name |
| `api` | CNAME | `lottery-api`'s `onrender.com` name |
| `backoffice` | CNAME | `lottery-backoffice`'s `onrender.com` name |

## 3. Wait for the certificates, then check

Render issues a certificate for each name once DNS answers (minutes to an hour).

```sh
curl -fsS https://api.4draws.co.ke/readyz
curl -fsSI https://4draws.co.ke/ | head -1
curl -fsSI https://backoffice.4draws.co.ke/ | head -1
```

## 4. Render: allow the new origins (owner, dashboard)

`lottery-api` → Environment → `CORS_ALLOWED_ORIGINS`: add `https://4draws.co.ke` and
`https://backoffice.4draws.co.ke`, **keeping** the tajirika ones for now. Save (the API restarts).

## 5. Merge the change

It sets, in `render.yaml`: `PUBLIC_BASE_URL` (the M-Pesa callback address), the web app's and the back office's
`API_BASE_URL`, the links in mail (`WEB_APP_URL`, `BACKOFFICE_URL`); and in the web app: the canonical address, the
sitemap, robots.txt, the share image and the policy pages' addresses. Render rebuilds all three services.

Then check: sign in at https://4draws.co.ke, make a sandbox top-up (the STK prompt names 4draws and its callback now
arrives at `api.4draws.co.ke`), and open the back office.

## 6. M-Pesa: register the paybill addresses again

STK callbacks follow `PUBLIC_BASE_URL` on their own. The paybill (C2B) validation and confirmation addresses are
registered with Safaricom once, so register them again on the new host: back office → **System → Money → Paybill
addresses → Re-register paybill URLs** (admins). The API registers its own `PUBLIC_BASE_URL` with the credentials it
already holds; nobody copies a secret. The result and the last attempt show there and in the audit log
(`paybill.urls_registered` / `paybill.urls_register_failed`). From a shell instead:
`go run ./cmd/lotteryctl payments c2b-register` (see `docs/runbooks/payments-operations.md`).

Until then paybill payments still arrive on the old host, which keeps working.

## 7. Search engines and sign-in providers

- Google Search Console: add `4draws.co.ke`, submit `https://4draws.co.ke/sitemap.xml`, and use *Change of address*
  from the `tajirika.co.ke` property (`docs/runbooks/web-seo.md`).
- Google sign-in: add `https://4draws.co.ke` and `https://backoffice.4draws.co.ke` to the web clients' authorised
  JavaScript origins. Apple sign-in (when set up): the new domains and return URLs.
- Mail: when a sender on `@4draws.co.ke` exists, change `SMTP_FROM` in the dashboard. Staff accounts keep the email
  addresses they were created with.

## 8. Retire the old domain (done 2026-12-08)

- **API and back office:** `api.tajirika.co.ke` and `backoffice.tajirika.co.ke` were removed from their Render
  services and their Safaricom DNS records deleted, after the paybill addresses were registered on
  `api.4draws.co.ke` from the back office (System → Money → Paybill addresses; Daraja accepted).
- **Player web app:** `tajirika.co.ke` and `www.tajirika.co.ke` belong to the `tajirika-redirect` static site
  (`render.yaml`), which answers every path with a 301 to the same path on `https://4draws.co.ke`, query string kept
  (`www` first redirects to the apex: two hops). Render's redirect rules match paths, not hosts, so this cannot be a
  rule on `lottery-web`. DNS needed no change: the apex A record is Render's shared address and `www` is a CNAME to
  the apex.
- **CORS:** `CORS_ALLOWED_ORIGINS` on `lottery-api` lists only `https://4draws.co.ke`, `https://backoffice.4draws.co.ke`
  and the two static sites' onrender.com addresses.

Check at any time:

```sh
curl -sI https://tajirika.co.ke/terms/ | grep -i '^location'      # https://4draws.co.ke/terms/
curl -sI https://www.tajirika.co.ke/ | grep -i '^location'        # https://tajirika.co.ke/
```

Still to keep in mind: keep `tajirika.co.ke` registered with Safaricom for as long as old links and bookmarks matter
(if it lapses the redirects stop); the remaining step 7 items (Search Console change of address, sign-in origins,
`SMTP_FROM`) are separate.

**Doing it again without the dashboard:** the Blueprint's auto-sync is off, and its *Manual sync* applies the whole of
`render.yaml` at once, without a preview. Custom domains and environment variables have no Render CLI command; Render's
API does them (`/v1/services/{id}/custom-domains`, `/v1/services/{id}/env-vars/{key}`), and an environment change
takes effect at the next deploy.
