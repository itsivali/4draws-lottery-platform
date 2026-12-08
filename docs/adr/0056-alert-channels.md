# 0056. Alerts reach people: Telegram, chat-aware webhooks, retries and a test button

Status: accepted
Date: 2026-12-08

## Context
On 2026-12-08 the deployed API logged every alert as `alert event (no ALERT_WEBHOOK_URL: logged only)`: six
unconfirmed top-ups paged for a day and nobody was told. The only webhook format was Slack's (`text`), so pointing it at
Discord, a Teams workflow or Telegram would have failed or shown nothing; one timeout waited for the next 5-minute
watch; receivers could not tell our payloads from anyone's; and nothing let an operator check a channel worked.

## Decision
- **Telegram** is a channel of its own (`ALERT_TELEGRAM_BOT_TOKEN`, `ALERT_TELEGRAM_CHAT_ID`, both or neither): the
  bot's `sendMessage`, HTML-escaped, with an *Open in back office* button. Pages ring; warnings, resolutions and tests
  arrive silently. The token is in the request URL, so neither is ever logged; Telegram's own refusal ("chat not
  found") is, to help fix the setting.
- **The webhook speaks each service's format**, chosen from the URL's host or `ALERT_WEBHOOK_FORMAT`: Slack (a coloured
  attachment with a link), Discord (an embed; mentions disabled), a Teams workflow (an Adaptive Card with a button),
  Google Chat (text with a link), or generic JSON (`event`, `text`, `alert`, `link`), signed with
  `ALERT_WEBHOOK_SECRET` when set (`X-4draws-Signature: sha256=HMAC(timestamp.body)`, `X-4draws-Timestamp`).
- **Retries.** A timeout, 429 or 5xx is asked again after 1 s and 3 s (longer when the service's `Retry-After`, or
  Telegram's `retry_after`, asks, up to 15 s); a 4xx is not. Whatever still fails is sent again at the next watch, as
  before.
- **A test button.** Admins can send a test to every channel from the System page (or `lotteryctl alerts test`); each
  channel's result is shown and audited (`alert.test_sent`). With no channel configured the result says alerts only
  reach the log.
- **The sidebar's Alerts counter** takes the back office's indigo once every open alert has been taken on, a soft amber
  while a warning waits, and a soft red tint only while a page or payout freeze is unacknowledged; never a solid red.

## Consequences
- An operator must still create the bot and set the two Telegram variables on Render (secrets: never in the repository).
- If one channel works and another fails, the failed one is not retried for that event (as before): the System page's
  test shows which.
