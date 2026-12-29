package main

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"
)

func allowed(raw string, redirect bool) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil {
		return false
	}
	switch u.Host {
	case "github.com", "get.helm.sh", "raw.githubusercontent.com":
		return true
	case "release-assets.githubusercontent.com", "objects.githubusercontent.com":
		return redirect
	}
	return false
}

func fetch(raw, digest string) ([]byte, error) {
	if !allowed(raw, false) {
		return nil, errors.New("unreviewed source")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	client := http.Client{Timeout: 39 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 4 || !allowed(req.URL.String(), true) {
			return errors.New("unreviewed redirect")
		}
		return nil
	}}
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(attempt) * time.Second):
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
		if err != nil {
			break
		}
		res, err := client.Do(req)
		if err != nil {
			continue
		}
		if res.StatusCode == http.StatusOK {
			b, err := verified(res.Body, 128<<20, digest)
			res.Body.Close()
			return b, err
		}
		res.Body.Close()
		if res.StatusCode < 500 && res.StatusCode != 408 {
			break
		}
	}
	return nil, errors.New("reviewed source download failed")
}
