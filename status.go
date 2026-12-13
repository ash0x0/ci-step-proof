package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const statusWorkers = 4

type statusPR struct {
	Number int  `json:"number"`
	Draft  bool `json:"draft"`
	Head   struct {
		SHA string `json:"sha"`
	} `json:"head"`
}

type statusEntry struct {
	PR     int     `json:"pr"`
	URL    string  `json:"url"`
	Head   string  `json:"head"`
	Draft  bool    `json:"draft"`
	State  string  `json:"state"`
	Reason string  `json:"reason,omitempty"`
	Checks []check `json:"checks,omitempty"`
}

type statusReport struct {
	Version   int           `json:"schema_version"`
	Repo      string        `json:"repo"`
	Limit     int           `json:"limit"`
	Truncated bool          `json:"truncated"`
	Entries   []statusEntry `json:"entries"`
}

func resumeState(proof report) string {
	ready, waiting := len(proof.Checks) > 0 && proof.Passed, false
	for _, c := range proof.Checks {
		if c.State == "failed" {
			return "fix_required"
		}
		waiting = waiting || c.State == "pending"
		ready = ready && c.State == "passed"
	}
	if waiting {
		return "pending"
	}
	if ready {
		return "ready"
	}
	return "unverified"
}

func collectStatus(ctx context.Context, a api, repo, filename string, limit int) (statusReport, error) {
	out := statusReport{Version: schemaVersion, Repo: repo, Limit: limit, Entries: []statusEntry{}}
	query := url.Values{
		"state": {"open"}, "sort": {"updated"}, "direction": {"desc"},
		"per_page": {strconv.Itoa(limit)},
	}
	var prs []statusPR
	more, err := a.get(ctx, "/repos/"+repo+"/pulls?"+query.Encode(), &prs)
	if err != nil {
		return out, err
	}
	if prs == nil {
		return out, errors.New("GitHub did not return a pull request list")
	}
	out.Truncated = more || len(prs) > limit
	if len(prs) > limit {
		prs = prs[:limit]
	}
	// Fetch the project policy once from the default branch. Do not read PR files.
	rules, err := loadRules(ctx, a, repo, "", filename)
	if err != nil {
		return out, err
	}
	for _, rule := range rules {
		if rule.RunID != 0 {
			return out, errors.New("status needs a reusable policy; remove pinned run_id values (use them with a single PR instead)")
		}
	}
	if len(prs) == 0 {
		return out, nil
	}

	out.Entries = make([]statusEntry, len(prs))
	work := make(chan int, len(prs))
	for i := range prs {
		work <- i
	}
	close(work)
	var wg sync.WaitGroup
	for i := 0; i < min(statusWorkers, len(prs)); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := range work {
				pr := prs[n]
				entry := statusEntry{
					PR: pr.Number, Head: pr.Head.SHA, Draft: pr.Draft, State: "unverified",
				}
				if pr.Number < 1 || !shaPattern.MatchString(pr.Head.SHA) {
					entry.Reason = "GitHub returned an invalid PR number or head SHA."
				} else {
					entry.URL = fmt.Sprintf("https://github.com/%s/pull/%d", repo, pr.Number)
					proof, err := inspectFromHead(ctx, a, repo, pr.Number, rules, pr.Head.SHA)
					if err != nil {
						entry.Reason = err.Error()
					} else {
						entry.State, entry.Checks = resumeState(proof), proof.Checks
					}
				}
				out.Entries[n] = entry
			}
		}()
	}
	wg.Wait()
	return out, nil
}

func statusCommand(args []string, stdout, stderr io.Writer, a api) int {
	flags := flag.NewFlagSet("ci-step-proof status", flag.ContinueOnError)
	flags.SetOutput(stderr)
	repo := flags.String("repo", "", "GitHub.com repository as OWNER/REPO")
	filename := flags.String("policy", "", "trusted local JSON policy; otherwise use the default branch's policy")
	limit := flags.Int("limit", 10, "maximum open PRs to inspect (1–50), newest updates first")
	asJSON := flags.Bool("json", false, "machine-readable status report")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: ci-step-proof status --repo OWNER/REPO [--policy FILE] [--limit N] [--json]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 || !repoPattern.MatchString(*repo) || *limit < 1 || *limit > 50 {
		flags.Usage()
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	out, err := collectStatus(ctx, a, *repo, *filename, *limit)
	encode := json.NewEncoder(stdout)
	encode.SetIndent("", "  ")
	if err != nil {
		if *asJSON {
			if e := encode.Encode(map[string]any{"schema_version": schemaVersion, "passed": false, "error": map[string]string{"message": err.Error()}}); e != nil {
				fmt.Fprintln(stderr, e)
			}
		} else {
			fmt.Fprintln(stderr, "ci-step-proof status:", err)
		}
		return 2
	}
	if *asJSON {
		if err := encode.Encode(out); err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
	} else {
		fmt.Fprintf(stdout, "%s: %d open PRs checked\n", out.Repo, len(out.Entries))
		for _, entry := range out.Entries {
			draft := ""
			if entry.Draft {
				draft = " (draft)"
			}
			fmt.Fprintf(stdout, "%-12s #%d%s %s\n", strings.ToUpper(entry.State), entry.PR, draft, terminal(entry.Head))
			if entry.URL != "" {
				fmt.Fprintln(stdout, "             "+entry.URL)
			}
			if entry.Reason != "" {
				fmt.Fprintln(stdout, "             "+terminal(entry.Reason))
			}
			for _, c := range entry.Checks {
				link := c.JobURL
				if link == "" {
					link = c.RunURL
				}
				fmt.Fprintf(stdout, "             %-7s %s / %s: %s\n", strings.ToUpper(c.State), terminal(c.Workflow), terminal(c.Job), terminal(c.Reason))
				if link != "" {
					fmt.Fprintln(stdout, "                     "+terminal(link))
				}
			}
		}
		if out.Truncated {
			fmt.Fprintln(stdout, "More open PRs exist; this report covers only the most recently updated.")
		}
		fmt.Fprintln(stdout, "READY means verified CI only, not merge approval.")
	}
	if out.Truncated {
		return 1
	}
	for _, entry := range out.Entries {
		if entry.State != "ready" {
			return 1
		}
	}
	return 0
}
