package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"text/tabwriter"
)

func agents(ctx context.Context, e *env, args []string) error {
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
			return e.print(mustField(raw, "agents"), nil)
		}
		return e.print(raw, func(w *tabwriter.Writer) {
			fmt.Fprintln(w, "AGENT\tID\tSTATUS\tREQUESTS (30D)\tROUTING\tSPECIALISTS")
			for _, a := range v.Agents {
				var shares []string
				for _, r := range a.Routes {
					if r.Kind == "fine-tune" && r.Share > 0 {
						shares = append(shares, fmt.Sprintf("%s %d%%", r.Model, r.Share))
					}
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%s\t%s\n", a.Name, a.ID, a.Status, a.Requests, a.routingWord(), strings.Join(shares, ", "))
			}
		})
	case "get":
		if len(args) != 1 {
			return usage("Usage: verseta agents get <agent>")
		}
		raw, err := e.client.call(ctx, http.MethodGet, "/api/workspace", nil)
		if err != nil {
			return err
		}
		var v view
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		a, err := findAgent(v, args[0])
		if err != nil {
			return err
		}
		if e.json {
			var full struct{ Agents []json.RawMessage }
			_ = json.Unmarshal(raw, &full)
			for _, one := range full.Agents {
				var id struct{ ID string }
				if json.Unmarshal(one, &id) == nil && id.ID == a.ID {
					return e.print(one, nil)
				}
			}
		}
		return e.print(raw, func(w *tabwriter.Writer) {
			fmt.Fprintf(w, "%s (%s)\t%s, %d requests in 30 days, routing %s\n\n", a.Name, a.ID, a.Status, a.Requests, a.routingWord())
			fmt.Fprintln(w, "MODEL\tKIND\tSIZE\tSHARE\tANSWERED\tQUALITY\tP50")
			for _, r := range a.Routes {
				answered, quality, p50 := "", "", ""
				if r.Answered != nil {
					answered = fmt.Sprintf("%d%%", *r.Answered)
				}
				if q := r.Quality; q != nil && q.Checks > 0 {
					quality = fmt.Sprintf("%.0f%% as good or better (%d checks)", q.AsGoodOrBetter*100, q.Checks)
				}
				if r.P50 != nil {
					p50 = fmt.Sprintf("%.2f s", *r.P50)
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%d%%\t%s\t%s\t%s\n", r.Model, r.Kind, r.Size, r.Share, answered, quality, p50)
			}
			if len(a.History) > 0 {
				fmt.Fprintln(w, "\nHISTORY")
			}
			for _, h := range a.History[:min(len(a.History), 10)] {
				by := ""
				if h.By != "" {
					by = " (" + h.By + ")"
				}
				fmt.Fprintf(w, "%.10s\t%s%s\n", h.At, h.Text, by)
			}
		})
	case "routing":
		var mode string
		baseline := -1
		shares := pairs{}
		rest, err := flags("routing", args, func(fs *flag.FlagSet) {
			fs.StringVar(&mode, "mode", "", "")
			fs.IntVar(&baseline, "baseline", -1, "")
			fs.Var(shares, "share", "")
		})
		if err != nil {
			return err
		}
		if len(rest) != 1 || mode == "" {
			return usage("Usage: verseta agents routing <agent> --mode auto|fixed|base_only [--share <specialist>=<percent>]... [--baseline <percent>]")
		}
		v, err := e.client.view(ctx)
		if err != nil {
			return err
		}
		a, err := findAgent(v, rest[0])
		if err != nil {
			return err
		}
		body := map[string]any{"mode": mode, "shares": map[string]int{}, "baselineSample": 0, "expect": ""}
		split := map[string]int{}
		for name, pct := range shares {
			n, err := strconv.Atoi(strings.TrimSuffix(pct, "%"))
			if err != nil {
				return usage("--share %s=%s: the share is a whole percent.", name, pct)
			}
			split[name] = n
		}
		switch mode {
		case "base_only":
			body["mode"] = "fixed"
		case "fixed":
			if len(split) == 0 {
				return usage("--mode fixed needs at least one --share <specialist>=<percent>. To turn specialists off, use --mode base_only.")
			}
			body["shares"] = split
		case "auto":
		default:
			return usage("--mode is auto, fixed or base_only.")
		}
		if a.Routing != nil {
			body["baselineSample"], body["expect"] = a.Routing.BaselineSample, a.Routing.SetAt
		}
		if baseline >= 0 {
			body["baselineSample"] = baseline
		}
		raw, err := e.client.call(ctx, http.MethodPut, "/api/agents/"+url.PathEscape(a.ID)+"/routing", body)
		if err != nil {
			return err
		}
		var res struct{ Event struct{ Text string } }
		_ = json.Unmarshal(raw, &res)
		return e.print(raw, func(w *tabwriter.Writer) { fmt.Fprintf(w, "%s: %s\n", a.Name, res.Event.Text) })
	case "rename":
		if len(args) != 2 {
			return usage("Usage: verseta agents rename <agent> <name>")
		}
		v, err := e.client.view(ctx)
		if err != nil {
			return err
		}
		a, err := findAgent(v, args[0])
		if err != nil {
			return err
		}
		raw, err := e.client.call(ctx, http.MethodPatch, "/api/agents/"+url.PathEscape(a.ID), map[string]string{"name": args[1]})
		if err != nil {
			return err
		}
		return e.print(raw, func(w *tabwriter.Writer) { fmt.Fprintf(w, "Renamed %s to %s.\n", a.Name, args[1]) })
	}
	return usage("Unknown: verseta agents %s. Run verseta help.", sub)
}

func mustField(raw json.RawMessage, field string) json.RawMessage {
	var m map[string]json.RawMessage
	_ = json.Unmarshal(raw, &m)
	return m[field]
}
