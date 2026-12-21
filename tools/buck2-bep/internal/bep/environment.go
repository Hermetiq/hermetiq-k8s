package bep

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"time"
)

// CollectEnvironment fills in the user, host, directories and build metadata:
// the --metadata flags first, then git details for keys the caller didn't set.
func (inv *Invocation) CollectEnvironment(ctx context.Context, workspaceDir string, flags []string) {
	inv.User = os.Getenv("USER")
	inv.Host, _ = os.Hostname()
	inv.WorkingDir, _ = os.Getwd()
	inv.WorkspaceDir = workspaceDir
	inv.Metadata = map[string]string{"TAG_tool": inv.Tool}
	for _, kv := range flags {
		if k, v, ok := strings.Cut(kv, "="); ok && k != "" {
			inv.Metadata[k] = v
		}
	}
	gitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for key, args := range map[string][]string{
		"REPO_URL":    {"remote", "get-url", "origin"},
		"BRANCH_NAME": {"rev-parse", "--abbrev-ref", "HEAD"},
		"COMMIT_SHA":  {"rev-parse", "HEAD"},
	} {
		if _, set := inv.Metadata[key]; set {
			continue
		}
		out, err := exec.CommandContext(gitCtx, "git", append([]string{"-C", inv.WorkspaceDir}, args...)...).Output() //nolint:gosec // G204: fixed git subcommands
		if v := strings.TrimSpace(string(out)); err == nil && v != "" {
			if key == "REPO_URL" {
				var ok bool
				if v, ok = sanitizeRepoURL(v); !ok {
					continue
				}
			}
			inv.Metadata[key] = v
		}
	}
}

// sanitizeRepoURL strips credentials from an HTTP(S) or URL-formatted git
// remote so tokens in .git/config are not sent in build metadata. HTTP(S)
// remotes lose the whole userinfo; other schemes keep only the login name
// (ssh://git:pw@host becomes ssh://git@host). Scp-like remotes
// (git@host:org/repo) have no scheme and are returned unchanged.
//
// The authority is split by hand rather than with url.Parse, which rejects
// credentialed remotes such as a password containing '^' or a space, an invalid
// '%' escape or a non-numeric port. ok is false when any '@' appears after the
// authority, even if the authority has its own '@' (an unescaped '/', '?' or
// '#' in the password); the caller then omits REPO_URL rather than risk
// sending part of a secret.
func sanitizeRepoURL(raw string) (sanitized string, ok bool) {
	schemeEnd := strings.Index(raw, "://")
	if schemeEnd < 0 {
		return raw, true
	}
	start := schemeEnd + len("://")
	rest := raw[start:]
	authority := rest
	if end := strings.IndexAny(rest, "/?#"); end >= 0 {
		authority = rest[:end]
	}
	// An '@' after the authority means the delimiter we split on may sit
	// inside the userinfo (a password containing '/', '?' or '#'), so part of
	// a credential could survive whatever we keep. Omit the URL.
	if strings.Contains(rest[len(authority):], "@") {
		return "", false
	}
	at := strings.LastIndexByte(authority, '@')
	if at < 0 {
		return raw, true
	}
	scheme := raw[:schemeEnd]
	if strings.EqualFold(scheme, "http") || strings.EqualFold(scheme, "https") {
		return raw[:start] + rest[at+1:], true
	}
	if username, _, hasPassword := strings.Cut(authority[:at], ":"); hasPassword {
		return raw[:start] + username + rest[at:], true
	}
	return raw, true
}
