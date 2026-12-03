package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"text/tabwriter"
)

func providerKeys(ctx context.Context, e *env, args []string) error {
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
			return e.print(mustField(raw, "providerKeys"), nil)
		}
		return e.print(raw, func(w *tabwriter.Writer) {
			fmt.Fprintln(w, "PROVIDER\tLABEL\tKEY")
			for _, k := range v.ProviderKeys {
				masked := "not connected"
				if k.Masked != nil {
					masked = *k.Masked
				}
				fmt.Fprintf(w, "%s\t%s\t%s\n", k.Provider, k.label(), masked)
			}
		})
	case "set":
		var label, fromEnv, fromFile, dotenv string
		rest, err := flags("set", args, func(fs *flag.FlagSet) {
			fs.StringVar(&label, "label", "", "")
			fs.StringVar(&fromEnv, "from-env", "", "")
			fs.StringVar(&fromFile, "from-file", "", "")
			fs.StringVar(&dotenv, "from-dotenv", "", "")
		})
		if err != nil {
			return err
		}
		if len(rest) != 1 {
			return usage("Usage: verseta provider-keys set <openai|anthropic|openrouter> [--label L] (--from-env VAR | --from-dotenv FILE[:VAR] | --from-file F | standard input)")
		}
		provider := strings.ToLower(rest[0])
		secret, err := readSecret(e, fromEnv, fromFile, dotenv, strings.ToUpper(provider)+"_API_KEY")
		if err != nil {
			return err
		}
		method, path, body := http.MethodPut, "/api/provider-keys/"+url.PathEscape(provider), map[string]string{"key": secret}
		if label != "" && !strings.EqualFold(label, "default") {
			method, body["label"] = http.MethodPost, label
		}
		raw, err := e.client.call(ctx, method, path, body)
		if err != nil {
			return err
		}
		var saved struct{ Masked string }
		_ = json.Unmarshal(raw, &saved)
		return e.print(raw, func(w *tabwriter.Writer) {
			name := "default"
			if method == http.MethodPost {
				name = label
			}
			fmt.Fprintf(w, "Connected the %s %s key %s. It was checked with %s and encrypted.\n", name, provider, saved.Masked, provider)
		})
	case "rm":
		if len(args) < 1 || len(args) > 2 {
			return usage("Usage: verseta provider-keys rm <openai|anthropic|openrouter> [label]")
		}
		v, err := e.client.view(ctx)
		if err != nil {
			return err
		}
		ref := ""
		if len(args) == 2 {
			ref = args[1]
		}
		k, err := findProviderKey(v, strings.ToLower(args[0]), ref)
		if err != nil {
			return err
		}
		path := "/api/provider-keys/" + url.PathEscape(k.Provider)
		if k.ID != "" {
			path += "/" + url.PathEscape(k.ID)
		}
		raw, err := e.client.call(ctx, http.MethodDelete, path, nil)
		if err != nil {
			return err
		}
		return e.print(raw, func(w *tabwriter.Writer) { fmt.Fprintf(w, "Removed the %s %s key.\n", k.label(), k.Provider) })
	}
	return usage("Unknown: verseta provider-keys %s. Run verseta help.", sub)
}

// readSecret reads a provider key from an environment variable, a dotenv file, a file or standard input. It is
// never printed, and never taken as an argument, where it would land in shell history and process lists.
func readSecret(e *env, fromEnv, fromFile, dotenv, defaultVariable string) (string, error) {
	sources := 0
	for _, source := range []string{fromEnv, fromFile, dotenv} {
		if source != "" {
			sources++
		}
	}
	var secret string
	switch {
	case sources > 1:
		return "", usage("Use one of --from-env, --from-dotenv and --from-file.")
	case fromEnv != "":
		secret = e.getenv(fromEnv)
		if secret == "" {
			return "", usage("$%s is not set in this shell. If it is in a dotenv file, use --from-dotenv FILE.", fromEnv)
		}
	case dotenv != "":
		file, variable, named := strings.Cut(dotenv, ":")
		if !named || variable == "" {
			variable = defaultVariable
		}
		value, err := fromDotenv(file, variable)
		if err != nil {
			return "", err
		}
		secret = value
	case fromFile != "":
		raw, err := os.ReadFile(fromFile)
		if err != nil {
			return "", usage("Could not read %s: %v", fromFile, err)
		}
		secret = string(raw)
	default:
		if f, ok := e.stdin.(*os.File); ok {
			if info, err := f.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
				return "", usage("Pass the key with --from-env VAR, --from-dotenv FILE or --from-file F, or pipe it in. It is not taken as an argument, so it stays out of your shell history.")
			}
		}
		raw, err := io.ReadAll(io.LimitReader(e.stdin, 64<<10))
		if err != nil {
			return "", err
		}
		secret = string(raw)
	}
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return "", usage("The key is empty.")
	}
	return secret, nil
}
