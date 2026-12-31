package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"strings"
	"text/tabwriter"
	"time"
)

func login(ctx context.Context, e *env, args []string) error {
	var device bool
	if _, err := flags("login", args, func(fs *flag.FlagSet) { fs.BoolVar(&device, "device", false, "") }); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	var err error
	if device {
		err = e.session.loginDevice(ctx, e.out, e.sleep)
	} else {
		err = e.session.login(ctx, e.out, e.open)
	}
	if err != nil {
		return err
	}
	fmt.Fprintln(e.out, "Signed in. Try: verseta status")
	return nil
}

func logout(ctx context.Context, e *env, _ []string) error {
	if err := e.session.logout(ctx); err != nil {
		return err
	}
	fmt.Fprintln(e.out, "Signed out.")
	return nil
}

func status(ctx context.Context, e *env, _ []string) error {
	raw, err := e.client.call(ctx, http.MethodGet, "/api/status", nil)
	if err != nil {
		return err
	}
	var s struct {
		Workspace struct{ ID, Name string }
		Email     string
		Role      string
		Setup     []struct {
			Step     string
			Done     bool
			Next     string
			Optional bool
		}
		Agents struct{ Total, Live, Learning int }
		Credit *struct {
			BalanceUSD         float64 `json:"balanceUsd"`
			FineTunesAnswering bool
		}
		Connection *struct {
			Client        string
			Scopes        []string
			SpendLimitUSD int64 `json:"spendLimitUsd"`
		}
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return err
	}
	return e.print(raw, func(w *tabwriter.Writer) {
		fmt.Fprintf(w, "%s\t%s (%s), %s\n", s.Email, s.Workspace.Name, s.Workspace.ID, s.Role)
		fmt.Fprintf(w, "Agents\t%d (%d live, %d learning)\n", s.Agents.Total, s.Agents.Live, s.Agents.Learning)
		if s.Credit != nil {
			fmt.Fprintf(w, "Credit\t$%.2f\n", s.Credit.BalanceUSD)
		}
		if c := s.Connection; c != nil {
			may := strings.Join(c.Scopes, ", ")
			if c.SpendLimitUSD > 0 {
				may += fmt.Sprintf(" (up to $%d a day)", c.SpendLimitUSD)
			}
			fmt.Fprintf(w, "This sign-in\t%s\n", may)
		}
		fmt.Fprintln(w)
		next := ""
		for _, step := range s.Setup {
			mark := "[ ]"
			if step.Done {
				mark = "[x]"
			} else if next == "" && !step.Optional {
				next = step.Next
			}
			name := step.Step
			if step.Optional {
				name += " (optional)"
			}
			fmt.Fprintf(w, "%s %s\n", mark, name)
		}
		if next != "" {
			fmt.Fprintf(w, "\nNext: %s\n", next)
		}
	})
}
