package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"
)

// The commands that manage keys, webhooks, rules and settings. They talk to the running server over the admin socket,
// which serves the same /api/v1 handlers as the web UI; whoever can open the socket is the owner.

// flagList accepts both repeated flags and comma-separated values.
func flagList(in multi) []string {
	var out []string
	for _, v := range in {
		for _, p := range strings.Split(v, ",") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

func cmdKeys(args []string, env func(string) string, stdout, stderr io.Writer) int {
	sub := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub, args = args[0], args[1:]
	}
	fs, path := flagSet("keys "+sub, stderr, env)
	name := fs.String("name", "", "what the key is for (create)")
	var scopes multi
	fs.Var(&scopes, "scope", "read, relay, approve or admin (create; repeatable)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	c, _ := newAdminClient(env, *path, stderr)
	switch sub {
	case "":
		var out struct{ Keys []keyView }
		if err := c.call("GET", "/api/v1/keys", nil, &out); err != nil {
			fmt.Fprintln(stderr, "knockknockie keys:", err)
			return 1
		}
		if len(out.Keys) == 0 {
			fmt.Fprintln(stdout, "no keys; make one with: knockknockie keys create --name console --scope admin")
			return 0
		}
		tw := tabwriter.NewWriter(stdout, 2, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tNAME\tSCOPES\tCREATED\tLAST USED")
		for _, k := range out.Keys {
			last := "never"
			if k.LastUsedAt != nil {
				last = *k.LastUsedAt
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", k.ID, k.Name, strings.Join(k.Scopes, ","), k.CreatedAt, last)
		}
		tw.Flush()
		return 0
	case "create":
		if *name == "" || fs.NArg() != 0 {
			fmt.Fprintln(stderr, "usage: knockknockie keys create --name N --scope read|relay|approve|admin [--scope ...]")
			return 2
		}
		var out struct {
			ID, Name string
			Scopes   []string
			Key      string
		}
		if err := c.call("POST", "/api/v1/keys", map[string]any{"name": *name, "scopes": flagList(scopes)}, &out); err != nil {
			fmt.Fprintln(stderr, "knockknockie keys create:", err)
			return 1
		}
		fmt.Fprintf(stderr, "key %s (%s) created with scopes %s. This is the only time the key is shown.\n", out.ID, out.Name, strings.Join(out.Scopes, ","))
		fmt.Fprintln(stdout, out.Key)
		return 0
	case "remove":
		if fs.NArg() != 1 {
			fmt.Fprintln(stderr, "usage: knockknockie keys remove <id>")
			return 2
		}
		if err := c.call("DELETE", "/api/v1/keys/"+fs.Arg(0), nil, nil); err != nil {
			fmt.Fprintln(stderr, "knockknockie keys remove:", err)
			return 1
		}
		fmt.Fprintln(stdout, "removed", fs.Arg(0))
		return 0
	}
	fmt.Fprintln(stderr, "usage: knockknockie keys [create|remove]")
	return 2
}

func cmdWebhooks(args []string, env func(string) string, stdout, stderr io.Writer) int {
	sub := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub, args = args[0], args[1:]
	}
	fs, path := flagSet("webhooks "+sub, stderr, env)
	url := fs.String("url", "", "where to POST (add)")
	secretFile := fs.String("secret-file", "", "file with the signing secret (16 or more characters), or - for stdin (add; generated when omitted). Never on the command line: argv is readable by every user of the machine")
	var events multi
	fs.Var(&events, "event", "an event to send (add; repeatable; default: all)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	c, _ := newAdminClient(env, *path, stderr)
	switch sub {
	case "":
		var out struct{ Webhooks []hookView }
		if err := c.call("GET", "/api/v1/webhooks", nil, &out); err != nil {
			fmt.Fprintln(stderr, "knockknockie webhooks:", err)
			return 1
		}
		if len(out.Webhooks) == 0 {
			fmt.Fprintln(stdout, "no webhooks")
			return 0
		}
		tw := tabwriter.NewWriter(stdout, 2, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tURL\tEVENTS")
		for _, w := range out.Webhooks {
			fmt.Fprintf(tw, "%s\t%s\t%s\n", w.ID, w.URL, strings.Join(w.Events, ","))
		}
		tw.Flush()
		return 0
	case "add":
		if *url == "" || fs.NArg() != 0 {
			fmt.Fprintln(stderr, "usage: knockknockie webhooks add --url U [--event E]... [--secret-file FILE|-]")
			return 2
		}
		ev := flagList(events)
		if len(ev) == 0 {
			ev = hookEvents
		}
		body := map[string]any{"url": *url, "events": ev}
		given := false
		if *secretFile != "" {
			var data []byte
			var err error
			if *secretFile == "-" {
				data, err = io.ReadAll(io.LimitReader(os.Stdin, 4<<10))
			} else {
				data, err = os.ReadFile(*secretFile)
			}
			if err != nil {
				fmt.Fprintln(stderr, "knockknockie webhooks add: cannot read the secret:", err)
				return 1
			}
			body["secret"], given = strings.TrimSpace(string(data)), true
		}
		var out struct {
			ID, Secret string
		}
		if err := c.call("POST", "/api/v1/webhooks", body, &out); err != nil {
			fmt.Fprintln(stderr, "knockknockie webhooks add:", err)
			return 1
		}
		if given {
			fmt.Fprintf(stderr, "webhook %s added\n", out.ID)
			return 0
		}
		// like `keys create`: the secret alone on stdout, the notice on stderr
		fmt.Fprintf(stderr, "webhook %s added. This is the only time its signing secret is shown.\n", out.ID)
		fmt.Fprintln(stdout, out.Secret)
		return 0
	case "test":
		if fs.NArg() != 1 {
			fmt.Fprintln(stderr, "usage: knockknockie webhooks test <id>")
			return 2
		}
		var d delivery
		if err := c.call("POST", "/api/v1/webhooks/"+fs.Arg(0)+"/test", nil, &d); err != nil {
			fmt.Fprintln(stderr, "knockknockie webhooks test:", err)
			return 1
		}
		if !d.OK {
			fmt.Fprintf(stdout, "failed: %s\n", d.Error)
			return 1
		}
		fmt.Fprintf(stdout, "accepted (HTTP %d)\n", d.Status)
		return 0
	case "remove":
		if fs.NArg() != 1 {
			fmt.Fprintln(stderr, "usage: knockknockie webhooks remove <id>")
			return 2
		}
		if err := c.call("DELETE", "/api/v1/webhooks/"+fs.Arg(0), nil, nil); err != nil {
			fmt.Fprintln(stderr, "knockknockie webhooks remove:", err)
			return 1
		}
		fmt.Fprintln(stdout, "removed", fs.Arg(0))
		return 0
	}
	fmt.Fprintln(stderr, "usage: knockknockie webhooks [add|test|remove]")
	return 2
}

func cmdRules(args []string, env func(string) string, stdout, stderr io.Writer) int {
	sub := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub, args = args[0], args[1:]
	}
	fs, path := flagSet("rules "+sub, stderr, env)
	url := fs.String("url", "", "the URL or host/path to test")
	ip := fs.String("ip", "", "the client address to test from")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	c, _ := newAdminClient(env, *path, stderr)
	switch sub {
	case "":
		var out struct {
			Settings settingsDoc
		}
		if err := c.call("GET", "/api/v1/settings", nil, &out); err != nil {
			fmt.Fprintln(stderr, "knockknockie rules:", err)
			return 1
		}
		d := out.Settings
		tw := tabwriter.NewWriter(stdout, 2, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "#\tID\tACTION\tMATCH\tFROM")
		for i, r := range d.Rules {
			from := "any"
			if len(r.From) > 0 {
				from = strings.Join(r.From, ", ")
			}
			fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\n", i+1, r.ID, r.Action, strings.Join(r.Match, ", "), from)
		}
		fmt.Fprintf(tw, "\t(default)\t%s\t\t\n", d.DefaultAction)
		tw.Flush()
		for _, a := range d.Apps {
			fmt.Fprintf(stdout, "app %s (%s): %s\n", a.ID, a.Name, strings.Join(a.Match, ", "))
		}
		return 0
	case "test":
		if *url == "" || fs.NArg() != 0 {
			fmt.Fprintln(stderr, "usage: knockknockie rules test --url URL [--ip IP]")
			return 2
		}
		type reading struct {
			Path, NormalizedPath string
			Ambiguous, Uncertain bool
			HostWide             bool
			Action               string
			RuleID               *string
			App                  appRef
			Notes                []string
		}
		var out struct {
			reading
			Host    string
			Note    string
			Browser *reading
		}
		if err := c.call("POST", "/api/v1/policy/test", map[string]any{"url": *url, "ip": *ip}, &out); err != nil {
			fmt.Fprintln(stderr, "knockknockie rules test:", err)
			return 1
		}
		show := func(label string, r reading) {
			by := "the default action"
			if r.RuleID != nil {
				by = "rule " + *r.RuleID
			}
			if out.Note != "" {
				by = out.Note
			}
			fmt.Fprintf(stdout, "%s%s (%s)\n  host %s, path %s, app %s (%s)\n", label, r.Action, by, out.Host, r.NormalizedPath, r.App.Name, r.App.ID)
			if r.Uncertain {
				fmt.Fprintln(stdout, "  uncertain: the app is unknown; the gate refuses it outright, only a grant for everything covers it")
			}
			if r.App.Shared && !r.Uncertain {
				fmt.Fprintln(stdout, "  shared app: covered by any approval")
			}
			if r.HostWide {
				fmt.Fprintln(stdout, "  decided by a rule without a path part: it covers every path")
			}
			if r.Ambiguous {
				fmt.Fprintln(stdout, "  the path is ambiguous: no rule matches it through a path, and it belongs to no narrower app")
			}
		}
		if out.Browser != nil {
			show("as typed (raw): ", out.reading)
			show("as a browser sends it ("+out.Browser.Path+"): ", *out.Browser)
		} else {
			show("", out.reading)
		}
		return 0
	}
	fmt.Fprintln(stderr, "usage: knockknockie rules [test]")
	return 2
}

func cmdSettings(args []string, env func(string) string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "get" && args[0] != "put" {
		fmt.Fprintln(stderr, "usage: knockknockie settings get | put <file>|-")
		return 2
	}
	sub := args[0]
	fs, path := flagSet("settings "+sub, stderr, env)
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	c, _ := newAdminClient(env, *path, stderr)
	var cur struct {
		ETag     string
		Settings json.RawMessage
		Fixed    []string
	}
	if err := c.call("GET", "/api/v1/settings", nil, &cur); err != nil {
		fmt.Fprintln(stderr, "knockknockie settings:", err)
		return 1
	}
	if sub == "get" {
		var pretty strings.Builder
		var v any
		json.Unmarshal(cur.Settings, &v)
		enc := json.NewEncoder(&pretty)
		enc.SetIndent("", "  ")
		enc.Encode(v)
		fmt.Fprint(stdout, pretty.String())
		if len(cur.Fixed) > 0 {
			fmt.Fprintf(stderr, "fixed by the configuration (read-only): %s\n", strings.Join(cur.Fixed, ", "))
		}
		return 0
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "usage: knockknockie settings put <file>|-")
		return 2
	}
	var data []byte
	var err error
	if fs.Arg(0) == "-" {
		data, err = io.ReadAll(io.LimitReader(os.Stdin, maxSettingsBody+1))
	} else {
		data, err = os.ReadFile(fs.Arg(0))
	}
	if err != nil || len(data) > maxSettingsBody {
		fmt.Fprintln(stderr, "knockknockie settings put: cannot read the document (or it is too large):", err)
		return 1
	}
	var doc settingsDoc
	if !strictJSON(data, &doc) {
		fmt.Fprintln(stderr, "knockknockie settings put: the file must be one settings document (what `settings get` prints), with no unknown fields")
		return 1
	}
	if err := c.call("PUT", "/api/v1/settings", map[string]any{"etag": cur.ETag, "settings": doc}, nil); err != nil {
		fmt.Fprintln(stderr, "knockknockie settings put:", err)
		return 1
	}
	fmt.Fprintln(stdout, "settings saved; they apply to the next request")
	return 0
}

func cmdPasskeys(args []string, env func(string) string, stdout, stderr io.Writer) int {
	sub := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub, args = args[0], args[1:]
	}
	fs, path := flagSet("passkeys "+sub, stderr, env)
	removeAll := fs.Bool("remove-all", false, "also remove every existing passkey (reset); by default they are kept")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	c, _ := newAdminClient(env, *path, stderr)
	switch sub {
	case "":
		if fs.NArg() != 0 || *removeAll {
			fmt.Fprintln(stderr, "usage: knockknockie passkeys [remove <id>|reset [--remove-all]]")
			return 2
		}
		var out struct{ Passkeys []passkeyView }
		if err := c.call("GET", "/passkeys", nil, &out); err != nil {
			fmt.Fprintln(stderr, "knockknockie passkeys:", err)
			return 1
		}
		if len(out.Passkeys) == 0 {
			fmt.Fprintln(stdout, "no passkeys: the console signs in once with an admin key and then asks for one (or run: knockknockie passkeys reset)")
			return 0
		}
		tw := tabwriter.NewWriter(stdout, 2, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tNAME\tSITE\tCREATED\tLAST USED")
		for _, p := range out.Passkeys {
			last := "never"
			if p.LastUsedAt != nil {
				last = *p.LastUsedAt
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", p.ID, p.Name, p.RPID, p.CreatedAt, last)
		}
		tw.Flush()
		return 0
	case "remove":
		if fs.NArg() != 1 || *removeAll {
			fmt.Fprintln(stderr, "usage: knockknockie passkeys remove <id>")
			return 2
		}
		var out struct {
			Removed   string
			Remaining int
		}
		if err := c.call("DELETE", "/passkeys/"+fs.Arg(0), nil, &out); err != nil {
			fmt.Fprintln(stderr, "knockknockie passkeys remove:", err)
			return 1
		}
		fmt.Fprintln(stdout, "removed", out.Removed)
		if out.Remaining == 0 {
			fmt.Fprintln(stdout, "no passkey is left: the console signs in once with an admin key and then asks for a new passkey")
		}
		return 0
	case "reset":
		if fs.NArg() != 0 {
			fmt.Fprintln(stderr, "usage: knockknockie passkeys reset [--remove-all]")
			return 2
		}
		var out struct {
			Path, Link, Local, ExpiresAt string
			ValidMinutes, Removed        int
		}
		if err := c.call("POST", "/passkeys/reset", map[string]any{"removeAll": *removeAll}, &out); err != nil {
			fmt.Fprintln(stderr, "knockknockie passkeys reset:", err)
			return 1
		}
		exp, _ := time.Parse("2006-01-02T15:04:05Z", out.ExpiresAt)
		fmt.Fprintf(stdout, "Recovery link (works once, valid for %d minutes, until %s):\n\n", out.ValidMinutes, exp.Local().Format("15:04"))
		if out.Link != "" {
			fmt.Fprintf(stdout, "  %s\n", out.Link)
		} else {
			fmt.Fprintf(stdout, "  %s   (put your console's address in front: console_url is not set)\n", out.Path)
		}
		if out.Local != "" {
			fmt.Fprintf(stdout, "  or, on this machine:  %s\n", out.Local)
		}
		fmt.Fprintln(stdout, "\nOpen it in a browser and add a passkey there; that browser is then signed in. Anyone who has the link can do this: do not share it.")
		if *removeAll {
			plural := "s"
			if out.Removed == 1 {
				plural = ""
			}
			fmt.Fprintf(stdout, "removed %d passkey%s (every session signed in with one has ended)\n", out.Removed, plural)
		} else {
			fmt.Fprintln(stdout, "The existing passkeys were kept. To drop them: knockknockie passkeys remove <id>, or reset with --remove-all.")
		}
		return 0
	}
	fmt.Fprintln(stderr, "usage: knockknockie passkeys [remove <id>|reset [--remove-all]]")
	return 2
}
