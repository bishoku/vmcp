package audit

// LocalCapture is keyed by immutable resource ID in the stored policy.
// A missing entry always means off. Tool keys are native upstream names.
type LocalCapture struct {
	Server Capture            `json:"server"`
	Tools  map[string]Capture `json:"tools,omitempty"`
}

func (c Capture) Limit(local Capture) Capture {
	return Capture{Request: c.Request && local.Request, Response: c.Response && local.Response}
}

// Keep global scopes intact. They also control whether protocol attempts
// produce metadata. Each operation pins its own independent body limits.
func (e *Event) LimitVirtual(c Capture)  { e.virtualCapture = &c }
func (e *Event) LimitProvider(c Capture) { e.providerCapture = &c }
func (e Event) capture(scope string) Capture {
	c := e.Policy.Scopes[scope]
	if scope == "virtual" && e.virtualCapture != nil {
		return c.Limit(*e.virtualCapture)
	}
	if scope == "upstream" && e.providerCapture != nil {
		return c.Limit(*e.providerCapture)
	}
	return c
}
