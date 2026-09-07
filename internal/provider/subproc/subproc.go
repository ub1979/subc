// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/subproc/subproc.go
// Purpose       : Serves a vendor CLI as a provider by streaming its stdout
// =============================================================================

// Package subproc serves a provider whose CLI we have not mapped to an HTTP
// endpoint, by running that CLI in headless mode and streaming its stdout.
//
// This path is deliberately limited. It cannot express tool calls, it cannot
// report token usage, and it re-sends the whole conversation as one prompt on
// every turn. It exists so that a provider is usable on day one, not as the
// destination for a provider worth supporting properly.
package subproc

import (
	// ===============================
	// standard library
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	// ===============================
	// own packages
	"github.com/idrak/subc/internal/core"
)

// =============================================================================
//  Options - everything the operator must tell us about a CLI we cannot probe
// =============================================================================

// Options configures one CLI-backed provider.
type Options struct {
	// ================================================
	// what to run, and under what name callers route to it

	// ProviderName is the routing prefix, e.g. "gemini".
	ProviderName string
	// Command is the executable to run, e.g. "gemini".
	Command string

	// ================================================
	// the placeholders are how an operator describes a CLI's own calling
	// convention without us needing to know it

	// Args are the arguments. The token {{model}} is replaced with the
	// resolved upstream model name; {{prompt}}, if present, is replaced with
	// the flattened prompt instead of writing it to stdin.
	Args []string
	// Env are extra environment variables, as "KEY=value".
	Env []string
	// WorkDir is the working directory for the process.
	WorkDir string

	// ================================================
	// a CLI has no endpoint that lists what it serves, so the catalogue can
	// only come from configuration

	// Models is the advertised catalogue; required, since a CLI cannot be
	// asked what it serves in any consistent way.
	Models []core.Model

	// ================================================
	// a wedged CLI would otherwise hold the request open forever

	// Timeout bounds a single turn. Zero means ten minutes.
	Timeout time.Duration

	// ================================================
	// many CLIs colour their output even with no terminal attached, and those
	// escapes would reach the client as literal text

	// StripANSI removes terminal escape sequences from the CLI's output.
	StripANSI bool
	Debug     bool
}

// =============================================================================
//  Provider - one configured CLI, presented to the server as an upstream
// =============================================================================

type Provider struct {
	// ================================================
	// the catalogue is normalised once at construction, so serving it costs
	// nothing per request
	opts   Options
	models []core.Model

	// ================================================
	// looking the executable up walks PATH, so the answer is found once and
	// then reused by every health check and every turn
	checkOnce sync.Once
	checkErr  error
}

// =============================================================================
//  New - normalises the configured options into a ready provider
// =============================================================================

func New(opts Options) *Provider {
	// ===============================
	// an unset timeout would mean no timeout at all, which is the one value
	// this must never take
	if opts.Timeout == 0 {
		opts.Timeout = 10 * time.Minute
	}

	// ===============================
	// the catalogue is stamped with this provider's identity here so that
	// nothing downstream has to know where a model came from
	models := make([]core.Model, 0, len(opts.Models))
	for _, m := range opts.Models {
		m.Provider = opts.ProviderName
		if m.UpstreamID == "" {
			m.UpstreamID = m.ID
		}
		// A subprocess turn exposes text only; do not advertise otherwise.
		m.Capabilities = nil
		models = append(models, m)
	}
	return &Provider{opts: opts, models: models}
}

// =============================================================================
//  Name - the routing prefix the operator chose for this CLI
// =============================================================================

func (p *Provider) Name() string { return p.opts.ProviderName }

// =============================================================================
//  Models - the configured catalogue, already normalised by New
// =============================================================================

func (p *Provider) Models(context.Context) ([]core.Model, error) { return p.models, nil }

// =============================================================================
//  Health - whether the configured executable actually exists on this machine
// =============================================================================

func (p *Provider) Health(context.Context) error {
	// ===============================
	// a missing executable is a configuration mistake rather than a transient
	// fault, so the answer is settled once and the message tells the operator
	// which of the two fixes to reach for
	p.checkOnce.Do(func() {
		if _, err := exec.LookPath(p.opts.Command); err != nil {
			p.checkErr = fmt.Errorf("%q is not on PATH; install the CLI or correct the command in config", p.opts.Command)
		}
	})
	return p.checkErr
}

// =============================================================================
//  Chat - runs one CLI invocation and streams what it prints as the reply
// =============================================================================

func (p *Provider) Chat(ctx context.Context, req *core.Request) (core.Stream, error) {
	// ================================================
	// refusing early: a turn that cannot possibly work should fail as a
	// request error rather than as a broken stream

	// ===============================
	// starting a process we know is not there would surface as a confusing
	// exec failure halfway through the response
	if err := p.Health(ctx); err != nil {
		return nil, core.Wrap(err, 503, "cli_unavailable", err.Error())
	}

	// ===============================
	// a CLI given an empty prompt typically waits for input or prints its
	// help, neither of which is an answer
	prompt := flatten(req)
	if strings.TrimSpace(prompt) == "" {
		return nil, core.Errorf(400, "empty_input", "request contains no text content")
	}

	// ================================================
	// building the invocation from the operator's argument template

	// ===============================
	// the timeout is the only thing that will stop a CLI that never exits
	runCtx, cancel := context.WithTimeout(ctx, p.opts.Timeout)

	// ===============================
	// a CLI takes its prompt either on the command line or on stdin, and the
	// template tells us which by whether it mentions {{prompt}}
	inlinePrompt := false
	args := make([]string, 0, len(p.opts.Args))
	for _, a := range p.opts.Args {
		a = strings.ReplaceAll(a, "{{model}}", req.Model)
		if strings.Contains(a, "{{prompt}}") {
			a = strings.ReplaceAll(a, "{{prompt}}", prompt)
			inlinePrompt = true
		}
		args = append(args, a)
	}

	// ===============================
	// the configured environment is layered over this process's own, so a CLI
	// still sees HOME and PATH and finds its own credentials
	cmd := exec.CommandContext(runCtx, p.opts.Command, args...)
	cmd.Dir = p.opts.WorkDir
	cmd.Env = append(os.Environ(), p.opts.Env...)
	if !inlinePrompt {
		cmd.Stdin = strings.NewReader(prompt)
	}

	// ================================================
	// starting the process, with its two output channels wired up differently

	// ===============================
	// stdout is the reply itself, so it is read as it arrives rather than
	// collected and handed over at the end
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}

	// ===============================
	// stderr is only ever quoted back in an error message, and a CLI that
	// spews progress output must not be allowed to fill memory with it
	var stderr strings.Builder
	cmd.Stderr = &limitedWriter{w: &stderr, remaining: 16 << 10}

	// ===============================
	// nothing has been promised to the caller yet, so a failure to start is
	// still reportable as a plain error
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, core.Wrap(err, 500, "cli_start_failed", "could not start "+p.opts.Command)
	}

	// ===============================
	// a client that hangs up must kill the process, or an abandoned CLI keeps
	// running and keeps consuming the user's quota
	stream, emit, finish := core.NewStream(runCtx, cancel, func() error {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		return nil
	})

	go func() {
		// ===============================
		// every path out of this goroutine has to close the stream, or the
		// client waits for an end that never comes
		defer finish()

		// ===============================
		// a false emit means the consumer is gone, and each one below returns
		// for that reason
		if !emit(core.Event{Kind: core.EventStart, Model: req.Model}) {
			return
		}

		// ================================================
		// pumping stdout to the client as it is produced

		// Read in chunks rather than lines so that partial lines reach the
		// client as they are produced, which is what makes this feel live.
		buf := make([]byte, 4096)
		var wrote bool
		for {
			// ===============================
			// a read can return both data and the end of the stream, so the
			// bytes are dealt with before the error is
			n, rerr := stdout.Read(buf)
			if n > 0 {
				text := string(buf[:n])
				if p.opts.StripANSI {
					text = stripANSI(text)
				}
				// ===============================
				// a chunk that was nothing but escape sequences is not
				// content, and emitting it would show up as an empty delta
				if text != "" {
					wrote = true
					if !emit(core.Event{Kind: core.EventTextDelta, Text: text}) {
						return
					}
				}
			}
			if rerr != nil {
				break
			}
		}

		// ================================================
		// deciding whether a non-zero exit was a failure or just how this CLI
		// ends a successful run

		// ===============================
		// a CLI that already produced an answer is treated as having
		// succeeded, because many exit non-zero for reasons of their own;
		// with no output there is nothing to show but the failure, and
		// stderr explains it better than the exit status does
		werr := cmd.Wait()
		if werr != nil && !wrote {
			msg := strings.TrimSpace(stderr.String())
			if msg == "" {
				msg = werr.Error()
			}
			emit(core.Event{Kind: core.EventError, Err: &core.Error{
				Status:   502,
				Code:     "cli_failed",
				Message:  fmt.Sprintf("%s exited with an error: %s", p.opts.Command, msg),
				Provider: p.opts.ProviderName,
				Upstream: msg,
			}})
			return
		}

		// ===============================
		// there is no usage to report, because a CLI does not tell us what
		// the turn cost
		emit(core.Event{Kind: core.EventDone, StopReason: core.StopEnd})
	}()

	// ===============================
	// the stream is handed back while the process is still running, which is
	// the contract every provider owes the server
	return stream, nil
}
