package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"knockknockie/internal/qr"
)

const usage = `knockknockie: an approval gate for anything behind a reverse proxy.

Usage:
  knockknockie serve                           run the gate, the app API and the web UI
  knockknockie pair [--name N] [--no-approve] [--pass-host H]... [--url U] [--qr|--no-qr] [--no-wait]
                                               print a pairing link, QR code and code for the Knockie app,
                                               then wait and say who enrolled (compare its fingerprint with the phone)
  knockknockie devices                         list paired devices
  knockknockie devices remove <id>             unpair a device
  knockknockie sessions                        list open sessions
  knockknockie sessions end <id>|--all         end one session, or all of them
  knockknockie keys                            list integration API keys
  knockknockie keys create --name N --scope S... [--scope S]   make a key (scopes: read, relay, approve, admin); shown once
  knockknockie keys remove <id>                remove a key (what it approved is taken back)
  knockknockie passkeys                        list the console's passkeys
  knockknockie passkeys remove <id>            remove a passkey (the console then needs another, or signs in once with an admin key)
  knockknockie passkeys reset [--remove-all]   print a one-time link (30 minutes) that adds a passkey without signing in, for when
                                               every passkey is lost; --remove-all also removes the existing ones
  knockknockie webhooks                        list webhooks
  knockknockie webhooks add --url U [--event E]... [--secret-file F|-]   add one (default: every event); a generated secret is shown once
  knockknockie webhooks test <id>              send a test delivery
  knockknockie webhooks remove <id>            remove one
  knockknockie rules                           list the policy rules and apps in order
  knockknockie rules test --url URL [--ip IP]  what the gate would do with a request
  knockknockie settings get                    print the settings (rules, apps, limits, look) as JSON
  knockknockie settings put <file>|-           replace the settings with a JSON document (what get prints)
  knockknockie config check                    check the configuration and say what is wrong
  knockknockie config options                  list every option with its default
  knockknockie health [--allow-degraded]       exit 0 when the running server is healthy (1 when it works but started without
                                               something, e.g. a damaged file set aside, unless --allow-degraded)
  knockknockie version

Configuration: a JSON file (--config FILE or KNOCKKNOCKIE_CONFIG) and KNOCKKNOCKIE_* environment variables,
which win over the file. Secrets can come from files: KNOCKKNOCKIE_<NAME>_FILE.
Commands other than serve, config and version talk to the running server over a Unix socket in the state directory.
`

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

// runCLI runs one command and returns the exit code.
func runCLI(args []string, env func(string) string, stdout, stderr io.Writer, tty bool) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(stdout, usage)
		if len(args) == 0 {
			return 2
		}
		return 0
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "version":
		fmt.Fprintln(stdout, "knockknockie", version)
		return 0
	case "serve":
		return cmdServe(rest, env, stderr)
	case "config":
		return cmdConfig(rest, env, stdout, stderr)
	case "pair":
		return cmdPair(rest, env, stdout, stderr, tty)
	case "devices":
		return cmdDevices(rest, env, stdout, stderr)
	case "sessions":
		return cmdSessions(rest, env, stdout, stderr)
	case "health":
		return cmdHealth(rest, env, stdout, stderr)
	case "keys":
		return cmdKeys(rest, env, stdout, stderr)
	case "webhooks":
		return cmdWebhooks(rest, env, stdout, stderr)
	case "rules":
		return cmdRules(rest, env, stdout, stderr)
	case "settings":
		return cmdSettings(rest, env, stdout, stderr)
	case "passkeys":
		return cmdPasskeys(rest, env, stdout, stderr)
	}
	fmt.Fprintf(stderr, "knockknockie: unknown command %q\n\n%s", cmd, usage)
	return 2
}

// flagSet makes a FlagSet that reports to stderr and knows --config.
func flagSet(name string, stderr io.Writer, env func(string) string) (*flag.FlagSet, *string) {
	fs := flag.NewFlagSet("knockknockie "+name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	path := fs.String("config", env("KNOCKKNOCKIE_CONFIG"), "path of the JSON configuration file")
	return fs, path
}

func cmdServe(args []string, env func(string) string, stderr io.Writer) int {
	fs, path := flagSet("serve", stderr, env)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, errs, warns := loadConfig(*path, env)
	for _, n := range unknownEnv(cfg) {
		warns = append(warns, "environment variable "+n+" is not an option and is ignored (typo?)")
	}
	if len(errs) > 0 {
		for _, e := range errs {
			fmt.Fprintln(stderr, "knockknockie: configuration error:", e)
		}
		fmt.Fprintln(stderr, "knockknockie: run `knockknockie config check` for details")
		return 1
	}
	if err := serve(cfg, warns); err != nil {
		fmt.Fprintln(stderr, "knockknockie:", err)
		return 1
	}
	return 0
}

func cmdConfig(args []string, env func(string) string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "check" && args[0] != "options" {
		fmt.Fprintln(stderr, "usage: knockknockie config check|options")
		return 2
	}
	fs, path := flagSet("config "+args[0], stderr, env)
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if args[0] == "options" {
		c := &config{}
		tw := tabwriter.NewWriter(stdout, 2, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "KEY\tENVIRONMENT\tDEFAULT\tMEANING")
		for _, o := range c.options() {
			def := o.def
			if o.kind == kSecret {
				def = ""
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", o.key, o.env(), def, o.doc)
		}
		tw.Flush()
		return 0
	}
	cfg, errs, warns := loadConfig(*path, env)
	for _, n := range unknownEnv(cfg) {
		warns = append(warns, "environment variable "+n+" is not an option and is ignored (typo?)")
	}
	src := *path
	if src == "" {
		src = "no file, environment only"
	}
	fmt.Fprintf(stdout, "configuration: %s\n", src)
	for _, e := range errs {
		fmt.Fprintln(stdout, "  ERROR  ", e)
	}
	for _, w := range warns {
		fmt.Fprintln(stdout, "  warning", w)
	}
	if len(cfg.socketPath()) > 100 {
		fmt.Fprintln(stdout, "  ERROR   the admin socket path is longer than a Unix socket allows (about 100 bytes): set socket to a shorter path")
		errs = append(errs, "socket")
	}
	if len(errs) > 0 {
		fmt.Fprintf(stdout, "%d error(s), %d warning(s): the server will not start\n", len(errs), len(warns))
		return 1
	}
	fmt.Fprintf(stdout, "ok: %d warning(s)\n", len(warns))
	return 0
}

// ---- talking to the running server ----

type adminClient struct {
	http *http.Client
}

func newAdminClient(env func(string) string, path string, stderr io.Writer) (*adminClient, bool) {
	cfg, errs, _ := loadConfig(path, env)
	if path != "" {
		// An explicitly named file that cannot be used must not silently turn into the default instance.
		for _, e := range errs {
			if strings.HasPrefix(e, "config file") {
				return &adminClient{http: &http.Client{Transport: failTransport{configError(e)}}}, false
			}
		}
	}
	sock := cfg.socketPath()
	return &adminClient{http: &http.Client{
		Timeout: 30 * time.Second, // the pairing wait holds a request for up to 20 s
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", sock)
		}},
	}}, true
}

// failTransport refuses every request: nothing is dialed when the configuration is unusable.
type failTransport struct{ err configError }

func (f failTransport) RoundTrip(*http.Request) (*http.Response, error) { return nil, f.err }

type configError string

func (e configError) Error() string { return string(e) }

// call sends one request and decodes the JSON answer; a non-2xx answer becomes an error with the server's message.
func (c *adminClient) call(method, path string, in, out any) error {
	return c.callCtx(context.Background(), method, path, in, out)
}

func (c *adminClient) callCtx(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = strings.NewReader(string(b))
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://admin"+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	var ce configError
	if errors.As(err, &ce) {
		return ce
	}
	if err != nil {
		return fmt.Errorf("cannot reach the running server (is it started, and is state_dir the same?): %v", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode/100 != 2 {
		var e struct {
			Error, Message string
			Details        []string
		}
		json.Unmarshal(data, &e)
		msg := e.Message
		if msg == "" {
			msg = e.Error
		}
		if msg == "" {
			msg = resp.Status
		}
		for _, d := range e.Details {
			msg += "\n  " + d
		}
		return fmt.Errorf("%s", msg)
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

func cmdPair(args []string, env func(string) string, stdout, stderr io.Writer, tty bool) int {
	fs, path := flagSet("pair", stderr, env)
	name := fs.String("name", "", "name of the device, shown in `devices`")
	noApprove := fs.Bool("no-approve", false, "the device may not approve requests")
	url := fs.String("url", "", "public API URL (default: public_url)")
	noWait := fs.Bool("no-wait", false, "print the link and return, without waiting for the app to pair")
	showQR := fs.Bool("qr", false, "draw the QR code even when stdout is not a terminal")
	noQR := fs.Bool("no-qr", false, "do not draw the QR code")
	var hosts multi
	fs.Var(&hosts, "pass-host", "host the device may pass the gate for with a signed pass (repeatable)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "knockknockie pair: unexpected argument", fs.Arg(0))
		return 2
	}
	c, _ := newAdminClient(env, *path, stderr)
	var out struct {
		Token, Code, URL, ExpiresAt, Link, ID string
	}
	if err := c.call("POST", "/pair", pairRequest{Name: *name, NoApprove: *noApprove, PassHosts: hosts, URL: *url}, &out); err != nil {
		fmt.Fprintln(stderr, "knockknockie pair:", err)
		return 1
	}
	exp, _ := time.Parse("2006-01-02T15:04:05Z", out.ExpiresAt)
	fmt.Fprintf(stdout, "Pairing link (one use, valid until %s):\n\n  %s\n\n", exp.Local().Format("15:04"), out.Link)
	if (tty || *showQR) && !*noQR {
		if m, err := qr.Encode(out.Link); err == nil {
			fmt.Fprint(stdout, qr.Terminal(m), "\n")
		} else {
			fmt.Fprintln(stderr, "knockknockie pair: no QR code:", err)
		}
	}
	fmt.Fprintf(stdout, "Or in the app choose \"Enter code\" and type:\n\n  Server  %s\n  Code    %s\n\n", out.URL, out.Code)
	if *noWait {
		return 0
	}
	return waitForPairing(c, out.ID, exp, stdout, stderr)
}

// waitForPairing blocks until the pairing is used, expires or the operator interrupts, and prints who enrolled: the
// operator compares the key fingerprint with the one the phone shows, which proves it is their phone that paired.
func waitForPairing(c *adminClient, id string, expires time.Time, stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	fmt.Fprintln(stdout, "Waiting for the app to pair (Ctrl-C to stop waiting; the link stays valid until it expires)...")
	for {
		var res struct {
			State  string
			Device struct {
				Name, Platform, Fingerprint string
				Approve                     bool
			}
		}
		err := c.callCtx(ctx, "GET", "/pair/wait?id="+id, nil, &res)
		switch {
		case ctx.Err() != nil:
			fmt.Fprintln(stdout, "Stopped waiting.")
			return 130
		case err != nil:
			fmt.Fprintln(stderr, "knockknockie pair:", err)
			return 1
		case res.State == "paired":
			role := "may let people in"
			if !res.Device.Approve {
				role = "pass-only, cannot approve"
			}
			fmt.Fprintf(stdout, "Paired: %q (%s), %s\n  Key fingerprint  %s\n  Compare it with the fingerprint on the phone (Settings > this server); if it differs, remove it: knockknockie devices remove <id>\n", res.Device.Name, res.Device.Platform, role, res.Device.Fingerprint)
			return 0
		case res.State != "pending":
			fmt.Fprintln(stdout, "The pairing link expired unused.")
			return 1
		}
	}
}

func cmdDevices(args []string, env func(string) string, stdout, stderr io.Writer) int {
	remove := len(args) > 0 && args[0] == "remove"
	if remove {
		args = args[1:]
	}
	fs, path := flagSet("devices", stderr, env)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	c, _ := newAdminClient(env, *path, stderr)
	if remove {
		if fs.NArg() != 1 {
			fmt.Fprintln(stderr, "usage: knockknockie devices remove <id>")
			return 2
		}
		var out struct{ Removed string }
		if err := c.call("DELETE", "/devices/"+fs.Arg(0), nil, &out); err != nil {
			fmt.Fprintln(stderr, "knockknockie devices remove:", err)
			return 1
		}
		fmt.Fprintln(stdout, "removed", out.Removed)
		return 0
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: knockknockie devices [remove <id>]")
		return 2
	}
	var out struct{ Devices []deviceRow }
	if err := c.call("GET", "/devices", nil, &out); err != nil {
		fmt.Fprintln(stderr, "knockknockie devices:", err)
		return 1
	}
	if len(out.Devices) == 0 {
		fmt.Fprintln(stdout, "no devices paired; run `knockknockie pair`")
		return 0
	}
	tw := tabwriter.NewWriter(stdout, 2, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tNAME\tPLATFORM\tFINGERPRINT\tAPPROVE\tPASS HOSTS\tPUSH\tLAST SEEN")
	for _, d := range out.Devices {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%v\t%s\t%s\t%s\n", d.ID, d.Name, d.Platform, d.Fingerprint, d.Approve, strings.Join(d.PassHosts, ","), dash(d.Push), d.LastSeenAt)
	}
	tw.Flush()
	return 0
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func cmdSessions(args []string, env func(string) string, stdout, stderr io.Writer) int {
	end := len(args) > 0 && args[0] == "end"
	if end {
		args = args[1:]
	}
	fs, path := flagSet("sessions", stderr, env)
	all := fs.Bool("all", false, "end every session (and expire pending requests)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	ids := fs.Args()
	c, _ := newAdminClient(env, *path, stderr)
	if end {
		if *all == (len(ids) == 1) || len(ids) > 1 {
			fmt.Fprintln(stderr, "usage: knockknockie sessions end <id>|--all")
			return 2
		}
		in := map[string]any{"all": *all}
		if !*all {
			in = map[string]any{"id": ids[0]}
		}
		var out struct {
			Ended any
		}
		if err := c.call("POST", "/sessions/end", in, &out); err != nil {
			fmt.Fprintln(stderr, "knockknockie sessions end:", err)
			return 1
		}
		if *all {
			fmt.Fprintf(stdout, "ended %v session(s)\n", out.Ended)
		} else {
			fmt.Fprintln(stdout, "ended", out.Ended)
		}
		return 0
	}
	if len(ids) != 0 || *all {
		fmt.Fprintln(stderr, "usage: knockknockie sessions [end <id>|--all]")
		return 2
	}
	var out struct{ Sessions []sessionRow }
	if err := c.call("GET", "/sessions", nil, &out); err != nil {
		fmt.Fprintln(stderr, "knockknockie sessions:", err)
		return 1
	}
	if len(out.Sessions) == 0 {
		fmt.Fprintln(stdout, "no open sessions")
		return 0
	}
	tw := tabwriter.NewWriter(stdout, 2, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tHOST\tADDRESS\tCLIENT\tSINCE\tEXPIRES\tLAST SEEN")
	for _, s := range out.Sessions {
		ip := s.IP
		if s.Country != "" {
			ip += " (" + s.Country + ")"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", s.ID, s.Host, ip, dash(s.Client), s.CreatedAt, s.ExpiresAt, s.LastSeenAt)
	}
	tw.Flush()
	return 0
}

// cmdHealth asks the running server and then its gate listener; exit 0 only when both are fine.
func cmdHealth(args []string, env func(string) string, stdout, stderr io.Writer) int {
	fs, path := flagSet("health", stderr, env)
	allowDegraded := fs.Bool("allow-degraded", false, "exit 0 even when the server started without something (a damaged file set aside): for a container health check that must not take the gate offline")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, _, _ := loadConfig(*path, env)
	c, _ := newAdminClient(env, *path, stderr)
	var out struct {
		OK       bool
		Version  string
		Degraded []string
	}
	if err := c.call("GET", "/health", nil, &out); err != nil || !out.OK {
		if err == nil {
			err = fmt.Errorf("the server reports a problem (state files cannot be written)")
		}
		fmt.Fprintln(stderr, "knockknockie health:", err)
		return 1
	}
	host, port, err := net.SplitHostPort(cfg.Listen)
	if err != nil {
		fmt.Fprintln(stderr, "knockknockie health: bad listen address:", err)
		return 1
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	hc := http.Client{Timeout: 3 * time.Second}
	resp, err := hc.Get("http://" + net.JoinHostPort(host, port) + "/healthz")
	if err != nil {
		fmt.Fprintln(stderr, "knockknockie health: gate listener:", err)
		return 1
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintln(stderr, "knockknockie health: gate listener answered", resp.Status)
		return 1
	}
	fmt.Fprintln(stdout, "ok", out.Version)
	for _, d := range out.Degraded { // working, but started without something: say so
		fmt.Fprintln(stdout, "degraded:", d)
	}
	if len(out.Degraded) > 0 && !*allowDegraded {
		return 1
	}
	return 0
}
