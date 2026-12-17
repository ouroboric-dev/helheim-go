// Command ygg-probe is the caller of accept-api.sh, the acceptance check of a Go API leaf (change
// 2026-12-17-go-only-accept, spec §9.5). The image builds it from this folder, with the hash of its one dependency in
// go.sum, into /usr/local/bin where the agent cannot write.
//
//	ygg-probe -spec openapi.yaml -base http://127.0.0.1:8080 [-operations ids]
//
// Every operation of the contract is called on the API's own port with no session, a placeholder ("ygg-probe") for each
// path variable and an empty JSON object as the body of an operation that takes JSON, and no redirect is followed. The
// answer must be one the contract declares for the operation, and not the answer of a path with no route. It is the
// probe of midgard-react's acceptance run, without the web server in between: the same rules, one port nearer.
//
// -operations, in a run with a binding contract (change 2026-12-12-binding-contract-and-scenarios), is the list of the
// operations built so far, by operationId, separated by commas or spaces: only those are called, the others are named
// as not built yet, and an id the contract lacks is a problem. Without it, or with an empty one, every operation counts.
//
// It prints a line "probe: ..." for each problem and exits 1; it exits 0 when every operation passes, 2 on a wrong use
// and 3 when it cannot read the contract.
package main

import (
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

const (
	maxContract = 4 << 20
	control     = "/api/ygg-probe-no-route"
)

var (
	methods  = []string{"get", "put", "post", "delete", "patch", "head", "options"}
	pathVars = regexp.MustCompile(`\{[^{}]+\}`)
	// Answers that the probe's own request explains (no session, a placeholder value, an empty body), so a contract that
	// leaves one out is not failed for it: the probe checks that the route is there, not that the contract is complete.
	// A route the API does not have is still caught whatever its status, by the control.
	excused = map[int]bool{400: true, 401: true, 403: true, 413: true, 415: true, 422: true, 429: true}
)

type operation struct {
	ID          string               `yaml:"operationId"`
	Responses   map[string]yaml.Node `yaml:"responses"`
	RequestBody struct {
		Content map[string]yaml.Node `yaml:"content"`
	} `yaml:"requestBody"`
}

type document struct {
	Paths map[string]map[string]yaml.Node `yaml:"paths"`
}

type answer struct {
	status int
	body   string
}

func main() {
	fs := flag.NewFlagSet("ygg-probe", flag.ExitOnError)
	spec := fs.String("spec", "openapi.yaml", "the OpenAPI document of the API")
	base := fs.String("base", "", "the API's address, such as http://127.0.0.1:8080")
	built := fs.String("operations", "", "the operations built so far, by operationId; empty for all")
	wait := fs.Duration("timeout", 10*time.Second, "how long one call may take")
	_ = fs.Parse(os.Args[1:])
	root, err := url.Parse(*base)
	if err != nil || root.Scheme == "" || root.Host == "" {
		fmt.Println("usage: ygg-probe -spec openapi.yaml -base http://127.0.0.1:8080 [-operations ids]")
		os.Exit(2)
	}
	doc, err := read(*spec)
	if err != nil {
		fmt.Printf("probe: the contract could not be read: %v\n", err)
		os.Exit(3)
	}
	client := &http.Client{Timeout: *wait, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	problems, summary := probe(doc, root, client, strings.FieldsFunc(*built, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' }))
	for _, p := range problems {
		fmt.Println("probe: " + p)
	}
	if len(problems) > 0 {
		os.Exit(1)
	}
	fmt.Println("probe: " + summary)
}

func read(path string) (document, error) {
	var doc document
	info, err := os.Lstat(path)
	if err != nil {
		return doc, err
	}
	if !info.Mode().IsRegular() {
		return doc, fmt.Errorf("%s is not a regular file", path)
	}
	if info.Size() > maxContract {
		return doc, fmt.Errorf("%s is over 4 MiB", path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return doc, err
	}
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return doc, fmt.Errorf("%s is not an OpenAPI document: %w", path, err)
	}
	return doc, nil
}

func call(client *http.Client, root *url.URL, method, path string, body bool) answer {
	target := root.JoinPath(path).String()
	var rd io.Reader
	if body {
		rd = strings.NewReader("{}")
	}
	req, err := http.NewRequest(strings.ToUpper(method), target, rd)
	if err != nil {
		return answer{0, err.Error()}
	}
	req.Header.Set("Accept", "application/json")
	if body {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := client.Do(req)
	if err != nil {
		return answer{0, err.Error()}
	}
	defer res.Body.Close()
	text, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	return answer{res.StatusCode, string(text)}
}

// declared reports whether the contract declares the status for the operation: by its code, its class (2XX) or default.
func declared(responses map[string]yaml.Node, status int) bool {
	s := strconv.Itoa(status)
	for k := range responses {
		if k == s || k == s[:1]+"XX" || k == "default" {
			return true
		}
	}
	return false
}

func probe(doc document, root *url.URL, client *http.Client, built []string) (problems []string, summary string) {
	only := map[string]bool{}
	for _, id := range built {
		only[id] = true
	}
	paths := make([]string, 0, len(doc.Paths))
	for p := range doc.Paths {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	type call_ struct {
		name   string
		method string
		path   string
		op     operation
	}
	var ops []call_
	ids := map[string]bool{}
	total := 0
	var later []string
	for _, p := range paths {
		for _, m := range methods {
			node, ok := doc.Paths[p][m]
			if !ok {
				continue
			}
			var op operation
			if err := node.Decode(&op); err != nil {
				problems = append(problems, fmt.Sprintf("%s %s: the operation could not be read: %v", strings.ToUpper(m), p, err))
				continue
			}
			total++
			name := strings.ToUpper(m) + " " + p
			if op.ID != "" {
				ids[op.ID] = true
			}
			if len(only) > 0 && !only[op.ID] {
				if op.ID != "" {
					later = append(later, op.ID)
				} else {
					later = append(later, name)
				}
				continue
			}
			ops = append(ops, call_{name, m, p, op})
		}
	}
	if total == 0 {
		return append(problems, "the contract declares no operation, so there is nothing to call"), ""
	}
	for _, id := range built {
		if !ids[id] {
			problems = append(problems, fmt.Sprintf("the run built %s, which is no operation of the API's contract", id))
		}
	}
	// The control: a path no API has. Its answer must be a 404, and an operation that gets the very same answer did not
	// reach a route of the API.
	none := call(client, root, "get", control, false)
	if none.status != 404 {
		return append(problems, fmt.Sprintf("a path with no route, GET %s, answered %d, not 404; the API must answer 404 to a path it has no route for", control, none.status)), ""
	}
	for _, c := range ops {
		if !strings.HasPrefix(c.path, "/api/") {
			problems = append(problems, fmt.Sprintf("%s: the path does not start with /api/, and the web leaf forwards only /api/ to the API, so a browser cannot reach it", c.name))
			continue
		}
		json := false
		for ct := range c.op.RequestBody.Content {
			json = json || strings.Contains(ct, "json")
		}
		got := call(client, root, c.method, pathVars.ReplaceAllString(c.path, "ygg-probe"), json)
		want := "nothing"
		if len(c.op.Responses) > 0 {
			keys := make([]string, 0, len(c.op.Responses))
			for k := range c.op.Responses {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			want = strings.Join(keys, ", ")
		}
		switch {
		case got.status == 0:
			problems = append(problems, fmt.Sprintf("%s: no answer (%s)", c.name, got.body))
		case got.status == none.status && got.body == none.body:
			problems = append(problems, fmt.Sprintf("%s: answered %d, the same answer as a path with no route; the API has no route for it (the contract declares %s)", c.name, got.status, want))
		case !declared(c.op.Responses, got.status) && !excused[got.status]:
			problems = append(problems, fmt.Sprintf("%s: answered %d; the contract declares %s", c.name, got.status, want))
		}
	}
	if len(only) > 0 {
		rest := ""
		if len(later) > 0 {
			verb := "were"
			if len(later) == 1 {
				verb = "was"
			}
			rest = fmt.Sprintf("; %d not built yet %s not called: %s", len(later), verb, strings.Join(later, ", "))
		}
		return problems, fmt.Sprintf("the %d built operations of the contract answered as it declares%s", len(ops), rest)
	}
	return problems, fmt.Sprintf("the %d operations of the contract answered as it declares", len(ops))
}
