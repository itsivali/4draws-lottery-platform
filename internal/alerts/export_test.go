package alerts

import "time"

// Ages and MaskMSISDN expose the wording helpers to the tests.
var (
	Ages       = ages
	MaskMSISDN = maskMSISDN
	FirstLine  = firstLine
)

// FastRetries makes the delivery retries immediate for a test, and undoes it at the end.
func FastRetries(t interface{ Cleanup(func()) }) {
	old := attemptWaits
	attemptWaits = []time.Duration{time.Millisecond, time.Millisecond}
	t.Cleanup(func() { attemptWaits = old })
}

// WithNow fixes the webhook's signature clock.
func (w Webhook) WithNow(f func() time.Time) Webhook {
	w.now = f
	return w
}
