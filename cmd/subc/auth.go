package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/idrak/subc/internal/oauth"
	"github.com/idrak/subc/internal/provider"
)

func cmdLogin(args []string) error {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	var manual, noBrowser *bool
	cfg, _, err := loadConfig(fs, args, func(fs *flag.FlagSet) {
		manual = fs.Bool("manual", false, "paste the code back by hand instead of using a local callback")
		noBrowser = fs.Bool("no-browser", false, "print the URL instead of opening a browser")
	})
	if err != nil {
		return err
	}

	reg, err := buildQuiet(cfg)
	if err != nil {
		return err
	}

	name := fs.Arg(0)
	if name == "" {
		return fmt.Errorf("which provider? %s\n\n  subc login codex", signInNames(reg))
	}

	p, ok := reg.Get(name)
	if !ok {
		return fmt.Errorf("no provider named %q; configured: %s", name, allNames(reg))
	}
	auth, ok := p.(provider.Authenticator)
	if !ok {
		return fmt.Errorf("provider %q does not support signing in", name)
	}
	desc := auth.AuthDescriptor()
	if desc == nil {
		return fmt.Errorf("%s is configured with an API key, so there is nothing to sign in to", name)
	}

	sess, err := oauth.Start(desc, *manual)
	if err != nil {
		return err
	}
	defer sess.Close()

	if desc.Hint != "" {
		fmt.Printf("%s\n\n", desc.Hint)
	}
	fmt.Printf("Open this URL to sign in:\n\n  %s\n\n", sess.AuthURL)
	if !*noBrowser && !*manual {
		if err := oauth.OpenBrowser(sess.AuthURL); err != nil {
			fmt.Printf("(could not open a browser automatically — open the URL above)\n\n")
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	if *manual {
		fmt.Print("Paste the code shown by the provider: ")
		line, rerr := bufio.NewReader(os.Stdin).ReadString('\n')
		if rerr != nil {
			return fmt.Errorf("reading the pasted code: %w", rerr)
		}
		t, err := sess.Complete(ctx, strings.TrimSpace(line))
		if err != nil {
			return err
		}
		if err := auth.SaveToken(t); err != nil {
			return fmt.Errorf("signed in, but the credential could not be saved: %w", err)
		}
	} else {
		fmt.Printf("Waiting for the browser to finish (listening on %s)...\n", desc.Redirect)
		t, err := sess.Wait(ctx, 10*time.Minute)
		if err != nil {
			return err
		}
		if err := auth.SaveToken(t); err != nil {
			return fmt.Errorf("signed in, but the credential could not be saved: %w", err)
		}
	}

	st := provider.Status(p)
	plan := ""
	if st.Plan != "" {
		plan = " (plan: " + st.Plan + ")"
	}
	fmt.Printf("\nSigned in to %s%s.\n", desc.DisplayName, plan)
	fmt.Printf("Credential saved to %s\n", credentialsPathFor(cfg))
	return nil
}

func cmdLogout(args []string) error {
	fs := flag.NewFlagSet("logout", flag.ContinueOnError)
	cfg, _, err := loadConfig(fs, args, nil)
	if err != nil {
		return err
	}
	reg, err := buildQuiet(cfg)
	if err != nil {
		return err
	}

	name := fs.Arg(0)
	if name == "" {
		return fmt.Errorf("which provider? %s", signInNames(reg))
	}
	p, ok := reg.Get(name)
	if !ok {
		return fmt.Errorf("no provider named %q; configured: %s", name, allNames(reg))
	}
	auth, ok := p.(provider.Authenticator)
	if !ok {
		return fmt.Errorf("provider %q has no credential to remove", name)
	}
	if err := auth.Forget(); err != nil {
		return err
	}
	fmt.Printf("Removed subc's credential for %s.\n", name)
	fmt.Printf("Any login the vendor CLI made on this machine was left untouched.\n")
	return nil
}

func cmdAuth(args []string) error {
	fs := flag.NewFlagSet("auth", flag.ContinueOnError)
	cfg, _, err := loadConfig(fs, args, nil)
	if err != nil {
		return err
	}
	reg, err := buildQuiet(cfg)
	if err != nil {
		return err
	}

	fmt.Printf("credentials: %s\n\n", credentialsPathFor(cfg))

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "PROVIDER\tSTATE\tDETAIL")
	needLogin := []string{}
	for _, p := range reg.Providers() {
		st := provider.Status(p)
		switch {
		case st.SignedIn:
			detail := st.Plan
			if detail == "" {
				detail = st.Source
			}
			if st.Expires != "" {
				detail += "  expires " + st.Expires
			}
			fmt.Fprintf(w, "%s\tsigned in\t%s\n", st.Provider, detail)
		case st.Error != "":
			fmt.Fprintf(w, "%s\tproblem\t%s\n", st.Provider, oneLine(st.Error))
		case st.CanSignIn:
			needLogin = append(needLogin, st.Provider)
			fmt.Fprintf(w, "%s\tnot signed in\trun: subc login %s\n", st.Provider, st.Provider)
		default:
			fmt.Fprintf(w, "%s\tready\tno sign-in needed\n", st.Provider)
		}
	}
	w.Flush()

	if len(needLogin) > 0 {
		fmt.Printf("\nSign in from a browser instead: start the server and open http://%s/auth\n", cfg.Listen)
	}
	return nil
}

func signInNames(reg *provider.Registry) string {
	var names []string
	for _, p := range reg.Providers() {
		if a, ok := p.(provider.Authenticator); ok && a.AuthDescriptor() != nil {
			names = append(names, p.Name())
		}
	}
	if len(names) == 0 {
		return "(no configured provider supports signing in)"
	}
	return strings.Join(names, ", ")
}

func allNames(reg *provider.Registry) string {
	var names []string
	for _, p := range reg.Providers() {
		names = append(names, p.Name())
	}
	return strings.Join(names, ", ")
}
