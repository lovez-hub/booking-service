package conference

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

type client struct {
	base *url.URL
	http *http.Client
}

const providerTimeout = 4 * time.Second
const maxResponseSize = 16 << 10

func httpURL(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	return u, err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil
}

func newClient(base string) (*client, error) {
	u, ok := httpURL(base)
	if !ok || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("conference provider must have an absolute HTTP(S) base URL")
	}
	return &client{
		base: u,
		http: &http.Client{
			Timeout:       providerTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

func (c *client) Close() error {
	c.http.CloseIdleConnections()
	return nil
}

func (c *client) meeting(ctx context.Context, id string) (string, error) {
	// PUT addresses a unique meeting resource across retries and process restarts.
	target := c.base.JoinPath("meetings", id)
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, target.String(), nil)
	if err != nil {
		return "", err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("request meeting: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusCreated {
		return "", fmt.Errorf("conference provider returned HTTP %d", res.StatusCode)
	}
	var result struct {
		Link string `json:"conferenceLink"`
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxResponseSize+1))
	if err != nil {
		return "", fmt.Errorf("read conference response: %w", err)
	}
	if len(raw) > maxResponseSize || json.Unmarshal(raw, &result) != nil {
		return "", errors.New("invalid conference response")
	}
	return checkedLink(result.Link)
}

func checkedLink(link string) (string, error) {
	if _, ok := httpURL(link); !ok {
		return "", errors.New("invalid conference link")
	}
	return link, nil
}
