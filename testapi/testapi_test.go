package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func (r request) passes(status int, body []byte) bool {
	for _, a := range r.asserts {
		switch a.expr {
		case statusExpr:
			if strconv.Itoa(status) != a.value {
				return false
			}
		case "res.body.total":
			var got struct{ Total int }
			json.Unmarshal(body, &got)
			if strconv.Itoa(got.Total) != a.value {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func jobAnswer(t *testing.T, id string) string {
	t.Helper()
	raw, err := os.ReadFile("../evals/jobs/" + id + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var j struct{ Answer string }
	if err := json.Unmarshal(raw, &j); err != nil {
		t.Fatal(err)
	}
	return j.Answer
}

func newTestServer(t *testing.T, cfg config) (*server, *httptest.Server) {
	t.Helper()
	s := newServer(cfg)
	ts := httptest.NewServer(s)
	t.Cleanup(ts.Close)
	return s, ts
}

func get(t *testing.T, url, key string) (int, []byte) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	req.Header.Set("x-api-key", key)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return res.StatusCode, body
}

func TestSeedIsStable(t *testing.T) {
	a, _ := json.Marshal(struct {
		C []customer
		O []order
	}{seedCustomers(), seedOrders()})
	b, _ := json.Marshal(struct {
		C []customer
		O []order
	}{seedCustomers(), seedOrders()})
	if string(a) != string(b) {
		t.Fatal("two seeds differ")
	}
	if string(jobResult()) != string(jobResult()) {
		t.Fatal("two job results differ")
	}
}

func TestJobResultIsTwoMegabytes(t *testing.T) {
	n := len(jobResult())
	if n < 2_000_000 || n > 2_500_000 {
		t.Fatalf("job result is %d bytes, want about 2 MB", n)
	}
}

func sanityFailures(t *testing.T, faults bool) int {
	t.Helper()
	cfg := defaultConfig()
	cfg.faults = faults
	_, ts := newTestServer(t, cfg)
	failed := 0
	for _, r := range sanityRequests() {
		url := strings.NewReplacer("{{host}}", ts.URL, "{{api_version}}", "v1").Replace(r.url)
		status, body := get(t, url, cfg.apiKey)
		if !r.passes(status, body) {
			failed++
		}
	}
	return failed
}

func TestSanitySuiteHasSixtyRequests(t *testing.T) {
	if n := len(sanityRequests()); n != 60 {
		t.Fatalf("sanity suite has %d requests, want 60", n)
	}
}

func TestSanitySuitePassesWithoutFaults(t *testing.T) {
	if n := sanityFailures(t, false); n != 0 {
		t.Fatalf("%d sanity requests fail with faults off, want 0", n)
	}
}

func TestDeploySwitchCausesExactlyFourteenFailures(t *testing.T) {
	if n := sanityFailures(t, true); n != 14 {
		t.Fatalf("%d sanity requests fail with faults on, want 14", n)
	}
}

func TestJobIsPendingUntilItsDelayPasses(t *testing.T) {
	cfg := defaultConfig()
	cfg.jobDelay = time.Hour
	s, ts := newTestServer(t, cfg)
	now := time.Unix(1_800_000_000, 0)
	s.now = func() time.Time { return now }

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/jobs", nil)
	req.Header.Set("x-api-key", cfg.apiKey)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var job struct{ ID, Status string }
	json.NewDecoder(res.Body).Decode(&job)
	res.Body.Close()

	if status, _ := get(t, ts.URL+"/v1/jobs/"+job.ID+"/result", cfg.apiKey); status != http.StatusConflict {
		t.Fatalf("result before the delay: status %d, want 409", status)
	}
	now = now.Add(2 * time.Hour)
	if status, _ := get(t, ts.URL+"/v1/jobs/"+job.ID+"/result", cfg.apiKey); status != http.StatusOK {
		t.Fatalf("result after the delay: status %d, want 200", status)
	}
}

func TestRequestWithoutCredentialsIsRefused(t *testing.T) {
	_, ts := newTestServer(t, defaultConfig())
	if status, _ := get(t, ts.URL+"/v1/customers/cus_1", ""); status != http.StatusUnauthorized {
		t.Fatalf("status %d, want 401", status)
	}
}

func TestUnknownVersionIsNamed(t *testing.T) {
	cfg := defaultConfig()
	_, ts := newTestServer(t, cfg)
	status, body := get(t, ts.URL+"/v2/orders/ord_7", cfg.apiKey)
	if status != http.StatusNotFound || !strings.Contains(string(body), "v2") {
		t.Fatalf("status %d body %s, want 404 naming v2", status, body)
	}
}

func TestJobAnswersMatchSeed(t *testing.T) {
	for id, want := range seedAnswers() {
		got := jobAnswer(t, id)
		if got != want {
			t.Errorf("job %s: file says %q, seed says %q", id, got, want)
		}
	}
}
