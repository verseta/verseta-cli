package main

import (
	"context"
	"fmt"
	"strings"
)

// view is the part of the workspace view the CLI reads.
type view struct {
	Workspace struct {
		ID, Name string
	}
	Email        string
	Role         string
	Workspaces   []struct{ ID, Name, Role string }
	Endpoints    struct{ OpenAI, Anthropic, OpenRouter string }
	Agents       []agent
	ProviderKeys []providerKey
	APIKeys      []apiKey
	Members      []struct{ UserID, Email, Role, Joined string }
	Invites      []struct{ ID, Email, InvitedBy string }
	Billing      *struct {
		BalanceNano, SpentNano, SavedNano, MinBalanceNano int64
		HasCard                                           bool
		AutoTopUp                                         *struct {
			ThresholdCents, AmountCents, DailyLimitCents int64
			Paused                                       string
		}
	}
}

type agent struct {
	ID, Name, Status, BaseModel string
	Requests                    int64
	Routing                     *struct {
		Mode           string
		Shares         map[string]int
		BaselineSample int
		SetAt          string
	}
	Routes []struct {
		Model, Kind, Size string
		Share             int
		Answered          *int
		Quality           *struct {
			AsGoodOrBetter, Wins float64
			Checks               int
		}
		P50 *float64
	}
	History []struct{ At, By, Text string } // newest first
}

func (a agent) routingWord() string {
	switch {
	case a.Routing == nil || a.Routing.Mode == "auto":
		return "auto"
	case len(a.Routing.Shares) == 0:
		return "base only"
	}
	return "fixed"
}

type providerKey struct {
	Provider, ID, Label, Name string
	Masked                    *string
}

func (k providerKey) label() string {
	if k.ID == "" && k.Label == "" {
		return "Default"
	}
	return k.Label
}

type apiKey struct {
	ID, Name, Masked, Created string
	Bindings                  map[string]string
}

func (c *client) view(ctx context.Context) (view, error) {
	var v view
	err := c.get(ctx, "/api/workspace", &v)
	return v, err
}

func usd(nano int64) string { return fmt.Sprintf("$%.2f", float64(nano)/1e9) }

// findAgent finds an agent by ID or exact name.
func findAgent(v view, ref string) (agent, error) {
	var named []agent
	var all []string
	for _, a := range v.Agents {
		if a.ID == ref {
			return a, nil
		}
		if strings.EqualFold(a.Name, ref) {
			named = append(named, a)
		}
		all = append(all, fmt.Sprintf("%s (%s)", a.Name, a.ID))
	}
	if len(named) == 1 {
		return named[0], nil
	}
	if len(named) > 1 {
		return agent{}, &apiError{status: 409, message: fmt.Sprintf("More than one agent is called %q. Use its ID: %s.", ref, strings.Join(all, ", "))}
	}
	return agent{}, &apiError{status: 404, message: fmt.Sprintf("No agent called %q. Agents: %s.", ref, strings.Join(all, ", "))}
}

// findKey finds a Verseta key by ID, name or masked form.
func findKey(v view, ref string) (apiKey, error) {
	var found []apiKey
	for _, k := range v.APIKeys {
		if k.ID == ref {
			return k, nil
		}
		if (k.Name != "" && strings.EqualFold(k.Name, ref)) || k.Masked == ref {
			found = append(found, k)
		}
	}
	if len(found) == 1 {
		return found[0], nil
	}
	return apiKey{}, &apiError{status: 404, message: fmt.Sprintf("No single Verseta key matches %q. See: verseta keys ls", ref)}
}

// findProviderKey finds a provider's key by label or ID; "" or "default" is the default key.
func findProviderKey(v view, provider, ref string) (providerKey, error) {
	for _, k := range v.ProviderKeys {
		if k.Provider != provider || k.Masked == nil {
			continue
		}
		isDefault := k.ID == "" && (ref == "" || strings.EqualFold(ref, "default"))
		if isDefault || (ref != "" && (k.ID == ref || strings.EqualFold(k.label(), ref))) {
			return k, nil
		}
	}
	return providerKey{}, &apiError{status: 404, message: fmt.Sprintf("No %s key called %q is connected. See: verseta provider-keys ls", provider, ref)}
}
