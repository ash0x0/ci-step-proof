package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

type commitRef struct {
	SHA string `json:"sha"`
}
type prInfo struct {
	Head commitRef `json:"head"`
	Base commitRef `json:"base"`
}

func readPR(ctx context.Context, a api, repo string, pr int) (prInfo, error) {
	var info prInfo
	_, err := a.get(ctx, fmt.Sprintf("/repos/%s/pulls/%d", repo, pr), &info)
	if err == nil && !shaPattern.MatchString(info.Head.SHA) {
		err = errors.New("GitHub returned an invalid PR head SHA")
	}
	return info, err
}

func fetchRun(ctx context.Context, a api, repo string, id int64) (run, error) {
	var x run
	if id < 1 {
		return x, errors.New("invalid run ID")
	}
	_, err := a.get(ctx, fmt.Sprintf("/repos/%s/actions/runs/%d", repo, id), &x)
	if err == nil && x.ID != id {
		err = errors.New("GitHub returned a different run ID")
	}
	return x, err
}

func fetchJobs(ctx context.Context, a api, repo string, x run) ([]job, error) {
	if x.ID < 1 || x.Attempt < 1 {
		return nil, errors.New("GitHub did not identify the run and attempt")
	}
	p := fmt.Sprintf("/repos/%s/actions/runs/%d/attempts/%d/jobs", repo, x.ID, x.Attempt)
	return pages[job](ctx, a, p, "jobs", nil)
}

func githubPath(raw string) ([]string, error) {
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || u.Host != "github.com" || u.User != nil ||
		strings.Contains(u.EscapedPath(), "%") {
		return nil, errors.New("expected a canonical https://github.com URL")
	}
	p := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(p) < 2 || !repoPattern.MatchString(p[0]+"/"+p[1]) {
		return nil, errors.New("URL must identify a GitHub repository")
	}
	return p, nil
}

func parsePR(raw, repo string) (string, int, error) {
	if repo != "" && !repoPattern.MatchString(repo) {
		return "", 0, errors.New("invalid OWNER/REPO")
	}
	if strings.Contains(raw, "://") {
		p, e := githubPath(raw)
		if e != nil || len(p) != 4 || p[2] != "pull" {
			return "", 0, errors.New("expected a GitHub pull request URL")
		}
		fromURL := p[0] + "/" + p[1]
		if repo != "" && !strings.EqualFold(repo, fromURL) {
			return "", 0, errors.New("PR URL conflicts with --repo")
		}
		repo, raw = fromURL, p[3]
	}
	n, e := strconv.Atoi(raw)
	if e != nil || n < 1 || repo == "" {
		return "", 0, errors.New("provide a PR URL, or a positive PR number with --repo OWNER/REPO")
	}
	return repo, n, nil
}

func parseRun(raw, repo string) (int64, error) {
	if strings.Contains(raw, "://") {
		p, e := githubPath(raw)
		if e != nil || len(p) != 5 || p[2] != "actions" || p[3] != "runs" {
			return 0, errors.New("expected a GitHub Actions run URL, without a job or attempt suffix")
		}
		if !strings.EqualFold(repo, p[0]+"/"+p[1]) {
			return 0, errors.New("run URL is for a different repository")
		}
		raw = p[4]
	}
	n, e := strconv.ParseInt(raw, 10, 64)
	if e != nil || n < 1 {
		return 0, errors.New("expected a positive GitHub Actions run ID")
	}
	return n, nil
}

// Without an explicitly trusted local policy, read from the PR's base commit
// or the repository default branch for a batch. Never read an implicit policy
// from the checked-out working tree or a PR head.
func loadRules(ctx context.Context, a api, repo, ref, filename string) ([]rule, error) {
	if filename != "" {
		return policy(filename)
	}
	if ref != "" && !shaPattern.MatchString(ref) {
		return nil, errors.New("invalid trusted base commit")
	}
	var file struct {
		Type     string `json:"type"`
		Encoding string `json:"encoding"`
		Content  string `json:"content"`
		Size     int    `json:"size"`
	}
	path := "/repos/" + repo + "/contents/.ci-step-proof.json"
	if ref != "" {
		path += "?" + url.Values{"ref": {ref}}.Encode()
	}
	_, err := a.get(ctx, path, &file)
	if err != nil {
		return nil, fmt.Errorf("cannot load .ci-step-proof.json from the trusted base; specify --policy: %w", err)
	}
	if file.Type != "file" || file.Encoding != "base64" || file.Size < 1 || file.Size > 1<<20 {
		return nil, errors.New("trusted policy must be a regular JSON file no larger than 1 MiB")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(file.Content, "\n", ""))
	if err != nil || len(raw) != file.Size {
		return nil, errors.New("GitHub returned invalid policy contents")
	}
	return decodePolicy(bytes.NewReader(raw))
}
