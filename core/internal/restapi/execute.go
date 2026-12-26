package restapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/bishoku/vmcp/core/internal/audit"
	"github.com/bishoku/vmcp/core/internal/callercontext"
	"github.com/bishoku/vmcp/core/internal/mockupstream"
	"github.com/bishoku/vmcp/core/internal/netpolicy"
	"github.com/bishoku/vmcp/core/internal/oauthtoken"
	"github.com/bishoku/vmcp/core/internal/tlsconf"
)

const MaxResponseBytes = 1 << 20

type Identity struct{ Type, ID, Issuer, Subject, Tenant, VirtualServer string }

func (i Identity) AgentID() string {
	switch i.Type {
	case "agent-key":
		return i.ID
	case "oauth":
		if i.Issuer != "" && i.Subject != "" {
			raw, _ := json.Marshal([]string{i.Tenant, i.Issuer, i.Subject})
			sum := sha256.Sum256(raw)
			return "oauth:" + hex.EncodeToString(sum[:])
		}
	}
	return ""
}

type Preview struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Body    json.RawMessage   `json:"body,omitempty"`
}

// Build performs schema validation and URL encoding without network access or authentication side effects.
func (c *Compiled) Build(base, name string, args json.RawMessage, common map[string]string, identity Identity) (*http.Request, error) {
	prepared, err := c.prepare(base, name, args, common, identity)
	return prepared.request, err
}

// Preview, audit and transport use the same validated bytes. Keep the
// operation selected during preparation through response validation.
type preparedRequest struct {
	request   *http.Request
	operation *PreparedOperation
	body      json.RawMessage
}

func (c *Compiled) prepare(base, name string, args json.RawMessage, common map[string]string, identity Identity) (preparedRequest, error) {
	op := c.Operations[name]
	if op == nil {
		return preparedRequest{}, errors.New("REST operation unavailable")
	}
	var values map[string]any
	if decodeJSON(args, &values) != nil || values == nil {
		return preparedRequest{}, errors.New("arguments must be a JSON object")
	}
	if err := op.Input.Validate(values); err != nil {
		return preparedRequest{}, errors.New("arguments do not match the operation input schema")
	}
	var agentID string
	if c.Config.ForwardIdentity || c.Config.RequireIdentity {
		agentID = identity.AgentID()
	}
	if c.Config.RequireIdentity && agentID == "" {
		return preparedRequest{}, errors.New("verified caller identity is required")
	}
	path := op.Definition.Path
	q := url.Values{}
	for _, p := range op.Definition.Parameters {
		v, ok := values[p.Name]
		if ok && p.ExposeToMCP != nil && !*p.ExposeToMCP {
			return preparedRequest{}, errors.New("arguments do not match the operation input schema")
		}
		if !ok {
			v, ok = op.ParameterDefaults[p.Name]
		}
		if !ok {
			if p.PathMode == "relative" {
				path = strings.TrimSuffix(path, "/{"+p.Name+"}")
			}
			continue
		}
		value := fmt.Sprint(v)
		if p.In == "path" {
			escaped, err := p.escapePath(value)
			if err != nil {
				return preparedRequest{}, err
			}
			path = strings.ReplaceAll(path, "{"+p.Name+"}", escaped)
		} else {
			q.Set(p.Name, value)
		}
	}
	if c.Config.Mock != nil {
		path = mockupstream.Prefix(c.Config.Mock.Namespace) + path
	}
	target := strings.TrimSuffix(base, "/") + path
	if query := q.Encode(); query != "" {
		target += "?" + query
	}
	var body []byte
	if op.Body != nil {
		var payload any
		if op.BodyArgument == "" {
			for _, parameter := range op.Definition.Parameters {
				delete(values, parameter.Name)
			}
			payload = values
		} else {
			payload = values[op.BodyArgument]
		}
		if err := op.Body.Validate(payload); err != nil {
			return preparedRequest{}, errors.New("arguments do not match the request body schema")
		}
		encoded, err := json.Marshal(payload)
		if err != nil {
			return preparedRequest{}, errors.New("cannot encode REST request body")
		}
		body = encoded
	}
	req, err := http.NewRequest(op.Definition.Method, target, bytes.NewReader(body))
	if err != nil {
		return preparedRequest{}, errors.New("cannot construct REST request")
	}
	// A non-rewindable body prevents net/http from replaying GET or requests
	// with Idempotency-Key after losing a response on a reused connection.
	// Keep this wrapper for empty bodies too; retain connection pooling.
	req.Body = io.NopCloser(bytes.NewReader(body))
	req.GetBody = nil
	req.Header = Headers(common, op.Definition.Headers)
	accept := "application/json"
	if op.Definition.ResponseFormat == "text" {
		accept = "text/plain"
	}
	req.Header.Set("Accept", accept)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Config.ForwardIdentity && agentID != "" {
		req.Header.Set("X-VMCP-Agent-Id", agentID)
		req.Header.Set("X-VMCP-Auth-Type", identity.Type)
		req.Header.Set("X-VMCP-Virtual-Server", identity.VirtualServer)
	}
	return preparedRequest{request: req, operation: op, body: body}, nil
}
func (c *Compiled) Preview(base, name string, args json.RawMessage, common map[string]string) (Preview, error) {
	// Operator preview never impersonates an agent. Missing required identity is represented separately by the UI.
	clone := *c
	clone.Config.RequireIdentity = false
	prepared, err := clone.prepare(base, name, args, common, Identity{})
	if err != nil {
		return Preview{}, err
	}
	req := prepared.request
	result := Preview{Body: prepared.body, Method: req.Method, URL: req.URL.String(), Headers: map[string]string{}}
	for k := range req.Header {
		result.Headers[k] = "[configured]"
	}
	result.Headers["Accept"] = req.Header.Get("Accept")
	if c.Config.Auth.Type != "none" {
		result.Headers["Authorization"] = "[managed secret]"
	}
	if c.Config.ForwardIdentity {
		result.Headers["X-VMCP-Agent-Id"] = "[verified caller, when available]"
	}
	return result, nil
}

// Execute preserves the MCP contract shared by virtual calls and management tests.
func (c *Compiled) Execute(ctx context.Context, base, name string, args json.RawMessage, headers map[string]string, tl tlsconf.Settings, identity Identity, authorize func() error) (json.RawMessage, error) {
	result, err := c.ExecuteOperation(ctx, base, name, args, headers, tl, identity, authorize)
	if err != nil {
		return nil, err
	}
	return result.MCP()
}

// ExecuteOperation runs one prepared REST operation. Callers supply the
// dispatch guard and remain responsible for virtual policy and output masking.
func (c *Compiled) ExecuteOperation(ctx context.Context, base, name string, args json.RawMessage, headers map[string]string, tl tlsconf.Settings, identity Identity, authorize func() error) (result OperationResult, executionErr error) {
	prepared, err := c.prepare(base, name, args, headers, identity)
	if err != nil {
		return failure(err.Error()), nil
	}
	req := prepared.request
	op := prepared.operation
	callercontext.ApplyHeaders(ctx, req)
	ctx, cancel := context.WithTimeout(ctx, time.Duration(c.Config.TimeoutSeconds)*time.Second)
	defer cancel()
	req = req.WithContext(netpolicy.WithRouteTemplate(ctx, op.Definition.Path))
	attempt, err := audit.BeginObservation(ctx, req.Method, func() any {
		return map[string]any{"operation": name, "path": req.URL.Path, "query": req.URL.Query(), "body": prepared.body}
	})
	if err != nil {
		return OperationResult{}, err
	}
	var observed responseObservation
	if attempt != nil {
		defer func() {
			attempt.EndHTTP()
			if !attempt.WantsResponse() {
				if err := attempt.Complete(ctx, audit.ProtocolOutcome{HTTPStatus: observed.status}, nil, executionErr); err != nil {
					result, executionErr = OperationResult{}, err
				}
				return
			}
			result, executionErr = observed.finish(ctx, attempt.Complete, result, executionErr)
		}()
	}
	var tokenSource *oauthtoken.Source
	var token string
	switch a := c.Config.Auth; a.Type {
	case "basic":
		req.SetBasicAuth(a.Username, a.Password)
	case "bearer":
		req.Header.Set("Authorization", "Bearer "+a.Token)
	case "oauth2":
		tokenSource = oauthtoken.For(*a.OAuth())
		token, err = tokenSource.Token(ctx)
		if err != nil {
			return failure("REST authentication service unavailable"), nil
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	hc, err := tl.Client()
	if err != nil {
		return OperationResult{}, &ExecutionError{Stage: "tls_configuration", cause: err}
	}
	client := netpolicy.Client(hc)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if authorize != nil {
		if err := authorize(); err != nil {
			return OperationResult{}, err
		}
	}
	attempt.StartHTTP()
	resp, err := client.Do(req)
	if err != nil {
		return OperationResult{}, &ExecutionError{Stage: "request", cause: err}
	}
	defer resp.Body.Close()
	observed.status = resp.StatusCode
	observed.text = op.Definition.ResponseFormat == "text"
	if resp.StatusCode == 401 && tokenSource != nil {
		tokenSource.Invalidate(token)
	} // Never replay an operation, including after token renewal.
	if resp.StatusCode < 200 || resp.StatusCode > 299 || (len(op.Definition.SuccessStatuses) > 0 && !slices.Contains(op.Definition.SuccessStatuses, resp.StatusCode)) {
		if attempt != nil && attempt.WantsResponse() {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, MaxResponseBytes+1))
			observed.body = body
		}
		return failure(fmt.Sprintf("REST service returned HTTP %d", resp.StatusCode)), nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxResponseBytes+1))
	attempt.EndHTTP()
	if err != nil || len(raw) > MaxResponseBytes {
		return failure("REST response exceeded the size limit or could not be read; operation may have completed"), nil
	}
	observed.body = raw
	return op.decodeResponse(resp.StatusCode, raw), nil
}

// responseObservation stays separate from the projected value returned to callers.
// An HTTP response takes precedence over the tool outcome for upstream audit.
type responseObservation struct {
	status int
	text   bool
	body   json.RawMessage
}

func (o responseObservation) finish(ctx context.Context, complete func(context.Context, audit.ProtocolOutcome, json.RawMessage, error) error, result OperationResult, executionErr error) (OperationResult, error) {
	var content json.RawMessage
	if o.status != 0 {
		var body any
		if !o.text && json.Valid(o.body) {
			body = o.body
		} else {
			body = string(o.body)
		}
		content, _ = json.Marshal(map[string]any{"statusCode": o.status, "body": body})
	} else if result.toolError != "" {
		// Token failures have no HTTP response. Preserve their audit classification.
		content = encodeToolError(result.toolError)
	}
	state := audit.ProtocolOutcome{HTTPStatus: o.status, ToolError: o.status == 0 && result.IsError()}
	if err := complete(ctx, state, content, executionErr); err != nil {
		return OperationResult{}, err
	}
	return result, executionErr
}

// Decode one JSON value without rounding large integer IDs.
func decodeJSON(raw []byte, into any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err := d.Decode(into); err != nil {
		return err
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return errors.New("expected one JSON value")
	}
	return nil
}

func (p Parameter) escapePath(value string) (string, error) {
	if p.PathMode != "relative" {
		if unsafePathValue(value) {
			return "", errors.New("unsafe path parameter")
		}
		return url.PathEscape(value), nil
	}
	if strings.HasPrefix(value, "/") {
		return "", errors.New("expected a repository-relative path; omit the leading slash, for example src/main")
	}
	segments := strings.Split(value, "/")
	for i, segment := range segments {
		if segment == "" || unsafePathValue(segment) || strings.IndexFunc(segment, unicode.IsControl) >= 0 {
			return "", errors.New("invalid repository-relative path segment")
		}
		segments[i] = url.PathEscape(segment)
	}
	return strings.Join(segments, "/"), nil
}

// Keep validation identical for configured and caller-provided path values.
func unsafePathValue(value string) bool {
	return value == "." || value == ".." || strings.ContainsAny(value, "/\\%\x00")
}
