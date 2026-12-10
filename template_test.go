package helheim

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// copyTemplate copies templates/<name> into a temp dir, where it is a module of its own, as it is in a
// product.
func copyTemplate(t *testing.T, name string) string {
	t.Helper()
	dst := t.TempDir()
	if err := os.CopyFS(dst, os.DirFS(filepath.Join("templates", name))); err != nil {
		t.Fatalf("templates/%s: %v", name, err)
	}
	return dst
}

func toolIn(t *testing.T, dir, tool string, args ...string) string {
	t.Helper()
	cmd := exec.Command(tool, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOWORK=off")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %s in the template: %v\n%s", tool, strings.Join(args, " "), err, out)
	}
	return string(out)
}

func goIn(t *testing.T, dir string, args ...string) string { return toolIn(t, dir, "go", args...) }

// needModules downloads the template's modules, and skips the test when the module proxy can't be
// reached, unless YGG_REQUIRE_TEMPLATES is set (a CI that must not skip). It is the one place these
// tests need the network, and only on a machine that has not built the template before.
func needModules(t *testing.T, dir string) {
	t.Helper()
	cmd := exec.Command("go", "mod", "download")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		if os.Getenv("YGG_REQUIRE_TEMPLATES") != "" {
			t.Fatalf("go mod download: %v\n%s", err, out)
		}
		t.Skipf("the template's modules can't be downloaded (set YGG_REQUIRE_TEMPLATES to fail instead): %v", err)
	}
}

func TestTheAPITemplateBuildsAndPassesItsOwnChecks(t *testing.T) {
	dir := copyTemplate(t, "api")
	needModules(t, dir)
	if out := toolIn(t, dir, "gofmt", "-l", "."); out != "" {
		t.Errorf("not gofmt-clean:\n%s", out)
	}
	goIn(t, dir, "vet", "./...")
	goIn(t, dir, "vet", "-tags", "integration", "./...")
	goIn(t, dir, "test", "-race", "-count=1", "./...")
}

func TestATemplateCarriesWhatARepoOfTheFactoryNeeds(t *testing.T) {
	dir := copyTemplate(t, "api")
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("the template lacks %s: %v", name, err)
		}
		return string(b)
	}
	if lic := read("LICENSE"); !strings.HasPrefix(lic, "MIT License") {
		t.Errorf("LICENSE starts %q; a product may use a template under its own licence only if it is MIT", lic[:20])
	}
	if n := strings.Count(read("AGENTS.md"), "\n"); n > 100 {
		t.Errorf("AGENTS.md is %d lines; a short file that points into docs, about 100 lines (spec §4.2)", n)
	}
	for _, name := range []string{"init.sh", "openapi.yaml", ".golangci.yml", ".gitignore"} {
		read(name)
	}
	// The devcontainer.json is for people's editors. The factory never reads it, and it must stay one a
	// person can open without running anything of the repo's.
	var dc map[string]any
	if err := json.Unmarshal([]byte(read(".devcontainer/devcontainer.json")), &dc); err != nil {
		t.Fatalf(".devcontainer/devcontainer.json: %v", err)
	}
	for _, key := range []string{"initializeCommand", "onCreateCommand", "updateContentCommand", "postCreateCommand", "postStartCommand",
		"postAttachCommand", "mounts", "runArgs", "privileged", "capAdd", "securityOpt", "dockerComposeFile", "build", "features", "containerEnv", "remoteEnv", "forwardPorts"} {
		if _, bad := dc[key]; bad {
			t.Errorf(".devcontainer/devcontainer.json sets %s, which runs or widens something when a person opens the repo", key)
		}
	}
}

// freePort asks the kernel for a port nobody holds, and gives it back at once.
func freePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
}

// startRunSh starts the template copy's run.sh in a process group of its own, with env added to a
// clean environment (no PORT unless env sets it). TMPDIR is a folder of the test, so the script's
// temporary folder goes away with it.
func startRunSh(t *testing.T, dir string, env ...string) (*exec.Cmd, *bytes.Buffer) {
	t.Helper()
	var out bytes.Buffer
	cmd := exec.Command("./run.sh")
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "TMPDIR=" + t.TempDir(), "GOWORK=off"}
	for _, kv := range []string{"GOMODCACHE", "GOCACHE", "GOPATH", "GOFLAGS"} {
		if v := os.Getenv(kv); v != "" {
			cmd.Env = append(cmd.Env, kv+"="+v)
		}
	}
	cmd.Env = append(cmd.Env, env...)
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatalf("run.sh does not start: %v", err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
	})
	return cmd, &out
}

// leafFiles lists the files under dir, to see that a run leaves the leaf as it was.
func leafFiles(t *testing.T, dir string) []string {
	t.Helper()
	var names []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			names = append(names, p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return names
}

// RR-23: the template ships a run.sh that builds the leaf and starts it on PORT.
func TestRunScriptStarts(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		if os.Getenv("YGG_REQUIRE_TEMPLATES") != "" {
			t.Fatalf("no go toolchain: %v", err)
		}
		t.Skip("no go toolchain (set YGG_REQUIRE_TEMPLATES to fail instead)")
	}
	dir := copyTemplate(t, "api")
	needModules(t, dir)
	if fi, err := os.Stat(filepath.Join(dir, "run.sh")); err != nil || fi.Mode()&0o111 == 0 {
		t.Fatalf("the template needs an executable run.sh: %v", err)
	}
	before := leafFiles(t, dir)
	port := freePort(t)
	cmd, out := startRunSh(t, dir, "PORT="+port)
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	deadline := time.Now().Add(60 * time.Second)
	for {
		if c, err := net.DialTimeout("tcp", "127.0.0.1:"+port, time.Second); err == nil {
			_ = c.Close()
			break
		}
		select {
		case err := <-exited:
			t.Fatalf("run.sh stopped before the port answered: %v\n%s", err, out)
		case <-time.After(200 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatalf("port %s did not answer within 60 s\n%s", port, out)
		}
	}
	resp, err := http.Get("http://127.0.0.1:" + port + "/")
	if err == nil {
		_ = resp.Body.Close()
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
	select {
	case <-exited:
	case <-time.After(15 * time.Second):
		t.Errorf("run.sh did not stop on SIGTERM")
	}
	if after := leafFiles(t, dir); !slices.Equal(before, after) {
		t.Errorf("run.sh changed the files of the leaf:\nbefore %v\nafter  %v", before, after)
	}
}

func TestRunScriptFailsWithoutPort(t *testing.T) {
	dir := copyTemplate(t, "api")
	cmd, out := startRunSh(t, dir)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatalf("run.sh exited 0 with PORT unset\n%s", out)
		}
		if !strings.Contains(out.String(), "PORT") {
			t.Errorf("the message does not name PORT:\n%s", out)
		}
	case <-time.After(30 * time.Second):
		t.Fatalf("run.sh did not stop with PORT unset\n%s", out)
	}
}

// The template's contract names every path as the API serves it and the browser asks for it, under /api (change
// 2026-12-10-api-seam): the web leaf forwards /api/... to the API with the path unchanged.
func TestTheTemplatesContractNamesEveryPathUnderTheAPIPrefix(t *testing.T) {
	b, err := os.ReadFile("templates/api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	inPaths, n := false, 0
	for _, line := range strings.Split(string(b), "\n") {
		switch {
		case line == "paths:":
			inPaths = true
		case inPaths && line != "" && !strings.HasPrefix(line, " "):
			inPaths = false
		case inPaths && strings.HasPrefix(line, "  /"):
			n++
			if !strings.HasPrefix(line, "  /api/") {
				t.Errorf("the contract's path %s is not under /api/", strings.TrimSpace(line))
			}
		}
	}
	if n == 0 {
		t.Error("the template's contract has no path")
	}
}
