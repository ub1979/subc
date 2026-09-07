package codex

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"

	"github.com/idrak/subc/internal/core"
	"github.com/idrak/subc/internal/sse"
)

// responseEvent covers the fields we read from the Responses SSE stream.
// The backend names events both in the SSE `event:` field and in a `type`
// field inside the payload; we read the payload first and fall back to the
// SSE name, so a change in either place alone does not break the adapter.
type responseEvent struct {
	Type        string `json:"type"`
	OutputIndex int    `json:"output_index"`
	ItemID      string `json:"item_id"`
	Delta       string `json:"delta"`
	Text        string `json:"text"`
	Arguments   string `json:"arguments"`

	Item *responseItem `json:"item"`

	Response *struct {
		Status            string `json:"status"`
		IncompleteDetails *struct {
			Reason string `json:"reason"`
		} `json:"incomplete_details"`
		Usage *struct {
			InputTokens       int `json:"input_tokens"`
			OutputTokens      int `json:"output_tokens"`
			InputTokenDetails *struct {
				CachedTokens int `json:"cached_tokens"`
			} `json:"input_tokens_details"`
			OutputTokenDetails *struct {
				ReasoningTokens int `json:"reasoning_tokens"`
			} `json:"output_tokens_details"`
		} `json:"usage"`
		Error *struct {
			Message string `json:"message"`
			Code    string `json:"code"`
			Type    string `json:"type"`
		} `json:"error"`
	} `json:"response"`

	// Top-level error events.
	Message string `json:"message"`
	Code    string `json:"code"`
}

type responseItem struct {
	Type      string `json:"type"`
	ID        string `json:"id"`
	Name      string `json:"name"`
	CallID    string `json:"call_id"`
	Arguments string `json:"arguments"`
	Status    string `json:"status"`
}

// pump reads the upstream SSE stream and emits canonical events. It owns the
// response body and closes the event channel exactly once, on every path.
func (p *Provider) pump(ctx context.Context, resp *http.Response, model string, emit func(core.Event) bool, finish func()) {
	defer finish()
	defer resp.Body.Close()

	if !emit(core.Event{Kind: core.EventStart, Model: model}) {
		return
	}

	r := sse.NewReader(resp.Body, 4<<20)

	// Map an upstream output_index to a dense tool-call index, so that a turn
	// mixing text and tool calls still numbers its calls 0,1,2 as the OpenAI
	// wire format expects.
	toolIndex := map[int]int{}
	nextTool := 0
	callIDs := map[int]string{}

	var usage core.Usage
	var sawUsage bool
	stop := core.StopEnd
	completed := false

	fail := func(err error) {
		emit(core.Event{Kind: core.EventError, Err: err})
	}

	for {
		ev, err := r.Next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			if ctx.Err() != nil {
				return // consumer went away; not an error worth reporting
			}
			fail(core.Wrap(err, 502, "stream_read_error", "upstream stream ended unexpectedly"))
			return
		}
		if ev.Data == "" || ev.Data == "[DONE]" {
			continue
		}

		var re responseEvent
		if err := json.Unmarshal([]byte(ev.Data), &re); err != nil {
			if p.opts.Debug {
				log.Printf("codex: unparsable event %q: %v", ev.Data, err)
			}
			continue
		}
		kind := re.Type
		if kind == "" {
			kind = ev.Type
		}
		if p.opts.Debug {
			log.Printf("codex <- %s", kind)
		}

		switch kind {
		case "response.output_text.delta":
			if re.Delta != "" && !emit(core.Event{Kind: core.EventTextDelta, Text: re.Delta}) {
				return
			}

		case "response.reasoning_summary_text.delta", "response.reasoning_text.delta":
			if re.Delta != "" && !emit(core.Event{Kind: core.EventThinkingDelta, Text: re.Delta}) {
				return
			}

		case "response.output_item.added":
			if re.Item == nil || re.Item.Type != "function_call" {
				continue
			}
			idx, ok := toolIndex[re.OutputIndex]
			if !ok {
				idx = nextTool
				toolIndex[re.OutputIndex] = idx
				nextTool++
			}
			id := re.Item.CallID
			if id == "" {
				id = re.Item.ID
			}
			callIDs[idx] = id
			if !emit(core.Event{
				Kind:       core.EventToolCallStart,
				Index:      idx,
				ToolCallID: id,
				ToolName:   re.Item.Name,
			}) {
				return
			}

		case "response.function_call_arguments.delta":
			idx, ok := toolIndex[re.OutputIndex]
			if !ok {
				// Arguments before the item announcement: allocate anyway
				// rather than dropping the call.
				idx = nextTool
				toolIndex[re.OutputIndex] = idx
				nextTool++
			}
			if re.Delta != "" && !emit(core.Event{
				Kind:      core.EventToolCallDelta,
				Index:     idx,
				ArgsDelta: re.Delta,
			}) {
				return
			}

		case "response.output_item.done":
			if re.Item == nil || re.Item.Type != "function_call" {
				continue
			}
			idx, ok := toolIndex[re.OutputIndex]
			if !ok {
				idx = nextTool
				toolIndex[re.OutputIndex] = idx
				nextTool++
			}
			id := re.Item.CallID
			if id == "" {
				id = callIDs[idx]
			}
			// Arguments are sent as deltas; only fill them in here if we never
			// saw any, otherwise we would duplicate the JSON.
			if !emit(core.Event{
				Kind:       core.EventToolCallEnd,
				Index:      idx,
				ToolCallID: id,
				ToolName:   re.Item.Name,
			}) {
				return
			}
			stop = core.StopToolUse

		case "response.completed":
			completed = true
			if re.Response != nil {
				if u := re.Response.Usage; u != nil {
					usage = core.Usage{InputTokens: u.InputTokens, OutputTokens: u.OutputTokens}
					if u.InputTokenDetails != nil {
						usage.CachedInputTokens = u.InputTokenDetails.CachedTokens
					}
					if u.OutputTokenDetails != nil {
						usage.ReasoningTokens = u.OutputTokenDetails.ReasoningTokens
					}
					sawUsage = true
				}
				if d := re.Response.IncompleteDetails; d != nil && d.Reason == "max_output_tokens" {
					stop = core.StopLength
				}
			}

		case "response.failed", "error", "response.error":
			msg := re.Message
			code := re.Code
			if re.Response != nil && re.Response.Error != nil {
				msg = re.Response.Error.Message
				code = re.Response.Error.Code
			}
			if msg == "" {
				msg = "upstream reported a failure without a message"
			}
			if code == "" {
				code = "upstream_error"
			}
			fail(&core.Error{Status: 502, Code: code, Message: msg, Provider: "codex", Upstream: ev.Data})
			return

		case "response.incomplete":
			completed = true
			stop = core.StopLength
		}
	}

	if !completed {
		// The connection ended without a terminal event. Report it rather than
		// presenting a truncated turn as a finished one.
		fail(core.Errorf(502, "incomplete_stream", "upstream closed the stream before completing the response"))
		return
	}

	if sawUsage {
		emit(core.Event{Kind: core.EventUsage, Usage: usage})
	}
	emit(core.Event{Kind: core.EventDone, StopReason: stop, Usage: usage})
}
