//go:build stream

package stream_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
)

type streamClient struct {
	t      *testing.T
	client *http.Client
}

func newStreamClient(t *testing.T) streamClient {
	return streamClient{t: t, client: &http.Client{Timeout: 5 * time.Second}}
}

func (c streamClient) requestWithKey(method, url, token, key string, body any, status int, dest any) {
	c.t.Helper()
	var input bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&input).Encode(body); err != nil {
			c.t.Fatal(err)
		}
	}
	req, err := http.NewRequestWithContext(c.t.Context(), method, url, &input)
	if err != nil {
		c.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != status {
		c.t.Fatalf("%s %s: got HTTP %d, want %d", method, req.URL.Path, resp.StatusCode, status)
	}
	if dest == nil {
		_, err = io.Copy(io.Discard, resp.Body)
	} else {
		err = json.NewDecoder(resp.Body).Decode(dest)
	}
	if err != nil {
		c.t.Fatal(err)
	}
}

func (c streamClient) request(method, url, token string, body any, status int, dest any) {
	c.t.Helper()
	c.requestWithKey(method, url, token, "", body, status, dest)
}

func (c streamClient) register(api, role, email string) (token, password string) {
	c.t.Helper()
	credentials := map[string]string{"email": email, "password": uuid.NewString(), "role": role}
	c.request("POST", api+"/register", "", credentials, 201, nil)
	delete(credentials, "role")
	var result struct{ Token string }
	c.request("POST", api+"/login", "", credentials, 200, &result)
	if result.Token == "" {
		c.t.Fatal("empty token")
	}
	return result.Token, credentials["password"]
}
