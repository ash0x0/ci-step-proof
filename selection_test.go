package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPRActionsURLValidation(t *testing.T) {
	repo, pr, err := parsePR("https://github.com/example/demo/pull/123?tab=checks", "EXAMPLE/demo")
	if err != nil || repo != "example/demo" || pr != 123 {
		t.Fatal(repo, pr, err)
	}
	if _, _, err := parsePR("https://github.com/example/demo/pull/123", "example/other"); err == nil {
		t.Fatal("accepted wrong repo")
	}
	for _, u := range []string{"https://evil.example/example/demo/actions/runs/42", "https://github.com/other/demo/actions/runs/42", "https://github.com/example/demo/actions/runs/42/attempts/1", "https://github.com/example/demo/actions/runs/42/job/53"} {
		if _, err := parseRun(u, repo); err == nil {
			t.Fatal("accepted", u)
		}
	}
	if id, err := parseRun("https://github.com/example/demo/actions/runs/42", repo); err != nil || id != 42 {
		t.Fatal(id, err)
	}
}

func TestSeparateSuitesOnSameCommit(t *testing.T) {
	smoke, visual := goodRun(), goodRun()
	smoke.Title = "Extended / smoke"
	visual.ID, visual.Number, visual.Title = 43, 2, "Extended / visual"
	smokeStep, visualStep := "Run smoke coverage", "Run visual tests"
	jobs := func(x run) ([]job, error) {
		j := goodJob()
		j.Steps = []step{{Name: smokeStep, Status: "completed", Conclusion: "success"}, {Name: visualStep, Status: "completed", Conclusion: "skipped"}}
		if x.ID == 43 {
			j.Steps[0].Conclusion, j.Steps[1].Conclusion = "skipped", "success"
		}
		return []job{j}, nil
	}
	rows := []run{visual, smoke}
	r := example
	r.Steps = []string{smokeStep}
	got, err := classify(r, rows, testHead, jobs)
	if err != nil || got.State != "skipped" || got.RunID != 43 {
		t.Fatal(got, err)
	}
	r.RunID = 42
	got, err = classify(r, rows, testHead, jobs)
	if err != nil || got.State != "passed" || got.RunID != 42 {
		t.Fatal(got, err)
	}
	r.RunID, r.RunTitle = 0, "Extended / smoke"
	got, err = classify(r, rows, testHead, jobs)
	if err != nil || got.State != "passed" || got.RunID != 42 {
		t.Fatal(got, err)
	}
	newSmoke := smoke
	newSmoke.Number, newSmoke.ID, newSmoke.Status = 3, 44, "queued"
	got, err = classify(r, append(rows, newSmoke), testHead, jobs)
	if err != nil || got.State != "pending" || got.RunID != 44 {
		t.Fatal(got, err)
	}
	r.RunID = 43
	got, err = classify(r, rows, testHead, jobs)
	if err != nil || got.State != "unknown" {
		t.Fatal("conflicting run id/title must not pass", got, err)
	}
}

func TestPinnedRunAndTrustedPRBase(t *testing.T) {
	const repo = "example/demo"
	baseHead := strings.Repeat("e", 40)
	localPolicy := "{\"checks\":[{\"workflow\":\".github/workflows/ci.yml\",\"job\":\"Web checks\",\"steps\":[\"Run visual tests\"]}]}"
	for _, bad := range []string{"", "stale", "wrong-workflow", "wrong-event"} {
		t.Run(bad, func(t *testing.T) {
			var endpointNames []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				p := r.URL.Path
				endpointNames = append(endpointNames, p)
				switch p {
				case "/repos/" + repo + "/pulls/123":
					fmt.Fprintf(w, `{"head":{"sha":%q},"base":{"sha":%q}}`, testHead, baseHead)
				case "/repos/" + repo + "/contents/.ci-step-proof.json":
					if r.URL.Query().Get("ref") != baseHead {
						t.Error("policy was not pinned to the base commit")
					}
					payload := localPolicy
					if bad == "wrong-event" {
						payload = strings.Replace(payload, `"job":`, `"event":"push","job":`, 1)
					}
					json.NewEncoder(w).Encode(map[string]any{"type": "file", "encoding": "base64", "content": base64.StdEncoding.EncodeToString([]byte(payload)), "size": len(payload)})
				case "/repos/" + repo + "/actions/runs/42":
					x := goodRun()
					if bad == "stale" {
						x.Head = oldHead
					}
					if bad == "wrong-workflow" {
						x.Path = ".github/workflows/other.yml"
					}
					json.NewEncoder(w).Encode(x)
				case "/repos/" + repo + "/actions/runs/42/attempts/2/jobs":
					if bad != "" {
						t.Error("unmatched run must not trigger jobs read")
					}
					json.NewEncoder(w).Encode(map[string]any{"jobs": []job{goodJob()}})
				default:
					t.Error("unexpected endpoint", p)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			var out, stderr bytes.Buffer
			code := command([]string{"https://github.com/example/demo/pull/123", "--run", "https://github.com/example/demo/actions/runs/42", "--json"}, &out, &stderr, api{server.URL, "", server.Client()})
			want := 0
			if bad != "" {
				want = 1
			}
			if code != want {
				t.Fatal(code, out.String(), stderr.String(), endpointNames)
			}
			var result report
			if e := json.Unmarshal(out.Bytes(), &result); e != nil || result.Passed != (bad == "") {
				t.Fatal(e, result)
			}
		})
	}
}

func TestFetchedRunMustMatchID(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { json.NewEncoder(w).Encode(goodRun()) }))
	defer server.Close()
	if _, err := fetchRun(context.Background(), api{server.URL, "", server.Client()}, "example/demo", 99); err == nil {
		t.Fatal("wrong run ID accepted")
	}
}

func TestExactRunRerunDuringCheckIsUnverified(t *testing.T) {
	queries := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/pulls/123"):
			fmt.Fprintf(w, `{"head":{"sha":%q}}`, testHead)
		case strings.HasSuffix(r.URL.Path, "/attempts/2/jobs"):
			json.NewEncoder(w).Encode(map[string]any{"jobs": []job{goodJob()}})
		case strings.HasSuffix(r.URL.Path, "/actions/runs/42"):
			queries++
			x := goodRun()
			if queries > 1 {
				x.Attempt++
			}
			json.NewEncoder(w).Encode(x)
		default:
			t.Errorf("unexpected request: %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	r := example
	r.RunID = 42
	if result, err := inspect(context.Background(), api{server.URL, "", server.Client()}, "example/demo", 123, []rule{r}); err == nil || result.Passed {
		t.Fatal(result, err)
	}
}
