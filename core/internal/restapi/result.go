package restapi

import (
	"encoding/json"
	"net/http"
	"unicode/utf8"
)

// OperationResult contains only the projected value or a safe tool failure.
// A nil value is a successful JSON null. Infrastructure failures travel on
// the separate Go error path used by authorization, audit and breaker logic.
type OperationResult struct {
	Value     any
	toolError string
}

func failure(message string) OperationResult {
	return OperationResult{toolError: message}
}

func (op *PreparedOperation) decodeResponse(status int, raw []byte) OperationResult {
	var value any
	if op.Definition.ResponseFormat == "text" {
		if !utf8.Valid(raw) {
			return failure("REST service returned invalid UTF-8 text")
		}
		value = string(raw)
	} else if status != http.StatusNoContent {
		if decodeJSON(raw, &value) != nil {
			return failure("REST service returned invalid JSON")
		}
	}
	// Validate the full response, including fields omitted from the published tool.
	if err := op.Output.Validate(value); err != nil {
		return failure("REST response does not match the configured schema" + responseSchemaHint(err) + "; operation may have completed")
	}
	projected, err := op.Projection.apply(value, 0)
	if err != nil {
		return failure("REST response cannot be projected; operation may have completed")
	}
	return OperationResult{Value: projected}
}

func encodeToolError(message string) json.RawMessage {
	raw, _ := json.Marshal(map[string]any{"isError": true, "content": []map[string]string{{"type": "text", "text": message}}})
	return raw
}

// IsError reports a safe tool failure, independent of transport errors.
func (r OperationResult) IsError() bool { return r.toolError != "" }

// MCP renders the existing structured and text tool response.
func (r OperationResult) MCP() (json.RawMessage, error) {
	if r.toolError != "" {
		return encodeToolError(r.toolError), nil
	}
	structured := map[string]any{"result": r.Value}
	text, err := json.Marshal(structured)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"structuredContent": structured, "content": []map[string]string{{"type": "text", "text": string(text)}}})
}
