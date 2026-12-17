package loop

// Live steering of a running Responses call (agent._steer). The Responses provider (internal/providers/responses,
// Responses.sendWS) installs the sender with SetSteer for the length of a WebSocket call and clears it after; an
// interface that someone types into sets Steerable and sends what they type with SteerLive.

func (a *Agent) setSteer(f func(string) bool) {
	a.mu.Lock()
	a.steer = f
	a.mu.Unlock()
}

// SteerReady reports whether a steerable call is running (agent._steer is not None).
func (a *Agent) SteerReady() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.steer != nil
}

// SteerLive is the `steer(text)` half of queue_message: hand the text to the running call, which sends it as
// `response.steer` (or holds it until the response has an id). It returns false when no steerable call is running or
// the call has stopped taking messages; the caller keeps the message for the next call (the inbox).
func (a *Agent) SteerLive(text string) bool {
	a.mu.Lock()
	f := a.steer
	a.mu.Unlock()
	return f != nil && f(text)
}
