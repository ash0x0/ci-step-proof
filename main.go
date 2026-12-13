package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const version = "0.3.0"
const schemaVersion = 1
const maxPageBytes = 16 << 20

var repoPattern = regexp.MustCompile("^[A-Za-z0-9_-][A-Za-z0-9_.-]*/[A-Za-z0-9_-][A-Za-z0-9_.-]*$")
var shaPattern = regexp.MustCompile("^[0-9a-f]{40}$")
var pathPattern = regexp.MustCompile(`^\.github/workflows/[A-Za-z0-9_.-]+\.ya?ml$`)
var nextLink = regexp.MustCompile(`;\s*rel="next"`)

type rule struct {
	Workflow string   `json:"workflow"`
	Job      string   `json:"job"`
	Steps    []string `json:"steps"`
	Event    string   `json:"event,omitempty"`
	RunID    int64    `json:"run_id,omitempty"`
	RunTitle string   `json:"run_title,omitempty"`
}
type run struct {
	ID      int64  `json:"id"`
	Number  int64  `json:"run_number"`
	Attempt int    `json:"run_attempt"`
	Path    string `json:"path"`
	Head    string `json:"head_sha"`
	Status  string `json:"status"`
	Event   string `json:"event"`
	URL     string `json:"html_url"`
	Title   string `json:"display_title"`
}
type step struct {
	Name       string `json:"name"`
	Status     string `json:"status,omitempty"`
	Conclusion string `json:"conclusion"`
}
type job struct {
	Name       string `json:"name"`
	Head       string `json:"head_sha"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	URL        string `json:"html_url"`
	Steps      []step `json:"steps"`
}
type check struct {
	Workflow string `json:"workflow"`
	Job      string `json:"job"`
	Event    string `json:"event,omitempty"`
	State    string `json:"state"`
	Reason   string `json:"reason"`
	RunURL   string `json:"run_url,omitempty"`
	RunID    int64  `json:"run_id,omitempty"`
	RunTitle string `json:"run_title,omitempty"`
	RunEvent string `json:"run_event,omitempty"`
	JobURL   string `json:"job_url,omitempty"`
	Attempt  int    `json:"attempt,omitempty"`
	Steps    []step `json:"steps,omitempty"`
}
type report struct {
	Version int     `json:"schema_version"`
	Repo    string  `json:"repo"`
	PR      int     `json:"pr"`
	Head    string  `json:"head"`
	Passed  bool    `json:"passed"`
	Checks  []check `json:"checks"`
}
type api struct {
	base  string
	token string
	http  *http.Client
}

func (a api) get(ctx context.Context, path string, value any) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.base+path, nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "ci-step-proof/"+version)
	req.Header.Set("X-GitHub-Api-Version", "2026-03-10")
	if a.token != "" {
		req.Header.Set("Authorization", "Bearer "+a.token)
	}
	res, err := a.http.Do(req)
	if err != nil {
		return false, fmt.Errorf("GitHub API request failed: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return false, fmt.Errorf("GitHub API HTTP %d for %s (check repository access and rate limits)", res.StatusCode, req.URL.Path)
	}
	var body, readErr = io.ReadAll(io.LimitReader(res.Body, maxPageBytes+1))
	if readErr != nil {
		return false, fmt.Errorf("read GitHub response: %w", readErr)
	}
	if len(body) > maxPageBytes {
		return false, errors.New("GitHub API page exceeds the size limit")
	}
	if err := json.Unmarshal(body, value); err != nil {
		return false, fmt.Errorf("invalid GitHub API response: %w", err)
	}
	return nextLink.MatchString(strings.Join(res.Header.Values("Link"), ",")), nil
}

// Request only fixed-host, numbered pages. Do not follow arbitrary Link targets.
func pages[T any](ctx context.Context, a api, path, key string, q url.Values) ([]T, error) {
	result := []T{}
	if q == nil {
		q = url.Values{}
	}
	q.Set("per_page", "100")
	for page := 1; page <= 20; page++ {
		q.Set("page", strconv.Itoa(page))
		var data map[string]json.RawMessage
		more, err := a.get(ctx, path+"?"+q.Encode(), &data)
		if err != nil {
			return nil, err
		}
		var entries []T
		raw, present := data[key]
		if !present || json.Unmarshal(raw, &entries) != nil || entries == nil {
			return nil, fmt.Errorf("GitHub API response missing %s", key)
		}
		result = append(result, entries...)
		if !more {
			return result, nil
		}
	}
	return nil, errors.New("more GitHub pages than supported; no verdict")
}

func active(status string) bool {
	switch status {
	case "queued", "requested", "waiting", "pending", "in_progress":
		return true
	}
	return false
}
func failed(s string) bool {
	switch s {
	case "failure", "timed_out", "action_required", "startup_failure", "stale":
		return true
	}
	return false
}
func newest(r rule, runs []run, head string) (run, bool) {
	var current run
	found := false
	for _, x := range runs {
		path, _, _ := strings.Cut(x.Path, "@")
		if x.Head != head || path != r.Workflow || (r.Event != "" && x.Event != r.Event) ||
			(r.RunID != 0 && x.ID != r.RunID) || (r.RunTitle != "" && x.Title != r.RunTitle) {
			continue
		}
		if !found || x.Number > current.Number || (x.Number == current.Number && x.ID > current.ID) {
			current, found = x, true
		}
	}
	return current, found
}

func classify(r rule, runs []run, head string, jobs func(run) ([]job, error)) (check, error) {
	out := check{Workflow: r.Workflow, Job: r.Job, Event: r.Event}
	with := func(state, reason string) (check, error) {
		out.State, out.Reason = state, reason
		return out, nil
	}
	x, exists := newest(r, runs, head)
	if !exists {
		if r.RunID != 0 {
			return with("unknown", "Selected run does not match this PR head or policy.")
		}
		return with("unknown", "No matching run for this commit.")
	}
	out.RunURL, out.Attempt, out.RunID, out.RunTitle, out.RunEvent = githubURL(x.URL), x.Attempt, x.ID, x.Title, x.Event
	if active(x.Status) {
		return with("pending", "Latest matching run is still active.")
	}
	if x.Status != "completed" {
		return with("unknown", "Latest matching run has an unrecognized status.")
	}
	if x.ID < 1 || x.Attempt < 1 || x.Number < 1 {
		return with("unknown", "GitHub did not identify the run and attempt.")
	}
	list, err := jobs(x)
	if err != nil {
		return out, err
	}
	var j job
	n := 0
	for _, row := range list {
		if row.Name == r.Job {
			n++
			j = row
		}
	}
	if n != 1 {
		return with("unknown", "Expected exactly one named job in the latest attempt.")
	}
	if j.Head != head {
		return with("unknown", "Job commit does not match the PR head.")
	}
	out.JobURL = githubURL(j.URL)
	if active(j.Status) {
		return with("pending", "Job is still active.")
	}
	if j.Status != "completed" {
		return with("unknown", "Job has an unrecognized status.")
	}
	isFailed, isSkipped, fullyPassed := failed(j.Conclusion), j.Conclusion == "skipped", j.Conclusion == "success"
	for _, name := range r.Steps {
		count, verdict := 0, "missing"
		for _, s := range j.Steps {
			if s.Name != name {
				continue
			}
			count++
			verdict = "unknown"
			if s.Status == "completed" && s.Conclusion != "" {
				verdict = s.Conclusion
			}
		}
		if count > 1 {
			verdict = "ambiguous"
		}
		out.Steps = append(out.Steps, step{Name: name, Conclusion: verdict})
		isFailed = isFailed || failed(verdict)
		isSkipped = isSkipped || verdict == "skipped"
		fullyPassed = fullyPassed && verdict == "success"
	}
	switch {
	case isFailed:
		return with("failed", "Job or required step failed.")
	case isSkipped:
		return with("skipped", "Job or required step was skipped.")
	case fullyPassed:
		return with("passed", "Job and every required step succeeded.")
	default:
		return with("unknown", "Success could not be verified for every required step.")
	}
}

func githubURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != "github.com" || u.User != nil {
		return ""
	}
	return raw
}

func inspect(ctx context.Context, a api, repo string, pr int, rules []rule) (report, error) {
	info, err := readPR(ctx, a, repo, pr)
	if err != nil {
		return report{}, err
	}
	return inspectFromHead(ctx, a, repo, pr, rules, info.Head.SHA)
}

func inspectFromHead(ctx context.Context, a api, repo string, pr int, rules []rule, head string) (report, error) {
	if !shaPattern.MatchString(head) {
		return report{}, errors.New("GitHub returned an invalid PR head SHA")
	}
	pinned := map[int64]run{}
	var runs []run
	hasUnpinned := false
	for _, r := range rules {
		if r.RunID == 0 {
			hasUnpinned = true
			break
		}
	}
	if hasUnpinned {
		var err error
		runs, err = pages[run](ctx, a, "/repos/"+repo+"/actions/runs", "workflow_runs", url.Values{"head_sha": {head}})
		if err != nil {
			return report{}, err
		}
	}
	type attempt struct {
		id int64
		n  int
	}
	cache := map[attempt][]job{}
	jobs := func(x run) ([]job, error) {
		key := attempt{x.ID, x.Attempt}
		if known, found := cache[key]; found {
			return known, nil
		}
		items, err := fetchJobs(ctx, a, repo, x)
		if err == nil {
			cache[key] = items
		}
		return items, err
	}
	out := report{Version: schemaVersion, Repo: repo, PR: pr, Head: head, Passed: true}
	for _, r := range rules {
		candidates := runs
		if r.RunID != 0 {
			x, ok := pinned[r.RunID]
			if !ok {
				var err error
				x, err = fetchRun(ctx, a, repo, r.RunID)
				if err != nil {
					return report{}, err
				}
				pinned[r.RunID] = x
			}
			candidates = []run{x}
		}
		c, err := classify(r, candidates, head, jobs)
		if err != nil {
			return report{}, err
		}
		out.Checks = append(out.Checks, c)
		out.Passed = out.Passed && c.State == "passed"
	}
	// An explicit run can be rerun while jobs are being read without a new PR head.
	// Recheck pinned attempts in policy order, once per run, before returning a verdict.
	verified := map[int64]bool{}
	for _, rule := range rules {
		id := rule.RunID
		if id == 0 || verified[id] {
			continue
		}
		verified[id] = true
		current, err := fetchRun(ctx, a, repo, id)
		if err != nil {
			return report{}, err
		}
		old := pinned[id]
		if current.Attempt != old.Attempt || current.Head != old.Head {
			return report{}, errors.New("a selected run changed while checking; run the command again")
		}
	}
	current, err := readPR(ctx, a, repo, pr)
	if err != nil {
		return report{}, err
	}
	if current.Head.SHA != head {
		return report{}, errors.New("the PR head changed while checking; run the command again")
	}
	return out, nil
}

func policy(name string) ([]rule, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > (1<<20) {
		return nil, errors.New("policy must be a regular JSON file no larger than 1 MiB")
	}
	return decodePolicy(io.LimitReader(f, (1<<20)+1))
}

func decodePolicy(src io.Reader) ([]rule, error) {
	dec := json.NewDecoder(src)
	dec.DisallowUnknownFields()
	var p struct {
		Checks []rule `json:"checks"`
	}
	if err := dec.Decode(&p); err != nil {
		return nil, err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, errors.New("policy must contain exactly one JSON object")
	}
	if len(p.Checks) == 0 {
		return nil, errors.New("policy requires a nonempty checks array")
	}
	for _, r := range p.Checks {
		if !pathPattern.MatchString(r.Workflow) || strings.TrimSpace(r.Job) == "" || len(r.Steps) == 0 || (r.Event != "" && strings.TrimSpace(r.Event) == "") || r.RunID < 0 || (r.RunTitle != "" && strings.TrimSpace(r.RunTitle) == "") {
			return nil, errors.New("check needs a workflow path, exact job name, and required step names")
		}
		seen := map[string]bool{}
		for _, name := range r.Steps {
			if strings.TrimSpace(name) == "" || seen[name] {
				return nil, errors.New("required step names must be nonempty and unique")
			}
			seen[name] = true
		}
	}
	return p.Checks, nil
}

func command(args []string, stdout, stderr io.Writer, a api) int {
	flags := flag.NewFlagSet("ci-step-proof", flag.ContinueOnError)
	flags.SetOutput(stderr)
	repo := flags.String("repo", "", "GitHub.com repository as OWNER/REPO")
	rulesFile := flags.String("policy", "", "trusted local JSON policy; default: base commit’s .ci-step-proof.json")
	runSelection := flags.String("run", "", "exact run ID or GitHub URL (single-check policies)")
	asJSON := flags.Bool("json", false, "machine-readable result")
	showVersion := flags.Bool("version", false, "show version")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: ci-step-proof PR_OR_URL [--repo OWNER/REPO] [--policy FILE] [--run ID_OR_URL] [--json]")
		fmt.Fprintln(stderr, "Also: ci-step-proof init --help | ci-step-proof status --help")
		flags.PrintDefaults()
	}
	// Accept the documented PR-first style as well as flags-first.
	var first string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		first, args = args[0], args[1:]
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *showVersion {
		fmt.Fprintln(stdout, "ci-step-proof", version)
		return 0
	}
	rest := flags.Args()
	if first == "" && len(rest) == 1 {
		first, rest = rest[0], nil
	}
	name, pr, err := parsePR(first, *repo)
	if err != nil || len(rest) != 0 {
		if err != nil {
			fmt.Fprintln(stderr, err)
		}
		flags.Usage()
		return 2
	}
	encode := json.NewEncoder(stdout)
	encode.SetIndent("", "  ")
	fail := func(err error) int {
		if *asJSON {
			if e := encode.Encode(map[string]any{"schema_version": schemaVersion, "passed": false, "error": map[string]string{"message": err.Error()}}); e != nil {
				fmt.Fprintln(stderr, e)
			}
		} else {
			fmt.Fprintln(stderr, "ci-step-proof:", err)
		}
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var rules []rule
	var info prInfo
	if *rulesFile != "" {
		rules, err = policy(*rulesFile)
		if err == nil {
			info, err = readPR(ctx, a, name, pr)
		}
	} else {
		info, err = readPR(ctx, a, name, pr)
		if err == nil {
			if !shaPattern.MatchString(info.Base.SHA) {
				return fail(errors.New("GitHub did not provide a valid base commit; specify --policy"))
			}
			rules, err = loadRules(ctx, a, name, info.Base.SHA, "")
		}
	}
	if err != nil {
		return fail(err)
	}
	if *runSelection != "" {
		if len(rules) != 1 {
			return fail(errors.New("--run requires a single check; use run_id in each rule for multiple pinned runs"))
		}
		id, e := parseRun(*runSelection, name)
		if e != nil {
			return fail(e)
		}
		if rules[0].RunID != 0 && rules[0].RunID != id {
			return fail(errors.New("--run conflicts with the policy run_id"))
		}
		rules[0].RunID = id
	}
	out, err := inspectFromHead(ctx, a, name, pr, rules, info.Head.SHA)
	if err != nil {
		return fail(err)
	}
	if *asJSON {
		if err := encode.Encode(out); err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
	} else {
		fmt.Fprintf(stdout, "%s #%d  %s\n", out.Repo, out.PR, out.Head)
		for _, c := range out.Checks {
			fmt.Fprintf(stdout, "%-7s %s / %s: %s\n", strings.ToUpper(c.State), terminal(c.Workflow), terminal(c.Job), c.Reason)
			link := c.JobURL
			if link == "" {
				link = c.RunURL
			}
			if link != "" {
				fmt.Fprintln(stdout, "        "+terminal(link))
			}
			for _, s := range c.Steps {
				fmt.Fprintf(stdout, "        %-10s %s\n", terminal(s.Conclusion), terminal(s.Name))
			}
		}
	}
	if out.Passed {
		return 0
	}
	return 1
}

func terminal(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 32 || (r >= 127 && r < 160) {
			return -1
		}
		return r
	}, s)
}

func main() {
	token := os.Getenv("GH_TOKEN")
	if token == "" {
		token = os.Getenv("GITHUB_TOKEN")
	}
	client := &http.Client{
		Timeout:       20 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
	}
	a := api{"https://api.github.com", token, client}
	args := os.Args[1:]
	if len(args) > 0 {
		switch args[0] {
		case "init":
			os.Exit(initCommand(args[1:], os.Stdout, os.Stderr, a))
		case "status":
			os.Exit(statusCommand(args[1:], os.Stdout, os.Stderr, a))
		case "check":
			args = args[1:]
		}
	}
	os.Exit(command(args, os.Stdout, os.Stderr, a))
}
