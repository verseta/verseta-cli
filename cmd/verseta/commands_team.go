package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"text/tabwriter"
)

func team(ctx context.Context, e *env, args []string) error {
	sub, args := subcommand(args, "ls")
	switch sub {
	case "ls":
		raw, err := e.client.call(ctx, http.MethodGet, "/api/workspace", nil)
		if err != nil {
			return err
		}
		var v view
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		if e.json {
			return e.print(mustField(raw, "members"), nil)
		}
		return e.print(raw, func(w *tabwriter.Writer) {
			fmt.Fprintln(w, "EMAIL\tROLE\tJOINED")
			for _, m := range v.Members {
				fmt.Fprintf(w, "%s\t%s\t%s\n", m.Email, m.Role, m.Joined)
			}
			for _, inv := range v.Invites {
				fmt.Fprintf(w, "%s\tinvited by %s\t\n", inv.Email, inv.InvitedBy)
			}
		})
	case "invite":
		if len(args) != 1 {
			return usage("Usage: verseta team invite <email>")
		}
		raw, err := e.client.call(ctx, http.MethodPost, "/api/invites", map[string]string{"email": args[0]})
		if err != nil {
			return err
		}
		return e.print(raw, func(w *tabwriter.Writer) { fmt.Fprintf(w, "Invited %s. Verseta emailed them a link.\n", args[0]) })
	case "remove":
		if len(args) != 1 {
			return usage("Usage: verseta team remove <email>")
		}
		v, err := e.client.view(ctx)
		if err != nil {
			return err
		}
		for _, m := range v.Members {
			if strings.EqualFold(m.Email, args[0]) {
				raw, err := e.client.call(ctx, http.MethodDelete, "/api/members/"+url.PathEscape(m.UserID), nil)
				if err != nil {
					return err
				}
				return e.print(raw, func(w *tabwriter.Writer) { fmt.Fprintf(w, "Removed %s.\n", m.Email) })
			}
		}
		for _, inv := range v.Invites {
			if strings.EqualFold(inv.Email, args[0]) {
				raw, err := e.client.call(ctx, http.MethodDelete, "/api/invites/"+url.PathEscape(inv.ID), nil)
				if err != nil {
					return err
				}
				return e.print(raw, func(w *tabwriter.Writer) { fmt.Fprintf(w, "Withdrew the invitation to %s.\n", inv.Email) })
			}
		}
		return &apiError{status: 404, message: args[0] + " is not a member and has no open invitation."}
	}
	return usage("Unknown: verseta team %s. Run verseta help.", sub)
}

func connections(ctx context.Context, e *env, args []string) error {
	sub, args := subcommand(args, "ls")
	switch sub {
	case "ls":
		raw, err := e.client.call(ctx, http.MethodGet, "/api/connections", nil)
		if err != nil {
			return err
		}
		var list struct {
			Connections []struct {
				ID, Client, Created, LastUsed string
				Scopes                        []string
				SpendLimitUSD                 int64 `json:"spendLimitUsd"`
				Current                       bool
			}
		}
		if err := json.Unmarshal(raw, &list); err != nil {
			return err
		}
		return e.print(raw, func(w *tabwriter.Writer) {
			fmt.Fprintln(w, "APP\tID\tMAY\tSPEND / DAY\tLAST USED\t")
			for _, c := range list.Connections {
				limit, here := "", ""
				if c.SpendLimitUSD > 0 {
					limit = fmt.Sprintf("$%d", c.SpendLimitUSD)
				}
				if c.Current {
					here = "(this sign-in)"
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", c.Client, c.ID, strings.Join(c.Scopes, ", "), limit, c.LastUsed, here)
			}
		})
	case "revoke":
		if len(args) != 1 {
			return usage("Usage: verseta connections revoke <id>")
		}
		raw, err := e.client.call(ctx, http.MethodDelete, "/api/connections/"+url.PathEscape(args[0]), nil)
		if err != nil {
			return err
		}
		return e.print(raw, func(w *tabwriter.Writer) { fmt.Fprintln(w, "Ended. Its tokens stopped working.") })
	}
	return usage("Unknown: verseta connections %s. Run verseta help.", sub)
}

func audit(ctx context.Context, e *env, _ []string) error {
	raw, err := e.client.call(ctx, http.MethodGet, "/api/audit", nil)
	if err != nil {
		return err
	}
	var log struct {
		Events []struct {
			At, By, Via, Action, Target, Detail string
			Status                              int
		}
	}
	if err := json.Unmarshal(raw, &log); err != nil {
		return err
	}
	return e.print(raw, func(w *tabwriter.Writer) {
		fmt.Fprintln(w, "WHEN\tWHO\tVIA\tWHAT\tON\tDETAIL\tRESULT")
		for _, ev := range log.Events {
			result := "done"
			if ev.Status >= 400 {
				result = fmt.Sprintf("refused (%d)", ev.Status)
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", ev.At, ev.By, ev.Via, ev.Action, ev.Target, ev.Detail, result)
		}
	})
}

func rawAPI(ctx context.Context, e *env, args []string) error {
	var data string
	rest, err := flags("api", args, func(fs *flag.FlagSet) { fs.StringVar(&data, "d", "", "") })
	if err != nil {
		return err
	}
	if len(rest) != 2 || !strings.HasPrefix(rest[1], "/api/") {
		return usage("Usage: verseta api <METHOD> /api/<path> [-d JSON]")
	}
	var body any
	if data != "" {
		if err := json.Unmarshal([]byte(data), &body); err != nil {
			return usage("-d is not JSON: %v", err)
		}
	}
	raw, err := e.client.call(ctx, strings.ToUpper(rest[0]), rest[1], body)
	if err != nil {
		return err
	}
	return e.print(raw, nil)
}
