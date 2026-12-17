package helheim

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
)

// accept-api.sh is the acceptance check of a Go API leaf (change 2026-12-17-go-only-accept, spec §9.5): in the snapshot
// of a project it builds the API leaf, starts it with the names of the runtime, and calls every operation of the leaf's
// openapi.yaml on the API's own port. The reader of the contract and the caller is ygg-probe, which the image builds
// from devcontainer/checks/lib/probe. These tests run the script on small snapshots, with the real go, the real
// ygg-probe and the real converter; the services are listeners the test opens.

func TestThePackDefinesAcceptOnAnAcceptanceStack(t *testing.T) {
	p, err := schema.LoadPack(".")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(p.Checks["accept"], ","); got != "/opt/ygg/checks/accept-api.sh" {
		t.Errorf("accept = %q, want /opt/ygg/checks/accept-api.sh", got)
	}
	for _, c := range p.Leaf.Checks {
		if c == "accept" {
			t.Error("accept is a rung of leaf.checks; a pointer move runs it on the acceptance stack, no loop does")
		}
	}
	// The acceptance stack is the same image: the same build context, under the acceptance name.
	if a := p.Sandbox.Acceptance; a == nil || a.Build != p.Sandbox.Build || a.Target != p.Sandbox.Target || a.Stack != "" {
		t.Fatalf("sandbox.acceptance = %+v; accept runs on the same build as the ladder", a)
	}
	ref, err := p.StackRef(".")
	if err != nil {
		t.Fatal(err)
	}
	acc, err := p.AcceptanceRef(".")
	if err != nil || acc != strings.Replace(ref, "helheim-go:", "helheim-go-acceptance:", 1) {
		t.Errorf("AcceptanceRef() = %q, %v; want the stack's image under the acceptance name", acc, err)
	}
}

func TestTheStackImageBuildsTheProbe(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("devcontainer", "Containerfile"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "/usr/local/bin/ygg-probe") {
		t.Error("the Containerfile does not build ygg-probe into /usr/local/bin, where the agent cannot write")
	}
}

var (
	probeOnce sync.Once
	probeBin  string
	probeErr  error
)

// probeTool builds ygg-probe once, as the Containerfile does, and returns the folder that holds it.
func probeTool(t *testing.T) string {
	t.Helper()
	probeOnce.Do(func() {
		probeBin, probeErr = os.MkdirTemp("", "ygg-probe")
		if probeErr != nil {
			return
		}
		src, _ := filepath.Abs(filepath.Join("devcontainer", "checks", "lib", "probe"))
		cmd := exec.Command("go", "build", "-o", filepath.Join(probeBin, "ygg-probe"), ".")
		cmd.Dir = src
		cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=readonly")
		if out, err := cmd.CombinedOutput(); err != nil {
			probeErr = &buildError{err, string(out)}
		}
	})
	if probeErr != nil {
		if os.Getenv("YGG_REQUIRE_TEMPLATES") != "" {
			t.Fatal(probeErr)
		}
		t.Skipf("ygg-probe can't be built (set YGG_REQUIRE_TEMPLATES to fail instead): %v", probeErr)
	}
	return probeBin
}

const thingsContract = `openapi: 3.1.0
info: {title: Example Studio API, version: 0.1.0}
paths:
  /api/healthz:
    get:
      operationId: getHealth
      responses: {"200": {description: ok}}
  /api/things:
    get:
      operationId: listThings
      responses: {"200": {description: ok}}
  /api/things/{thingId}:
    get:
      operationId: getThing
      responses: {"200": {description: ok}, "404": {description: no such thing}}
`

// apiMain is an API with a route for each path in routes (a path with a {variable} matches any value) and a 404 for
// every other path, listening on PORT.
func apiMain(routes ...string) string {
	var cases strings.Builder
	for _, r := range routes {
		cases.WriteString("\tmux.HandleFunc(\"GET " + r + "\", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) })\n")
	}
	return `package main

import (
	"net/http"
	"os"
)

func main() {
	mux := http.NewServeMux()
` + cases.String() + `	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { http.NotFound(w, nil) })
	if err := http.ListenAndServe("127.0.0.1:"+os.Getenv("PORT"), mux); err != nil {
		panic(err)
	}
}
`
}

// snapshot is a project's snapshot as the acceptance sandbox holds it: the API leaf at repos/api, listed in .gitmodules,
// and a web leaf beside it that is no concern of this check.
func snapshot(t *testing.T, contract, main string) string {
	t.Helper()
	files := map[string]string{
		".gitmodules":            "[submodule \"repos/api\"]\n\tpath = repos/api\n\turl = https://example.invalid/api.git\n[submodule \"repos/web\"]\n\tpath = repos/web\n\turl = https://example.invalid/web.git\n",
		"repos/web/package.json": "{}\n",
	}
	if contract != "" {
		files["repos/api/openapi.yaml"] = contract
	}
	if main != "" {
		files["repos/api/go.mod"] = "module example.com/api\n\ngo 1.26\n"
		files["repos/api/cmd/api/main.go"] = main
	}
	return leaf(t, files)
}

// acceptEnv is what the script needs beside its tools: services that answer, a free port for the API and a short wait.
func acceptEnv(t *testing.T, extra ...string) (bin string, env []string) {
	t.Helper()
	bin = probeTool(t)
	converterWrapper(t, bin)
	env, _, _ = servicesOn(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := portOf(ln)
	ln.Close()
	return bin, append(append(env, "YGG_API_PORT="+port, "YGG_ACCEPT_WAIT=5"), extra...)
}

func TestAcceptPassesAnAPIThatAnswersEveryOperationOfItsContract(t *testing.T) {
	bin, env := acceptEnv(t)
	dir := snapshot(t, thingsContract, apiMain("/api/healthz", "/api/things", "/api/things/{thingId}"))
	code, out, r := typed(t, dir, bin, "accept-api.sh", env...)
	if code != 0 || r == nil || !r.Passed || r.Check != "accept" {
		t.Fatalf("exit %d, result %+v\n%s", code, r, out)
	}
	if !strings.Contains(out, "3 operations") {
		t.Errorf("the output does not say how many operations answered:\n%s", out)
	}
}

func TestAcceptFailsOnceForEachOperationThatHasNoRoute(t *testing.T) {
	bin, env := acceptEnv(t)
	dir := snapshot(t, thingsContract, apiMain("/api/healthz", "/api/things/{thingId}")) // no GET /api/things
	code, out, r := typed(t, dir, bin, "accept-api.sh", env...)
	if code == 0 || r == nil || r.Passed {
		t.Fatalf("exit %d, result %+v\n%s", code, r, out)
	}
	if len(r.Failures) != 1 || !strings.Contains(r.Failures[0].Message, "GET /api/things") || !strings.Contains(r.Failures[0].Message, "no route") {
		t.Errorf("failures %+v; want one that names GET /api/things and says the API has no route for it", r.Failures)
	}
}

func TestAcceptCallsOnlyTheOperationsOfTheRunSoFar(t *testing.T) {
	bin, env := acceptEnv(t, "YGG_OPERATIONS=getHealth")
	dir := snapshot(t, thingsContract, apiMain("/api/healthz")) // the other two are not built yet
	code, out, r := typed(t, dir, bin, "accept-api.sh", env...)
	if code != 0 || r == nil || !r.Passed {
		t.Fatalf("exit %d, result %+v\n%s", code, r, out)
	}
	if !strings.Contains(out, "not built yet") {
		t.Errorf("the output does not name the operations that were not called:\n%s", out)
	}
	// An id the contract lacks is a failure: the run built something the contract does not declare.
	bin, env = acceptEnv(t, "YGG_OPERATIONS=getHealth,noSuchOperation")
	if code, out, r = typed(t, dir, bin, "accept-api.sh", env...); code == 0 || r == nil || r.Passed || !strings.Contains(out, "noSuchOperation") {
		t.Errorf("an operation id the contract lacks: exit %d, result %+v\n%s", code, r, out)
	}
}

func TestAcceptFailsClosed(t *testing.T) {
	tests := []struct {
		name     string
		contract string
		main     string
		listed   bool // false: the snapshot has no .gitmodules
		env      []string
		want     string
	}{
		{"no .gitmodules", thingsContract, apiMain("/api/healthz"), false, nil, "no .gitmodules"},
		{"no listed leaf holds an openapi.yaml", "", apiMain("/api/healthz"), true, nil, "no API leaf"},
		{"a contract with no operation", "openapi: 3.1.0\ninfo: {title: A, version: 0.1.0}\npaths: {}\n", apiMain(), true, nil, "no operation"},
		{"an API that never listens", thingsContract, "package main\n\nfunc main() { select {} }\n", true, []string{"YGG_ACCEPT_WAIT=2"}, "did not answer"},
		{"an API that does not build", thingsContract, "package main\n\nfunc main() { missing() }\n", true, nil, "build"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			bin, env := acceptEnv(t, tc.env...)
			dir := snapshot(t, tc.contract, tc.main)
			if !tc.listed {
				if err := os.Remove(filepath.Join(dir, ".gitmodules")); err != nil {
					t.Fatal(err)
				}
			}
			code, out, r := typed(t, dir, bin, "accept-api.sh", env...)
			if code == 0 || r == nil || r.Passed || len(r.Failures) == 0 {
				t.Fatalf("exit %d, result %+v; a check that checked nothing must not pass\n%s", code, r, out)
			}
			if !strings.Contains(out+r.Failures[0].Message, tc.want) {
				t.Errorf("neither the output nor the failure %q says %q\n%s", r.Failures[0].Message, tc.want, out)
			}
		})
	}
}

func TestAcceptSaysWhichServiceDidNotAnswer(t *testing.T) {
	bin, env := acceptEnv(t, "YGG_DB_PORT=1", "YGG_ACCEPT_WAIT=2") // the later variable wins
	dir := snapshot(t, thingsContract, apiMain("/api/healthz", "/api/things", "/api/things/{thingId}"))
	code, out, r := typed(t, dir, bin, "accept-api.sh", env...)
	if code == 0 || r == nil || len(r.Failures) != 1 || r.Failures[0].Kind != "service" || !strings.Contains(r.Failures[0].Message, "postgres") {
		t.Errorf("exit %d, result %+v; want one failure of the kind service that names postgres\n%s", code, r, out)
	}
}
