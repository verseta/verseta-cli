package main

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func mcpCommand(ctx context.Context, e *env, args []string) error {
	sub, _ := subcommand(args, "")
	switch sub {
	case "serve":
		return mcpServe(ctx, e, &mcp.StdioTransport{})
	case "install":
		return mcpInstall(ctx, e)
	}
	return usage("Usage: verseta mcp serve | install")
}

// bearer adds this sign-in's access token to each request to Verseta, refreshing it as it expires. A request to any
// other host, such as one a redirect led to, goes without it.
type bearer struct{ session *session }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	if home, err := url.Parse(b.session.url); err != nil || r.URL.Host != home.Host || r.URL.Scheme != home.Scheme {
		return http.DefaultTransport.RoundTrip(r)
	}
	token, err := b.session.token(r.Context())
	if err != nil {
		return nil, err
	}
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+token)
	return http.DefaultTransport.RoundTrip(r)
}

// mcpServe serves Verseta's tools over transport (stdio), each call passed to Verseta's own MCP server with this
// sign-in. It is for machines where an agent cannot do the browser sign-in itself: sign in once with
// `verseta login --device`, and every agent on the machine uses that.
func mcpServe(ctx context.Context, e *env, transport mcp.Transport) error {
	if _, err := e.session.token(ctx); err != nil {
		return err
	}
	impl := &mcp.Implementation{Name: "verseta", Title: "Verseta", Version: version}
	remote, err := mcp.NewClient(impl, nil).Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: e.session.url + "/mcp", HTTPClient: &http.Client{Transport: bearer{e.session}}, MaxRetries: -1,
	}, nil)
	if err != nil {
		return unreachable(err)
	}
	defer remote.Close()
	instructions := ""
	if init := remote.InitializeResult(); init != nil {
		instructions = init.Instructions
	}
	local := mcp.NewServer(impl, &mcp.ServerOptions{Instructions: instructions, Capabilities: &mcp.ServerCapabilities{}})
	for tool, err := range remote.Tools(ctx, nil) {
		if err != nil {
			return unreachable(err)
		}
		local.AddTool(tool, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return remote.CallTool(ctx, &mcp.CallToolParams{Name: req.Params.Name, Arguments: req.Params.Arguments})
		})
	}
	for resource, err := range remote.Resources(ctx, nil) {
		if err != nil {
			return unreachable(err)
		}
		local.AddResource(resource, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			return remote.ReadResource(ctx, &mcp.ReadResourceParams{URI: req.Params.URI})
		})
	}
	return local.Run(ctx, transport)
}

// mcpInstall points each coding agent found on this machine at `verseta mcp serve`.
func mcpInstall(ctx context.Context, e *env) error {
	if _, err := e.session.token(ctx); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		exe = "verseta"
	}
	serve := []string{exe}
	if e.session.url != defaultURL {
		serve = append(serve, "--url", e.session.url)
	}
	serve = append(serve, "mcp", "serve")
	installers := []struct {
		name, binary string
		args         []string
	}{
		{"Claude Code", "claude", append([]string{"mcp", "add", "--scope", "user", "verseta", "--"}, serve...)},
		{"Codex", "codex", append([]string{"mcp", "add", "verseta", "--"}, serve...)},
	}
	found := 0
	for _, in := range installers {
		if _, err := exec.LookPath(in.binary); err != nil {
			continue
		}
		found++
		out, err := exec.CommandContext(ctx, in.binary, in.args...).CombinedOutput()
		switch {
		case err == nil:
			fmt.Fprintf(e.out, "%s: added. Its next session has Verseta’s tools.\n", in.name)
		case strings.Contains(string(out), "already exists"):
			fmt.Fprintf(e.out, "%s: already set up.\n", in.name)
		default:
			fmt.Fprintf(e.out, "%s: could not add it (%s). Run it yourself:\n  %s %s\n", in.name, strings.TrimSpace(string(out)), in.binary, strings.Join(in.args, " "))
		}
	}
	if found == 0 {
		fmt.Fprintf(e.out, "No coding agent was found on this machine. For any MCP client, add a stdio server that runs:\n  %s\n", strings.Join(serve, " "))
	}
	return nil
}
