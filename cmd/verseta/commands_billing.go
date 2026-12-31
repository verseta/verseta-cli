package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"text/tabwriter"
)

func billing(ctx context.Context, e *env, args []string) error {
	sub, args := subcommand(args, "show")
	switch sub {
	case "show":
		raw, err := e.client.call(ctx, http.MethodGet, "/api/workspace", nil)
		if err != nil {
			return err
		}
		var v view
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		if e.json {
			return e.print(mustField(raw, "billing"), nil)
		}
		b := v.Billing
		if b == nil {
			return fmt.Errorf("Billing can’t be read right now. Try again.")
		}
		return e.print(raw, func(w *tabwriter.Writer) {
			fmt.Fprintf(w, "Credit\t%s\n", usd(b.BalanceNano))
			if b.BalanceNano < b.MinBalanceNano {
				fmt.Fprintln(w, "\tSpecialists are paused until credit is added; the base model answers meanwhile.")
			}
			fmt.Fprintf(w, "Spent, 30 days\t%s\nSaved, 30 days\t%s\n", usd(b.SpentNano), usd(b.SavedNano))
			card := "none saved"
			if b.HasCard {
				card = "saved"
			}
			fmt.Fprintf(w, "Card\t%s\n", card)
			rule := "off"
			if r := b.AutoTopUp; r != nil {
				rule = fmt.Sprintf("below $%d add $%d", r.ThresholdCents/100, r.AmountCents/100)
				if r.DailyLimitCents > 0 {
					rule += fmt.Sprintf(", at most $%d a day", r.DailyLimitCents/100)
				}
				if r.Paused != "" {
					rule += " (paused: " + r.Paused + ")"
				}
			}
			fmt.Fprintf(w, "Automatic top-up\t%s\n", rule)
		})
	case "buy":
		if len(args) != 1 {
			return usage("Usage: verseta billing buy <usd>")
		}
		amount, err := strconv.Atoi(strings.TrimPrefix(args[0], "$"))
		if err != nil {
			return usage("The amount is whole dollars, such as 50.")
		}
		key := make([]byte, 16)
		_, _ = rand.Read(key)
		raw, err := e.client.call(ctx, http.MethodPost, "/api/billing/buy", map[string]any{"usd": amount, "key": hex.EncodeToString(key)})
		var refused *apiError
		if errors.As(err, &refused) && refused.status == http.StatusConflict {
			raw, err = e.client.call(ctx, http.MethodPost, "/api/billing/checkout", map[string]int{"usd": amount})
			if err != nil {
				return err
			}
			var link struct{ URL string }
			_ = json.Unmarshal(raw, &link)
			return e.print(raw, func(w *tabwriter.Writer) {
				fmt.Fprintf(w, "No card is saved, so nothing was charged. Pay $%d here; it saves the card:\n\n  %s\n", amount, link.URL)
			})
		}
		if err != nil {
			return err
		}
		return e.print(raw, func(w *tabwriter.Writer) {
			fmt.Fprintf(w, "Charged $%d to the saved card. The credit lands within seconds.\n", amount)
		})
	case "auto-topup":
		if len(args) == 1 && args[0] == "off" {
			raw, err := e.client.call(ctx, http.MethodDelete, "/api/billing/auto-topup", nil)
			if err != nil {
				return err
			}
			return e.print(raw, func(w *tabwriter.Writer) { fmt.Fprintln(w, "Automatic top-up is off.") })
		}
		var below, add, limit int
		if _, err := flags("auto-topup", args, func(fs *flag.FlagSet) {
			fs.IntVar(&below, "below", 0, "")
			fs.IntVar(&add, "add", 0, "")
			fs.IntVar(&limit, "daily-limit", 0, "")
		}); err != nil {
			return err
		}
		if below == 0 || add == 0 {
			return usage("Usage: verseta billing auto-topup --below N --add N --daily-limit N | off")
		}
		raw, err := e.client.call(ctx, http.MethodPut, "/api/billing/auto-topup", map[string]int{"thresholdUsd": below, "amountUsd": add, "dailyLimitUsd": limit})
		if err != nil {
			return err
		}
		return e.print(raw, func(w *tabwriter.Writer) {
			fmt.Fprintf(w, "When credit falls below $%d, $%d is added, at most $%d a day.\n", below, add, limit)
		})
	case "portal":
		raw, err := e.client.call(ctx, http.MethodPost, "/api/billing/portal", nil)
		if err != nil {
			return err
		}
		var link struct{ URL string }
		_ = json.Unmarshal(raw, &link)
		return e.print(raw, func(w *tabwriter.Writer) { fmt.Fprintln(w, link.URL) })
	}
	return usage("Unknown: verseta billing %s. Run verseta help.", sub)
}
