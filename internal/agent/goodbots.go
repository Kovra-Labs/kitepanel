package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/kitepanel/kitepanel/internal/spec"
)

// Verified search engine crawlers are never blocked, rate limited or banned by the WAF:
// blocking them hurts the website in search results. The engines below publish the IP ranges
// of their crawlers, so only the address decides: a "Googlebot" user agent alone proves nothing.

type goodBotSource struct{ name, url string }

var goodBotSources = []goodBotSource{
	{"google", "https://developers.google.com/static/crawling/ipranges/common-crawlers.json"},
	{"google-special", "https://developers.google.com/static/crawling/ipranges/special-crawlers.json"},
	{"bing", "https://www.bing.com/toolbox/bingbot.json"},
	{"apple", "https://search.developer.apple.com/applebot.json"},
	{"duckduckgo", "https://duckduckgo.com/duckduckbot.json"},
}

const goodBotsMaxAge = 24 * time.Hour

var goodBotsConf = wafDir + "/goodbots.conf"

// sampleGoodBots is used by dry-runs instead of a download.
const sampleGoodBots = "# google\n66.249.64.0/27 1;\n2001:4860:4801:10::/64 1;\n# bing\n157.55.39.0/24 1;\n"

var goodBotClient = &http.Client{Timeout: 30 * time.Second}

// parseGoodBots reads the shared IP range format: {"prefixes":[{"ipv4Prefix":"…"},{"ipv6Prefix":"…"}]}.
func parseGoodBots(raw []byte) ([]netip.Prefix, error) {
	var doc struct {
		Prefixes []struct {
			V4 string `json:"ipv4Prefix"`
			V6 string `json:"ipv6Prefix"`
		} `json:"prefixes"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, errors.New("not a crawler IP range list")
	}
	var out []netip.Prefix
	for _, p := range doc.Prefixes {
		for _, s := range []string{p.V4, p.V6} {
			if s == "" {
				continue
			}
			pfx, err := netip.ParsePrefix(s)
			if err != nil {
				return nil, fmt.Errorf("invalid range %q", s)
			}
			out = append(out, pfx.Masked())
		}
	}
	return out, nil
}

// renderGoodBots writes the ranges as an nginx geo include, one "# name" section per source.
// A range listed twice is kept once (nginx warns about duplicates).
func renderGoodBots(sections map[string][]netip.Prefix) string {
	var b strings.Builder
	seen := map[netip.Prefix]bool{}
	for _, src := range goodBotSources {
		var lines []string
		for _, p := range sections[src.name] {
			if !seen[p] {
				seen[p] = true
				lines = append(lines, p.String()+" 1;")
			}
		}
		if len(lines) == 0 {
			continue
		}
		slices.Sort(lines)
		b.WriteString("# " + src.name + "\n" + strings.Join(lines, "\n") + "\n")
	}
	return b.String()
}

// goodBotSections splits a saved list back into its sources.
func goodBotSections(body string) map[string][]netip.Prefix {
	out := map[string][]netip.Prefix{}
	name := ""
	for _, l := range strings.Split(body, "\n") {
		if n, ok := strings.CutPrefix(l, "# "); ok {
			name = strings.TrimSpace(n)
		} else if p, err := netip.ParsePrefix(strings.Fields(l + " x")[0]); err == nil && name != "" {
			out[name] = append(out[name], p)
		}
	}
	return out
}

// readGoodBots loads the ranges from the geo include.
func readGoodBots(path string) []netip.Prefix {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return readGoodBotsString(string(b))
}

func readGoodBotsString(body string) []netip.Prefix {
	var out []netip.Prefix
	for _, l := range strings.Split(body, "\n") {
		if p, err := netip.ParsePrefix(strings.Fields(l + " x")[0]); err == nil {
			out = append(out, p)
		}
	}
	return out
}

func fetchURL(ctx context.Context, url string, max int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "KitePanel-Agent")
	res, err := goodBotClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: HTTP %d", url, res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, max+1))
	if int64(len(b)) > max {
		return nil, errors.New("download exceeds size limit")
	}
	return b, err
}

// downloadGoodBots fetches every published list. A source that fails keeps its ranges from
// old, so one engine being down never unblocks or drops the others. It reports those sources.
func downloadGoodBots(ctx context.Context, get func(context.Context, string, int64) ([]byte, error), old string) (string, []string, error) {
	saved := goodBotSections(old)
	sections := map[string][]netip.Prefix{}
	var failed []string
	for _, src := range goodBotSources {
		raw, err := get(ctx, src.url, 2<<20)
		var ps []netip.Prefix
		if err == nil {
			ps, err = parseGoodBots(raw)
		}
		if err == nil && len(ps) == 0 {
			err = errors.New("empty list")
		}
		if err != nil {
			failed = append(failed, src.name)
			ps = saved[src.name]
		}
		sections[src.name] = ps
	}
	body := renderGoodBots(sections)
	if body == "" {
		return "", failed, errors.New("no crawler list could be downloaded")
	}
	return body, failed, nil
}

// goodBotsFile returns the crawler list for the WAF: the saved one while it is fresh, a new
// download otherwise, and the saved one again when the download fails.
func (e *Executor) goodBotsFile(ctx context.Context) string {
	if e.DryRun {
		return sampleGoodBots
	}
	old, err := os.ReadFile(goodBotsConf)
	if fi, statErr := os.Stat(goodBotsConf); err == nil && statErr == nil && time.Since(fi.ModTime()) < goodBotsMaxAge {
		return string(old)
	}
	body, failed, err := downloadGoodBots(ctx, fetchURL, string(old))
	if err != nil {
		e.Log("search engine crawler IP lists not updated (" + err.Error() + "); keeping the saved ones")
		return string(old)
	}
	if len(failed) > 0 {
		e.Log("could not download the crawler list of " + strings.Join(failed, ", ") + "; their saved ranges are kept")
	}
	e.Log(fmt.Sprintf("search engine crawler IP lists updated (Google, Bing, Apple, DuckDuckGo): %d ranges are never blocked", len(readGoodBotsString(body))))
	return body
}

// refreshGoodBots renews a stale list once a day while the WAF runs, and reloads nginx.
func (w *wafBanner) refreshGoodBots(ctx context.Context) {
	w.Lock()
	active := slices.ContainsFunc(w.cfg.Sites, func(s spec.WAFSite) bool { return s.Enabled })
	w.Unlock()
	fi, err := os.Stat(goodBotsConf)
	if !active || err != nil || time.Since(fi.ModTime()) < goodBotsMaxAge {
		return
	}
	old, _ := os.ReadFile(goodBotsConf)
	body, _, err := downloadGoodBots(ctx, fetchURL, string(old))
	if err != nil {
		return
	}
	if string(old) == body {
		now := time.Now()
		_ = os.Chtimes(goodBotsConf, now, now)
		return
	}
	if os.WriteFile(goodBotsConf, []byte(body), 0o644) != nil {
		return
	}
	if _, err := output(ctx, "nginx", "-t"); err != nil {
		_ = os.WriteFile(goodBotsConf, old, 0o644)
		return
	}
	_, _ = output(ctx, "systemctl", "reload", "nginx")
	w.loadGoodBots()
}

func (w *wafBanner) loadGoodBots() {
	bots := readGoodBots(goodBotsConf)
	w.Lock()
	w.bots = bots
	w.Unlock()
}
