package core

import "strings"

// ToolCall is a completed tool call assembled from stream events.
type ToolCall struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Args string `json:"args"` // raw JSON object
}

// Response is a fully assembled non-streaming turn.
type Response struct {
	Model      string     `json:"model"`
	Text       string     `json:"text"`
	Thinking   string     `json:"thinking,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	StopReason StopReason `json:"stop_reason"`
	Usage      Usage      `json:"usage"`
}

// Collect drains a stream into a Response. It always closes the stream.
// A mid-stream error is returned as-is; partial output is discarded, because
// no API surface can honestly present a truncated turn as a complete one.
func Collect(s Stream) (*Response, error) {
	defer s.Close()

	resp := &Response{StopReason: StopEnd}
	var text, thinking strings.Builder
	// Preserve call order while accumulating argument deltas by index.
	order := []int{}
	byIndex := map[int]*ToolCall{}

	get := func(i int) *ToolCall {
		tc, ok := byIndex[i]
		if !ok {
			tc = &ToolCall{}
			byIndex[i] = tc
			order = append(order, i)
		}
		return tc
	}

	for ev := range s.Events() {
		switch ev.Kind {
		case EventStart:
			resp.Model = ev.Model
		case EventTextDelta:
			text.WriteString(ev.Text)
		case EventThinkingDelta:
			thinking.WriteString(ev.Text)
		case EventToolCallStart:
			tc := get(ev.Index)
			if ev.ToolCallID != "" {
				tc.ID = ev.ToolCallID
			}
			if ev.ToolName != "" {
				tc.Name = ev.ToolName
			}
			tc.Args += ev.ArgsDelta
		case EventToolCallDelta:
			get(ev.Index).Args += ev.ArgsDelta
		case EventToolCallEnd:
			tc := get(ev.Index)
			if ev.ToolCallID != "" {
				tc.ID = ev.ToolCallID
			}
			if ev.ToolName != "" {
				tc.Name = ev.ToolName
			}
			tc.Args += ev.ArgsDelta
		case EventUsage:
			resp.Usage = ev.Usage
		case EventDone:
			if ev.StopReason != "" {
				resp.StopReason = ev.StopReason
			}
			if ev.Usage != (Usage{}) {
				resp.Usage = ev.Usage
			}
		case EventError:
			return nil, ev.Err
		}
	}

	resp.Text = text.String()
	resp.Thinking = thinking.String()
	for _, i := range order {
		tc := byIndex[i]
		if tc.Args == "" {
			tc.Args = "{}"
		}
		resp.ToolCalls = append(resp.ToolCalls, *tc)
	}
	if len(resp.ToolCalls) > 0 && resp.StopReason == StopEnd {
		resp.StopReason = StopToolUse
	}
	return resp, nil
}
