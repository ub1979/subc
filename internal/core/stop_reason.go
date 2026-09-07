// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/core/stop_reason.go
// Purpose       : Says why generation ended, in provider-neutral terms
// =============================================================================

package core

// =============================================================================
//  StopReason - why the model stopped producing output
// =============================================================================

// StopReason is why generation ended.
type StopReason string

// =============================================================================
//  StopReason values - the outcomes every surface must be able to render
// =============================================================================

// ===============================
// the caller's next move depends entirely on this: a length stop invites a
// continuation, a tool_use stop demands one, a filtered stop forbids one
const (
	StopEnd       StopReason = "stop"
	StopLength    StopReason = "length"
	StopToolUse   StopReason = "tool_use"
	StopFiltered  StopReason = "content_filter"
	StopCancelled StopReason = "cancelled"
)
