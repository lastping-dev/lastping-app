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
//
// Three other tools take an agent id and are not covered. create_monitor and
// update_monitor are writes, and the API's own 400 (UNKNOWN_AGENT) already
// names the value and the fix. adopt_discovered_agent takes two ids and its
// 404 does not say which of them was not found, so blaming the agent could be
// wrong.

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/mark3labs/mcp-go/mcp"
)

const (
	// unknownAgentListMax is how many of the project's agents the error names.
	unknownAgentListMax = 10
	// unknownAgentTextMax bounds, in runes, each name and slug in it and the
	// refused id every one of these errors repeats.
	unknownAgentTextMax = 100
	// unknownAgentLookupTimeout bounds the lookup, so a slow API delays an
	// error the caller already has by this much at most.
	unknownAgentLookupTimeout = 3 * time.Second
)

// agentRef is one agent as the error names it.
type agentRef struct {
	ID   string `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// agentRefusal is an agent id that was refused, and what to say about it.
type agentRefusal struct {
	arg string // the tool's own name for the argument
	id  string // the value the caller sent
	// malformed: the value is not an agent id at all, as opposed to one the
	// API did not find.
	malformed bool
	// inbox: the tool was asked for incidents, which a project without
	// agents can still have.
	inbox bool
	// fallback is the error when the project's agents cannot be read.
	fallback string
}

// clip cuts s to unknownAgentTextMax runes, marking the cut.
func clip(s string) string {
	if r := []rune(s); len(r) > unknownAgentTextMax {
		return string(r[:unknownAgentTextMax]) + "..."
	}
	return s
}

// quoteArg is a caller's argument as it may appear inside this server's own
// sentences: cut short and quoted, with every quote, line break and invisible
// character escaped, so the value cannot read as a sentence of ours or as the
// envelope that follows. The value may have come from text the assistant read,
// not from its user.
func quoteArg(s string) string { return fmt.Sprintf("%q", clip(s)) }

// dotSegment reports whether id is "." or "..", which url.PathEscape leaves as
// they are and a server resolves as path steps: "/agents/../usage" is a
// different route. Every agent route refuses them before building its path.
func dotSegment(id string) bool { return id == "." || id == ".." }

// invalidAgentID is the short error for a dotSegment id.
func invalidAgentID(arg, id string) string {
	return fmt.Sprintf("Not a valid agent id: %s=%s. Use list_agents to find valid IDs.", arg, quoteArg(id))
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

// unknownAgent is the tool error for an agent id that was refused. When the
// project's agents cannot be read it is ref.fallback, unchanged.
//
// The wording for an id the API did not find stays inside what the API said:
// it answers the same for an agent that was deleted, never existed or is in
// another project.
//
// Names and slugs are user-supplied (agentUntrustedFields), so they appear only
// inside the untrusted-output envelope, JSON-encoded, after this server's own
// sentences and never within them.
func (c *APIClient) unknownAgent(ctx context.Context, ref agentRefusal) *mcp.CallToolResult {
	agents, ok := c.projectAgents(ctx)
	if !ok {
		return mcp.NewToolResultError(ref.fallback)
	}

	msg := fmt.Sprintf("Agent not found in this project: %s=%s. It may have been deleted or belong to another project; the API does not say which.", ref.arg, quoteArg(ref.id))
	if ref.malformed {
		msg = fmt.Sprintf("Not a valid agent id: %s=%s. An agent id is a UUID.", ref.arg, quoteArg(ref.id))
	}
	msg += " Do not retry with the same id: the answer will be the same."

	if len(agents) == 0 {
		msg += " This project has no agents, so no agent id works here. If the user wants one, register_agent creates it; " +
			"its id then replaces the old one wherever that is saved (a prompt, a config file, a script)."
		if ref.inbox {
			msg += " For the project's incidents, call list_monitors, then list_incidents with a monitor's id."
		}
		return mcp.NewToolResultError(msg)
	}

	msg += " Find the agent that is meant and replace the id wherever it is saved (a prompt, a config file, a script). " +
		"If it is not clear which agent is meant, ask the user before replacing a saved id; do not guess."

	// A slug sent where an id belongs names its agent exactly, so that agent
	// is listed first, whatever its place in the whole list.
	if i := slices.IndexFunc(agents, func(a agentRef) bool { return a.Slug == ref.id }); i >= 0 {
		match := agents[i]
		agents = slices.Insert(slices.Delete(agents, i, i+1), 0, match)
		msg += " The value sent is the slug of the first agent below."
	}

	if total := len(agents); total > unknownAgentListMax {
		agents = agents[:unknownAgentListMax]
		msg += fmt.Sprintf(" %d of this project's agents are below, and %d more are in list_agents.", len(agents), total-len(agents))
	} else {
		msg += " This project's agents are below."
	}
	for i := range agents {
		agents[i].Name, agents[i].Slug = clip(agents[i].Name), clip(agents[i].Slug)
	}
	envelope, err := untrustedText(agents, "name", "slug")
	if err != nil {
		return mcp.NewToolResultError(ref.fallback)
	}
	return mcp.NewToolResultError(msg + "\n" + envelope)
}

// projectAgents reads the agents of the caller's own project with the caller's
// own credential. ok is false when they could not be read.
//
// The request is sent outside the tool call (withoutToolCall), so its
// success is never taken for the outcome of the call that failed.
func (c *APIClient) projectAgents(ctx context.Context) (agents []agentRef, ok bool) {
	ctx, cancel := context.WithTimeout(withoutToolCall(ctx), c.agentLookupTimeout)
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
