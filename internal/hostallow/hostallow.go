// Package hostallow parses, normalizes, and enforces the per-project HTTPS host
// allowlist that pins stored git credentials to approved hosts.
//
// Security defaults:
//   - only https:// entries are accepted;
//   - http:// requires CADENCE_ALLOW_INSECURE_HOSTS=true;
//   - wildcard entries require CADENCE_ALLOW_HOST_WILDCARDS=true and never match bare domains;
//   - empty or malformed lists fail closed (deny all).
package hostallow

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"
)

const (
	WildcardEnv = "CADENCE_ALLOW_HOST_WILDCARDS"
	InsecureEnv = "CADENCE_ALLOW_INSECURE_HOSTS"
)

func WildcardsEnabled() bool { return truthy(os.Getenv(WildcardEnv)) }
func InsecureEnabled() bool  { return truthy(os.Getenv(InsecureEnv)) }

func truthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// Parse decodes a JSON array of allowed hosts. Empty or invalid input yields nil (deny all).
func Parse(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "[]" {
		return nil
	}
	var hosts []string
	if err := json.Unmarshal([]byte(raw), &hosts); err != nil {
		return nil
	}
	out := make([]string, 0, len(hosts))
	for _, h := range hosts {
		if h = strings.TrimSpace(h); h != "" {
			out = append(out, h)
		}
	}
	return out
}

// Encode serializes hosts as a JSON array (never null).
func Encode(hosts []string) (string, error) {
	if hosts == nil {
		hosts = []string{}
	}
	b, err := json.Marshal(hosts)
	if err != nil {
		return "", fmt.Errorf("hostallow: encode: %w", err)
	}
	return string(b), nil
}

// Normalize validates one allowlist entry as lowercased scheme://host.
func Normalize(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("hostallow: empty host")
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}

	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("hostallow: invalid host %q", strings.TrimSpace(raw))
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "https":
	case "http":
		if !InsecureEnabled() {
			return "", fmt.Errorf("hostallow: insecure http host rejected (set %s=true to opt in)", InsecureEnv)
		}
	default:
		return "", fmt.Errorf("hostallow: unsupported scheme %q (only https)", scheme)
	}

	host := strings.ToLower(u.Host)
	if strings.Contains(host, "*") {
		if !WildcardsEnabled() {
			return "", fmt.Errorf("hostallow: wildcard %q rejected (set %s=true to opt in)", host, WildcardEnv)
		}
		if !strings.HasPrefix(host, "*.") || strings.Contains(host[2:], "*") || len(host) <= 2 {
			return "", fmt.Errorf("hostallow: wildcard must be a leading label like *.example.com, got %q", host)
		}
	}
	return scheme + "://" + host, nil
}

// NormalizeList normalizes and deduplicates entries, returning accepted and rejected reasons.
func NormalizeList(raw []string) (accepted []string, rejected []string) {
	seen := make(map[string]bool, len(raw))
	for _, r := range raw {
		h, err := Normalize(r)
		if err != nil {
			rejected = append(rejected, strings.TrimSpace(r)+": "+err.Error())
			continue
		}
		if seen[h] {
			continue
		}
		seen[h] = true
		accepted = append(accepted, h)
	}
	return accepted, rejected
}

// HostFromRepoURL returns normalized scheme://host for HTTP(S) repo URLs, or "" otherwise.
func HostFromRepoURL(repoURL string) string {
	u, err := url.Parse(strings.TrimSpace(repoURL))
	if err != nil || u.Host == "" {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return ""
	}
	return scheme + "://" + strings.ToLower(u.Host)
}

// Contains reports whether host is matched by the allowlist.
func Contains(hosts []string, host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		return false
	}
	for _, entry := range hosts {
		entry = strings.ToLower(strings.TrimSpace(entry))
		switch {
		case entry == "":
			continue
		case entry == host:
			return true
		case strings.Contains(entry, "*"):
			idx := strings.Index(entry, "://*.")
			if idx < 0 {
				continue
			}
			scheme := entry[:idx+3]
			suffix := entry[idx+4:]
			if strings.HasPrefix(host, scheme) {
				hostPart := strings.TrimPrefix(host, scheme)
				if strings.HasSuffix(hostPart, suffix) && len(hostPart) > len(suffix) {
					return true
				}
			}
		}
	}
	return false
}
