package api

import "time"

// SetWebhookReadTimeout changes the body read deadline of the webhook route
// and returns a function that restores it.
func SetWebhookReadTimeout(d time.Duration) func() {
	old := webhookReadTimeout
	webhookReadTimeout = d
	return func() { webhookReadTimeout = old }
}
