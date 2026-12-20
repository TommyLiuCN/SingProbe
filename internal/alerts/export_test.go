package alerts

import "net/http"

// Tests inject an in-memory transport. The production client never accepts a
// custom dialer or relaxed address policy from API clients.
func (e *Engine) SetTestTransport(rt http.RoundTripper) { e.client.Transport = rt }
