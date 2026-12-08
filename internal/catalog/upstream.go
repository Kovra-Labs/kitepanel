package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"time"
)

// Release is the newest known upstream release for one app branch.
type Release struct {
	AppID  string
	Branch string
	Latest string
	EOL    bool
}

var httpClient = &http.Client{Timeout: 20 * time.Second}

// CheckUpstream queries endoflife.date for every app with an upstream product.
// Branches not listed upstream (e.g. "mainline", "latest") map to the newest release.
func (c *Catalog) CheckUpstream(ctx context.Context) ([]Release, []error) {
	var out []Release
	var errs []error
	for _, a := range c.Apps {
		if a.Upstream == nil || a.Upstream.Type != "endoflife" {
			continue
		}
		rels, err := fetchEndOfLife(ctx, a.Upstream.Product)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", a.ID, err))
			continue
		}
		if len(rels) == 0 {
			continue
		}
		for _, v := range a.Versions {
			i := slices.IndexFunc(rels, func(r eolRelease) bool { return r.Name == v })
			if i < 0 {
				i = 0 // newest release
			}
			out = append(out, Release{AppID: a.ID, Branch: v, Latest: rels[i].Latest.Name, EOL: rels[i].IsEOL})
		}
	}
	return out, errs
}

type eolRelease struct {
	Name   string `json:"name"`
	IsEOL  bool   `json:"isEol"`
	Latest struct {
		Name string `json:"name"`
	} `json:"latest"`
}

func fetchEndOfLife(ctx context.Context, product string) ([]eolRelease, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://endoflife.date/api/v1/products/"+product+"/", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "KitePanel")
	res, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("endoflife.date: HTTP %d", res.StatusCode)
	}
	var doc struct {
		Result struct {
			Releases []eolRelease `json:"releases"`
		} `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&doc); err != nil {
		return nil, err
	}
	return doc.Result.Releases, nil
}
