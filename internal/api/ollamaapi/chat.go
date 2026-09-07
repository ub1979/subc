// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/api/ollamaapi/chat.go
// Purpose       : serves the two completion endpoints over one shared path
//                 through the provider
// =============================================================================

package ollamaapi

import (
	// ===============================
	// standard library
	"encoding/json"
	"net/http"
	"time"

	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/core"
)

// =============================================================================
//  chat - answers POST /api/chat, the multi-turn conversation endpoint
// =============================================================================

func (h *Handler) chat(w http.ResponseWriter, r *http.Request) {
	// ===============================
	// the cap is generous because a conversation may carry base64 images, but
	// it is still a cap: an unbounded body is a way to exhaust this process
	var req chatRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<20)).Decode(&req); err != nil {
		writeError(w, core.Errorf(400, "invalid_request", "could not parse request body: %v", err))
		return
	}

	// ===============================
	// translation is where a malformed conversation is caught, before any
	// upstream call is made
	cr, err := req.toCore()
	if err != nil {
		writeError(w, core.AsError(err))
		return
	}

	// ===============================
	// false: this endpoint reports the answer under "message"
	h.run(w, r, cr, false)
}

// =============================================================================
//  generate - answers POST /api/generate, the single-prompt endpoint
// =============================================================================

func (h *Handler) generate(w http.ResponseWriter, r *http.Request) {
	// ===============================
	// same cap as /api/chat, for the same reason: images make the body large
	// but not unbounded
	var req generateRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<20)).Decode(&req); err != nil {
		writeError(w, core.Errorf(400, "invalid_request", "could not parse request body: %v", err))
		return
	}

	// ================================================
	// there is no chatRequest.toCore equivalent here, because this body is a
	// prompt rather than a conversation and is assembled by hand
	cr := &core.Request{Model: req.Model}
	req.Options.apply(cr)

	// ===============================
	// as on /api/chat, an absent stream field means the client expects a
	// stream
	cr.Stream = req.Stream == nil || *req.Stream

	// ===============================
	// this endpoint passes the system prompt out of band rather than as a
	// message, so it is lifted into the core request's own system field
	if req.System != "" {
		cr.System = append(cr.System, core.TextPart(req.System))
	}

	// ===============================
	// the prompt and its images become the single user turn
	parts, err := userParts(req.Prompt, req.Images)
	if err != nil {
		writeError(w, core.AsError(err))
		return
	}

	// ===============================
	// nothing to complete is the client's mistake, and refusing here spends no
	// upstream quota finding that out
	if len(parts) == 0 {
		writeError(w, core.Errorf(400, "invalid_request", "prompt must not be empty"))
		return
	}

	// ===============================
	// true: this endpoint reports the answer under "response"
	cr.Messages = []core.Message{{Role: core.RoleUser, Content: parts}}
	h.run(w, r, cr, true)
}

// =============================================================================
//  run - the completion path both endpoints share
// =============================================================================

// run is shared by /api/chat and /api/generate, which differ only in whether
// the assistant text is reported under "message" or "response".
func (h *Handler) run(w http.ResponseWriter, r *http.Request, cr *core.Request, generate bool) {
	// ===============================
	// the registry decides which subscription answers this name, and refusing
	// an unknown model here keeps the failure a clean 4xx
	p, upstream, err := h.Registry.Resolve(r.Context(), cr.Model)
	if err != nil {
		writeError(w, core.AsError(err))
		return
	}

	// ================================================
	// the client must see back the name it asked for, so the upstream id is
	// only substituted for the call itself
	clientModel := cr.Model
	cr.Model = upstream

	// ===============================
	// the clock starts before the upstream call, because the durations Ollama
	// clients read to show tokens/second are measured over the whole request
	started := time.Now()
	stream, err := p.Chat(r.Context(), cr)
	if err != nil {
		writeError(w, core.AsError(err))
		return
	}

	// ================================================
	// a client that opted out of streaming wants one complete JSON object, so
	// the stream is drained here and reported as a single final frame
	if !cr.Stream {
		resp, err := core.Collect(stream)
		if err != nil {
			writeError(w, core.AsError(err))
			return
		}

		// ===============================
		// blocking: the terminal frame carries the whole answer rather than
		// closing off a run of deltas
		body := h.finalFrame(clientModel, resp, started, generate, true)

		// ===============================
		// the one place the two endpoints actually differ on the wire
		if generate {
			body["response"] = resp.Text
		} else {
			body["message"] = assistantMessage(resp)
		}
		writeJSON(w, http.StatusOK, body)
		return
	}

	// ===============================
	// the default path: newline-delimited JSON frames, written as they arrive
	h.streamNDJSON(w, r, stream, clientModel, started, generate)
}
