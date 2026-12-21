package channels

// Wake makes every channel worker look for due deliveries now instead of at
// its next tick. A caller that moves deliveries to pending outside Dispatch
// (the API releasing a held page) calls it.
func (o *Outbox) Wake() { o.wakeAll() }
