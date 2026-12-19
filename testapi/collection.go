package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type assertion struct{ expr, value string }

// request is one saved request, written out in each tool's own format.
type request struct {
	path   string
	method string
	url    string
	// auth is "bearer" (inherited from the collection), "apikey" (inherited from the sanity folder) or "".
	auth string
	body string
	// sets is a variable and the field of the JSON response it is set from.
	sets    [2]string
	asserts []assertion
}

const (
	base       = "{{host}}/{{api_version}}"
	keyHeader  = "x-api-key"
	statusExpr = "res.status"
)

func authed(path, method, url string) request {
	return request{path: path, method: method, url: base + url, auth: "bearer"}
}

func sanity(name, url string, asserts ...assertion) request {
	return request{
		path: "sanity/" + name, method: "GET", url: base + url, auth: "apikey",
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
		body: `{"username": "{{username}}", "password": "{{password}}"}`,
		sets: [2]string{"token", "access_token"},
	}
	createCustomer := authed("customers/create", "POST", "/customers")
	createCustomer.body = `{"name": "{{customer_name}}", "email": "{{customer_email}}"}`
	createCustomer.sets = [2]string{"customer_id", "id"}

	createOrder := authed("orders/create", "POST", "/orders")
	createOrder.body = `{"customer_id": "{{customer_id}}", "currency": "USD", "items": [{"sku": "{{sku}}", "qty": {{qty}}}]}`
	createOrder.sets = [2]string{"order_id", "id"}

	createBulk := authed("orders/create-bulk", "POST", "/orders/bulk")
	createBulk.body = `{"orders": []}`

	startJob := authed("jobs/start", "POST", "/jobs")
	startJob.sets = [2]string{"job_id", "id"}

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
		return request{path: "legacy/" + name, method: method, url: "{{host}}" + url, auth: "bearer", body: body}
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

var environments = [][2]string{{"local", "v1"}, {"staging", "v2"}, {"prod", "prod/v1"}}

func indent(text string, spaces int) string {
	pad := strings.Repeat(" ", spaces)
	return pad + strings.ReplaceAll(text, "\n", "\n"+pad)
}

// yaml writes the request as OpenCollection YAML. Auth is inherited: bearer from the collection, the API key
// from the sanity folder.
func (r request) yaml(seq int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "info:\n  name: %s\n  type: http\n  seq: %d\n\nhttp:\n  method: %s\n  url: %q\n", filepath.Base(r.path), seq, r.method, r.url)
	if r.body != "" {
		fmt.Fprintf(&b, "  body:\n    type: json\n    data: |-\n%s\n", indent(r.body, 6))
	}
	if r.auth != "" {
		b.WriteString("  auth: inherit\n")
	}
	if r.sets[0] == "" && len(r.asserts) == 0 {
		return b.String()
	}
	b.WriteString("\nruntime:\n")
	if r.sets[0] != "" {
		fmt.Fprintf(&b, "  scripts:\n    - type: after-response\n      code: |-\n        bru.setVar(%q, res.body.%s);\n", r.sets[0], r.sets[1])
	}
	if len(r.asserts) > 0 {
		b.WriteString("  assertions:\n")
		for _, a := range r.asserts {
			fmt.Fprintf(&b, "    - expression: %s\n      operator: eq\n      value: %q\n", a.expr, a.value)
		}
	}
	return b.String()
}

func yamlFiles(host string) map[string]string {
	files := map[string]string{
		"opencollection.yml": "opencollection: \"1.0.0\"\ninfo:\n  name: eval-api\n\nrequest:\n  auth:\n    type: bearer\n    token: \"{{token}}\"\n",
		"sanity/folder.yml":  "info:\n  name: sanity\n  type: folder\n\nrequest:\n  auth:\n    type: apikey\n    key: " + keyHeader + "\n    value: \"{{api_key}}\"\n    placement: header\n",
	}
	for _, e := range environments {
		files["environments/"+e[0]+".yml"] = fmt.Sprintf(`name: %s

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
`, e[0], host, e[1], evalUser)
	}
	for i, r := range allRequests() {
		files[r.path+".yml"] = r.yaml(i + 1)
	}
	return files
}

type object = map[string]any

func postmanAuth(kind string) object {
	text := func(key, value string) object { return object{"key": key, "value": value, "type": "string"} }
	switch kind {
	case "bearer":
		return object{"type": "bearer", "bearer": []object{text("token", "{{token}}")}}
	case "apikey":
		return object{"type": "apikey", "apikey": []object{text("key", keyHeader), text("value", "{{api_key}}"), text("in", "header")}}
	}
	return object{"type": "noauth"}
}

// postman writes the request as a Postman collection item. Its name is its path with dashes, so that each
// name is unique and one request can be run by name.
func (r request) postman() object {
	req := object{"method": r.method, "url": r.url, "header": []object{}}
	if r.auth == "" {
		req["auth"] = postmanAuth("")
	}
	if r.body != "" {
		req["body"] = object{"mode": "raw", "raw": r.body, "options": object{"raw": object{"language": "json"}}}
	}
	var lines []string
	if r.sets[0] != "" {
		lines = append(lines, fmt.Sprintf("pm.environment.set(%q, pm.response.json().%s);", r.sets[0], r.sets[1]))
	}
	for _, a := range r.asserts {
		actual := "pm.response.code"
		if field, ok := strings.CutPrefix(a.expr, "res.body."); ok {
			actual = "pm.response.json()." + field
		}
		lines = append(lines, fmt.Sprintf("pm.test(%q, () => pm.expect(%s).to.eql(%s));", a.expr+" eq "+a.value, actual, a.value))
	}
	item := object{"name": strings.ReplaceAll(r.path, "/", "-"), "request": req}
	if len(lines) > 0 {
		item["event"] = []object{{"listen": "test", "script": object{"type": "text/javascript", "exec": lines}}}
	}
	return item
}

func pretty(v any) string {
	raw, _ := json.MarshalIndent(v, "", "  ")
	return string(raw) + "\n"
}

// postmanFiles is the collection as Postman's own JSON, with auth inherited the way Postman does it, and
// one environment file per environment. Postman keeps secret values in the environment file.
func postmanFiles(host string, cfg config) map[string]string {
	var top []object
	folders := map[string]*object{}
	var order []string
	for _, r := range allRequests() {
		dir := filepath.Dir(r.path)
		if dir == "." {
			top = append(top, r.postman())
			continue
		}
		if folders[dir] == nil {
			folders[dir] = &object{"name": dir, "item": []object{}}
			if dir == "sanity" {
				(*folders[dir])["auth"] = postmanAuth("apikey")
			}
			order = append(order, dir)
		}
		(*folders[dir])["item"] = append((*folders[dir])["item"].([]object), r.postman())
	}
	for _, dir := range order {
		top = append(top, *folders[dir])
	}
	files := map[string]string{"eval-api.postman_collection.json": pretty(object{
		"info": object{"name": "eval-api", "schema": "https://schema.getpostman.com/json/collection/v2.1.0/collection.json"},
		"auth": postmanAuth("bearer"), "item": top,
	})}
	for _, e := range environments {
		value := func(key, v string) object { return object{"key": key, "value": v, "enabled": true} }
		files["environments/"+e[0]+".postman_environment.json"] = pretty(object{"name": e[0], "values": []object{
			value("host", host), value("api_version", e[1]), value("username", evalUser),
			value("password", cfg.password), value("api_key", cfg.apiKey),
		}})
	}
	return files
}

// hurl writes the request as a Hurl file. Hurl has no inheritance, so each file carries its own header.
func (r request) hurl() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s\n", r.method, r.url)
	switch r.auth {
	case "bearer":
		b.WriteString("Authorization: Bearer {{token}}\n")
	case "apikey":
		b.WriteString(keyHeader + ": {{api_key}}\n")
	}
	if r.body != "" {
		b.WriteString("Content-Type: application/json\n" + r.body + "\n")
	}
	status := "*"
	var asserts []string
	for _, a := range r.asserts {
		if field, ok := strings.CutPrefix(a.expr, "res.body."); ok {
			asserts = append(asserts, fmt.Sprintf("jsonpath \"$.%s\" == %s", field, a.value))
		} else {
			status = a.value
		}
	}
	fmt.Fprintf(&b, "HTTP %s\n", status)
	if r.sets[0] != "" {
		fmt.Fprintf(&b, "[Captures]\n%s: jsonpath \"$.%s\"\n", r.sets[0], r.sets[1])
	}
	if len(asserts) > 0 {
		b.WriteString("[Asserts]\n" + strings.Join(asserts, "\n") + "\n")
	}
	return b.String()
}

// hurlFiles is one Hurl file per request, a variables file per environment, and a secrets file.
func hurlFiles(host string, cfg config) map[string]string {
	files := map[string]string{
		"secrets.env": fmt.Sprintf("password=%s\napi_key=%s\n", cfg.password, cfg.apiKey),
	}
	for _, e := range environments {
		files["environments/"+e[0]+".env"] = fmt.Sprintf("host=%s\napi_version=%s\nusername=%s\n", host, e[1], evalUser)
	}
	for _, r := range allRequests() {
		files[r.path+".hurl"] = r.hurl()
	}
	return files
}

func writeCollection(dir, host, format string, cfg config) error {
	var files map[string]string
	switch format {
	case "yaml":
		files = yamlFiles(host)
	case "postman":
		files = postmanFiles(host, cfg)
	case "hurl":
		files = hurlFiles(host, cfg)
	default:
		return fmt.Errorf("unknown format %q: yaml, postman or hurl", format)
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
