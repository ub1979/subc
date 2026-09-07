// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/config/duration.go
// Purpose       : The duration field type a config may spell in two ways
// =============================================================================

package config

import (
	// ===============================
	// standard library
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// =============================================================================
//  Duration - a timeout written either as "90s" or as a bare number of seconds
// =============================================================================

// Duration accepts either a number of seconds or a Go duration string.
type Duration time.Duration

// =============================================================================
//  Duration.UnmarshalJSON - accepts both spellings a person is likely to write
// =============================================================================

func (d *Duration) UnmarshalJSON(b []byte) error {
	// ================================================
	// the string form first, because it is the more expressive one and the
	// only one that can carry a unit
	var s string
	// ===============================
	// a value that decodes as a string is a duration literal such as "1m30s"
	if err := json.Unmarshal(b, &s); err == nil {
		v, err := time.ParseDuration(s)
		// ===============================
		// a misspelt unit is a config mistake worth naming, not a zero timeout
		if err != nil {
			return fmt.Errorf("invalid duration %q: %w", s, err)
		}
		*d = Duration(v)
		return nil
	}

	// ================================================
	// the numeric form, which is what a config written by hand usually holds
	var n float64
	// ===============================
	// neither spelling matched, so say what the two accepted forms are rather
	// than leaking the decoder's own wording
	if err := json.Unmarshal(b, &n); err != nil {
		return errors.New("duration must be a string like \"90s\" or a number of seconds")
	}
	// ===============================
	// a bare number is read as seconds, and float maths keeps fractions of a
	// second meaningful
	*d = Duration(time.Duration(n * float64(time.Second)))
	return nil
}

// =============================================================================
//  Duration.Std - hands the value back in the form the standard library takes
// =============================================================================

func (d Duration) Std() time.Duration { return time.Duration(d) }
