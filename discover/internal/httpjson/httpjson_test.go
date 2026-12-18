package httpjson

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDoRoundTrip(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "application/json" || r.Header.Get("X-Test") != "1" {
			t.Errorf("headers: %v", r.Header)
		}
		b, _ := io.ReadAll(r.Body)
		if string(b) != `{"a":1}` {
			t.Errorf("body: %s", b)
		}
		io.WriteString(w, `{"b":2}`)
	}))
	defer srv.Close()

	var out struct{ B int }
	err := Do(context.Background(), nil, "POST", srv.URL, http.Header{"X-Test": {"1"}}, map[string]int{"a": 1}, &out)
	if err != nil || out.B != 2 {
		t.Fatalf("got %+v, %v", out, err)
	}
}

func TestDoStatusErrorRedactsKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusUnauthorized)
	}))
	defer srv.Close()

	err := Do(context.Background(), nil, "GET", srv.URL+"/x?api_key=secret", nil, nil, nil)
	var se *StatusError
	if !errors.As(err, &se) || se.Status != http.StatusUnauthorized {
		t.Fatalf("want StatusError 401, got %v", err)
	}
	if strings.Contains(err.Error(), "secret") {
		t.Errorf("error leaks the key: %v", err)
	}
}

func TestDoEmptyBodyIsFine(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	var out struct{}
	if err := Do(context.Background(), nil, "DELETE", srv.URL, nil, nil, &out); err != nil {
		t.Fatal(err)
	}
}
