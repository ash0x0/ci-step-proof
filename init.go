package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strings"
	"time"
)

type initStepNames []string

func (s *initStepNames) String() string { return strings.Join(*s, ", ") }

func (s *initStepNames) Set(value string) error {
	if strings.TrimSpace(value) == "" {
		return errors.New("step name cannot be empty")
	}
	for _, name := range *s {
		if name == value {
			return fmt.Errorf("step %q specified more than once", value)
		}
	}
	*s = append(*s, value)
	return nil
}

type initRunInfo struct {
	ID       int64  `json:"run_id"`
	Workflow string `json:"workflow"`
	Title    string `json:"run_title,omitempty"`
	Event    string `json:"event,omitempty"`
	Status   string `json:"status"`
	Attempt  int    `json:"attempt"`
	URL      string `json:"url,omitempty"`
}

type initJobInfo struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion,omitempty"`
	URL        string `json:"url,omitempty"`
	Steps      []step `json:"steps"`
}

type initDiscovery struct {
	Version int            `json:"schema_version"`
	Repo    string         `json:"repo"`
	PR      int            `json:"pr"`
	Head    string         `json:"head"`
	Runs    []initRunInfo  `json:"runs"`
	Jobs    *[]initJobInfo `json:"jobs,omitempty"`
}

func describeInitRun(x run) initRunInfo {
	path, _, _ := strings.Cut(x.Path, "@")
	return initRunInfo{ID: x.ID, Workflow: path, Title: x.Title, Event: x.Event,
		Status: x.Status, Attempt: x.Attempt, URL: githubURL(x.URL)}
}

func initCommand(args []string, stdout, stderr io.Writer, a api) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: ci-step-proof init PR_OR_URL [--repo OWNER/REPO] [--run ID_OR_URL] [--json]")
		fmt.Fprintln(stderr, "Add --job NAME and one or more --step NAME options to print a draft policy.")
		fs.PrintDefaults()
	}
	repository := fs.String("repo", "", "GitHub.com repository as OWNER/REPO")
	runArg := fs.String("run", "", "GitHub Actions run ID or URL")
	jobName := fs.String("job", "", "exact job name to include in the draft policy")
	runTitle := fs.String("run-title", "", "restrict the draft to this exact run title (when stable across PRs)")
	pin := fs.Bool("pin-run", false, "restrict the draft policy to the discovered run ID")
	asJSON := fs.Bool("json", false, "print discovery results as JSON")
	var names initStepNames
	fs.Var(&names, "step", "exact required step name (repeat to add more)")
	first := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		first, args = args[0], args[1:]
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	rest := fs.Args()
	if first == "" && len(rest) == 1 {
		first, rest = rest[0], nil
	}
	fail := func(err error) int {
		if *asJSON {
			if encodeErr := json.NewEncoder(stdout).Encode(map[string]any{
				"schema_version": schemaVersion,
				"error":          map[string]string{"message": err.Error()},
			}); encodeErr != nil {
				fmt.Fprintln(stderr, "ci-step-proof init:", encodeErr)
			}
		} else {
			fmt.Fprintln(stderr, "ci-step-proof init:", err)
		}
		return 2
	}
	if first == "" || len(rest) != 0 {
		fs.Usage()
		return 2
	}
	repo, pr, err := parsePR(first, *repository)
	if err != nil {
		return fail(err)
	}
	draft := *jobName != "" || len(names) != 0 || *pin || *runTitle != ""
	if draft && (*runArg == "" || strings.TrimSpace(*jobName) == "" || len(names) == 0) {
		return fail(errors.New("drafting a policy requires --run, --job, and at least one --step"))
	}
	var runID int64
	if *runArg != "" {
		runID, err = parseRun(*runArg, repo)
		if err != nil {
			return fail(err)
		}
		if runID < 1 {
			return fail(errors.New("run ID must be positive"))
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	info, err := readPR(ctx, a, repo, pr)
	if err != nil {
		return fail(err)
	}
	head := info.Head.SHA
	if !shaPattern.MatchString(head) {
		return fail(errors.New("GitHub returned an invalid PR head SHA"))
	}
	result := initDiscovery{Version: schemaVersion, Repo: repo, PR: pr, Head: head, Runs: []initRunInfo{}}
	var config *rule
	if runID == 0 {
		list, err := pages[run](ctx, a, "/repos/"+repo+"/actions/runs", "workflow_runs", url.Values{"head_sha": {head}})
		if err != nil {
			return fail(err)
		}
		// Sort across workflows by ID, since run numbers are only per workflow.
		sort.SliceStable(list, func(i, j int) bool { return list[i].ID > list[j].ID })
		for _, x := range list {
			if x.Head == head && x.ID > 0 && x.Attempt > 0 {
				result.Runs = append(result.Runs, describeInitRun(x))
			}
		}
	} else {
		x, err := fetchRun(ctx, a, repo, runID)
		if err != nil {
			return fail(err)
		}
		if x.ID != runID || x.Head != head || x.Attempt < 1 {
			return fail(errors.New("the requested run does not match the exact PR head and a known attempt"))
		}
		summary := describeInitRun(x)
		result.Runs = append(result.Runs, summary)
		list, err := fetchJobs(ctx, a, repo, x)
		if err != nil {
			return fail(err)
		}
		jobs := []initJobInfo{}
		var chosen *job
		for i := range list {
			j := &list[i]
			if j.Head != head {
				return fail(errors.New("GitHub returned a job that does not match the exact PR head"))
			}
			allSteps := j.Steps
			if allSteps == nil {
				allSteps = []step{}
			}
			jobs = append(jobs, initJobInfo{Name: j.Name, Status: j.Status,
				Conclusion: j.Conclusion, URL: githubURL(j.URL), Steps: allSteps})
			if draft && j.Name == *jobName {
				if chosen != nil {
					return fail(fmt.Errorf("job name %q is ambiguous in this run", *jobName))
				}
				chosen = j
			}
		}
		result.Jobs = &jobs
		if draft {
			if chosen == nil {
				return fail(fmt.Errorf("job %q was not found in this run", *jobName))
			}
			if !pathPattern.MatchString(summary.Workflow) {
				return fail(errors.New("run does not identify a supported workflow path"))
			}
			for _, name := range names {
				count := 0
				for _, s := range chosen.Steps {
					if s.Name == name {
						count++
					}
				}
				if count != 1 {
					return fail(fmt.Errorf("expected exactly one step named %q in job %q", name, chosen.Name))
				}
			}
			if *runTitle != "" && *runTitle != summary.Title {
				return fail(fmt.Errorf("run title does not exactly match %q", *runTitle))
			}
			config = &rule{Workflow: summary.Workflow, Job: chosen.Name, Steps: names,
				Event: summary.Event, RunTitle: *runTitle}
			if *pin {
				config.RunID = runID
			}
		}
		// A new attempt can begin without the head SHA changing.
		latest, err := fetchRun(ctx, a, repo, runID)
		if err != nil {
			return fail(err)
		}
		if latest.ID != x.ID || latest.Head != head || latest.Attempt != x.Attempt {
			return fail(errors.New("the selected run changed while inspecting; run the command again"))
		}
	}
	current, err := readPR(ctx, a, repo, pr)
	if err != nil {
		return fail(err)
	}
	if current.Head.SHA != head {
		return fail(errors.New("the PR head changed while inspecting; run the command again"))
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if config != nil {
		if err := enc.Encode(struct {
			Checks []rule `json:"checks"`
		}{Checks: []rule{*config}}); err != nil {
			return fail(err)
		}
		if !*asJSON && config.RunID == 0 && config.RunTitle == "" {
			fmt.Fprintln(stderr, "Draft selects a workflow and event, not a specific suite. Use --pin-run or a stable --run-title to narrow it.")
		}
		return 0
	}
	if *asJSON {
		if err := enc.Encode(result); err != nil {
			return fail(err)
		}
		return 0
	}
	fmt.Fprintf(stdout, "%s #%d  %s\n", repo, pr, head)
	for _, x := range result.Runs {
		fmt.Fprintf(stdout, "Run %d (attempt %d, %s) %s", x.ID, x.Attempt, terminal(x.Status), terminal(x.Workflow))
		if x.Event != "" {
			fmt.Fprintf(stdout, " [%s]", terminal(x.Event))
		}
		if x.Title != "" {
			fmt.Fprintf(stdout, " %s", terminal(x.Title))
		}
		fmt.Fprintln(stdout)
		if x.URL != "" {
			fmt.Fprintln(stdout, "  "+terminal(x.URL))
		}
	}
	if len(result.Runs) == 0 {
		fmt.Fprintln(stdout, "No runs found for this exact commit.")
	} else if result.Jobs == nil {
		fmt.Fprintln(stdout, "Add --run ID to list the jobs and steps in that run.")
	}
	if result.Jobs != nil {
		if len(*result.Jobs) == 0 {
			fmt.Fprintln(stdout, "No jobs are visible in this attempt yet.")
		}
		for _, j := range *result.Jobs {
			fmt.Fprintf(stdout, "  Job: %s (%s)\n", terminal(j.Name), terminal(j.Status))
			if j.URL != "" {
				fmt.Fprintln(stdout, "    "+terminal(j.URL))
			}
			for _, s := range j.Steps {
				fmt.Fprintf(stdout, "    Step: %s (%s)\n", terminal(s.Name), terminal(s.Conclusion))
			}
		}
	}
	return 0
}
