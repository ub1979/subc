// Package subproc serves a provider whose CLI we have not mapped to an HTTP
// endpoint, by running that CLI in headless mode and streaming its stdout.
//
// This path is deliberately limited. It cannot express tool calls, it cannot
// report token usage, and it re-sends the whole conversation as one prompt on
// every turn. It exists so that a provider is usable on day one, not as the
// destination for a provider worth supporting properly.
package subproc

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/idrak/subc/internal/core"
)

// Options configures one CLI-backed provider.
type Options struct {
	// ProviderName is the routing prefix, e.g. "gemini".
	ProviderName string
	// Command is the executable to run, e.g. "gemini".
	Command string
	// Args are the arguments. The token {{model}} is replaced with the
	// resolved upstream model name; {{prompt}}, if present, is replaced with
	// the flattened prompt instead of writing it to stdin.
	Args []string
	// Env are extra environment variables, as "KEY=value".
	Env []string
	// WorkDir is the working directory for the process.
	WorkDir string
	// Models is the advertised catalogue; required, since a CLI cannot be
	// asked what it serves in any consistent way.
	Models []core.Model
	// Timeout bounds a single turn. Zero means ten minutes.
	Timeout time.Duration
	// StripANSI removes terminal escape sequences from the CLI's output.
	StripANSI bool
	Debug     bool
}

type Provider struct {
	opts   Options
	models []core.Model

	checkOnce sync.Once
	checkErr  error
}

func New(opts Options) *Provider {
	if opts.Timeout == 0 {
		opts.Timeout = 10 * time.Minute
	}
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

func (p *Provider) Name() string { return p.opts.ProviderName }

func (p *Provider) Models(context.Context) ([]core.Model, error) { return p.models, nil }

func (p *Provider) Health(context.Context) error {
	p.checkOnce.Do(func() {
		if _, err := exec.LookPath(p.opts.Command); err != nil {
			p.checkErr = fmt.Errorf("%q is not on PATH; install the CLI or correct the command in config", p.opts.Command)
		}
	})
	return p.checkErr
}

func (p *Provider) Chat(ctx context.Context, req *core.Request) (core.Stream, error) {
	if err := p.Health(ctx); err != nil {
		return nil, core.Wrap(err, 503, "cli_unavailable", err.Error())
	}

	prompt := flatten(req)
	if strings.TrimSpace(prompt) == "" {
		return nil, core.Errorf(400, "empty_input", "request contains no text content")
	}

	runCtx, cancel := context.WithTimeout(ctx, p.opts.Timeout)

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

	cmd := exec.CommandContext(runCtx, p.opts.Command, args...)
	cmd.Dir = p.opts.WorkDir
	cmd.Env = append(os.Environ(), p.opts.Env...)
	if !inlinePrompt {
		cmd.Stdin = strings.NewReader(prompt)
	}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	var stderr strings.Builder
	cmd.Stderr = &limitedWriter{w: &stderr, remaining: 16 << 10}

	if err := cmd.Start(); err != nil {
		cancel()
		return nil, core.Wrap(err, 500, "cli_start_failed", "could not start "+p.opts.Command)
	}

	stream, emit, finish := core.NewStream(runCtx, cancel, func() error {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		return nil
	})

	go func() {
		defer finish()

		if !emit(core.Event{Kind: core.EventStart, Model: req.Model}) {
			return
		}

		// Read in chunks rather than lines so that partial lines reach the
		// client as they are produced, which is what makes this feel live.
		buf := make([]byte, 4096)
		var wrote bool
		for {
			n, rerr := stdout.Read(buf)
			if n > 0 {
				text := string(buf[:n])
				if p.opts.StripANSI {
					text = stripANSI(text)
				}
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

		emit(core.Event{Kind: core.EventDone, StopReason: core.StopEnd})
	}()

	return stream, nil
}

// flatten renders the conversation as a single prompt, since a headless CLI
// invocation has no notion of message history.
func flatten(req *core.Request) string {
	var b strings.Builder
	if s := textOf(req.System); s != "" {
		b.WriteString(s)
		b.WriteString("\n\n")
	}
	for _, m := range req.Messages {
		text := m.Text()
		if text == "" {
			continue
		}
		switch m.Role {
		case core.RoleAssistant:
			b.WriteString("Assistant: ")
		case core.RoleUser:
			b.WriteString("User: ")
		case core.RoleSystem:
			b.WriteString("System: ")
		case core.RoleTool:
			b.WriteString("Tool result: ")
		}
		b.WriteString(text)
		b.WriteString("\n\n")
	}
	return strings.TrimSpace(b.String())
}

func textOf(parts []core.Part) string {
	var out []string
	for _, p := range parts {
		if p.Kind == core.PartText && p.Text != "" {
			out = append(out, p.Text)
		}
	}
	return strings.Join(out, "\n\n")
}

// stripANSI removes CSI and OSC escape sequences, which CLIs emit even when
// not attached to a terminal.
func stripANSI(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == 0x1b && i+1 < len(s) {
			switch s[i+1] {
			case '[':
				j := i + 2
				for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
					j++
				}
				i = j + 1
				continue
			case ']':
				j := i + 2
				for j < len(s) && s[j] != 0x07 {
					j++
				}
				i = j + 1
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

type limitedWriter struct {
	w         io.Writer
	remaining int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if l.remaining <= 0 {
		return len(p), nil
	}
	if len(p) > l.remaining {
		p = p[:l.remaining]
	}
	n, err := l.w.Write(p)
	l.remaining -= n
	return len(p), err
}
