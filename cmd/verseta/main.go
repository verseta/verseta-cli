// Command verseta runs Verseta from a terminal: sign in once, then do anything the portal does. It is also how a
// secret goes from this machine to Verseta without passing through a conversation with an agent.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"text/tabwriter"
	"time"
)

var version = "dev"

const defaultURL = "https://mcp.verseta.ai"

// env is what a command runs with.
type env struct {
	stdin   io.Reader
	out     io.Writer
	err     io.Writer
	getenv  func(string) string
	session *session
	client  *client
	json    bool
	open    func(string) error
	sleep   func(time.Duration)
}

const help = `verseta runs Verseta from your terminal.

  verseta login [--device]            Sign in (browser), or with a code on a machine with no browser
  verseta logout                      End this sign-in
  verseta status                      Who you are, what is set up, what to do next
  verseta agents [ls]                 Agents, routing and who answers
  verseta agents get <agent>          One agent in full
  verseta agents routing <agent> --mode auto|fixed|base_only [--share <specialist>=<percent>]... [--baseline <percent>]
  verseta agents rename <agent> <name>
  verseta keys [ls]                   Verseta keys and the endpoints
  verseta keys create [--name N] [--bind <provider>=<label>]... [--write-env FILE[:VAR]]
  verseta keys revoke <key>
  verseta provider-keys [ls]          Provider keys (masked)
  verseta provider-keys set <openai|anthropic|openrouter> [--label L] (--from-env VAR | --from-dotenv FILE[:VAR] | --from-file F | standard input)
  verseta provider-keys rm <openai|anthropic|openrouter> [label]
  verseta billing                     Credit, spend and the top-up rule
  verseta billing buy <usd>           Charge the saved card, or print a payment link
  verseta billing auto-topup --below N --add N --daily-limit N | off
  verseta billing portal              A link to change the card and see payments
  verseta team [ls] | invite <email> | remove <email>
  verseta connections [ls] | revoke <id>
  verseta audit                       Who changed what
  verseta api <METHOD> <path> [-d JSON]   Any route, raw
  verseta mcp serve                   Verseta's tools over stdio, with this sign-in
  verseta mcp install                 Point Claude Code and Codex on this machine at it
  verseta version                     This CLI's version

Global flags, before the command:
  --json             Print Verseta's answer as JSON
  --workspace <id>   Act in a workspace you joined (ws_…)
  --url <url>        Another Verseta (default ` + defaultURL + `, or $VERSETA_URL)

Docs: https://app.verseta.ai/docs
Exit codes: 0 done, 1 refused, 2 usage, 3 sign in again, 4 not found, 5 could not reach Verseta.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	e := &env{stdin: os.Stdin, out: os.Stdout, err: os.Stderr, getenv: os.Getenv, open: openBrowser, sleep: time.Sleep}
	os.Exit(run(ctx, e, os.Args[1:]))
}

func run(ctx context.Context, e *env, args []string) int {
	global := flag.NewFlagSet("verseta", flag.ContinueOnError)
	global.SetOutput(io.Discard)
	baseURL := global.String("url", "", "")
	workspace := global.String("workspace", "", "")
	global.BoolVar(&e.json, "json", false, "")
	if err := global.Parse(args); err != nil {
		fmt.Fprint(e.err, help)
		return exitUsage
	}
	if *baseURL == "" {
		*baseURL = e.getenv("VERSETA_URL")
	}
	if *baseURL == "" {
		*baseURL = defaultURL
	}
	if e.session == nil {
		checked, err := validURL(*baseURL)
		if err != nil {
			fmt.Fprintln(e.err, err.Error())
			return exitUsage
		}
		e.session = newSession(checked)
	}
	e.client = &client{session: e.session, workspace: *workspace}
	rest := global.Args()
	if len(rest) == 0 || rest[0] == "help" || rest[0] == "--help" || rest[0] == "-h" {
		fmt.Fprint(e.out, help)
		return 0
	}
	command, ok := commands[rest[0]]
	if !ok {
		fmt.Fprintf(e.err, "Unknown command %q. Run verseta help.\n", rest[0])
		return exitUsage
	}
	err := command(ctx, e, rest[1:])
	if err != nil {
		fmt.Fprintln(e.err, err.Error())
	}
	return exitCode(err)
}

var commands map[string]func(context.Context, *env, []string) error

func init() {
	commands = map[string]func(context.Context, *env, []string) error{
		"login": login, "logout": logout, "status": status, "whoami": status,
		"agents": agents, "keys": keys, "provider-keys": providerKeys, "billing": billing, "team": team,
		"connections": connections, "audit": audit, "api": rawAPI, "mcp": mcpCommand,
		"version": func(_ context.Context, e *env, _ []string) error {
			fmt.Fprintln(e.out, "verseta", version)
			return nil
		},
	}
}

// print writes a route's answer: as it came with --json, else through human.
func (e *env) print(raw json.RawMessage, human func(w *tabwriter.Writer)) error {
	if e.json || human == nil {
		var pretty any
		if err := json.Unmarshal(raw, &pretty); err != nil {
			return err
		}
		enc := json.NewEncoder(e.out)
		enc.SetIndent("", "  ")
		return enc.Encode(pretty)
	}
	w := tabwriter.NewWriter(e.out, 0, 4, 2, ' ', 0)
	human(w)
	return w.Flush()
}

// subcommand splits args into a subcommand and the rest, with a default for none.
func subcommand(args []string, fallback string) (string, []string) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return fallback, args
	}
	return args[0], args[1:]
}

// flags parses a subcommand's flags, which may come before or after its arguments.
func flags(name string, args []string, define func(*flag.FlagSet)) ([]string, error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	define(fs)
	var positional []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return nil, usage("%v. Run verseta help.", err)
		}
		args = fs.Args()
		if len(args) > 0 {
			positional = append(positional, args[0])
			args = args[1:]
		}
	}
	return positional, nil
}

// pairs collects repeated name=value flags.
type pairs map[string]string

func (p pairs) String() string { return "" }

func (p pairs) Set(v string) error {
	name, value, ok := strings.Cut(v, "=")
	if !ok || name == "" {
		return fmt.Errorf("%q is not name=value", v)
	}
	p[name] = value
	return nil
}
