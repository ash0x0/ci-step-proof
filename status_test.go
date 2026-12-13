package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestStatusCommandMixedEvidence(t *testing.T) {
	jobName, stepName := "CI test", "Verify"
	policy := filepath.Join(t.TempDir(), "policy.json")
	if err := os.WriteFile(policy, []byte(`{"checks":[{"workflow":".github/workflows/ci.yml","job":"CI test","steps":["Verify"]}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	head := func(n int) string { return fmt.Sprintf("%040x", n) }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet {
			t.Error("expected read-only API requests")
		}
		path := strings.TrimPrefix(req.URL.Path, "/repos/example/repo")
		switch {
		case path == "/pulls":
			if req.URL.Query().Get("state") != "open" || req.URL.Query().Get("per_page") != "5" || req.URL.Query().Get("sort") != "updated" {
				t.Error("unexpected pull request list query:", req.URL.RawQuery)
			}
			prs := []statusPR{}
			for i := 5; i >= 1; i-- {
				p := statusPR{Number: i, Draft: i == 2}
				p.Head.SHA = head(i)
				prs = append(prs, p)
			}
			w.Header().Set("Link", `<https://api.github.com/repos/example/repo/pulls?page=2>; rel="next"`)
			json.NewEncoder(w).Encode(prs)
		case path == "/actions/runs":
			n, _ := strconv.ParseInt(req.URL.Query().Get("head_sha"), 16, 64)
			status := "completed"
			if n == 3 {
				status = "queued"
			}
			x := run{ID: n, Attempt: 1, Number: 1, Path: ".github/workflows/ci.yml",
				Head: head(int(n)), Status: status, Event: "pull_request"}
			json.NewEncoder(w).Encode(map[string]any{"workflow_runs": []run{x}})
		case strings.HasPrefix(path, "/actions/runs/") && strings.HasSuffix(path, "/jobs"):
			n, _ := strconv.Atoi(strings.Split(path, "/")[3])
			stepState := "success"
			if n == 4 {
				stepState = "failure"
			} else if n == 2 {
				stepState = "skipped"
			}
			j := job{Name: jobName, Head: head(n), Status: "completed", Conclusion: "success",
				URL:   "https://github.com/example/repo/actions/runs/1/job/2",
				Steps: []step{{Name: stepName, Status: "completed", Conclusion: stepState}}}
			json.NewEncoder(w).Encode(map[string]any{"jobs": []job{j}})
		case strings.HasPrefix(path, "/pulls/"):
			n, _ := strconv.Atoi(strings.TrimPrefix(path, "/pulls/"))
			if n == 1 { // An otherwise green check is stale by report time.
				n = 999
			}
			fmt.Fprintf(w, `{"head":{"sha":%q}}`, head(n))
		default:
			http.NotFound(w, req)
		}
	}))
	defer server.Close()

	var stdout, stderr bytes.Buffer
	code := statusCommand([]string{"--repo", "example/repo", "--policy", policy, "--limit", "5", "--json"},
		&stdout, &stderr, api{server.URL, "", server.Client()})
	if code != 1 {
		t.Fatalf("exit %d, stdout %s, stderr %s", code, stdout.String(), stderr.String())
	}
	var out statusReport
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Entries) != 5 || !out.Truncated {
		t.Fatal(out)
	}
	want := []string{"ready", "fix_required", "pending", "unverified", "unverified"}
	for i, entry := range out.Entries {
		if entry.PR != 5-i || entry.State != want[i] || entry.URL == "" {
			t.Fatalf("entry %d: %+v", i, entry)
		}
	}
	if out.Entries[0].Checks[0].JobURL == "" || !out.Entries[3].Draft || !strings.Contains(out.Entries[4].Reason, "head changed") {
		t.Fatal(out.Entries)
	}
}

func TestStatusRejectsPinnedRule(t *testing.T) {
	policy := filepath.Join(t.TempDir(), "policy.json")
	if err := os.WriteFile(policy, []byte(`{"checks":[{"workflow":".github/workflows/ci.yml","job":"Test","steps":["Verify"],"run_id":123}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/repos/example/repo/pulls" {
			t.Errorf("unexpected read: %s", req.URL.Path)
		}
		fmt.Fprint(w, "[]")
	}))
	defer server.Close()
	var stdout, stderr bytes.Buffer
	code := statusCommand([]string{"--repo", "example/repo", "--policy", policy, "--json"}, &stdout, &stderr, api{server.URL, "", server.Client()})
	if code != 2 || !strings.Contains(stdout.String(), "remove pinned run_id") {
		t.Fatalf("exit %d, stdout %s, stderr %s", code, stdout.String(), stderr.String())
	}
}

func TestStatusNotReadyWithoutProof(t *testing.T) {
	if got := resumeState(report{Passed: true}); got != "unverified" {
		t.Fatal(got)
	}
	if got := resumeState(report{Checks: []check{{State: "pending"}, {State: "failed"}}}); got != "fix_required" {
		t.Fatal(got)
	}
}
