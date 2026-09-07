package anthropic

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

type streamEvent struct {
	Type string `json:"type"`

	Index int `json:"index"`

	ContentBlock *struct {
		Type  string          `json:"type"`
		ID    string          `json:"id"`
		Name  string          `json:"name"`
		Input json.RawMessage `json:"input"`
		Text  string          `json:"text"`
	} `json:"content_block"`

	Delta *struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		PartialJSON string `json:"partial_json"`
		Thinking    string `json:"thinking"`
		StopReason  string `json:"stop_reason"`
	} `json:"delta"`

	Message *struct {
		Model string `json:"model"`
		Usage *usage `json:"usage"`
	} `json:"message"`

	Usage *usage `json:"usage"`

	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

type usage struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
}

// pump translates Messages API SSE into canonical events.
func (p *Provider) pump(ctx context.Context, resp *http.Response, model string, emit func(core.Event) bool, finish func()) {
	defer finish()
	defer resp.Body.Close()

	if !emit(core.Event{Kind: core.EventStart, Model: model}) {
		return
	}

	r := sse.NewReader(resp.Body, 4<<20)

	// Content blocks are indexed across all types; map those indices onto a
	// dense tool-call numbering.
	toolIndex := map[int]int{}
	nextTool := 0

	var acc core.Usage
	stop := core.StopEnd
	sawStop := false

	for {
		ev, err := r.Next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			if ctx.Err() != nil {
				return
			}
			emit(core.Event{Kind: core.EventError,
				Err: core.Wrap(err, 502, "stream_read_error", "upstream stream ended unexpectedly")})
			return
		}
		if ev.Data == "" {
			continue
		}

		var se streamEvent
		if err := json.Unmarshal([]byte(ev.Data), &se); err != nil {
			if p.opts.Debug {
				log.Printf("claude: unparsable event %q: %v", ev.Data, err)
			}
			continue
		}
		kind := se.Type
		if kind == "" {
			kind = ev.Type
		}

		switch kind {
		case "message_start":
			if se.Message != nil && se.Message.Usage != nil {
				acc.InputTokens = se.Message.Usage.InputTokens
				acc.CachedInputTokens = se.Message.Usage.CacheReadInputTokens
			}

		case "content_block_start":
			if se.ContentBlock == nil {
				continue
			}
			if se.ContentBlock.Type != "tool_use" {
				continue
			}
			idx := nextTool
			toolIndex[se.Index] = idx
			nextTool++
			if !emit(core.Event{
				Kind:       core.EventToolCallStart,
				Index:      idx,
				ToolCallID: se.ContentBlock.ID,
				ToolName:   se.ContentBlock.Name,
			}) {
				return
			}

		case "content_block_delta":
			if se.Delta == nil {
				continue
			}
			switch se.Delta.Type {
			case "text_delta":
				if se.Delta.Text != "" && !emit(core.Event{Kind: core.EventTextDelta, Text: se.Delta.Text}) {
					return
				}
			case "thinking_delta":
				if se.Delta.Thinking != "" && !emit(core.Event{Kind: core.EventThinkingDelta, Text: se.Delta.Thinking}) {
					return
				}
			case "input_json_delta":
				idx, ok := toolIndex[se.Index]
				if !ok {
					continue
				}
				if se.Delta.PartialJSON != "" && !emit(core.Event{
					Kind:      core.EventToolCallDelta,
					Index:     idx,
					ArgsDelta: se.Delta.PartialJSON,
				}) {
					return
				}
			}

		case "content_block_stop":
			if idx, ok := toolIndex[se.Index]; ok {
				if !emit(core.Event{Kind: core.EventToolCallEnd, Index: idx}) {
					return
				}
			}

		case "message_delta":
			if se.Usage != nil {
				acc.OutputTokens = se.Usage.OutputTokens
			}
			if se.Delta != nil && se.Delta.StopReason != "" {
				sawStop = true
				switch se.Delta.StopReason {
				case "max_tokens":
					stop = core.StopLength
				case "tool_use":
					stop = core.StopToolUse
				case "refusal":
					stop = core.StopFiltered
				default:
					stop = core.StopEnd
				}
			}

		case "message_stop":
			// terminal; loop exits on EOF

		case "error":
			msg := "upstream reported a failure"
			code := "upstream_error"
			if se.Error != nil {
				if se.Error.Message != "" {
					msg = se.Error.Message
				}
				if se.Error.Type != "" {
					code = se.Error.Type
				}
			}
			emit(core.Event{Kind: core.EventError,
				Err: &core.Error{Status: 502, Code: code, Message: msg, Provider: "claude", Upstream: ev.Data}})
			return
		}
	}

	if !sawStop {
		emit(core.Event{Kind: core.EventError,
			Err: core.Errorf(502, "incomplete_stream", "upstream closed the stream before completing the response")})
		return
	}

	emit(core.Event{Kind: core.EventUsage, Usage: acc})
	emit(core.Event{Kind: core.EventDone, StopReason: stop, Usage: acc})
}
