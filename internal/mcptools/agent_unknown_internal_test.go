package mcptools

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"
)

// lookupTransport answers an agent request 404 and hands the lookup of the
// project's agents to lookup.
type lookupTransport struct {
	lookup func(*http.Request) (*http.Response, error)
}

func (l lookupTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path == "/api/v1/agents" {
		return l.lookup(r)
	}
	return &http.Response{StatusCode: http.StatusNotFound, Header: http.Header{}, Request: r,
		Body: io.NopCloser(strings.NewReader(`{"title":"Not Found","status":404}`))}, nil
}

// callInbox calls list_open_incidents through the server and returns the error
// text.
func callInbox(t *testing.T, ctx context.Context, c *APIClient) string {
	t.Helper()
	payload, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "list_open_incidents", "arguments": map[string]any{"agent_id": "gone"}}})
	require.NoError(t, err)
	jr, ok := NewServer("test", "https://ping.lastping.dev").HandleMessage(ContextWithClient(ctx, c), payload).(mcp.JSONRPCResponse)
	require.True(t, ok)
	res, ok := jr.Result.(*mcp.CallToolResult)
	require.True(t, ok)
	require.True(t, res.IsError)
	return res.Content[0].(mcp.TextContent).Text
}

const inboxFallback = `Agent not found in this project: agent_id="gone". Use list_agents to find valid IDs, or register_agent to create one.`

// waitDone waits for the lookup's own context to end, and fails the test when
// it has not after a second.
func waitDone(t *testing.T, r *http.Request) error {
	select {
	case <-r.Context().Done():
		return r.Context().Err()
	case <-time.After(time.Second):
		t.Error("the lookup outlived its context")
		return context.DeadlineExceeded
	}
}

// TestUnknownAgentLookup_DefaultDeadline: a client from NewAPIClient gives the
// lookup three seconds, not the client's own fifteen.
func TestUnknownAgentLookup_DefaultDeadline(t *testing.T) {
	c := NewAPIClient("http://api.test", "k")
	var left time.Duration
	c.HTTP.Transport = lookupTransport{func(r *http.Request) (*http.Response, error) {
		deadline, ok := r.Context().Deadline()
		require.True(t, ok)
		left = time.Until(deadline)
		return nil, io.ErrUnexpectedEOF
	}}
	require.Equal(t, inboxFallback, callInbox(t, context.Background(), c))
	require.Greater(t, left, time.Duration(0))
	require.LessOrEqual(t, left, 3*time.Second)
}

// TestUnknownAgentLookup_TimesOut: a lookup that never answers is abandoned at
// the timeout and the caller gets the short error.
func TestUnknownAgentLookup_TimesOut(t *testing.T) {
	c := NewAPIClient("http://api.test", "k")
	c.agentLookupTimeout = 10 * time.Millisecond
	c.HTTP.Transport = lookupTransport{func(r *http.Request) (*http.Response, error) { return nil, waitDone(t, r) }}
	require.Equal(t, inboxFallback, callInbox(t, context.Background(), c))
}

// TestUnknownAgentLookup_FollowsTheCaller: when the caller goes away the
// lookup stops with it, long before its own timeout.
func TestUnknownAgentLookup_FollowsTheCaller(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := NewAPIClient("http://api.test", "k")
	c.HTTP.Transport = lookupTransport{func(r *http.Request) (*http.Response, error) {
		cancel()
		return nil, waitDone(t, r)
	}}
	require.Equal(t, inboxFallback, callInbox(t, ctx, c))
}
