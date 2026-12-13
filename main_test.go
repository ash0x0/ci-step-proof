package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
)

var testHead = strings.Repeat("a", 40)
var oldHead = strings.Repeat("b", 40)
var example = rule{Workflow: ".github/workflows/ci.yml", Job: "Web checks", Steps: []string{"Run visual tests"}}

func goodRun() run {
	return run{ID: 42, Number: 1, Attempt: 2, Path: example.Workflow, Head: testHead, Status: "completed", Event: "pull_request", URL: "https://github.com/example/demo/actions/runs/42"}
}
func goodJob() job {
	return job{Name: example.Job, Head: testHead, Status: "completed", Conclusion: "success", Steps: []step{{Name: example.Steps[0], Status: "completed", Conclusion: "success"}}}
}
func TestEvidence(t *testing.T) {
	tests := []struct {
		name, want string
		adjustRun  func(*run)
		adjustJobs func([]job) []job
	}{
		{"passed", "passed", nil, nil},
		{"skipped step in green job", "skipped", nil, func(j []job) []job { j[0].Steps[0].Conclusion = "skipped"; return j }},
		{"missing step in green job", "unknown", nil, func(j []job) []job { j[0].Steps = nil; return j }},
		{"failed step in green job", "failed", nil, func(j []job) []job { j[0].Steps[0].Conclusion = "failure"; return j }},
		{"stale run", "unknown", func(r *run) { r.Head = oldHead }, nil},
		{"stale job", "unknown", nil, func(j []job) []job { j[0].Head = oldHead; return j }},
		{"queued", "pending", func(r *run) { r.Status = "queued" }, nil},
		{"partial rerun", "unknown", nil, func(j []job) []job { return nil }},
		{"duplicate job", "unknown", nil, func(j []job) []job { return append(j, j[0]) }},
		{"duplicate step", "unknown", nil, func(j []job) []job { j[0].Steps = append(j[0].Steps, j[0].Steps[0]); return j }},
		{"different workflow", "unknown", func(r *run) { r.Path = ".github/workflows/other.yml" }, nil},
	}
	for _, x := range tests {
		t.Run(x.name, func(t *testing.T) {
			r, j := goodRun(), []job{goodJob()}
			if x.adjustRun != nil {
				x.adjustRun(&r)
			}
			if x.adjustJobs != nil {
				j = x.adjustJobs(j)
			}
			got, err := classify(example, []run{r}, testHead, func(r run) ([]job, error) { return j, nil })
			if err != nil || got.State != x.want {
				t.Fatalf("got %+v, %v; want %s", got, err, x.want)
			}
		})
	}
}
func TestLatestAndEvent(t *testing.T) {
	old, latest := goodRun(), goodRun()
	latest.Status, latest.Number, latest.ID = "queued", 2, 43
	get := func(run) ([]job, error) { t.Fatal("must not look up a job in an older run"); return nil, nil }
	c, _ := classify(example, []run{latest, old}, testHead, get)
	if c.State != "pending" {
		t.Fatal(c)
	}
	r := example
	r.Event = "workflow_dispatch"
	c, _ = classify(r, []run{latest, old}, testHead, get)
	if c.State != "unknown" {
		t.Fatal(c)
	}
}
func TestRESTAndCommand(t *testing.T) {
	for _, tc := range []struct {
		conclusion string
		headMoves  bool
		code       int
	}{{"success", false, 0}, {"skipped", false, 1}, {"success", true, 2}} {
		t.Run(fmt.Sprint(tc), func(t *testing.T) {
			type request struct{ path, page string }
			var requests []request
			var heads int
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer test-token" {
					t.Error("unexpected method or authentication")
				}
				p := r.URL.Path
				page := r.URL.Query().Get("page")
				requests = append(requests, request{p, page})
				switch {
				case strings.HasSuffix(p, "/pulls/123"):
					heads++
					head := testHead
					if heads == 2 && tc.headMoves {
						head = oldHead
					}
					fmt.Fprintf(w, `{"head":{"sha":%q}}`, head)
				case strings.HasSuffix(p, "/actions/runs"):
					if r.URL.Query().Get("head_sha") != testHead {
						t.Error("wrong requested SHA")
					}
					if page == "1" {
						w.Header().Set("Link", `<https://invalid.example/>; rel="next"`)
						fmt.Fprint(w, `{"total_count":1,"workflow_runs":[]}`)
					} else {
						json.NewEncoder(w).Encode(map[string]any{"total_count": 1, "workflow_runs": []run{goodRun()}})
					}
				case strings.HasSuffix(p, "/actions/runs/42/attempts/2/jobs"):
					j := goodJob()
					j.Steps[0].Conclusion = tc.conclusion
					json.NewEncoder(w).Encode(map[string]any{"total_count": 1, "jobs": []job{j}})
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			var stdout, stderr bytes.Buffer
			code := command([]string{"123", "--repo", "example/demo", "--policy", "example-policy.json", "--json"}, &stdout, &stderr, api{server.URL, "test-token", server.Client()})
			if code != tc.code {
				t.Fatalf("exit %d; %s %s", code, stdout.String(), stderr.String())
			}
			var got map[string]any
			if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got["schema_version"] != float64(1) || got["passed"] != (code == 0) {
				t.Fatal(got)
			}
			if want := []string{"", "1", "2", "1", ""}; len(requests) != len(want) {
				t.Fatal(requests)
			} else {
				var pages []string
				for _, q := range requests {
					pages = append(pages, q.page)
				}
				if !reflect.DeepEqual(pages, want) {
					t.Fatal(pages)
				}
			}
		})
	}
}
func TestNoTokenOrUntrustedRedirect(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("client followed redirect") }))
	defer target.Close()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("unexpected auth")
		}
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer s.Close()
	client := s.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	_, err := (api{s.URL, "", client}).get(context.Background(), "/", new(any))
	if err == nil || !strings.Contains(err.Error(), "302") {
		t.Fatal(err)
	}
}
func TestInvalidPolicyIsMachineReadable(t *testing.T) {
	file := t.TempDir() + "/bad.json"
	if err := os.WriteFile(file, []byte(`{"checks":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := command([]string{"123", "--repo", "example/demo", "--policy", file, "--json"}, &stdout, &stderr, api{})
	if code != 2 || !strings.Contains(stdout.String(), `"schema_version": 1`) || stderr.Len() != 0 {
		t.Fatal(code, stdout.String(), stderr.String())
	}
}

func BenchmarkClassify(b *testing.B) {
	j := []job{goodJob()}
	r := []run{goodRun()}
	for i := 0; i < b.N; i++ {
		_, _ = classify(example, r, testHead, func(run) ([]job, error) { return j, nil })
	}
}
