package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
)

func keys(ctx context.Context, e *env, args []string) error {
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
			return e.print(mustField(raw, "apiKeys"), nil)
		}
		return e.print(raw, func(w *tabwriter.Writer) {
			fmt.Fprintln(w, "KEY\tNAME\tID\tCREATED\tUSES")
			for _, k := range v.APIKeys {
				var uses []string
				for p, id := range k.Bindings {
					if pk, err := findProviderKey(v, p, id); err == nil {
						uses = append(uses, p+": "+pk.label())
					}
				}
				if len(uses) == 0 {
					uses = []string{"default keys"}
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", k.Masked, k.Name, k.ID, k.Created, strings.Join(uses, ", "))
			}
			fmt.Fprintf(w, "\nOpenAI SDK base_url\t%s\nAnthropic SDK base_url\t%s\nOpenRouter base_url\t%s\n", v.Endpoints.OpenAI, v.Endpoints.Anthropic, v.Endpoints.OpenRouter)
		})
	case "create":
		var name, writeEnv string
		binds := pairs{}
		if _, err := flags("create", args, func(fs *flag.FlagSet) {
			fs.StringVar(&name, "name", "", "")
			fs.StringVar(&writeEnv, "write-env", "", "")
			fs.Var(binds, "bind", "")
		}); err != nil {
			return err
		}
		v, err := e.client.view(ctx)
		if err != nil {
			return err
		}
		bound := map[string]string{}
		for p, label := range binds {
			pk, err := findProviderKey(v, strings.ToLower(p), label)
			if err != nil {
				return err
			}
			bound[pk.Provider] = pk.ID
		}
		raw, err := e.client.call(ctx, http.MethodPost, "/api/api-keys", map[string]any{"name": name, "bindings": bound})
		if err != nil {
			return err
		}
		var created struct{ ID, Key, Masked string }
		if err := json.Unmarshal(raw, &created); err != nil {
			return err
		}
		if writeEnv != "" {
			file, variable, ok := strings.Cut(writeEnv, ":")
			if !ok || variable == "" {
				variable = "VERSETA_API_KEY"
			}
			if err := setDotenv(file, variable, created.Key); err != nil {
				// The key exists and was never shown, so it is revoked rather than left unusable.
				if _, revokeErr := e.client.call(ctx, http.MethodDelete, "/api/api-keys/"+url.PathEscape(created.ID), nil); revokeErr != nil {
					return fmt.Errorf("Could not write %s: %v. The new key %s (%s) could not be revoked either: revoke it with verseta keys revoke %s.", file, err, created.Masked, created.ID, created.ID)
				}
				return fmt.Errorf("Could not write %s: %v. The key was revoked; nothing was left behind.", file, err)
			}
			fmt.Fprintf(e.out, "Created %s (%s) and wrote it to %s as %s. It was not printed.\n", created.Masked, created.ID, file, variable)
			fmt.Fprintf(e.out, "Make sure %s is git-ignored.\n", file)
			return nil
		}
		return e.print(raw, func(w *tabwriter.Writer) {
			fmt.Fprintf(w, "%s\n\nThis is the only time the key is shown. Store it now.\n", created.Key)
			fmt.Fprintf(w, "OpenAI SDK base_url\t%s\nAnthropic SDK base_url\t%s\nOpenRouter base_url\t%s\n", v.Endpoints.OpenAI, v.Endpoints.Anthropic, v.Endpoints.OpenRouter)
		})
	case "revoke":
		if len(args) != 1 {
			return usage("Usage: verseta keys revoke <key>")
		}
		v, err := e.client.view(ctx)
		if err != nil {
			return err
		}
		k, err := findKey(v, args[0])
		if err != nil {
			return err
		}
		raw, err := e.client.call(ctx, http.MethodDelete, "/api/api-keys/"+url.PathEscape(k.ID), nil)
		if err != nil {
			return err
		}
		return e.print(raw, func(w *tabwriter.Writer) {
			fmt.Fprintf(w, "Revoked %s. Apps using it get 401 within a minute.\n", k.Masked)
		})
	}
	return usage("Unknown: verseta keys %s. Run verseta help.", sub)
}

// setDotenv sets variable in a dotenv file, replacing its line or adding one. The file is written whole to a new
// file readable only by the user, then moved into place, so it is never half-written and a key never sits in a file
// others can read. A symbolic link is refused: the key would land wherever it points.
func setDotenv(path, variable, value string) error {
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("it is a symbolic link; name the file it points to")
	}
	existing, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	line := variable + "=" + value
	var out []string
	replaced := false
	for _, text := range dotenvLines(string(existing)) {
		if name, _, ok := dotenvAssignment(text); ok && name == variable {
			if !replaced {
				out = append(out, line)
				replaced = true
			}
			continue
		}
		out = append(out, text)
	}
	if !replaced {
		out = append(out, line)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".verseta-env-*") // created 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(strings.Join(out, "\n") + "\n"); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func dotenvLines(content string) []string {
	if content == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(strings.ReplaceAll(content, "\r\n", "\n"), "\n"), "\n")
}

// dotenvAssignment reads one line of a dotenv file as NAME=value, with an optional "export" and optional quotes.
func dotenvAssignment(line string) (name, value string, ok bool) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return "", "", false
	}
	line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
	name, value, ok = strings.Cut(line, "=")
	if !ok {
		return "", "", false
	}
	name, value = strings.TrimSpace(name), strings.TrimSpace(value)
	if value != "" && (value[0] == '"' || value[0] == '\'') {
		// A quoted value ends at its closing quote; a comment may follow.
		if end := strings.IndexByte(value[1:], value[0]); end >= 0 {
			return name, value[1 : end+1], name != ""
		}
	}
	if i := strings.Index(value, " #"); i >= 0 {
		value = strings.TrimSpace(value[:i])
	}
	return name, value, name != ""
}

// fromDotenv reads variable from a dotenv file, without running the file as a shell would.
func fromDotenv(path, variable string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", usage("Could not read %s: %v", path, err)
	}
	for _, line := range dotenvLines(string(raw)) {
		if name, value, ok := dotenvAssignment(line); ok && name == variable && value != "" {
			return value, nil
		}
	}
	return "", usage("%s has no %s.", path, variable)
}
