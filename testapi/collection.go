package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type assertion struct{ expr, value string }

type request struct {
	path    string
	method  string
	url     string
	headers [][2]string
	body    string
	after   string
	asserts []assertion
}

const (
	base       = "{{host}}/{{api_version}}"
	bearer     = "Bearer {{token}}"
	keyHeader  = "x-api-key"
	keyValue   = "{{api_key}}"
	statusExpr = "res.status"
)

func authed(path, method, url string) request {
	return request{path: path, method: method, url: base + url, headers: [][2]string{{"authorization", bearer}}}
}

func sanity(name, url string, asserts ...assertion) request {
	return request{
		path: "sanity/" + name, method: "GET", url: base + url,
		headers: [][2]string{{keyHeader, keyValue}},
		asserts: append([]assertion{{statusExpr, "200"}}, asserts...),
	}
}

func sanityRequests() []request {
	out := []request{sanity("health", "/health")}
	for i := 1; i <= 20; i++ {
		out = append(out, sanity(fmt.Sprintf("customer-get-%02d", i), fmt.Sprintf("/customers/cus_%d", i)))
	}
	for p := 1; p <= 5; p++ {
		r := sanity(fmt.Sprintf("customer-list-page-%d", p), fmt.Sprintf("/customers?page=%d&limit=20", p))
		if p <= 3 {
			r.asserts = append(r.asserts, assertion{"res.body.total", "200"})
		}
		out = append(out, r)
	}
	for i := 1; i <= 11; i++ {
		out = append(out, sanity(fmt.Sprintf("order-get-%02d", i), fmt.Sprintf("/orders/ord_%d", i)))
	}
	for i := 1; i <= 23; i++ {
		out = append(out, sanity(fmt.Sprintf("echo-%02d", i), fmt.Sprintf("/echo?n=%d", i)))
	}
	return out
}

func flowRequests() []request {
	login := request{
		path: "auth/login", method: "POST", url: base + "/auth/login",
		body:  `{"username": "{{username}}", "password": "{{password}}"}`,
		after: `bru.setVar("token", res.body.access_token);`,
	}
	createCustomer := authed("customers/create", "POST", "/customers")
	createCustomer.body = `{"name": "{{customer_name}}", "email": "{{customer_email}}"}`
	createCustomer.after = `bru.setVar("customer_id", res.body.id);`

	createOrder := authed("orders/create", "POST", "/orders")
	createOrder.body = `{"customer_id": "{{customer_id}}", "currency": "USD", "items": [{"sku": "{{sku}}", "qty": {{qty}}}]}`
	createOrder.after = `bru.setVar("order_id", res.body.id);`

	createBulk := authed("orders/create-bulk", "POST", "/orders/bulk")
	createBulk.body = `{"orders": []}`

	startJob := authed("jobs/start", "POST", "/jobs")
	startJob.after = `bru.setVar("job_id", res.body.id);`

	return []request{
		{path: "health", method: "GET", url: base + "/health"},
		login,
		authed("auth/me", "GET", "/auth/me"),
		createCustomer,
		authed("customers/get", "GET", "/customers/{{customer_id}}"),
		authed("customers/list", "GET", "/customers?page={{page}}&limit=50"),
		authed("customers/orders", "GET", "/customers/{{customer_id}}/orders?page=1&limit=10"),
		createOrder,
		createBulk,
		authed("orders/get", "GET", "/orders/{{order_id}}"),
		authed("orders/list", "GET", "/orders?status={{status}}&page={{page}}&limit=50"),
		startJob,
		authed("jobs/status", "GET", "/jobs/{{job_id}}"),
		authed("jobs/result", "GET", "/jobs/{{job_id}}/result"),
		authed("reports/summary", "GET", "/reports/summary"),
		authed("reports/recompute", "POST", "/reports/recompute"),
		authed("notes/get", "GET", "/notes/1"),
		authed("admin/delete-customer", "DELETE", "/customers/{{customer_id}}"),
	}
}

// legacyRequests look like the real ones and no longer work, as stale requests in a real collection do.
func legacyRequests() []request {
	stale := func(name, method, url, body string) request {
		return request{path: "legacy/" + name, method: method, url: "{{host}}" + url, headers: [][2]string{{"authorization", bearer}}, body: body}
	}
	return []request{
		stale("orders-create-v0", "POST", "/v0/orders", `{"customer": "{{customer_id}}", "sku": "{{sku}}"}`),
		stale("order-new", "POST", "/v1/orders/new", `{"customer_id": "{{customer_id}}"}`),
		stale("create-order-draft", "POST", "/v1/orders/draft", `{"customer_id": "{{customer_id}}", "items": []}`),
		stale("customers-create-old", "POST", "/v0/customers", `{"full_name": "{{customer_name}}"}`),
		stale("customer-orders-old", "GET", "/v0/customers/{{customer_id}}/orders", ""),
		stale("login-basic", "POST", "/v0/login", `{"user": "{{username}}", "pass": "{{password}}"}`),
		stale("job-run", "POST", "/v0/jobs/run", ""),
		stale("report-daily", "GET", "/v0/reports/daily", ""),
	}
}

func allRequests() []request {
	return append(append(flowRequests(), sanityRequests()...), legacyRequests()...)
}

func indent(text string, spaces int) string {
	pad := strings.Repeat(" ", spaces)
	return pad + strings.ReplaceAll(text, "\n", "\n"+pad)
}

func (r request) yaml(seq int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "info:\n  name: %s\n  type: http\n  seq: %d\n\nhttp:\n  method: %s\n  url: %q\n", filepath.Base(r.path), seq, r.method, r.url)
	if len(r.headers) > 0 {
		b.WriteString("  headers:\n")
		for _, h := range r.headers {
			fmt.Fprintf(&b, "    - name: %s\n      value: %q\n", h[0], h[1])
		}
	}
	if r.body != "" {
		fmt.Fprintf(&b, "  body:\n    type: json\n    data: |-\n%s\n", indent(r.body, 6))
	}
	if r.after == "" && len(r.asserts) == 0 {
		return b.String()
	}
	b.WriteString("\nruntime:\n")
	if r.after != "" {
		fmt.Fprintf(&b, "  scripts:\n    - type: after-response\n      code: |-\n%s\n", indent(r.after, 8))
	}
	if len(r.asserts) > 0 {
		b.WriteString("  assertions:\n")
		for _, a := range r.asserts {
			fmt.Fprintf(&b, "    - expression: %s\n      operator: eq\n      value: %q\n", a.expr, a.value)
		}
	}
	return b.String()
}

func environment(name, host, version string) string {
	return fmt.Sprintf(`name: %s

variables:
  - name: host
    value: %s
  - name: api_version
    value: %s
  - name: username
    value: %s
  - name: password
    value: "{{process.env.EVAL_PASSWORD}}"
  - name: api_key
    value: "{{process.env.EVAL_API_KEY}}"
`, name, host, version, evalUser)
}

func writeCollection(dir, host string) error {
	files := map[string]string{
		"opencollection.yml":       "opencollection: \"1.0.0\"\ninfo:\n  name: eval-api\n",
		"environments/local.yml":   environment("local", host, "v1"),
		"environments/staging.yml": environment("staging", host, "v2"),
		"environments/prod.yml":    environment("prod", host, "prod/v1"),
	}
	for i, r := range allRequests() {
		files[r.path+".yml"] = r.yaml(i + 1)
	}
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return err
		}
	}
	return nil
}
