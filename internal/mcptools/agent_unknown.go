package mcptools

// agent_unknown.go: the error a read tool returns when the API refuses the
// agent id it was given.
//
// An id that comes from a saved prompt or config is sent again on every run,
// so the error itself carries the ids that do work, says that retrying cannot
// help, and says to fix the saved copy. It stays an error. It matches the
// hosted server at mcp.lastping.dev.
//
// Only reads use it. update_agent and delete_agent keep their short message: a
// list of other agents is not something to offer to a call that would change
// or delete one.

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/mark3labs/mcp-go/mcp"
)

const (
	// unknownAgentListMax is how many of the project's agents the error names.
	unknownAgentListMax = 10
	// unknownAgentNameMax bounds each name in it, in runes.
	unknownAgentNameMax = 100
	// unknownAgentLookupTimeout bounds the lookup, so a slow API delays an
	// error the caller already has by this much at most.
	unknownAgentLookupTimeout = 3 * time.Second
)

// agentRef is one agent as the error names it.
type agentRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// agentIDMalformed reports whether a response with this status refused id for
// not being a UUID, rather than for some other bad argument.
func agentIDMalformed(status int, id string) bool {
	if status != http.StatusBadRequest {
		return false
	}
	_, err := uuid.Parse(id)
	return err != nil
}

// unknownAgent is the tool error for an agent id the API answered 404 or, when
// malformed, 400 for. arg is the tool's own name for the argument. When the
// project's agents cannot be read the error is fallback, unchanged.
//
// The wording of the 404 stays inside what the API said: it answers the same
// for an agent that was deleted, never existed or is in another project.
//
// Agent names are user-supplied (agentUntrustedFields), so they appear only
// inside the untrusted-output envelope, JSON-encoded, after this server's own
// sentences and never within them.
func (c *APIClient) unknownAgent(ctx context.Context, arg, id string, malformed bool, fallback string) *mcp.CallToolResult {
	agents, ok := c.projectAgents(ctx)
	if !ok {
		return mcp.NewToolResultError(fallback)
	}

	msg := fmt.Sprintf("Agent not found in this project: %s=%s. It may have been deleted or belong to another project; the API does not say which.", arg, id)
	if malformed {
		msg = fmt.Sprintf("Not a valid agent id: %s=%s. An agent id is a UUID.", arg, id)
	}
	msg += " Do not retry with the same id: the answer will be the same. Replace it wherever it is saved (a prompt, a config file, a script)."

	if len(agents) == 0 {
		return mcp.NewToolResultError(msg + " This project has no agents, so no agent id works here. " +
			"For the project's incidents, call list_monitors, then list_incidents with a monitor's id.")
	}

	total := len(agents)
	if total > unknownAgentListMax {
		agents = agents[:unknownAgentListMax]
		msg += fmt.Sprintf(" The first %d of this project's agents are below, and %d more are in list_agents.", len(agents), total-len(agents))
	} else {
		msg += " This project's agents are below."
	}
	for i := range agents {
		if r := []rune(agents[i].Name); len(r) > unknownAgentNameMax {
			agents[i].Name = string(r[:unknownAgentNameMax]) + "..."
		}
	}
	envelope, err := untrustedText(agents, "name")
	if err != nil {
		return mcp.NewToolResultError(fallback)
	}
	return mcp.NewToolResultError(msg + "\n" + envelope)
}

// projectAgents reads the agents of the caller's own project with the caller's
// own credential. ok is false when they could not be read.
//
// The request is sent outside the tool call (withoutToolCall), so its
// success is never taken for the outcome of the call that failed.
func (c *APIClient) projectAgents(ctx context.Context) (agents []agentRef, ok bool) {
	ctx, cancel := context.WithTimeout(withoutToolCall(ctx), unknownAgentLookupTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/api/v1/agents", nil)
	if err != nil {
		_ = buildFailed(err) // logs why, without the URL
		return nil, false
	}
	c.auth(req)
	resp, err := c.do(req)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || decodeBody(resp, &agents) != nil {
		return nil, false
	}
	// The API always answers an array; a JSON null is not "no agents".
	return agents, agents != nil
}
