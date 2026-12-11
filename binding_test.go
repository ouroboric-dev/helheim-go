package helheim

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A binding contract (change 2026-12-12-binding-contract-and-scenarios, CS-T05): in a run whose graph writes the API's
// whole contract before any code, Odin gives every check of the leaf the contract's hash in YGG_CONTRACT_SHA256 and the
// operations built so far (the done tasks' and the current task's) in YGG_OPERATIONS. With the hash, the static rung
// fails an openapi.yaml of other bytes with a policy failure; with the operations, the authorisation rung asks for a
// cross-tenant test only for those. Without either variable, both rungs are as they were: the other tests of this
// package run without them.

// bindingContract is the leaf's contract in these tests.
const bindingContract = "openapi: 3.1.0\ninfo: {title: API, version: 0.1.0}\npaths:\n  /api/version:\n    get:\n      operationId: getVersion\n      responses: {\"200\": {description: ok}}\n"

func sha(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// bindingLeaf is a clean Go leaf with the contract committed on main.
func bindingLeaf(t *testing.T) string {
	t.Helper()
	return repo(t, map[string]string{"go.mod": goMod, "a.go": "package t\n\nfunc A() int { return 1 }\n", "openapi.yaml": bindingContract})
}

func TestStaticHoldsTheLeafToABindingContractOnlyWhenTheRunGivesItsHash(t *testing.T) {
	// Without the hash the rung does not look at openapi.yaml: a changed one passes, as it always did.
	dir := bindingLeaf(t)
	put(t, dir, map[string]string{"openapi.yaml": bindingContract + "  /api/more:\n    get: {operationId: getMore}\n"})
	bin := stubs(t, "golangci-lint")
	if code, out := script(t, dir, bin, "go-static.sh"); code != 0 || strings.Contains(out, "binding") {
		t.Errorf("no hash, a changed contract: exit %d\n%s", code, out)
	}
	// An empty hash is no hash.
	if code, out := script(t, dir, stubs(t, "golangci-lint"), "go-static.sh", "YGG_CONTRACT_SHA256="); code != 0 || strings.Contains(out, "binding") {
		t.Errorf("an empty hash: exit %d\n%s", code, out)
	}

	// With the hash of the contract as it is, the rung passes and says so.
	dir = bindingLeaf(t)
	bin = stubs(t, "golangci-lint")
	if code, out := script(t, dir, bin, "go-static.sh", "YGG_CONTRACT_SHA256="+sha(bindingContract)); code != 0 || !strings.Contains(out, "openapi.yaml is the binding contract") ||
		!strings.Contains(calls(bin), "golangci-lint run") {
		t.Errorf("the binding contract as it is: exit %d, calls %q\n%s", code, calls(bin), out)
	}
}

func TestStaticFailsAChangedBindingContractWithAPolicyFailure(t *testing.T) {
	changed := bindingContract + "  /api/more:\n    get: {operationId: getMore}\n"
	cases := map[string]struct {
		hash  string
		edit  func(t *testing.T, dir string)
		wants string
	}{
		"a contract with other bytes": {sha(bindingContract), func(t *testing.T, dir string) {
			put(t, dir, map[string]string{"openapi.yaml": changed})
		}, "openapi.yaml is not the binding contract"},
		"a contract changed and committed": {sha(bindingContract), func(t *testing.T, dir string) {
			work(t, dir, map[string]string{"openapi.yaml": changed})
		}, "openapi.yaml is not the binding contract"},
		"a contract that is gone": {sha(bindingContract), func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, "openapi.yaml")); err != nil {
				t.Fatal(err)
			}
		}, "openapi.yaml is missing"},
		"a contract swapped for a link to the same bytes": {sha(bindingContract), func(t *testing.T, dir string) {
			put(t, dir, map[string]string{"elsewhere.yaml": bindingContract})
			if err := os.Remove(filepath.Join(dir, "openapi.yaml")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("elsewhere.yaml", filepath.Join(dir, "openapi.yaml")); err != nil {
				t.Fatal(err)
			}
		}, "openapi.yaml is not a regular file"},
		"a hash that is not one": {"not-a-hash", func(*testing.T, string) {}, "YGG_CONTRACT_SHA256"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			dir := bindingLeaf(t)
			c.edit(t, dir)
			bin := stubs(t, "golangci-lint")
			converterWrapper(t, bin)
			code, out, r := typed(t, dir, bin, "go-static.sh", "YGG_CONTRACT_SHA256="+c.hash)
			if code == 0 || !strings.Contains(out, c.wants) {
				t.Fatalf("exit %d, want a failure that says %q\n%s", code, c.wants, out)
			}
			if r == nil || r.Passed || len(r.Failures) != 1 || r.Failures[0].Kind != "policy" || !strings.Contains(r.Failures[0].Message, c.wants) {
				t.Errorf("result %+v, want one policy failure that says %q", r, c.wants)
			}
			if strings.Contains(calls(bin), "golangci-lint") {
				t.Errorf("the rung went on after the contract failed: %s", calls(bin))
			}
		})
	}
}

// photosAndAlbums is a contract with two routes that take a resource id; the leaf has a cross-tenant test for
// getPhoto only.
const photosAndAlbums = photosAPI + "  /albums/{albumId}:\n    get:\n      operationId: getAlbum\n      responses: {\"200\": {description: ok}}\n"

func TestAuthzAsksForATestOnlyForTheBuiltOperationsWhenTheRunGivesThem(t *testing.T) {
	files := map[string]string{"openapi.yaml": photosAndAlbums, "internal/photos/photos_test.go": crossTenant("getPhoto", "Handler(false, http.StatusNotFound)")}

	// Without the list every route with a resource id needs its test, as before.
	code, out := runAuthz(t, authzLeaf(t, files))
	if code == 0 || !strings.Contains(out, "missing getAlbum GET /albums/{albumId}: no passing test TestCrossTenantGetAlbum") {
		t.Errorf("no list: exit %d\n%s", code, out)
	}
	// An empty list is no list.
	if code, out := runAuthz(t, authzLeaf(t, files), "YGG_OPERATIONS="); code == 0 || !strings.Contains(out, "missing getAlbum") {
		t.Errorf("an empty list: exit %d\n%s", code, out)
	}

	// getAlbum is not built yet: it needs no test, and the plan says so.
	for _, list := range []string{"getHealth,getPhoto", "getHealth, getPhoto", "getPhoto getHealth"} {
		code, out := runAuthz(t, authzLeaf(t, files), "YGG_OPERATIONS="+list)
		if code != 0 || !strings.Contains(out, "covered getPhoto") || strings.Contains(out, "missing getAlbum") ||
			!strings.Contains(out, "later getAlbum GET /albums/{albumId}: not built yet") {
			t.Errorf("list %q: exit %d\n%s", list, code, out)
		}
	}

	// A built operation still needs its test.
	code, out = runAuthz(t, authzLeaf(t, files), "YGG_OPERATIONS=getHealth,getPhoto,getAlbum")
	if code == 0 || !strings.Contains(out, "missing getAlbum") {
		t.Errorf("getAlbum built: exit %d\n%s", code, out)
	}
	code, out = runAuthz(t, authzLeaf(t, map[string]string{"openapi.yaml": photosAndAlbums}), "YGG_OPERATIONS=getAlbum")
	if code == 0 || !strings.Contains(out, "missing getAlbum") || strings.Contains(out, "missing getPhoto") {
		t.Errorf("getAlbum alone built, no test: exit %d\n%s", code, out)
	}

	// No built route takes a resource id: nothing to do.
	code, out = runAuthz(t, authzLeaf(t, map[string]string{"openapi.yaml": photosAndAlbums}), "YGG_OPERATIONS=getHealth")
	if code != 0 || !strings.Contains(out, "no route of the built operations takes a resource id") {
		t.Errorf("only getHealth built: exit %d\n%s", code, out)
	}
}

func TestAuthzRefusesABuiltOperationTheContractLacks(t *testing.T) {
	bin := t.TempDir()
	converterWrapper(t, bin)
	copyAuthzTool(t, bin)
	dir := authzLeaf(t, map[string]string{"openapi.yaml": photosAndAlbums, "internal/photos/photos_test.go": crossTenant("getPhoto", "Handler(false, http.StatusNotFound)")})
	code, out, r := typed(t, dir, bin, "go-authz.sh", "YGG_OPERATIONS=getHealth,getPhoto,getNothing")
	want := "authz: the run built getNothing, which is no operation of openapi.yaml"
	if code == 0 || !strings.Contains(out, want) {
		t.Fatalf("exit %d, want %q\n%s", code, want, out)
	}
	if r == nil || r.Passed || len(r.Failures) != 1 || r.Failures[0].Kind != "policy" || !strings.Contains(r.Failures[0].Message, want) {
		t.Errorf("result %+v, want one policy failure", r)
	}
}

// The paragraph both build realms' implementer prompts hold, word for word (CS-T05, CS-T06).
const bindingParagraph = "**A binding contract.** When your task says that the API's contract is binding, the contract was " +
	"written whole and approved before any code, and every task builds it as written. Never change it: not " +
	"`openapi.yaml` in the API leaf, and not its copy `contracts/api.openapi.yaml` in the web leaf. A check refuses a " +
	"contract file whose bytes changed. If your task cannot be built as the contract says, do not work around it: " +
	"answer `blocked`, and say in its reason which operation is wrong and what is wrong with it."

func TestTheImplementerPromptSaysABindingContractIsNeverChanged(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("prompts", "implementer.md"))
	if err != nil {
		t.Fatal(err)
	}
	flat := strings.Join(strings.Fields(string(b)), " ")
	if !strings.Contains(flat, bindingParagraph) {
		t.Errorf("the prompt lacks the paragraph on a binding contract:\n%s", bindingParagraph)
	}
	// The rule that the contract moves with the code no longer holds for a binding contract.
	if want := "Unless the contract is binding (below), a route or a field you add or change is described in `openapi.yaml` in the same change."; !strings.Contains(flat, want) {
		t.Errorf("the prompt lacks %q", want)
	}
}
