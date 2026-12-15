package github

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// fakeVariables serves installation tokens and one repository's Actions variables.
func fakeVariables(t *testing.T, forbidden bool) (*App, map[string]string, *[]string) {
	t.Helper()
	var mu sync.Mutex
	vars := map[string]string{}
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path == "/app/installations/7/access_tokens" {
			_ = json.NewEncoder(w).Encode(map[string]any{"token": "t", "expires_at": time.Now().Add(time.Hour)})
			return
		}
		calls = append(calls, r.Method+" "+r.URL.Path)
		if forbidden {
			http.Error(w, `{"message":"Resource not accessible by integration"}`, http.StatusForbidden)
			return
		}
		var body struct{ Name, Value string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch {
		case r.Method == http.MethodPatch && r.URL.Path == "/repos/acme/shop/actions/variables/PR_WORKFLOW":
			if _, ok := vars[body.Name]; !ok {
				http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
				return
			}
			vars[body.Name] = body.Value
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/shop/actions/variables":
			vars[body.Name] = body.Value
			w.WriteHeader(http.StatusCreated)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	app := &App{ID: 1, Key: key, APIURL: srv.URL, HTTP: srv.Client(), tokens: map[int64]cachedToken{}}
	return app, vars, &calls
}

func TestSetRepositoryVariable(t *testing.T) {
	app, vars, calls := fakeVariables(t, false)
	ctx := t.Context()
	if err := app.SetRepositoryVariable(ctx, 7, "acme/shop", WorkflowVariable, "draft"); err != nil {
		t.Fatal(err)
	}
	if err := app.SetRepositoryVariable(ctx, 7, "acme/shop", WorkflowVariable, "draft-automerge"); err != nil {
		t.Fatal(err)
	}
	if vars["PR_WORKFLOW"] != "draft-automerge" {
		t.Fatalf("PR_WORKFLOW = %q", vars["PR_WORKFLOW"])
	}
	want := []string{"PATCH /repos/acme/shop/actions/variables/PR_WORKFLOW", "POST /repos/acme/shop/actions/variables", "PATCH /repos/acme/shop/actions/variables/PR_WORKFLOW"}
	if len(*calls) != len(want) {
		t.Fatalf("calls = %v", *calls)
	}
	for i := range want {
		if (*calls)[i] != want[i] {
			t.Fatalf("calls = %v", *calls)
		}
	}
}

func TestSetRepositoryVariableForbidden(t *testing.T) {
	app, _, _ := fakeVariables(t, true)
	err := app.SetRepositoryVariable(t.Context(), 7, "acme/shop", WorkflowVariable, "draft")
	if !errors.Is(err, ErrNoVariablesPermission) {
		t.Fatalf("err = %v, want ErrNoVariablesPermission", err)
	}
}
