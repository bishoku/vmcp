package mcp

// TelemetryMethod bounds method names for both incoming and outgoing signals.
func TelemetryMethod(method string) string {
	switch method {
	case "server/discover", "initialize", "notifications/initialized", "ping", "tools/list", "tools/call", "resources/list", "resources/templates/list", "resources/read", "resources/subscribe", "resources/unsubscribe", "prompts/list", "prompts/get", "completion/complete", "logging/setLevel", "notifications/cancelled", "notifications/progress":
	case "":
		method = "response"
	default:
		method = "_OTHER"
	}
	return method
}
