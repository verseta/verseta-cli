package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// Exit codes: 0 done, 1 refused, 2 usage, 3 sign in again, 4 not found, 5 could not reach Verseta.
const (
	exitRefused  = 1
	exitUsage    = 2
	exitSignIn   = 3
	exitNotFound = 4
	exitNetwork  = 5
)

// apiError is Verseta refusing a request, in its own words.
type apiError struct {
	status  int
	message string
}

func (e *apiError) Error() string { return e.message }

type usageError struct{ message string }

func (e *usageError) Error() string { return e.message }

func usage(format string, args ...any) error { return &usageError{fmt.Sprintf(format, args...)} }

type networkError struct{ err error }

func (e *networkError) Error() string {
	return "Verseta can’t be reached. Check your connection. (" + e.err.Error() + ")"
}

func unreachable(err error) error { return &networkError{err} }

func exitCode(err error) int {
	var api *apiError
	var use *usageError
	var net *networkError
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errSignedOut):
		return exitSignIn
	case errors.As(err, &use):
		return exitUsage
	case errors.As(err, &net):
		return exitNetwork
	case errors.As(err, &api) && api.status == http.StatusUnauthorized:
		return exitSignIn
	case errors.As(err, &api) && api.status == http.StatusNotFound:
		return exitNotFound
	}
	return exitRefused
}

// client calls the agent API's routes as the signed-in person.
type client struct {
	session   *session
	workspace string // a joined workspace's ID, or "" for the person's own
}

// call runs one route and returns its JSON answer. A body may be any JSON-encodable value; nil sends none.
func (c *client) call(ctx context.Context, method, path string, body any) (json.RawMessage, error) {
	token, err := c.session.token(ctx)
	if err != nil {
		return nil, err
	}
	var payload io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		payload = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.session.url+path, payload)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.workspace != "" {
		req.Header.Set("X-Verseta-Workspace", c.workspace)
	}
	res, err := c.session.http.Do(req)
	if err != nil {
		return nil, unreachable(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return nil, unreachable(err)
	}
	if res.StatusCode >= http.StatusBadRequest {
		var refused struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &refused)
		if refused.Error == "" {
			refused.Error = fmt.Sprintf("Verseta answered %d.", res.StatusCode)
		}
		if res.StatusCode == http.StatusUnauthorized {
			refused.Error += " Run: verseta login"
		}
		return nil, &apiError{status: res.StatusCode, message: refused.Error}
	}
	return raw, nil
}

// get runs a GET and decodes its answer into out.
func (c *client) get(ctx context.Context, path string, out any) error {
	raw, err := c.call(ctx, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}
