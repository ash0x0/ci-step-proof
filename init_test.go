package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInitDiscoveryAndPolicy(t *testing.T) {
	const pull = "https://github.com/example/project/pull/7"
	head := strings.Repeat("a", 40)
	old := strings.Repeat("b", 40)
	for _, tc := range []struct {
		name        string
		args        []string
		movedHead   bool
		movedRun    bool
		staleRun    bool
		code        int
		contains    []string
		notContains []string
	}{
		{"list exact head only", []string{pull, "--json"}, false, false, false, 0, []string{`"run_id": 19`, `"run_title": "visual suite"`}, []string{`"run_id": 20`, `"jobs"`}},
		{"inspect latest attempt", []string{pull, "--run", "https://github.com/example/project/actions/runs/19", "--json"}, false, false, false, 0, []string{`"attempt": 3`, `"name": "UI tests"`, `"name": "Run visual tests"`}, nil},
		{"draft reusable policy", []string{pull, "--run", "19", "--job", "UI tests", "--step", "Run visual tests", "--step", "Upload results"}, false, false, false, 0, []string{`"checks"`, `"workflow": ".github/workflows/ci.yml"`, `"event": "pull_request"`, `"Upload results"`}, []string{`"run_id"`, `"run_title"`}},
		{"draft pinned policy", []string{pull, "--run", "19", "--job", "UI tests", "--step", "Run visual tests", "--pin-run", "--run-title", "visual suite"}, false, false, false, 0, []string{`"run_id": 19`, `"run_title": "visual suite"`}, nil},
		{"reject unknown step", []string{pull, "--run", "19", "--job", "UI tests", "--step", "wrong", "--json"}, false, false, false, 2, []string{"expected exactly one step"}, []string{`"checks"`}},
		{"reject title mismatch", []string{pull, "--run", "19", "--job", "UI tests", "--step", "Run visual tests", "--run-title", "smoke suite", "--json"}, false, false, false, 2, []string{"does not exactly match"}, []string{`"checks"`}},
		{"reject new head", []string{pull, "--run", "19", "--json"}, true, false, false, 2, []string{"PR head changed"}, []string{`"jobs"`}},
		{"reject new attempt", []string{pull, "--run", "19", "--json"}, false, true, false, 2, []string{"selected run changed"}, []string{`"jobs"`}},
		{"reject stale run", []string{pull, "--run", "19", "--json"}, false, false, true, 2, []string{"does not match the exact PR head"}, []string{`"jobs"`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pulls, runs := 0, 0
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if req.Method != http.MethodGet {
					t.Error("init attempted a mutation")
				}
				good := run{ID: 19, Number: 2, Attempt: 3, Path: ".github/workflows/ci.yml@refs/pull/7/merge",
					Head: head, Title: "visual suite", Status: "completed", Event: "pull_request",
					URL: "https://github.com/example/project/actions/runs/19"}
				switch req.URL.Path {
				case "/repos/example/project/pulls/7":
					pulls++
					sha := head
					if pulls == 2 && tc.movedHead {
						sha = old
					}
					fmt.Fprintf(w, `{"head":{"sha":%q}}`, sha)
				case "/repos/example/project/actions/runs":
					if req.URL.Query().Get("head_sha") != head {
						t.Error("missing exact head filter")
					}
					other := good
					other.ID, other.Head = 20, old
					json.NewEncoder(w).Encode(map[string]any{"workflow_runs": []run{other, good}})
				case "/repos/example/project/actions/runs/19":
					runs++
					if tc.movedRun && runs == 2 {
						good.Attempt = 4
					}
					if tc.staleRun {
						good.Head = old
					}
					json.NewEncoder(w).Encode(good)
				case "/repos/example/project/actions/runs/19/attempts/3/jobs":
					j := job{Name: "UI tests", Head: head, Status: "completed", Steps: []step{
						{Name: "Run visual tests", Status: "completed", Conclusion: "success"},
						{Name: "Upload results", Status: "completed", Conclusion: "skipped"},
					}}
					json.NewEncoder(w).Encode(map[string]any{"jobs": []job{j}})
				default:
					t.Errorf("unexpected request: %s", req.URL.Path)
					http.NotFound(w, req)
				}
			}))
			defer s.Close()
			var out, stderr bytes.Buffer
			got := initCommand(tc.args, &out, &stderr, api{s.URL, "", s.Client()})
			if got != tc.code {
				t.Fatalf("exit %d, want %d; stdout=%s stderr=%s", got, tc.code, out.String(), stderr.String())
			}
			for _, wanted := range tc.contains {
				if !strings.Contains(out.String(), wanted) {
					t.Errorf("missing %q in %s", wanted, out.String())
				}
			}
			for _, unwanted := range tc.notContains {
				if strings.Contains(out.String(), unwanted) {
					t.Errorf("unexpected %q in %s", unwanted, out.String())
				}
			}
		})
	}
}
