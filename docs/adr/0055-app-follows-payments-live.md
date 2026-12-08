# 0055. The app follows top-ups on the live payment stream

Status: accepted
Date: 2026-12-08

## Context
`GET /v1/payments/events` (server-sent events) has streamed every payment change since 2026-10, but the app only
polled `GET /v1/payments/{id}`. A browser's `EventSource` cannot send the `Authorization: Bearer` header the stream
requires, and Flutter Web's default HTTP client buffers whole responses, so the web build could not read it.

Render serves long responses (up to 100 minutes per request, by its own guidance), keeps a stream open while bytes
flow, and closes every connection when an instance is replaced (a deploy). The server writes a heartbeat every 25 s
and ends a stream with `expired` when the access token (10 minutes) lapses, well inside both limits.

## Decision
- The app reads the stream with an ordinary authenticated GET whose body is read as it arrives: the Fetch API in CORS
  mode on the web (`package:fetch_client`), dart:io elsewhere. No token goes in a URL.
- `PaymentEvents` holds the stream open only while a top-up is being followed (sending, waiting, still waiting), and
  closes it in the background. It reconnects at once after `expired` (with a fresh token), after a deploy or a network
  drop with backoff from 1 s to a minute (never sooner than `Retry-After`), and when the stream is silent for 70 s.
  Each connection starts with the server's snapshot, so changes missed while disconnected arrive.
- A `payment` event is applied to the followed top-up as if a poll had answered it. While the stream is live the app
  still polls every 30 s as a safety net; without it, polling returns to the server's pace (ADR 0054). The stream is
  an accelerator, never the source of truth.

## Consequences
- A top-up shows *Credited* the moment the server settles it, with fewer requests while it waits.
- One more long-lived connection per player following a top-up (the server allows 3 per player, 60 an hour).
